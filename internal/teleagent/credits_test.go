package teleagent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"wild-work/internal/auth"
	"wild-work/internal/provider"
)

func TestCreditsDetailMergesAndKeepsEarliestExpiry(t *testing.T) {
	payload := `{"code":200,"data":{"pointsBalance":9291.12,"groups":[
		{"typeName":"积分福利社","active":[
			{"name":"积分福利社","balance":9291.12,"isAggregated":true,"subItems":[
				{"name":"每日登录积分","totalQuota":100,"usedQuota":0,"balance":100,"status":"active","effectiveEnd":"2026-11-28 23:59:59"},
				{"name":"每日登录积分","totalQuota":100,"usedQuota":0,"balance":100,"status":"active","effectiveEnd":"2026-12-27 23:59:59"}
			]},
			{"name":"月度积分赠礼","totalQuota":3000,"usedQuota":8.88,"balance":2991.12,"status":"consuming","effectiveEnd":"2026-11-30 23:59:59"}
		],"invalid":[
			{"name":"过期包","totalQuota":50,"usedQuota":0,"balance":50,"status":"invalid","effectiveEnd":"2026-10-01 00:00:00"}
		]}
	]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != PointsDetailPath {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()
	c := New()
	c.BaseURL = srv.URL

	primary, items, err := c.UserResourceDetail(&auth.Auth{AccessToken: "a.b.c"})
	if err != nil {
		t.Fatal(err)
	}
	if primary != 9291 {
		t.Fatalf("primary=%d want 9291", primary)
	}
	byName := map[string]provider.ResourceItem{}
	for _, it := range items {
		byName[it.Name] = it
	}
	daily, ok := byName["每日登录积分"]
	if !ok {
		t.Fatalf("missing merged daily item: %+v", items)
	}
	if daily.Total != 200 || daily.Remain != 200 {
		t.Fatalf("daily must merge two grants, got %+v", daily)
	}
	if daily.ExpireAt != "2026-11-28T23:59:59+08:00" {
		t.Fatalf("daily expiry must be earliest, got %s", daily.ExpireAt)
	}
	if !daily.Usable || daily.InfoOnly {
		t.Fatalf("active grant must be usable: %+v", daily)
	}
	expired := byName["过期包"]
	if !expired.Usable || !expired.InfoOnly {
		t.Fatalf("invalid group must be usable+info-only: %+v", expired)
	}
	if _, ok := byName["积分福利社"]; ok {
		t.Fatal("aggregated parent must not be emitted")
	}
}

func TestInvalidItemDoesNotInflateSameNameActive(t *testing.T) {
	payload := `{"code":200,"data":{"pointsBalance":100,"groups":[
		{"active":[{"name":"每日登录积分","balance":100,"effectiveEnd":"2026-12-27 23:59:59"}],
		 "invalid":[{"name":"每日登录积分","balance":50,"effectiveEnd":"2026-10-01 00:00:00"}]}]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()
	c := New()
	c.BaseURL = srv.URL
	_, items, err := c.UserResourceDetail(&auth.Auth{AccessToken: "a.b.c"})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]provider.ResourceItem{}
	for _, it := range items {
		byName[it.Name] = it
	}
	if got := byName["每日登录积分"]; got.Remain != 100 || !got.Usable || got.InfoOnly {
		t.Fatalf("active must stay 100 and usable: %+v", got)
	}
	inv, ok := byName["每日登录积分（已失效）"]
	if !ok || inv.Remain != 50 || !inv.Usable || !inv.InfoOnly {
		t.Fatalf("expired grant must be displayed separately: %+v", items)
	}
}

func TestModelsDynamicUnionAndPricing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != ModelOptionsPath {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"code":200,"data":{"models":[
			{"model":"chat-pro","display_name":"智能","category_name":"通用","points_multiplier":0.6,"description":"日常首选","capabilities":{"input":{"image":false}}},
			{"model":"chat-flagship","display_name":"旗舰","category_name":"通用","points_multiplier":"1.0"},
			{"model":"chat-vision","display_name":"视觉","points_multiplier":2,"capabilities":{"input":{"image":true}}}
		]}}`))
	}))
	defer srv.Close()
	c := New()
	c.BaseURL = srv.URL
	a := &auth.Auth{AccessToken: "a.b.c"}

	models, err := c.FetchModels(a)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 3 || models[2].ID != "chat-vision" || !models[2].SupportsImages {
		t.Fatalf("unexpected dynamic models: %+v", models)
	}
	if models[0].ContextWindow != 1_000_000 || models[0].MaxTokens != 393_216 || !models[0].ContextFromProbe {
		t.Fatalf("chat-pro 应补上探测容量（1M/393216，probe 来源）: %+v", models[0])
	}
	if models[2].ContextWindow != 0 || models[2].MaxTokens != 0 || models[2].ContextFromProbe {
		t.Fatalf("未知模型不得编造容量: %+v", models[2])
	}
	if !c.knownModel("chat-vision") || !c.knownModel("chat-pro") {
		t.Fatal("knownModel must include dynamic + static")
	}
	pricing, err := c.FetchModelPricing(a)
	if err != nil {
		t.Fatal(err)
	}
	if len(pricing) != 3 || pricing[0].Rate != 0.6 || pricing[0].Explicit == nil || !*pricing[0].Explicit {
		t.Fatalf("unexpected pricing: %+v", pricing)
	}
	if pricing[1].Rate != 1.0 {
		t.Fatalf("string multiplier must parse, got %v", pricing[1].Rate)
	}
}

func TestCheckinStates(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case CheckDayTaskPath:
			_, _ = w.Write([]byte(`{"code":200,"data":{"activity_data":[
				{"action_text":"立即签到","action_status":"incomplete","jump_url":"/superCowork/sapi/user/portal/companyStore/checkTask?type=daily_login"}]}}`))
		case APIPrefix + "/user/portal/companyStore/checkTask":
			calls++
			if r.URL.Query().Get("type") != "daily_login" {
				t.Errorf("missing daily_login query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"code":200,"data":[]}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	c := New()
	c.BaseURL = srv.URL

	rep, err := c.DailyCheckinReport(&auth.Auth{AccessToken: "a.b.c"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Status != "claimed" || calls != 1 {
		t.Fatalf("incomplete must claim exactly once: %+v calls=%d", rep, calls)
	}
}

func TestCheckinAlreadyCompletedDoesNotClaim(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != CheckDayTaskPath {
			calls++
		}
		_, _ = w.Write([]byte(`{"code":200,"data":{"activity_data":[
			{"action_text":"已签到","action_status":"completed","jump_url":"/superCowork/sapi/user/portal/companyStore/checkTask?type=daily_login"}]}}`))
	}))
	defer srv.Close()
	c := New()
	c.BaseURL = srv.URL
	rep, err := c.DailyCheckinReport(&auth.Auth{AccessToken: "a.b.c"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Status != "already_claimed" || calls != 0 {
		t.Fatalf("completed must not claim: %+v calls=%d", rep, calls)
	}
}

func TestStaticModelsCarryProbedCaps(t *testing.T) {
	want := map[string]modelCaps{
		"chat-pro":      {1_000_000, 393_216},
		"chat-flagship": {1_000_000, 393_216},
		"chat-flash":    {1_000_000, 131_072},
	}
	models := StaticModels()
	if len(models) != 3 {
		t.Fatalf("want 3 static models, got %d", len(models))
	}
	for _, m := range models {
		w := want[m.ID]
		if m.ContextWindow != w.contextWindow || m.MaxTokens != w.maxTokens || !m.ContextFromProbe {
			t.Fatalf("%s 静态兜底应带探测容量 %+v: %+v", m.ID, w, m)
		}
	}
	// 返回副本：调用方改动不得污染共享表。
	models[0].ContextWindow = 1
	if got := StaticModels()[0].ContextWindow; got != 1_000_000 {
		t.Fatalf("StaticModels 必须返回副本，got %d", got)
	}
}

func TestProbedCapsCoverXingWhenDynamic(t *testing.T) {
	got := withProbedCaps(provider.ModelInfo{ID: "xing4.1-preview", Name: "xing4.1-preview"})
	if got.ContextWindow != 1_024_000 || got.MaxTokens != 128_000 || !got.ContextFromProbe {
		t.Fatalf("xing 出现在动态目录时应补 1M/128K，且不改静态白名单: %+v", got)
	}
	for _, m := range StaticModels() {
		if m.ID == "xing4.1-preview" {
			t.Fatal("xing 未证实可路由，不得进静态兜底表")
		}
	}
}

func TestModelOptionsParseArrayEnvelope(t *testing.T) {
	var raw json.RawMessage = []byte(`{"models":[{"model":"m1","display_name":"M1","points_multiplier":1}]}`)
	opts, err := parseModelOptions(raw)
	if err != nil || len(opts) != 1 || opts[0].Model != "m1" {
		t.Fatalf("parse failed: %+v %v", opts, err)
	}
}

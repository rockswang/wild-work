package raccoon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"wild-work/internal/auth"
)

// fakeGrantUpstream 假 /login/points/grant 端点：记录收到的身份头。
type fakeGrantUpstream struct {
	srv        *httptest.Server
	platform   string
	clientName string
	clientVer  string
	auth       string
	endpoint   string
	reply      string
}

func newFakeGrant(t *testing.T, reply string) *fakeGrantUpstream {
	f := &fakeGrantUpstream{reply: reply}
	mux := http.NewServeMux()
	handle := func(ep string) {
		mux.HandleFunc(ep, func(w http.ResponseWriter, r *http.Request) {
			f.platform = r.Header.Get("X-Client-Platform")
			f.clientName = r.Header.Get("X-Client-Name")
			f.clientVer = r.Header.Get("X-Client-Version")
			f.auth = r.Header.Get("Authorization")
			f.endpoint = ep
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(f.reply))
		})
	}
	handle(EpDesktopLoginGrant)
	handle(EpMobileLoginGrant)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func onbTestAuth() *auth.Auth {
	return &auth.Auth{Kind: "raccoon", UID: "pu-test", AccessToken: "tok"}
}

// TestClaimOnboardingDesktopHeaders 桌面端任务带 raccoon-work + desktop-<os> + v1.1.5。
func TestClaimOnboardingDesktopHeaders(t *testing.T) {
	f := newFakeGrant(t, `{"code":0,"data":{"granted":true,"popup":{"source":"desktop_login","points":3000}}}`)
	c := &Client{AuthBase: f.srv.URL}
	dir := t.TempDir()
	granted, points, row, err := c.ClaimOnboardingTask(onbTestAuth(), OnboardingTaskKeyDesktop, dir)
	if err != nil {
		t.Fatalf("ClaimOnboardingTask: %v", err)
	}
	if !granted || points != 3000 || !row.Done {
		t.Fatalf("granted=%v points=%d done=%v", granted, points, row.Done)
	}
	if f.platform != "desktop-"+runtime.GOOS || f.clientName != "raccoon-work" || f.clientVer != "v1.1.5" {
		t.Fatalf("桌面身份头不对: platform=%s name=%s ver=%s", f.platform, f.clientName, f.clientVer)
	}
	if f.endpoint != EpDesktopLoginGrant {
		t.Fatalf("端点不对: %s", f.endpoint)
	}
	if !strings.HasPrefix(f.auth, "Bearer tok") {
		t.Fatalf("鉴权头不对: %s", f.auth)
	}
	// 台账已落（该账号自己的桶里）
	store := loadOnboardingStore(dir)
	if store["pu-test"][OnboardingTaskKeyDesktop] <= 0 {
		t.Fatal("领取后台账必须落在该账号的桶里")
	}
}

// TestClaimOnboardingMobileHeaders 手机端任务带 app-android + v1.0.3、打手机端端点。
func TestClaimOnboardingMobileHeaders(t *testing.T) {
	f := newFakeGrant(t, `{"code":0,"data":{"granted":false}}`)
	c := &Client{AuthBase: f.srv.URL}
	dir := t.TempDir()
	granted, points, row, err := c.ClaimOnboardingTask(onbTestAuth(), OnboardingTaskKeyMobile, dir)
	if err != nil {
		t.Fatalf("ClaimOnboardingTask: %v", err)
	}
	// granted=false = 早已领过：幂等落定，本轮不加分但状态转为 done
	if granted || points != 0 || !row.Done {
		t.Fatalf("granted=%v points=%d done=%v（false 应视为已落定）", granted, points, row.Done)
	}
	if f.platform != "app-android" || f.clientVer != "v1.0.3" {
		t.Fatalf("手机身份头不对: platform=%s ver=%s", f.platform, f.clientVer)
	}
	if f.endpoint != EpMobileLoginGrant {
		t.Fatalf("端点不对: %s", f.endpoint)
	}
}

// TestClaimOnboardingIdempotentLedger 台账已结算时不得再打上游（幂等收敛）。
func TestClaimOnboardingIdempotentLedger(t *testing.T) {
	f := newFakeGrant(t, `{"code":0,"data":{"granted":true,"popup":{"points":3000}}}`)
	c := &Client{AuthBase: f.srv.URL}
	dir := t.TempDir()
	if _, _, _, err := c.ClaimOnboardingTask(onbTestAuth(), OnboardingTaskKeyDesktop, dir); err != nil {
		t.Fatal(err)
	}
	f.auth = "" // 第二次请求前清观测
	if _, _, _, err := c.ClaimOnboardingTask(onbTestAuth(), OnboardingTaskKeyDesktop, dir); err != nil {
		t.Fatal(err)
	}
	if f.auth != "" {
		t.Fatal("台账已结算的任务不得再打上游")
	}
}

// TestOnboardingStatusOf 快照与台账一致（含按 uid 分桶的隔离性）。
func TestOnboardingStatusOf(t *testing.T) {
	dir := t.TempDir()
	st := OnboardingStatusOf(dir, "pu-a")
	if len(st.Tasks) != 2 || st.Unclaimed != 2 || st.Total != 6000 {
		t.Fatalf("空台账快照不对: %+v", st)
	}
	// 手写一条台账（pu-a 桶）
	store := onboardingStore{"pu-a": onboardingLedger{OnboardingTaskKeyDesktop: 12345}}
	if err := saveOnboardingStore(dir, store); err != nil {
		t.Fatal(err)
	}
	st = OnboardingStatusOf(dir, "pu-a")
	if st.Unclaimed != 1 || st.Tasks[0].Done != true || st.Tasks[1].Done != false {
		t.Fatalf("落账后快照不对: %+v", st)
	}
	// 跨账号隔离：pu-b 不得看到 pu-a 的记录（2026-12-07 实测 bug 回归护栏）
	stB := OnboardingStatusOf(dir, "pu-b")
	if stB.Unclaimed != 2 || stB.Tasks[0].Done || stB.Tasks[1].Done {
		t.Fatalf("pu-b 必须仍是待领取（台账按 uid 分桶）: %+v", stB)
	}
	// 坏 JSON 不炸
	_ = os.WriteFile(filepath.Join(dir, raccoonOnboardingFile), []byte("not json"), 0o600)
	st = OnboardingStatusOf(dir, "pu-a")
	if st.Unclaimed != 2 {
		t.Fatal("坏 JSON 应退回空台账")
	}
	// 旧格式（全局一份 {taskKey: 时刻}）应被丢弃：它本身就是跨账号串号的 bug 产物
	_ = os.WriteFile(filepath.Join(dir, raccoonOnboardingFile), []byte(`{"desktop_login_grant":123}`), 0o600)
	st = OnboardingStatusOf(dir, "pu-a")
	if st.Unclaimed != 2 || st.Tasks[0].Done {
		t.Fatal("旧全局格式应丢弃（无法归属账号）")
	}
	_, _ = json.Marshal(st)
}

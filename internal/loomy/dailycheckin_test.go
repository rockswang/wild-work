package loomy

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"wild-work/internal/auth"
	"wild-work/internal/provider"
)

// 本文件锁定「Loomy 工作区每日签到」的协议形状与状态机（2026-12-29 接入）。
//
// 依据（离线取证，未打上游）：本机 magpie 插件 opencode-cn-ai-auth 的
// src/vendors/loomy/api.ts（workspaceRead / businessHeaders / fetchDailyCheckIn /
// claimDailyCheckIn）与 daily-checkin.ts（claimDailyCheckIn 的状态映射）。
// 它走 loomy.xunfei.cn/api/workspace（**不是**网关 /api/v1），信封是 {success,data}
// 而不是 {code:"000000",data} —— 两条链路不能共用一个解析器。

// dcSummary 组一个工作区 summary 信封。
func dcSummary(state string) string {
	return `{"success":true,"data":{"permanent":100,"daily":50,"dailyCheckIn":` + state + `}}`
}

// dcOK 组一个领取成功回执。
func dcOK(state string) string {
	return `{"success":true,"data":{"dailyCheckIn":` + state + `}}`
}

const (
	dcAvailable = `{"status":"available","amount":2000,"businessDate":"2026-12-29","resetsAt":"2026-12-29T16:00:00.000Z"}`
	dcClaimed   = `{"status":"claimed","amount":2000,"businessDate":"2026-12-29","resetsAt":"2026-12-29T16:00:00.000Z"}`
)

// newDailyCheckinServer 造一个同时应答工作区与 pet-work 的假上游。
//
// summary / claim 传 nil 表示该端点回 404（模拟「账号没有这个活动」或旧上游）。
// petSnap 为空串表示 pet-work 端点回 404。
func newDailyCheckinServer(t *testing.T,
	summary func(w http.ResponseWriter, r *http.Request),
	claim func(w http.ResponseWriter, r *http.Request),
	petSnap string,
) (*Client, *int32, *int32) {
	t.Helper()
	var claimHits, petHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case EpPointsSummary:
			if summary == nil {
				http.NotFound(w, r)
				return
			}
			summary(w, r)
		case EpDailyCheckIn:
			atomic.AddInt32(&claimHits, 1)
			if claim == nil {
				http.NotFound(w, r)
				return
			}
			claim(w, r)
		case EpPetWork:
			if petSnap == "" {
				http.NotFound(w, r)
				return
			}
			_, _ = io.WriteString(w, petSnap)
		case EpPetWorkRewards:
			atomic.AddInt32(&petHits, 1)
			_, _ = io.WriteString(w, okEnvelope(
				`{"businessDate":"2026-10-17","granted":true,"duplicate":false,"grantedPoints":100,`+
					`"grantedTierIds":["tier_1"],"status":{"earnedPointsToday":100,"rewardedTierIds":["tier_1"],"dailyRewardCapped":false}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c := New()
	c.Base = srv.URL
	c.WorkspaceBase = srv.URL
	return c, &claimHits, &petHits
}

// jsonBody 写一个 200 JSON 响应。
func jsonBody(body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body)
	}
}

// TestDailyCheckInRequestShape 守门：工作区两个端点的路径/方法/头/请求体。
//
// 依据 businessHeaders（只有 Accept + token）与 claimDailyCheckIn（body 只有 businessDate）。
func TestDailyCheckInRequestShape(t *testing.T) {
	type capture struct{ path, method, token, accept, authz, tp, version, ctype, body string }
	var seen []capture
	c, _, _ := newDailyCheckinServer(t,
		func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			seen = append(seen, capture{path: r.URL.Path, method: r.Method,
				token: r.Header.Get("token"), accept: r.Header.Get("Accept"),
				authz: r.Header.Get("Authorization"), tp: r.Header.Get("traceparent"),
				version: r.Header.Get("loomy-version"), ctype: r.Header.Get("Content-Type"), body: string(b)})
			_, _ = io.WriteString(w, dcSummary(dcAvailable))
		},
		func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			seen = append(seen, capture{path: r.URL.Path, method: r.Method,
				token: r.Header.Get("token"), accept: r.Header.Get("Accept"),
				authz: r.Header.Get("Authorization"), tp: r.Header.Get("traceparent"),
				version: r.Header.Get("loomy-version"), ctype: r.Header.Get("Content-Type"), body: string(b)})
			_, _ = io.WriteString(w, dcOK(dcClaimed))
		},
		"")

	a := testAuth()
	if _, err := c.ClaimDailyCheckIn(a); err != nil {
		t.Fatalf("ClaimDailyCheckIn: %v", err)
	}
	if len(seen) != 2 {
		t.Fatalf("请求数 = %d, want 2（读状态 + 领取）", len(seen))
	}
	read, claim := seen[0], seen[1]

	if read.path != EpPointsSummary || read.method != http.MethodGet {
		t.Fatalf("读状态 = %s %s, want GET %s", read.method, read.path, EpPointsSummary)
	}
	if claim.path != EpDailyCheckIn || claim.method != http.MethodPost {
		t.Fatalf("领取 = %s %s, want POST %s", claim.method, claim.path, EpDailyCheckIn)
	}
	for _, g := range []capture{read, claim} {
		if g.token != a.AccessToken {
			t.Fatalf("%s 的 token 头 = %q, want session", g.path, g.token)
		}
		if g.accept != "application/json" {
			t.Fatalf("%s 的 Accept = %q, want application/json", g.path, g.accept)
		}
		// 工作区不是推理网关：Authorization / traceparent / loomy-version 都不该出现。
		if g.authz != "" || g.tp != "" || g.version != "" {
			t.Fatalf("%s 带了网关头：authz=%q tp=%q version=%q", g.path, g.authz, g.tp, g.version)
		}
	}
	if read.ctype != "" {
		t.Fatalf("读状态不该带 Content-Type，got %q", read.ctype)
	}
	if claim.ctype != "application/json" {
		t.Fatalf("领取的 Content-Type = %q, want application/json", claim.ctype)
	}
	// 请求体只能有 businessDate 一个字段（多传的字段上游不认）。
	var body map[string]any
	if err := json.Unmarshal([]byte(claim.body), &body); err != nil {
		t.Fatalf("领取请求体不是 JSON: %v (%s)", err, claim.body)
	}
	if len(body) != 1 || body["businessDate"] != "2026-12-29" {
		t.Fatalf("领取请求体 = %v, want 只有 businessDate=2026-12-29", body)
	}
}

// TestDailyCheckInClaimed 可领 → 领取一次，报 +2000 分。
func TestDailyCheckInClaimed(t *testing.T) {
	c, claimHits, _ := newDailyCheckinServer(t,
		jsonBody(dcSummary(dcAvailable)), jsonBody(dcOK(dcClaimed)), "")
	rep, err := c.ClaimDailyCheckIn(testAuth())
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if rep.Status != provider.CheckinClaimed {
		t.Fatalf("Status = %v, want claimed", rep.Status)
	}
	if rep.Amount != 2000 {
		t.Fatalf("Amount = %d, want 2000", rep.Amount)
	}
	if !strings.Contains(rep.Msg, "2000") {
		t.Fatalf("Msg 应含金额: %q", rep.Msg)
	}
	if got := atomic.LoadInt32(claimHits); got != 1 {
		t.Fatalf("领取请求 = %d, want 1", got)
	}
}

// TestDailyCheckInAlreadyClaimed 今日已领：一个写请求都不发。
func TestDailyCheckInAlreadyClaimed(t *testing.T) {
	c, claimHits, _ := newDailyCheckinServer(t,
		jsonBody(dcSummary(dcClaimed)), jsonBody(dcOK(dcClaimed)), "")
	rep, err := c.ClaimDailyCheckIn(testAuth())
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if rep.Status != provider.CheckinAlready {
		t.Fatalf("Status = %v, want already_claimed", rep.Status)
	}
	if rep.Amount != 0 {
		t.Fatalf("Amount = %d, want 0（已领不是本次发放）", rep.Amount)
	}
	if !strings.Contains(rep.Msg, "2000") {
		t.Fatalf("Msg 应带上游金额: %q", rep.Msg)
	}
	if got := atomic.LoadInt32(claimHits); got != 0 {
		t.Fatalf("已领仍发了 %d 次领取请求", got)
	}
}

// TestDailyCheckInAbsentOrInactive 没有这个活动（含企业账号）不发写请求。
func TestDailyCheckInAbsentOrInactive(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"字段缺失", `{"success":true,"data":{"permanent":100}}`},
		{"inactive", dcSummary(`{"status":"inactive"}`)},
		{"状态值未知", dcSummary(`{"status":"weird"}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, claimHits, _ := newDailyCheckinServer(t, jsonBody(tc.body), jsonBody(dcOK(dcClaimed)), "")
			rep, err := c.ClaimDailyCheckIn(testAuth())
			if err != nil {
				t.Fatalf("err = %v, want nil（没有活动不是错误）", err)
			}
			if rep.Status != provider.CheckinNoCampaign {
				t.Fatalf("Status = %v, want no_campaign", rep.Status)
			}
			if got := atomic.LoadInt32(claimHits); got != 0 {
				t.Fatalf("没有活动却发了 %d 次领取请求", got)
			}
		})
	}
}

// TestDailyCheckInNoBusinessDate available 但不给业务日：不猜日期、不发写请求。
func TestDailyCheckInNoBusinessDate(t *testing.T) {
	c, claimHits, _ := newDailyCheckinServer(t,
		jsonBody(dcSummary(`{"status":"available","amount":2000}`)), jsonBody(dcOK(dcClaimed)), "")
	rep, err := c.ClaimDailyCheckIn(testAuth())
	if err == nil {
		t.Fatal("缺业务日必须返回 error（不得猜日期去写）")
	}
	if rep.Status == provider.CheckinClaimed {
		t.Fatal("缺业务日不得报 claimed")
	}
	if got := atomic.LoadInt32(claimHits); got != 0 {
		t.Fatalf("缺业务日却发了 %d 次领取请求", got)
	}
}

// TestDailyCheckInReadFailure 读状态失败：不领取，也不假成功。
func TestDailyCheckInReadFailure(t *testing.T) {
	cases := []struct {
		name string
		fn   func(http.ResponseWriter, *http.Request)
	}{
		{"success=false", jsonBody(`{"success":false,"code":"500","error":"boom"}`)},
		{"5xx", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }},
		{"非 JSON", jsonBody(`<html>oops</html>`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, claimHits, _ := newDailyCheckinServer(t, tc.fn, jsonBody(dcOK(dcClaimed)), "")
			rep, err := c.ClaimDailyCheckIn(testAuth())
			if err == nil {
				t.Fatal("读状态失败必须返回 error")
			}
			if rep.Status == provider.CheckinClaimed {
				t.Fatal("读状态失败不得报 claimed")
			}
			if !rep.Status.Retryable() {
				t.Fatalf("Status = %v 应可重试", rep.Status)
			}
			if got := atomic.LoadInt32(claimHits); got != 0 {
				t.Fatalf("读状态失败却发了 %d 次领取请求", got)
			}
		})
	}
}

// TestDailyCheckInVerificationRequired 需要安全验证：如实提示，不重试、不假成功。
func TestDailyCheckInVerificationRequired(t *testing.T) {
	c, _, _ := newDailyCheckinServer(t,
		jsonBody(dcSummary(dcAvailable)),
		jsonBody(`{"success":false,"code":"FREE_REWARD_VERIFICATION_REQUIRED","error":"verification required"}`),
		"")
	rep, err := c.ClaimDailyCheckIn(testAuth())
	if err == nil {
		t.Fatal("需要安全验证必须返回 error（不能报成功）")
	}
	if rep.Status == provider.CheckinClaimed {
		t.Fatal("需要安全验证不得报 claimed")
	}
	if !strings.Contains(rep.Msg, "安全验证") {
		t.Fatalf("Msg 应提示去主窗口完成安全验证: %q", rep.Msg)
	}
}

// TestDailyCheckInSessionDead 100002（HTTP 200 业务码 / 失败信封）都必须类型化为 ErrSessionDead。
func TestDailyCheckInSessionDead(t *testing.T) {
	t.Run("读状态被拒", func(t *testing.T) {
		c, claimHits, _ := newDailyCheckinServer(t,
			jsonBody(`{"success":false,"code":"100002","error":"未登录或登录已失效"}`), jsonBody(dcOK(dcClaimed)), "")
		_, err := c.ClaimDailyCheckIn(testAuth())
		var perr *provider.Error
		if !errors.As(err, &perr) || perr.Kind != provider.ErrSessionDead {
			t.Fatalf("err = %v, want ErrSessionDead", err)
		}
		if got := atomic.LoadInt32(claimHits); got != 0 {
			t.Fatalf("登录失效仍发了 %d 次领取请求", got)
		}
	})
	t.Run("领取被拒", func(t *testing.T) {
		c, _, _ := newDailyCheckinServer(t,
			jsonBody(dcSummary(dcAvailable)),
			jsonBody(`{"success":false,"code":"100002","error":"未登录或登录已失效"}`), "")
		_, err := c.ClaimDailyCheckIn(testAuth())
		var perr *provider.Error
		if !errors.As(err, &perr) || perr.Kind != provider.ErrSessionDead {
			t.Fatalf("err = %v, want ErrSessionDead", err)
		}
	})
	t.Run("401", func(t *testing.T) {
		c, _, _ := newDailyCheckinServer(t,
			func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) },
			jsonBody(dcOK(dcClaimed)), "")
		_, err := c.ClaimDailyCheckIn(testAuth())
		var perr *provider.Error
		if !errors.As(err, &perr) || perr.Kind != provider.ErrSessionDead {
			t.Fatalf("err = %v, want ErrSessionDead", err)
		}
	})
}

// TestDailyCheckInReceiptMismatch 回执没确认（状态/业务日不一致）不得报 claimed。
func TestDailyCheckInReceiptMismatch(t *testing.T) {
	cases := []struct{ name, body string }{
		{"仍是 available", dcOK(`{"status":"available","amount":2000,"businessDate":"2026-12-29"}`)},
		{"业务日不一致", dcOK(`{"status":"claimed","amount":2000,"businessDate":"2026-12-28"}`)},
		{"缺 dailyCheckIn", `{"success":true,"data":{}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _ := newDailyCheckinServer(t, jsonBody(dcSummary(dcAvailable)), jsonBody(tc.body), "")
			rep, err := c.ClaimDailyCheckIn(testAuth())
			if err == nil {
				t.Fatal("回执未确认必须返回 error")
			}
			if rep.Status == provider.CheckinClaimed {
				t.Fatalf("回执未确认不得报 claimed（body=%s）", tc.body)
			}
		})
	}
}

// TestDailyCheckInNoToken 零 token 不得发任何请求。
func TestDailyCheckInNoToken(t *testing.T) {
	c, claimHits, petHits := newDailyCheckinServer(t, jsonBody(dcSummary(dcAvailable)), jsonBody(dcOK(dcClaimed)), "")
	for _, a := range []*auth.Auth{nil, {Kind: "loomy"}, {Kind: "loomy", AccessToken: "  "}} {
		rep, err := c.ClaimDailyCheckIn(a)
		if rep.Status != provider.CheckinNoToken {
			t.Fatalf("Status = %v, want no_token", rep.Status)
		}
		if err != nil {
			t.Fatalf("no_token 不应同时返回 error: %v", err)
		}
	}
	if atomic.LoadInt32(claimHits) != 0 || atomic.LoadInt32(petHits) != 0 {
		t.Fatal("零 token 却发了上游请求")
	}
}

// TestDailyCheckinReportCombines 签到与宠物打工合并：金额相加、文案都带上。
func TestDailyCheckinReportCombines(t *testing.T) {
	c, claimHits, petHits := newDailyCheckinServer(t,
		jsonBody(dcSummary(dcAvailable)), jsonBody(dcOK(dcClaimed)), snapJSON)
	rep, err := c.DailyCheckinReport(testAuth())
	if err != nil {
		t.Fatalf("DailyCheckinReport: %v", err)
	}
	if rep.Status != provider.CheckinClaimed {
		t.Fatalf("Status = %v, want claimed", rep.Status)
	}
	if rep.Amount != 2100 { // 每日签到 2000 + 宠物打工 100
		t.Fatalf("Amount = %d, want 2100（两份相加）", rep.Amount)
	}
	for _, want := range []string{"每日签到", "宠物打工", "2000", "100"} {
		if !strings.Contains(rep.Msg, want) {
			t.Fatalf("Msg 缺 %q: %q", want, rep.Msg)
		}
	}
	if atomic.LoadInt32(claimHits) != 1 || atomic.LoadInt32(petHits) != 1 {
		t.Fatalf("请求次数 = %d/%d, want 1/1", claimHits, petHits)
	}
}

// TestDailyCheckinReportDailyClaimedPetNotAchieved 签到已到账、宠物打工未达档位：
// 本次签到算成功（否则面板显示「失败」而账上多了 2000 分），文案如实附注。
func TestDailyCheckinReportDailyClaimedPetNotAchieved(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case EpPointsSummary:
			_, _ = io.WriteString(w, dcSummary(dcAvailable))
		case EpDailyCheckIn:
			_, _ = io.WriteString(w, dcOK(dcClaimed))
		case EpPetWork:
			_, _ = io.WriteString(w, snapJSON)
		case EpPetWorkRewards:
			_, _ = io.WriteString(w, okEnvelope(
				`{"businessDate":"2026-10-17","granted":false,"duplicate":false,"grantedPoints":0,"grantedTierIds":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := New()
	c.Base = srv.URL
	c.WorkspaceBase = srv.URL

	rep, err := c.DailyCheckinReport(testAuth())
	if err != nil {
		t.Fatalf("err = %v, want nil（签到已到账，不应把整次签到标失败）", err)
	}
	if rep.Status != provider.CheckinClaimed {
		t.Fatalf("Status = %v, want claimed", rep.Status)
	}
	if rep.Amount != 2000 {
		t.Fatalf("Amount = %d, want 2000", rep.Amount)
	}
	if !strings.Contains(rep.Msg, "档位") && !strings.Contains(rep.Msg, "轮次") {
		t.Fatalf("Msg 应说明宠物打工未达档位: %q", rep.Msg)
	}
}

// TestDailyCheckinReportSkipsPetOnSessionDead 工作区已判登录失效时，不再打宠物打工接口。
func TestDailyCheckinReportSkipsPetOnSessionDead(t *testing.T) {
	var petCalls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case EpPointsSummary:
			_, _ = io.WriteString(w, `{"success":false,"code":"100002","error":"未登录或登录已失效"}`)
		case EpPetWork, EpPetWorkRewards:
			atomic.AddInt32(&petCalls, 1)
			_, _ = io.WriteString(w, snapJSON)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := New()
	c.Base = srv.URL
	c.WorkspaceBase = srv.URL

	_, err := c.DailyCheckinReport(testAuth())
	var perr *provider.Error
	if !errors.As(err, &perr) || perr.Kind != provider.ErrSessionDead {
		t.Fatalf("err = %v, want ErrSessionDead", err)
	}
	if got := atomic.LoadInt32(&petCalls); got != 0 {
		t.Fatalf("登录失效后仍打了 %d 次宠物打工接口", got)
	}
}

// TestDailyCheckinReportWithoutWorkspaceFeature 旧上游/无此活动（404）时行为与改造前一致：
// 只看宠物打工，不把 404 当登录失效。
func TestDailyCheckinReportWithoutWorkspaceFeature(t *testing.T) {
	c, _, petHits := newDailyCheckinServer(t, nil, nil, snapJSON)
	rep, err := c.DailyCheckinReport(testAuth())
	if err != nil {
		t.Fatalf("DailyCheckinReport: %v", err)
	}
	if rep.Status != provider.CheckinClaimed {
		t.Fatalf("Status = %v, want claimed（宠物打工成功）", rep.Status)
	}
	if rep.Amount != 100 {
		t.Fatalf("Amount = %d, want 100（只有宠物打工）", rep.Amount)
	}
	if got := atomic.LoadInt32(petHits); got != 1 {
		t.Fatalf("pet 领奖请求 = %d, want 1", got)
	}
}

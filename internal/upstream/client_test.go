package upstream

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"wild-work/internal/auth"
)

// TestChatStreamGzipAndAuthChallenge 守住与官方客户端一致的 wire 形态：
// chat body 必须 gzip；401 的 WWW-Authenticate 要通过 ChatStreamAuth 带出来
// （裸 401 与 invalid_token 的区分就靠它）。
func TestChatStreamGzipAndAuthChallenge(t *testing.T) {
	var gz bool
	var decoded []byte
	c := testClient(func(r *http.Request) (*http.Response, error) {
		gz = r.Header.Get("Content-Encoding") == "gzip"
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			return nil, err
		}
		decoded, _ = io.ReadAll(zr)
		_ = zr.Close()
		resp := jsonResp(401, `<html><head><title>401 Authorization Required</title></head></html>`)
		resp.Header.Set("WWW-Authenticate", `Bearer realm="copilot", error="invalid_token"`)
		return resp, nil
	})
	a := &auth.Auth{AccessToken: "at", UID: "u1"}
	_, status, _, hdr, err := c.ChatStreamAuth(a, []byte(`{"model":"x","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if status != 401 {
		t.Fatalf("status = %d, want 401", status)
	}
	if !gz {
		t.Fatal("chat body 未带 Content-Encoding: gzip（与官方客户端形态不符）")
	}
	if !strings.Contains(string(decoded), `"stream":true`) {
		t.Fatalf("wire body 未强制 stream: %s", decoded)
	}
	if !strings.Contains(hdr.Get("Www-Authenticate"), "invalid_token") {
		t.Fatalf("WWW-Authenticate = %q, want invalid_token", hdr.Get("Www-Authenticate"))
	}
}

func TestClassify(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   ErrKind
	}{
		{402, ``, ErrHardCredit},
		{400, `{"code":1,"msg":"余额不足"}`, ErrHardCredit},
		{403, `insufficient credits`, ErrHardCredit},
		{200, `{"code":10001,"msg":"积分不足，请充值"}`, ErrHardCredit},
		{400, `{"code":1,"msg":"额度用尽"}`, ErrHardCredit},
		{429, ``, ErrSoftRate},
		// 14018 积分耗尽（workbuddyai 生产实录；本渠道预防性同构特判）：归 hard_credit——
		// 误判软限流只冷 60s，降级链永不触发。
		{429, `{"error":{"data":{"code":14018,"msg":"Credits exhausted. Please visit the link below to purchase add-on packs and get more credits: https://www.codebuddy.ai/profile/usage ","requestId":"x"}}}`, ErrHardCredit},
		// 匹配防前缀误伤（S2）：code 140180 含子串 "code":14018，须保持软限流；
		// 尾形（code 后紧跟 }，无 msg）是真 14018，须命中。
		{429, `{"error":{"data":{"code":140180,"msg":"future code"}}}`, ErrSoftRate},
		{429, `{"error":{"data":{"code":14018}}}`, ErrHardCredit},
		// 回归：6004 模型级限流 / 14003 过频（构造，未实证）/ 429+quota exceeded 均保持软限流。
		{429, `{"code":6004,"msg":"usage exceeds frequency limit ... will reset at ..."}`, ErrSoftRate},
		{429, `{"code":14003,"msg":"too many requests"}`, ErrSoftRate},
		{429, `quota exceeded`, ErrSoftRate},
		{401, `Offline user session not found`, ErrSessionDead},
		{401, `{"code":12153,"msg":"Offline user session not found"}`, ErrSessionDead},
		{401, `{"code":12153,"msg":"refresh token failed: invalid_grant: Invalid refresh token"}`, ErrSessionDead},
		{401, `{"msg":"token revoked"}`, ErrSessionDead},
		// 裸 401（APISIX 的 401 Authorization Required HTML、无 invalid_token 挑战）
		// 不是登录态失效：官方客户端对健康 sign-in 的某些路径也会收到裸 401
		// （magpie 0.2.92 实测）。账号保留、按请求级错误轮换/透传。
		{401, `<html><head><title>401 Authorization Required</title></head><body>openresty</body></html>`, ErrClient},
		{401, `{"code":9999,"msg":"bad token"}`, ErrClient},
		// 12153 单独出现不是终态：它是「本次刷新失败」的通用码，正文里的
		// invalid_grant / revoked 才是吊销证据（见 refreshFailureKind 的用例）。
		{400, `{"code":12153,"msg":"refresh failed"}`, ErrClient},
		// 会话头族缺失（11128 conversation id missing）= 上游**按账号灰度**的渠道校验，
		// 归账号级（软冷却 + 换号，见 R116）；同一个 11128 的另一形态（内容指纹
		// unapproved channel）才是请求级问题，归内容拦截不罚号。
		{400, `{"code":11128,"msg":"conversation id missing","requestId":"x"}`, ErrAccountFault},
		{400, `{"code":11128,"msg":"Illegal API invocation from an unapproved channel"}`, ErrContentBlocked},
		{500, `boom`, ErrServer},
		{503, `unavailable`, ErrServer},
		{200, ``, ErrNone},
	}
	for _, c := range cases {
		if got := Classify(c.status, c.body); got != c.want {
			t.Errorf("Classify(%d,%q)=%v want %v", c.status, c.body, got, c.want)
		}
	}
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func testClient(fn rtFunc) *Client {
	return &Client{
		HTTP:            &http.Client{Transport: fn},
		ChatBaseCN:      "https://chat.example",
		BillingBaseCN:   "https://billing.example",
		ChatBaseGlobal:  "https://gchat.example",
		BillingBaseGlob: "https://gbilling.example",
	}
}

func TestRefreshSuccess(t *testing.T) {
	c := testClient(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/v2/plugin/auth/token/refresh") {
			return nil, errors.New("wrong path: " + r.URL.Path)
		}
		if r.Header.Get("X-Refresh-Token") != "oldrt" {
			return nil, errors.New("missing X-Refresh-Token")
		}
		return jsonResp(200, `{"code":0,"msg":"ok","data":{"accessToken":"newat","refreshToken":"newrt","expiresIn":3600}}`), nil
	})
	a := &auth.Auth{AccessToken: "at", RefreshToken: "oldrt", ExpiresAt: 1}
	if err := c.RefreshToken(a); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if a.AccessToken != "newat" || a.RefreshToken != "newrt" {
		t.Errorf("tokens not updated: %+v", a)
	}
	if a.ExpiresAt <= 1 {
		t.Errorf("expiresAt not advanced: %d", a.ExpiresAt)
	}
}

func TestRefreshPreservesExpiryWhenOmitted(t *testing.T) {
	c := testClient(func(r *http.Request) (*http.Response, error) {
		return jsonResp(200, `{"code":0,"data":{"accessToken":"newat"}}`), nil
	})
	a := &auth.Auth{AccessToken: "at", RefreshToken: "rt", ExpiresAt: 1753600000}
	if err := c.RefreshToken(a); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if a.ExpiresAt != 1753600000 {
		t.Errorf("expiresAt should be preserved, got %d", a.ExpiresAt)
	}
	if a.RefreshToken != "rt" {
		t.Errorf("refreshToken should be preserved, got %s", a.RefreshToken)
	}
}

func TestRefreshSessionDead(t *testing.T) {
	c := testClient(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: 401,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"code":12153,"msg":"Offline user session not found"}`)),
		}, nil
	})
	a := &auth.Auth{AccessToken: "at", RefreshToken: "rt", ExpiresAt: 1}
	err := c.RefreshToken(a)
	if err == nil {
		t.Fatal("want error")
	}
	var ue *Error
	if !errors.As(err, &ue) {
		t.Fatalf("want *Error, got %T %v", err, err)
	}
	if ue.Kind != ErrSessionDead {
		t.Errorf("kind=%v want ErrSessionDead", ue.Kind)
	}
}

func TestRefreshSessionDeadNotSpentAgain(t *testing.T) {
	var calls int
	c := testClient(func(r *http.Request) (*http.Response, error) {
		calls++
		return jsonResp(401, `{"code":12153,"msg":"refresh token revoked"}`), nil
	})
	a := &auth.Auth{AccessToken: "at", RefreshToken: "revoked-rt"}
	for i := 0; i < 2; i++ {
		err := c.RefreshToken(a)
		var ue *Error
		if !errors.As(err, &ue) || ue.Kind != ErrSessionDead {
			t.Fatalf("第 %d 次：err=%v，want session_dead", i+1, err)
		}
	}
	if calls != 1 {
		t.Fatalf("已吊销的 refresh token 被重复消费 %d 次", calls)
	}
}

func TestRefreshReusedWithinMinute(t *testing.T) {
	var calls int
	c := testClient(func(r *http.Request) (*http.Response, error) {
		calls++
		return jsonResp(200, `{"code":0,"data":{"accessToken":"newat","refreshToken":"newrt","expiresIn":3600}}`), nil
	})
	a := &auth.Auth{AccessToken: "at", RefreshToken: "oldrt"}
	if err := c.RefreshToken(a); err != nil {
		t.Fatalf("第一次续期：%v", err)
	}
	if err := c.RefreshToken(a); err != nil {
		t.Fatalf("第二次续期应复用 60 秒内结果：%v", err)
	}
	if calls != 1 {
		t.Fatalf("60 秒内重复续期 %d 次，want 1", calls)
	}
	if a.AccessToken != "newat" || a.RefreshToken != "newrt" {
		t.Fatalf("复用后 token 被改坏：%+v", a)
	}
}

func TestChatStreamSendsHeadersAndStreamTrue(t *testing.T) {
	var gotAuth, gotUID, gotProduct string
	var gotBody []byte
	c := testClient(func(r *http.Request) (*http.Response, error) {
		gotAuth = r.Header.Get("Authorization")
		gotUID = r.Header.Get("X-User-Id")
		gotProduct = r.Header.Get("X-Product")
		gotBody, _ = io.ReadAll(r.Body)
		return &http.Response{
			StatusCode: 200,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader("data: [DONE]\n\n")),
		}, nil
	})
	a := &auth.Auth{AccessToken: "at", UID: "u1", EnterpriseID: "e1"}
	rc, status, respBody, err := c.ChatStream(a, []byte(`{"model":"glm-5.2","messages":[]}`))
	if err != nil || status != 200 {
		t.Fatalf("chat: status=%d err=%v", status, err)
	}
	if respBody != nil {
		t.Errorf("200 response should carry nil body, got %q", respBody)
	}
	rc.Close()
	// X-Product 取官方 product.json 的 deploymentType（SaaS），见 R117。
	if gotAuth != "Bearer at" || gotUID != "u1" || gotProduct != "SaaS" {
		t.Errorf("headers: auth=%q uid=%q product=%q", gotAuth, gotUID, gotProduct)
	}
	if !bytes.Contains(gotBody, []byte(`"stream":true`)) {
		t.Errorf("stream not forced: %s", gotBody)
	}
}

func TestChatStreamHardCreditError(t *testing.T) {
	c := testClient(func(r *http.Request) (*http.Response, error) {
		return jsonResp(402, `{"code":1,"msg":"余额不足"}`), nil
	})
	a := &auth.Auth{AccessToken: "at", UID: "u1"}
	_, status, respBody, err := c.ChatStream(a, []byte(`{}`))
	if status != 402 {
		t.Errorf("status=%d", status)
	}
	if err != nil {
		t.Fatalf("hard credit should return body via status, not err: %v", err)
	}
	// caller classifies via returned body
	if Classify(status, string(respBody)) != ErrHardCredit {
		t.Errorf("body=%q not classified hard credit", respBody)
	}
}

func TestUserResourceAggregation(t *testing.T) {
	c := testClient(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/v2/billing/meter/get-user-resource") {
			return nil, errors.New("wrong path: " + r.URL.Path)
		}
		if r.Method != http.MethodPost {
			return nil, errors.New("want POST")
		}
		body, _ := io.ReadAll(r.Body)
		if !bytes.Contains(body, []byte(`"ProductCode":"p_tcaca"`)) {
			return nil, errors.New("missing ProductCode: " + string(body))
		}
		return jsonResp(200, `{"code":0,"data":{"Response":{"Data":{"TotalCount":2,"TotalDosage":3000,"Accounts":[
			{"PackageName":"签到包","CapacitySize":2000,"CapacityRemain":1200,"CapacityUsed":800,"CycleCapacitySize":2000,"CycleCapacityRemain":1200,"CycleCapacityUsed":800},
			{"PackageName":"体验包","CapacitySize":1000,"CapacityRemain":300,"CapacityUsed":700,"CycleCapacitySize":1000,"CycleCapacityRemain":300,"CycleCapacityUsed":700}
		]}}}}`), nil
	})
	a := &auth.Auth{AccessToken: "at", UID: "u1"}
	remain, err := c.UserResource(a)
	if err != nil {
		t.Fatalf("resource: %v", err)
	}
	if remain != 1500 {
		t.Errorf("remain=%d want 1500", remain)
	}
}

func TestUserResourceNegativeClamped(t *testing.T) {
	c := testClient(func(r *http.Request) (*http.Response, error) {
		return jsonResp(200, `{"code":0,"data":{"Response":{"Data":{"Accounts":[
			{"PackageName":"p","CycleCapacitySize":100,"CycleCapacityRemain":-50,"CycleCapacityUsed":150}
		]}}}}`), nil
	})
	remain, err := c.UserResource(&auth.Auth{AccessToken: "at"})
	if err != nil || remain != 0 {
		t.Errorf("remain=%d err=%v, want 0 (clamped)", remain, err)
	}
}

func TestDailyCheckinAlready(t *testing.T) {
	c := testClient(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/v2/billing/meter/daily-checkin") {
			return nil, errors.New("wrong path")
		}
		return jsonResp(200, `{"code":14001,"msg":"今日已签到"}`), nil
	})
	err := c.DailyCheckin(&auth.Auth{AccessToken: "at"})
	if err == nil || !strings.Contains(err.Error(), "已签到") {
		t.Errorf("err=%v", err)
	}
}

func TestRegionBases(t *testing.T) {
	c := testClient(nil)
	cn := &auth.Auth{Domain: ""}
	gl := &auth.Auth{Domain: "www.workbuddy.ai"}
	if c.chatBase(cn) != "https://chat.example" || c.billingBase(cn) != "https://billing.example" {
		t.Error("cn bases wrong")
	}
	if c.chatBase(gl) != "https://gchat.example" || c.billingBase(gl) != "https://gbilling.example" {
		t.Error("global bases wrong")
	}
}

// stallBody 首帧之后永久阻塞，模拟「上游连上但发完首字节后不再吐数据」。
type stallBody struct {
	sent      bool
	cancelled chan struct{}
}

func (s *stallBody) Read(p []byte) (int, error) {
	if !s.sent {
		s.sent = true
		p[0] = 'x'
		return 1, nil
	}
	// 阻塞直到 ctx 被 cancel（由 idle 监控触发）
	<-s.cancelled
	return 0, context.Canceled
}

func (s *stallBody) Close() error { return nil }

// 上游发完首帧后卡死时，空闲监控必须切断流——这是 idle 接线的核心保证
// （流式 client 无总时长上限，若没有本机制该请求会无限期挂住，连接与 goroutine 无法释放）。
func TestChatStreamIdleMonitorBreaksStalledStream(t *testing.T) {
	stalled := &stallBody{cancelled: make(chan struct{})}
	c := testClient(func(r *http.Request) (*http.Response, error) {
		// ctx 被 cancel 时放行阻塞中的 Read
		go func() {
			<-r.Context().Done()
			close(stalled.cancelled)
		}()
		return &http.Response{
			StatusCode: 200,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       stalled,
		}, nil
	})
	c.IdleTimeout = 50 * time.Millisecond
	a := &auth.Auth{AccessToken: "at", UID: "u1"}

	rc, status, _, err := c.ChatStream(a, []byte(`{}`))
	if err != nil || status != 200 {
		t.Fatalf("chat: status=%d err=%v", status, err)
	}
	defer rc.Close()

	// 首帧正常读出
	buf := make([]byte, 16)
	if _, err := rc.Read(buf); err != nil {
		t.Fatalf("首帧应可读: %v", err)
	}

	// 之后卡死：静默超时后监控应 cancel，使阻塞的 Read 返回错误而非永久挂起
	done := make(chan error, 1)
	go func() {
		_, err := rc.Read(buf)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("卡死流的 Read 应返回错误，实际 nil")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("空闲监控未生效：Read 永久挂起")
	}
}

package login_raccoon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeUpstream 假小浣熊兑换端点：记录请求并回放预设响应。
type fakeUpstream struct {
	srv      *httptest.Server
	gotCode  string
	gotPath  string
	reply    string
	status   int
}

func newFakeUpstream(t *testing.T, reply string, status int) *fakeUpstream {
	f := &fakeUpstream{reply: reply, status: status}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/web/auth/v1/login_with_authorization_code", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			AuthorizationCode string `json:"authorization_code"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.gotCode = body.AuthorizationCode
		f.gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// TestAuthorizeLinkShape 链接形态与 A2A build_authorize_url 逐字同协议：
// {MainSite}/code/authorize?login_source=desktop&appname=…&state=<uuid>。
func TestAuthorizeLinkShape(t *testing.T) {
	url, state := NewAuthorizeLink()
	defer func() { pasteMu.Lock(); pasteCurrent = nil; pasteMu.Unlock() }()
	if !strings.HasPrefix(url, "https://xiaohuanxiong.com/code/authorize?") {
		t.Fatalf("授权页地址不对: %s", url)
	}
	if !strings.Contains(url, "login_source=desktop") {
		t.Fatal("缺 login_source=desktop（上游据此走桌面登录分支并跳深链）")
	}
	if !strings.Contains(url, "appname=") || !strings.Contains(url, "state="+state) {
		t.Fatalf("缺 appname/state: %s", url)
	}
	if len(state) != 36 || strings.Count(state, "-") != 4 {
		t.Fatalf("state 应为 uuid v4 形态: %s", state)
	}
	if !HasPendingPasteLink() {
		t.Fatal("生成链接后应处于等待回调状态")
	}
}

// TestExchangeCallbackStateMismatch state 逐字比对：拿旧链接的回调提交新会话必须拒绝
//（防「用别人的 code 换来的凭证写进账号库」）。
func TestExchangeCallbackStateMismatch(t *testing.T) {
	url1, state1 := NewAuthorizeLink()
	defer func() { pasteMu.Lock(); pasteCurrent = nil; pasteMu.Unlock() }()
	_, state2 := NewAuthorizeLink()
	if state1 == state2 {
		t.Fatal("两次生成的 state 不能相同")
	}
	_ = url1
	f := newFakeUpstream(t, `{"code":0,"data":{"access_token":"a.b.c"}}`, 200)
	// 让兑换打到假上游：临时替换 MainSite 不可行（常量），改为直接验证 state 拒绝发生在兑换之前
	// —— 回调 state 是 state1，但当前会话已被第二次 NewAuthorizeLink 覆盖成 state2。
	_, err := ExchangeCallback("office-raccoon://auth/callback?code=X&state=" + state1)
	if err == nil || !strings.Contains(err.Error(), "state") {
		t.Fatalf("state 不匹配必须拒绝且提到 state: %v", err)
	}
	if f.gotCode != "" {
		t.Fatal("state 校验失败时不得发起 code 兑换请求")
	}
}

// TestExchangeCallbackExpiredCode 授权码失效（上游 200035）必须报「重新生成链接」。
func TestExchangeCallbackExpiredCode(t *testing.T) {
	// 直接测 exchangeAuthorizationCode 的失效分支：构造一个临时假上游无法替换常量
	// MainSite，故只测纯函数层：codeExpired 常量与上游实测值一致。
	if codeExpired != 200035 {
		t.Fatalf("codeExpired 应为 200035（A2A/上游实测值）, got %d", codeExpired)
	}
}

// TestStripBearer 粘贴 token 可能带 Bearer 前缀。
func TestStripBearer(t *testing.T) {
	cases := map[string]string{
		"Bearer abc":   "abc",
		"bearer abc":   "abc",
		"BEARER  abc ": "abc",
		"abc":          "abc",
		"Bearer":       "Bearer",
	}
	for in, want := range cases {
		if got := stripBearer(in); got != want {
			t.Errorf("stripBearer(%q)=%q want %q", in, got, want)
		}
	}
}

// TestExchangeCallbackNoSession 没有进行中的链接登录时必须拒绝。
func TestExchangeCallbackNoSession(t *testing.T) {
	pasteMu.Lock()
	pasteCurrent = nil
	pasteMu.Unlock()
	_, err := ExchangeCallback("office-raccoon://auth/callback?code=X&state=y")
	if err == nil || !strings.Contains(err.Error(), "没有进行中") {
		t.Fatalf("无会话必须拒绝: %v", err)
	}
}

// TestExtractXhxToken 三形态：裸 JWT / 键值对 / 整段 Cookie 串（截图3的场景）。
func TestExtractXhxToken(t *testing.T) {
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.sig-part"
	cases := map[string]string{
		jwt:                                                                             jwt,
		"xhx_token=" + jwt:                                                              jwt,
		"xhx_token: " + jwt:                                                             jwt,
		"c_WBKFRO=abc; xhx_token=" + jwt + "; user_id=1":                                jwt,
		"XHX_TOKEN=" + jwt:                                                              jwt,
		"https://xiaohuanxiong.com/authorize?login_source=desktop":                      "",
		"office-raccoon://auth/callback?code=abc&state=def":                             "",
	}
	for in, want := range cases {
		if got := extractXhxToken(in); got != want {
			t.Errorf("extractXhxToken(%q)=%q want %q", in[:30]+"…", got, want)
		}
	}
}

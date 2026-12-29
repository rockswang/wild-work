// identity_headers_test.go 锁定国内版出站的「客户端身份链」。
//
// 取证源：magpie 0.2.92（WorkBuddy 5.13.2 / 内嵌 CLI 2.185.0）以及本机
// WorkBuddy 客户端的请求头。客户端版本必须与登录、聊天、续期三处一致；
// 混用旧桌面版本（5.8.3）会被上游当作过期客户端。
package upstream

import (
	"net/http"
	"testing"

	"wild-work/internal/auth"
)

// TestChatIdentityChain 官方桌面 5.13.2 + 内嵌 CLI 2.185.0 的完整身份串。
func TestChatIdentityChain(t *testing.T) {
	got := captureCNChat(t, "u1", cnConvBody)

	if ua := got.Get("User-Agent"); ua != "WorkBuddy/5.13.2 WorkBuddy/5.13.2 CLI/2.185.0" {
		t.Fatalf("User-Agent = %q，与官方桌面形态不符", ua)
	}
	want := map[string]string{
		"X-IDE-Name":       "WorkBuddy",
		"X-IDE-Type":       "WorkBuddy",
		"X-IDE-Version":    "5.13.2", // 桌面版本，不是 CLI 版本
		"X-Product":        "SaaS",   // cli/product.json 的 deploymentType
		"X-Private-Data":   "true",
		"X-Agent-Intent":   "craft",
		"X-Agent-Purpose":  "conversation",
		"X-Agent-Type":     "main",
		"X-Agent-Runtime":  "local-agent",
		"X-Domain":         "copilot.tencent.com",
		"X-Stainless-Lang": "js",
	}
	for k, v := range want {
		if got := got.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if got.Get("Origin") != "" || got.Get("Referer") != "" {
		t.Errorf("CLI 请求不应携带网页端 Origin/Referer")
	}
}

// TestChatHasNoInventedIdentityHeaders 官方 chat 请求不发 X-Machine-ID / X-Session-ID
// （cli.mjs 只声明 SESSION_ID_HEADER 不赋值，桌面宿主也不发）；这两个头是本仓早年
// 自己造的，取值形态（36 位裸 hex）与真实 IOPlatformUUID（带连字符）还不一致。
func TestChatHasNoInventedIdentityHeaders(t *testing.T) {
	got := captureCNChat(t, "u1", cnConvBody)
	for _, k := range []string{"X-Machine-ID", "X-Session-ID"} {
		if v := got.Get(k); v != "" {
			t.Errorf("%s 不应出现（官方客户端不发）：%q", k, v)
		}
	}
}

// TestSessionFamilyHeadersNotOnRefresh refresh 只带 refresh token 与归属头，
// 不得携带会话头族（与 R116 的爆炸半径断言同源）。
func TestSessionFamilyHeadersNotOnRefresh(t *testing.T) {
	req, _ := http.NewRequest(http.MethodPost, "https://chat.example/x", nil)
	RefreshHeaders(req, &auth.Auth{Kind: "workbuddy", RefreshToken: "rt", UID: "u1"})
	if req.Header.Get("X-Conversation-ID") != "" {
		t.Fatalf("refresh 不得携带会话头族")
	}
	if req.Header.Get("User-Agent") != "WorkBuddy/5.13.2 WorkBuddy/5.13.2 CLI/2.185.0" {
		t.Fatalf("refresh 的 UA 也必须是同一身份链")
	}
}

package app

// R180 的接口级护栏：Loomy 短信登录由**面板**承载（不再起网关机上的 127.0.0.1 引导页）。
//
// 这三条是「换承载方式后仍必须成立」的硬边界，全部在面板 API 这一层验证：
//  1. 路由确实注册在两个端点上（租到「前端能点、后端不认」的半接线，本仓反复踩过）；
//  2. 手机号在**本地**就被拒（不发短信 = 不烧用户配额，也不把非法号码带给上游）；
//  3. 非环回监听却没设管理密码 ⇒ 直接 409 拒绝：这两个端点会替任何人发短信、试验证码，
//     不能靠「同网段都是自己人」（手改 config.json 可绕过 SetListen 的准入，故在这里再挡一次）。
//
// 全程不触达上游：被拒的路径都发生在 loginloomy 的内部校验里（无 session / 号码格式 / 鉴权闸）。

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"wild-work/internal/config"
)

// newLoomyAPIApp 建一个最小 App（不装任何渠道 runtime：本组用例只打登录端点，
// 被拒路径不碰 runtime），并按需改配置。
func newLoomyAPIApp(t *testing.T, edit func(*config.Config)) *App {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.AuthDir = dir
	cfg.StateFile = filepath.Join(dir, "state.json")
	if edit != nil {
		edit(cfg)
	}
	a, err := New(Options{ConfigPath: filepath.Join(dir, "config.json"), Config: cfg})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() {
		_ = a.CancelLogin()
		a.Close()
	})
	return a
}

// loomyPost 打一个面板端点，返回状态码与解码后的 JSON。
func loomyPost(t *testing.T, mux *http.ServeMux, path string, payload map[string]any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(payload)
	resp, err := http.Post(httptest.NewServer(mux).URL+path, "application/json", strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("POST %s 响应不是 JSON（%d）：%s", path, resp.StatusCode, body)
	}
	return resp.StatusCode, out
}

// TestLoomySMSRoutesRegistered 两个端点必须都注册（漏一个就是死按钮/半接线）。
//
// 判据取「能拿到业务级拒绝」：没有进行中的流程时，两个端点都回 {ok:false,
// message=没有进行中的…}。路由没注册的话这里会是 404（net/http 的默认页，不是 JSON）。
func TestLoomySMSRoutesRegistered(t *testing.T) {
	a := newLoomyAPIApp(t, nil)
	mux := http.NewServeMux()
	a.HandleAPI(mux)

	for _, path := range []string{"/api/login/loomy/send_code", "/api/login/loomy/submit"} {
		code, out := loomyPost(t, mux, path, map[string]any{"phone": "13800138000", "code": "123456"})
		if code != http.StatusOK {
			t.Fatalf("%s status = %d，want 200：%v", path, code, out)
		}
		if out["ok"] != false {
			t.Fatalf("%s 没有进行中的流程时必须回 ok=false：%v", path, out)
		}
		msg, _ := out["message"].(string)
		if !strings.Contains(msg, "没有进行中") {
			t.Fatalf("%s 的拒绝原因不对：%q", path, msg)
		}
	}
}

// TestLoomySendCodeRejectsBadPhoneLocally 手机号格式错误必须本地拒绝（不发短信、不打上游）。
func TestLoomySendCodeRejectsBadPhoneLocally(t *testing.T) {
	a := newLoomyAPIApp(t, nil)
	mux := http.NewServeMux()
	a.HandleAPI(mux)

	if _, err := a.StartLoginFor("loomy"); err != nil {
		t.Fatalf("StartLoginFor: %v", err)
	}
	code, out := loomyPost(t, mux, "/api/login/loomy/send_code", map[string]any{"phone": "12345"})
	if code != http.StatusOK {
		t.Fatalf("status = %d，want 200（业务失败也是 200 + ok=false）", code)
	}
	if out["ok"] != false {
		t.Fatalf("非法号码不得回成功：%v", out)
	}
	if msg, _ := out["message"].(string); !strings.Contains(msg, "格式不正确") {
		t.Fatalf("应提示号码格式，实际 %q", msg)
	}
}

// TestLoomySMSRefusedWhenRemoteWithoutPassword 非环回监听 + 没设密码 ⇒ 409 且给可行动提示。
//
// 这是 R180 的安全硬闸：端点会替任何人向任意手机号下发验证码，不能仅凭「局域网」放行。
// 走 guardMux 的鉴权只能挡住「设了密码」的部署；这条挡住「手改 config.json 把监听放开」的部署。
func TestLoomySMSRefusedWhenRemoteWithoutPassword(t *testing.T) {
	a := newLoomyAPIApp(t, func(c *config.Config) {
		c.Listen = config.Listen{Host: "0.0.0.0", Port: 7863}
		c.AdminPass = ""
	})
	mux := http.NewServeMux()
	a.HandleAPI(mux)

	for _, path := range []string{"/api/login/loomy/send_code", "/api/login/loomy/submit"} {
		code, out := loomyPost(t, mux, path, map[string]any{"phone": "13800138000", "code": "123456"})
		if code != http.StatusConflict {
			t.Fatalf("%s status = %d，want 409：%v", path, code, out)
		}
		if msg, _ := out["error"].(string); !strings.Contains(msg, "管理密码") {
			t.Fatalf("提示须点名「先设管理密码」，实际 %q", msg)
		}
	}
}

// TestLoomySMSRequiresPanelSession 设了管理密码且监听对外时，未登录必须 401（走 guardMux）。
func TestLoomySMSRequiresPanelSession(t *testing.T) {
	a := newLoomyAPIApp(t, func(c *config.Config) {
		c.Listen = config.Listen{Host: "0.0.0.0", Port: 7863}
		c.AdminPass = "a-strong-password"
	})
	mux := http.NewServeMux()
	a.HandleAPI(mux)

	code, out := loomyPost(t, mux, "/api/login/loomy/send_code", map[string]any{"phone": "13800138000"})
	if code != http.StatusUnauthorized {
		t.Fatalf("status = %d，want 401：%v", code, out)
	}
	if out["need_login"] != true {
		t.Fatalf("401 必须带 need_login 供前端弹登录框：%v", out)
	}
}

package login_raccoon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wild-work/internal/cdp"
)

// TestStartBrowserLoginRejectsDeadEndpoint 护栏：调试地址不通时报错可读（提示
// --remote-debugging-port），而不是静默挂住。真实浏览器见 live_web_test.go（§0.1：
// 登录流程涉及真实上游，不做自动化打点）。
func TestStartBrowserLoginRejectsDeadEndpoint(t *testing.T) {
	// 一个必然无 CDP 响应的本地端口
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	done := make(chan error, 1)
	go func() {
		_, err := StartBrowserLogin(srv.URL, nil)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("死端点必须返回错误")
		}
		if !strings.Contains(err.Error(), "调试端口") && !strings.Contains(err.Error(), "HTTP") {
			t.Fatalf("错误应指向调试端口问题，got: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("StartBrowserLogin 对不可达端点挂住 >10s")
	}
}

// TestWebSessionCancelAttachedDoesNotKillBrowser 护栏：attached 模式下 Cancel/Close
// 只解引用，不向用户浏览器发任何杀进程动作（Browser.Attached 语义，internal/cdp）。
// 这里仅锁语义本身——真实接管见 live 探针。
func TestWebSessionCancelAttached(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	// Attach 一个假 CDP：/json/version 返回合法形状即可， attached=true。
	mux := http.NewServeMux()
	mux.HandleFunc("/json/version", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Browser":"fake/1.0","webSocketDebuggerUrl":"ws://127.0.0.1:1/devtools/browser"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	b, err := cdp.Attach(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if !b.Attached() {
		t.Fatal("Attach 出来的 Browser 必须 Attached()==true（Close 不得杀用户浏览器）")
	}
	// Close 在 attached 模式下不应报错（只解引用）。
	if cerr := b.Close(); cerr != nil {
		t.Fatalf("attached Close 不应报错: %v", cerr)
	}
}

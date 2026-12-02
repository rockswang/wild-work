package teleagent

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wild-work/internal/auth"
	"wild-work/internal/provider"
)

func fakeJWT(exp int64) string {
	payload := fmt.Sprintf(`{"accountId":"u-refresh","exp":%d}`, exp)
	return "e30." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".sig"
}

func TestRefreshTokenPostsEmptyBodyAndRotates(t *testing.T) {
	oldToken := fakeJWT(time.Now().Add(time.Hour).Unix())
	newExp := time.Now().Add(6 * time.Hour).Unix()
	newToken := fakeJWT(newExp)
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodPost || r.URL.Path != TokenRefreshPath {
			t.Errorf("method/path = %s %s, want POST %s", r.Method, r.URL.Path, TokenRefreshPath)
		}
		if got := r.Header.Get("X-Token"); got != oldToken {
			t.Errorf("X-Token 不是旧 token")
		}
		if r.Header.Get("X-Timestamp") == "" || r.Header.Get("X-Nonce") == "" {
			t.Errorf("缺 X-Timestamp/X-Nonce")
		}
		if r.Header.Get("X-App-Version") != DefaultAppVersion || r.Header.Get("X-OS-Type") != DefaultOS {
			t.Errorf("客户端声明头不正确")
		}
		if r.ContentLength != 0 {
			t.Errorf("refresh body 必须为空，ContentLength=%d", r.ContentLength)
		}
		body, _ := io.ReadAll(r.Body)
		if len(body) != 0 {
			t.Errorf("refresh body 必须为空，got %q", body)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"code":0,"data":{"token":{"accessToken":%q,"expiresIn":7200}}}`, newToken)
	}))
	defer srv.Close()

	c := New()
	c.BaseURL = srv.URL
	c.HTTP = srv.Client()
	a := &auth.Auth{AccessToken: oldToken, Extra: map[string]string{ExtraInstallID: "install-test"}}
	if err := c.RefreshToken(a); err != nil {
		t.Fatalf("RefreshToken: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls=%d, want 1", calls)
	}
	if a.AccessToken != newToken {
		t.Fatalf("AccessToken 未轮换")
	}
	if a.ExpiresAt != newExp {
		t.Fatalf("ExpiresAt=%d, want %d（应取新 JWT exp）", a.ExpiresAt, newExp)
	}
}

func TestRefreshTokenDirectDataAndExpiresInFallback(t *testing.T) {
	fixed := time.Unix(1_700_000_000, 0)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"code":0,"data":{"accessToken":"opaque-new","expiresIn":7200}}`)
	}))
	defer srv.Close()

	c := New()
	c.BaseURL = srv.URL
	c.HTTP = srv.Client()
	c.now = func() time.Time { return fixed }
	a := &auth.Auth{AccessToken: "old-opaque"}
	if err := c.RefreshToken(a); err != nil {
		t.Fatalf("RefreshToken: %v", err)
	}
	if a.AccessToken != "opaque-new" {
		t.Fatalf("AccessToken=%q", a.AccessToken)
	}
	if want := fixed.Add(7200 * time.Second).Unix(); a.ExpiresAt != want {
		t.Fatalf("ExpiresAt=%d, want %d", a.ExpiresAt, want)
	}
}

func TestRefreshTokenAbsoluteExpiresAtFallback(t *testing.T) {
	want := time.Now().Add(3 * time.Hour).Unix()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"code":0,"data":{"token":{"accessToken":"opaque-new","absoluteExpiresAt":%d}}}`, want*1000)
	}))
	defer srv.Close()

	c := New()
	c.BaseURL = srv.URL
	c.HTTP = srv.Client()
	a := &auth.Auth{AccessToken: "old-opaque"}
	if err := c.RefreshToken(a); err != nil {
		t.Fatalf("RefreshToken: %v", err)
	}
	if a.ExpiresAt != want {
		t.Fatalf("ExpiresAt=%d, want %d（毫秒时间戳应归一为秒）", a.ExpiresAt, want)
	}
}

func TestRefreshTokenSessionDead(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"code":40108,"msg":"登录已过期"}`)
	}))
	defer srv.Close()

	c := New()
	c.BaseURL = srv.URL
	c.HTTP = srv.Client()
	a := &auth.Auth{AccessToken: "old-token"}
	err := c.RefreshToken(a)
	var pe *provider.Error
	if !errors.As(err, &pe) || pe.Kind != provider.ErrSessionDead {
		t.Fatalf("err=%v, want ErrSessionDead", err)
	}
	if a.AccessToken != "old-token" {
		t.Fatalf("失败时不得改动旧 token")
	}
	if strings.Contains(err.Error(), "old-token") {
		t.Fatalf("错误信息泄露 token：%v", err)
	}
}

func TestRefreshTokenMissingAccessTokenLeavesAuthUntouched(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"code":0,"data":{"token":{"expiresIn":7200}}}`)
	}))
	defer srv.Close()

	c := New()
	c.BaseURL = srv.URL
	c.HTTP = srv.Client()
	a := &auth.Auth{AccessToken: "old-token", ExpiresAt: 123}
	if err := c.RefreshToken(a); err == nil {
		t.Fatal("缺 accessToken 必须报错")
	}
	if a.AccessToken != "old-token" || a.ExpiresAt != 123 {
		t.Fatalf("失败时不得落半成品：token=%q exp=%d", a.AccessToken, a.ExpiresAt)
	}
}

func TestRefreshTokenEnvelopeError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 40101, "msg": "未登录"})
	}))
	defer srv.Close()

	c := New()
	c.BaseURL = srv.URL
	c.HTTP = srv.Client()
	a := &auth.Auth{AccessToken: "old-token"}
	err := c.RefreshToken(a)
	var pe *provider.Error
	if !errors.As(err, &pe) || pe.Kind != provider.ErrSessionDead {
		t.Fatalf("err=%v, want ErrSessionDead", err)
	}
}

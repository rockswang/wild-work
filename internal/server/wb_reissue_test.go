package server

// 本文件锁住 WorkBuddy chat 401 的自愈语义（与 magpie 0.2.92 对齐）：
//   - 401 先续期、再用新 token 重试一次；
//   - 续期端点说 invalid_grant/revoked 才标记登录态死亡；
//   - 续期暂时失败 / 续期后仍 401 → 502 软失败，账号保留；
//   - 裸 401 不因为「HTTP 401」本身就把账号判死。

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wild-work/internal/auth"
	"wild-work/internal/pool"
	"wild-work/internal/provider"
	"wild-work/internal/upstream"
)

type wbReissueUp struct {
	rotatingUpstream
	challenge  string
	refreshErr error
	chats      int
	refreshes  int
}

func (u *wbReissueUp) ChatStream(a *auth.Auth, body []byte) (io.ReadCloser, int, []byte, error) {
	rc, status, respBody, _, err := u.ChatStreamAuth(a, body)
	return rc, status, respBody, err
}

func (u *wbReissueUp) ChatStreamAuth(*auth.Auth, []byte) (io.ReadCloser, int, []byte, http.Header, error) {
	u.chats++
	if u.chats == 1 {
		h := http.Header{}
		if u.challenge != "" {
			h.Set("Www-Authenticate", u.challenge)
		}
		return nil, http.StatusUnauthorized,
			[]byte(`<html><head><title>401 Authorization Required</title></head><body>openresty</body></html>`), h, nil
	}
	return io.NopCloser(strings.NewReader("data: [DONE]\n\n")), http.StatusOK, nil, nil, nil
}

func (u *wbReissueUp) RefreshToken(*auth.Auth) error {
	u.refreshes++
	return u.refreshErr
}

func (u *wbReissueUp) Classify(status int, body string) provider.ErrKind {
	return upstream.Classify(status, body)
}

func newWBReissueHandler(t *testing.T, up *wbReissueUp) (*Handler, *pool.Pool) {
	t.Helper()
	p := pool.New(t.TempDir() + "/state.json")
	p.Add(&auth.Auth{Kind: "workbuddy", AccessToken: "at", ExpiresAt: 4102444800, UID: "wb-uid"})
	h := NewHandler(Config{
		Runtimes: map[provider.Kind]*Runtime{
			provider.WorkBuddy: {Kind: provider.WorkBuddy, Pool: p, Upstream: up},
		},
		HardCooldown: 60_000_000_000,
		SoftCooldown: 60_000_000_000,
		ErrThreshold: 3,
		ErrCooldown:  60_000_000_000,
	})
	return h, p
}

func postWBChat(h *Handler) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	body := `{"model":"workbuddy/deepseek-v4","messages":[{"role":"user","content":"hi"}],"stream":false}`
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)))
	return rec
}

// TestChat401BareChallengeSelfHeals 裸 401（无 invalid_token）也要先续期；
// 续期成功后重试，账号不能被标记死亡。
func TestChat401BareChallengeSelfHeals(t *testing.T) {
	up := &wbReissueUp{}
	h, p := newWBReissueHandler(t, up)
	rec := postWBChat(h)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200\n%s", rec.Code, rec.Body.String())
	}
	if up.refreshes != 1 {
		t.Fatalf("refreshes = %d, want 1（401 必须先续期）", up.refreshes)
	}
	if st, _ := p.Status("wb-uid"); st.SessionDead {
		t.Fatal("续期成功后账号不应被标记 SessionDead")
	}
}

// TestChat401RefreshRevokedMarksDead 续期端点明确说吊销时，才标记 SessionDead。
func TestChat401RefreshRevokedMarksDead(t *testing.T) {
	up := &wbReissueUp{
		challenge:  `Bearer realm="copilot", error="invalid_token"`,
		refreshErr: &provider.Error{Kind: provider.ErrSessionDead, Status: 401, Msg: `{"msg":"refresh token revoked: invalid_grant"}`},
	}
	h, p := newWBReissueHandler(t, up)
	rec := postWBChat(h)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401（真吊销要明确告知客户端）\n%s", rec.Code, rec.Body.String())
	}
	st, _ := p.Status("wb-uid")
	if !st.SessionDead {
		t.Fatal("续期 invalid_grant 后账号必须标记 SessionDead")
	}
}

// TestChat401RefreshTransientKeepsAccount 续期暂时失败（不是吊销）→ 502 软失败，
// 账号保留、不暂停。
func TestChat401RefreshTransientKeepsAccount(t *testing.T) {
	up := &wbReissueUp{
		refreshErr: &provider.Error{Kind: provider.ErrClient, Status: 401, Msg: `{"code":12153,"msg":"refresh failed: backend said no"}`},
	}
	h, p := newWBReissueHandler(t, up)
	rec := postWBChat(h)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502（软失败）\n%s", rec.Code, rec.Body.String())
	}
	st, _ := p.Status("wb-uid")
	if st.SessionDead {
		t.Fatal("续期暂时失败不应把账号判死")
	}
	if st.Disabled {
		t.Fatal("续期暂时失败不应停用账号")
	}
}

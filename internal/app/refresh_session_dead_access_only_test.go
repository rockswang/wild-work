package app

import (
	"path/filepath"
	"sync/atomic"
	"testing"

	"wild-work/internal/auth"
	"wild-work/internal/provider"
)

// accessOnlyRefreshUpstream 模拟 TeleAgent：唯一的轮换凭据就是 access token。
type accessOnlyRefreshUpstream struct {
	provider.Upstream
	calls int32
}

func (u *accessOnlyRefreshUpstream) SupportsAccessTokenRefresh() bool { return true }

func (u *accessOnlyRefreshUpstream) RefreshToken(a *auth.Auth) error {
	atomic.AddInt32(&u.calls, 1)
	a.AccessToken = "rotated"
	return nil
}

func TestRefreshIfSessionDeadAcceptsAccessOnlyAccount(t *testing.T) {
	dir := t.TempDir()
	a := &auth.Auth{UID: "u-access-only", AccessToken: "old", FilePath: filepath.Join(dir, "teleagent-u.json")}
	up := &accessOnlyRefreshUpstream{}
	app := &App{}
	rt := &Runtime{Kind: provider.TeleAgent, Upstream: up}
	if !app.refreshIfSessionDead(rt, a, &provider.Error{Kind: provider.ErrSessionDead}) {
		t.Fatal("access-only 账号在 401 时必须允许刷新，不能因 RefreshToken 为空直接放弃")
	}
	if got := atomic.LoadInt32(&up.calls); got != 1 {
		t.Fatalf("RefreshToken calls=%d, want 1", got)
	}
	if a.AccessToken != "rotated" {
		t.Fatalf("AccessToken=%q, want rotated", a.AccessToken)
	}
}

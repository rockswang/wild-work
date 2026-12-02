package scheduler

import (
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"wild-work/internal/auth"
	"wild-work/internal/pool"
	"wild-work/internal/provider"
)

// accessOnlyUpstream 模拟 TeleAgent：只有 access token，没有独立 refresh token。
type accessOnlyUpstream struct {
	provider.Upstream
	calls int32
}

func (u *accessOnlyUpstream) SupportsAccessTokenRefresh() bool { return true }

func (u *accessOnlyUpstream) RefreshToken(a *auth.Auth) error {
	atomic.AddInt32(&u.calls, 1)
	return nil
}

func TestRunKeepaliveRefreshesAccessTokenOnlyAccount(t *testing.T) {
	dir := t.TempDir()
	a := &auth.Auth{
		UID:         "u-access-only",
		AccessToken: "at-only",
		ExpiresAt:   time.Now().Add(time.Hour).Unix(),
		FilePath:    filepath.Join(dir, "teleagent-u.json"),
	}
	p := pool.New(filepath.Join(dir, "state-teleagent.json"))
	p.Add(a)
	up := &accessOnlyUpstream{}
	s := New(Config{Pool: p, Upstream: up, Name: "teleagent"})
	// 守卫必须允许「只有 access token」的渠道进入保活，否则 TeleAgent 永远不刷新。
	s.RunKeepaliveNow()
	if got := atomic.LoadInt32(&up.calls); got != 1 {
		t.Fatalf("RefreshToken calls=%d, want 1（access-only 账号不能被跳过）", got)
	}
}

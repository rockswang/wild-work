package loginteleagent

import (
	"errors"
	"net/url"
	"testing"
	"time"

	"wild-work/internal/cdp"
)

func TestWebLoginURLUsesWebSourceAndOfficialPage(t *testing.T) {
	u, err := url.Parse(WebLoginURL)
	if err != nil {
		t.Fatalf("WebLoginURL 不是合法 URL: %v", err)
	}
	if u.Scheme != "https" || u.Host != "agent.teleai.com.cn" {
		t.Fatalf("host=%q, want https://agent.teleai.com.cn", u.Host)
	}
	if u.Path != "/meter/teleagent-login/login" {
		t.Fatalf("path=%q, want 官方网页登录页", u.Path)
	}
	q := u.Query()
	if got := q.Get("source"); got != "03" {
		t.Fatalf("source=%q, want 03（官方 WEB 渠道）", got)
	}
	if got := q.Get("redirect_url"); got != "https://agent.teleai.com.cn/teleagent" {
		t.Fatalf("redirect_url=%q", got)
	}
}

func TestTokenFromCookiesOnlyAcceptsTeleAgentDomain(t *testing.T) {
	got := tokenFromCookies([]cdp.Cookie{
		{Name: CookieName, Value: "wrong-domain", Domain: "evilteleai.com.cn"},
		{Name: CookieName, Value: "right-domain", Domain: ".teleai.com.cn"},
	})
	if got != "right-domain" {
		t.Fatalf("token=%q, want right-domain", got)
	}
	if got := tokenFromCookies([]cdp.Cookie{
		{Name: "other", Value: "x", Domain: ".teleai.com.cn"},
	}); got != "" {
		t.Fatalf("错误 Cookie 名不应被采用，got %q", got)
	}
	if got := tokenFromCookies([]cdp.Cookie{
		{Name: CookieName, Value: "  ", Domain: "agent.teleai.com.cn"},
	}); got != "" {
		t.Fatalf("空 Cookie 不应被采用，got %q", got)
	}
}

func TestDomainMatches(t *testing.T) {
	for _, tc := range []struct {
		domain string
		want   bool
	}{
		{"teleai.com.cn", true},
		{".teleai.com.cn", true},
		{"agent.teleai.com.cn", true},
		{"AGENT.TELEAI.COM.CN", true},
		{"evilteleai.com.cn", false},
		{"teleai.com.cn.evil", false},
		{"", false},
	} {
		if got := domainMatches(tc.domain, CookieDomain); got != tc.want {
			t.Errorf("domainMatches(%q)=%v, want %v", tc.domain, got, tc.want)
		}
	}
}

func TestWebSessionStateTransitions(t *testing.T) {
	s := &WebSession{status: "pending"}
	s.succeed(Result{Token: "tok"})
	if st, _ := s.Status(); st != "success" {
		t.Fatalf("status=%q, want success", st)
	}
	if r, ok := s.Result(); !ok || r.Token != "tok" {
		t.Fatalf("result=%+v ok=%v", r, ok)
	}
	// 成功后再失败不得覆盖成功态（例如浏览器关闭与 Cookie 命中竞态）。
	s.fail(errors.New("late error"))
	if st, _ := s.Status(); st != "success" {
		t.Fatalf("status=%q, want success", st)
	}

	f := &WebSession{status: "pending"}
	f.fail(errors.New("boom"))
	if st, err := f.Status(); st != "failed" || err == nil || err.Error() != "boom" {
		t.Fatalf("status=%q err=%v", st, err)
	}
	if _, ok := f.Result(); ok {
		t.Fatal("失败态不得返回 Result")
	}

	c := &WebSession{status: "pending"}
	c.canceled()
	if st, _ := c.Status(); st != "cancelled" {
		t.Fatalf("status=%q, want cancelled", st)
	}
}

func TestPollTimeoutBeatsGenericLoginTimeout(t *testing.T) {
	// App 的通用 loginTimeout 是 5m；本包必须更长，否则轮询先超时会提前关浏览器。
	if PollTimeout() <= 5*time.Minute {
		t.Fatalf("PollTimeout=%v, want > 5m", PollTimeout())
	}
}

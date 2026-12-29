// renewal_test.go 锁定 WorkBuddy 长寿命 sign-in 的提前续期与「续期被拒」判据
// （2026-12-29，参考 magpie 0.2.42 / 0.2.89 的实测结论，离线取证）。
package upstream

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"wild-work/internal/auth"
	"wild-work/internal/provider"
)

// jwtWithLife 造一个带 iat/exp 的假 JWT（不校验签名，只需要 payload）。
func jwtWithLife(iat, exp int64) string {
	enc := func(v map[string]any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	return enc(map[string]any{"alg": "none"}) + "." +
		enc(map[string]any{"iat": iat, "exp": exp}) + ".sig"
}

// TestRefreshHeadersCarryDomainAndEnterprise 续期头必须与官方客户端同形：
// X-Domain（无 domain 时发实际 API host）、X-Enterprise-Id + X-Tenant-Id 双写。
func TestRefreshHeadersCarryDomainAndEnterprise(t *testing.T) {
	req, _ := http.NewRequest(http.MethodPost, "https://chat.example/x", nil)
	RefreshHeaders(req, &auth.Auth{RefreshToken: "rt", Domain: "dept.example.com", EnterpriseID: "e1"})
	if got := req.Header.Get("X-Domain"); got != "dept.example.com" {
		t.Fatalf("X-Domain = %q, want dept.example.com", got)
	}
	if got := req.Header.Get("X-Enterprise-Id"); got != "e1" {
		t.Fatalf("X-Enterprise-Id = %q", got)
	}
	if got := req.Header.Get("X-Tenant-Id"); got != "e1" {
		t.Fatalf("X-Tenant-Id = %q, want e1（官方客户端同值双写）", got)
	}
	if got := req.Header.Get("X-Auth-Refresh-Source"); got != "plugin" {
		t.Fatalf("X-Auth-Refresh-Source = %q", got)
	}
	if got := req.Header.Get("X-Refresh-Token"); got != "rt" {
		t.Fatalf("X-Refresh-Token = %q", got)
	}

	// 个人账号：没有 domain 时发实际 API host（magpie 同口径），不发 X-No-* 占位。
	req2, _ := http.NewRequest(http.MethodPost, "https://chat.example/x", nil)
	RefreshHeaders(req2, &auth.Auth{RefreshToken: "rt"})
	if got := req2.Header.Get("X-Domain"); got != "copilot.tencent.com" {
		t.Fatalf("个人账号 X-Domain = %q, want copilot.tencent.com", got)
	}
	if got := req2.Header.Get("X-No-Department-Info"); got != "" {
		t.Fatalf("个人账号不该发 X-No-Department-Info，got %q", got)
	}
	if got := req2.Header.Get("X-Enterprise-Id"); got != "" {
		t.Fatalf("个人账号不该有 X-Enterprise-Id，got %q", got)
	}
	if got := req2.Header.Get("X-Tenant-Id"); got != "" {
		t.Fatalf("个人账号不该有 X-Tenant-Id，got %q", got)
	}
}

// TestRefreshFailureKind 只对「refresh token 本身没了」判终态；
// 其余拒绝保留 token，返回可冷却/可重试的类别。
func TestRefreshFailureKind(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   provider.ErrKind
	}{
		{"invalid_grant（401）", 401, `{"code":12153,"msg":"refresh token failed:400 Bad Request: invalid_grant: Invalid refresh token"}`, ErrSessionDead},
		{"invalid_grant（400）", 400, `{"error":"invalid_grant","error_description":"refresh token expired"}`, ErrSessionDead},
		{"revoked + 12153", 400, `{"code":12153,"msg":"refresh token revoked"}`, ErrSessionDead},
		{"revoked + 401", 401, `{"msg":"token revoked"}`, ErrSessionDead},
		{"Offline user session not found", 401, `{"code":12153,"msg":"Offline user session not found"}`, ErrSessionDead},
		{"12153 无 revoked", 401, `{"code":12153,"msg":"refresh failed: backend said no"}`, ErrClient},
		{"裸 401", 401, `{}`, ErrClient},
		{"429", 429, `{"code":12153,"msg":"too many requests"}`, ErrSoftRate},
		{"502", 502, `bad gateway`, ErrServer},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := refreshFailureKind(tc.status, tc.body); got != tc.want {
				t.Fatalf("refreshFailureKind(%d, %s) = %v, want %v", tc.status, tc.body, got, tc.want)
			}
		})
	}
}

// TestRefreshTokenReclassifiesTransientRefusal 守门：续期被「临时」拒绝时
// 账号不能被标记登录失效（否则一次上游抖动就让用户重新登录）。
func TestRefreshTokenReclassifiesTransientRefusal(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   provider.ErrKind
	}{
		{"12153 无 revoked", 401, `{"code":12153,"msg":"refresh failed: backend said no"}`, ErrClient},
		{"裸 401", 401, `{}`, ErrClient},
		{"5xx 里带 12153", 502, `{"code":12153,"msg":"bad gateway"}`, ErrServer},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(func(r *http.Request) (*http.Response, error) {
				return jsonResp(tc.status, tc.body), nil
			})
			a := &auth.Auth{AccessToken: "at", RefreshToken: "rt", ExpiresAt: 1}
			err := c.RefreshToken(a)
			var ue *Error
			if !errors.As(err, &ue) {
				t.Fatalf("want *Error, got %T %v", err, err)
			}
			if ue.Kind == ErrSessionDead {
				t.Fatalf("临时拒绝被误判为登录失效（body=%s）", tc.body)
			}
			if ue.Kind != tc.want {
				t.Fatalf("kind = %v, want %v", ue.Kind, tc.want)
			}
			// token 必须原样保留：稍后重试还要用同一个 refresh token。
			if a.AccessToken != "at" || a.RefreshToken != "rt" {
				t.Fatalf("被拒后续期改写了 token：%+v", a)
			}
		})
	}
}

// TestRefreshTokenGoneKeepsClassification 真·吊销仍必须是 ErrSessionDead（不能为了防误杀而放过）。
func TestRefreshTokenGoneKeepsClassification(t *testing.T) {
	c := testClient(func(r *http.Request) (*http.Response, error) {
		return jsonResp(401, `{"code":12153,"msg":"refresh token revoked"}`), nil
	})
	err := c.RefreshToken(&auth.Auth{AccessToken: "at", RefreshToken: "rt", ExpiresAt: 1})
	var ue *Error
	if !errors.As(err, &ue) || ue.Kind != ErrSessionDead {
		t.Fatalf("err = %v, want ErrSessionDead", err)
	}
}

func TestAgedRefresh(t *testing.T) {
	now := time.Now()
	day := 24 * time.Hour
	cases := []struct {
		name string
		iat  time.Time
		life time.Duration
		want bool
	}{
		{"长寿命满 25 小时", now.Add(-25 * time.Hour), 28 * day, true},
		{"长寿命未满 23 小时", now.Add(-23 * time.Hour), 28 * day, false},
		{"短寿命满 25 小时", now.Add(-25 * time.Hour), time.Hour, false},
	}
	c := &Client{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &auth.Auth{AccessToken: jwtWithLife(tc.iat.Unix(), tc.iat.Add(tc.life).Unix())}
			if got := c.AgedRefresh(a); got != tc.want {
				t.Fatalf("AgedRefresh = %v, want %v", got, tc.want)
			}
		})
	}
	if c.AgedRefresh(nil) || c.AgedRefresh(&auth.Auth{AccessToken: "opaque"}) {
		t.Fatal("nil / 非 JWT 不应因年龄触发续期")
	}
}

// TestRefreshLeadForLongLivedSignIn 长寿命 sign-in（JWT 寿命 ≥ 20 天）提前 10 天续期；
// 短寿命 / 非 JWT 沿用默认窗口（返回 0）。
func TestRefreshLeadForLongLivedSignIn(t *testing.T) {
	now := time.Now().Unix()
	c := New()

	long := &auth.Auth{AccessToken: jwtWithLife(now-2*3600, now+28*86400)}
	if got := c.RefreshLead(long); got != 10*24*time.Hour {
		t.Fatalf("28 天寿命的 sign-in RefreshLead = %v, want 10 天", got)
	}
	short := &auth.Auth{AccessToken: jwtWithLife(now-60, now+3600)}
	if got := c.RefreshLead(short); got != 0 {
		t.Fatalf("1 小时寿命 RefreshLead = %v, want 0（沿用默认窗口）", got)
	}
	opaque := &auth.Auth{AccessToken: "not-a-jwt"}
	if got := c.RefreshLead(opaque); got != 0 {
		t.Fatalf("非 JWT RefreshLead = %v, want 0", got)
	}
	if got := c.RefreshLead(nil); got != 0 {
		t.Fatalf("nil RefreshLead = %v, want 0", got)
	}
}

// TestNeedsRenewalUsesChannelLead 请求路径的判据：长寿命 sign-in 剩余 5 天即续期，
// 而旧判据（NeedsRefresh(10 分钟)）此时还是 false。
func TestNeedsRenewalUsesChannelLead(t *testing.T) {
	now := time.Now()
	up := New()
	a := &auth.Auth{
		AccessToken: jwtWithLife(now.Unix()-20*86400, now.Unix()+8*86400), // 寿命 28 天，剩 8 天
		ExpiresAt:   now.Add(8 * 24 * time.Hour).Unix(),
	}
	if a.NeedsRefresh(10 * time.Minute) {
		t.Fatal("前置条件错误：剩余 8 天不该触发旧判据")
	}
	if !provider.NeedsRenewal(a, up, 10*time.Minute) {
		t.Fatal("长寿命 sign-in 剩余 8 天应触发提前续期")
	}
	// 短寿命渠道/账号：仍按默认 10 分钟。
	short := &auth.Auth{AccessToken: jwtWithLife(now.Unix()-3600, now.Unix()+3600),
		ExpiresAt: now.Add(time.Hour).Unix()}
	if provider.NeedsRenewal(short, up, 10*time.Minute) {
		t.Fatal("短寿命 token 不该因渠道窗口被提前续期")
	}
	if !provider.NeedsRenewal(&auth.Auth{ExpiresAt: now.Add(5 * time.Minute).Unix()}, up, 10*time.Minute) {
		t.Fatal("剩余 5 分钟应触发默认续期")
	}
}

// TestJWTWindow auth 包的解析：iat/exp 都取到；非 JWT 时为 0。
func TestJWTWindow(t *testing.T) {
	iat, exp := int64(1780000000), int64(1780000000+28*86400)
	a := &auth.Auth{AccessToken: jwtWithLife(iat, exp)}
	gotIat, gotExp := a.JWTWindow()
	if gotIat != iat || gotExp != exp {
		t.Fatalf("JWTWindow = %d,%d want %d,%d", gotIat, gotExp, iat, exp)
	}
	if i, e := (&auth.Auth{AccessToken: strings.Repeat("x", 10)}).JWTWindow(); i != 0 || e != 0 {
		t.Fatalf("非 JWT 应返回 0,0，got %d,%d", i, e)
	}
}

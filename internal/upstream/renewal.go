// renewal.go WorkBuddy 长寿命 sign-in 的**提前续期**与「续期被拒」判据。
//
// 依据（2026-12 本机已安装的 magpie 插件 @magpie-community/opencode-workbuddy-auth，
// README + index.mjs，离线取证、未打上游）：
//
//   - WorkBuddy 浏览器登录是长寿命 sign-in：access token 28 天、refresh token 30 天；
//     每次续期换发新的 refresh token 并重开 ≥30 天窗口（官方客户端 also renews a day
//     after its last renewal）。since 0.2.42 magpie 对这类 sign-in 在「剩余不足 10 天
//     或已满一天」时提前续期，于是**一个月内用过一次**的账号永远不会被登出
//     （plugins#1598：up to 0.2.41，只在「token 仍剩 10 天以上」时使用的账号每月被登出一次）。
//   - 2 个续期同时花同一个 refresh token，WorkBuddy 会把整个 sign-in 吊销
//     （12153 "refresh token revoked"，plugins#2156 五个账号一次）。本仓已有
//     provider.RefreshOnce 单飞，故这里不重复实现锁。
//   - 12153 只是「这次刷新失败」的通用码，正文可能是任何一个后端服务的答复；
//     401 也可能落在「另一个进程刚花掉同一个 token」的竞态上。只有
//     invalid_grant，或 revoked 且（code 12153 / HTTP 401）才说明 sign-in 回不来了；
//     其余拒绝保留 token、稍后重试（magpie 0.2.89）。
package upstream

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"wild-work/internal/auth"
	"wild-work/internal/provider"
)

const (
	// workbuddyLongLife 长寿命 sign-in 的判定门槛：access token 寿命 ≥ 20 天。
	// 实测 28 天（JWT iat→exp），与 magpie 的 LONG_MS（2×AHEAD_MS）同口径。
	workbuddyLongLife = 20 * 24 * time.Hour
	// workbuddyRefreshLead 长寿命 sign-in 的提前续期窗口：剩余不足 10 天即续期。
	workbuddyRefreshLead = 10 * 24 * time.Hour
	// workbuddyAgedRenewal 官方客户端在上次续期满一天后再次续期；
	// 不等快过期才续，避免 refresh token 自然到期前没有被滚动。
	workbuddyAgedRenewal = 24 * time.Hour
)

// RefreshLead 实现 provider.RefreshLeadProvider。
//
// 只对 JWT 自报寿命 ≥ 20 天的 token 生效（当前 WorkBuddy 浏览器登录 28 天）；
// 短寿命 token / 非 JWT 返回 0，调用方继续用默认的 10 分钟窗口 —— 否则「10 天」
// 会大于 token 寿命，导致每个请求都续期一次。
func (c *Client) RefreshLead(a *auth.Auth) time.Duration {
	if a == nil {
		return 0
	}
	iat, exp := a.JWTWindow()
	if iat <= 0 || exp <= iat {
		return 0
	}
	if time.Duration(exp-iat)*time.Second >= workbuddyLongLife {
		return workbuddyRefreshLead
	}
	return 0
}

var _ provider.RefreshLeadProvider = (*Client)(nil)

// AgedRefresh 实现 provider.AgedRefreshProvider：只看长寿命 sign-in 的
// access token 签发时间。非 JWT / 短寿命 token 不因年龄触发续期。
func (c *Client) AgedRefresh(a *auth.Auth) bool {
	if a == nil {
		return false
	}
	iat, exp := a.JWTWindow()
	if iat <= 0 || exp <= iat {
		return false
	}
	if time.Duration(exp-iat)*time.Second < workbuddyLongLife {
		return false
	}
	return time.Since(time.Unix(iat, 0)) >= workbuddyAgedRenewal
}

var _ provider.AgedRefreshProvider = (*Client)(nil)

// refreshFailureKind 判定一次**续期请求**的失败是否意味着登录态不可恢复。
//
// 只有上游明确说 refresh token 本身没了才算终态：
//
//	invalid_grant（任意位置、任意大小写）
//	"Offline user session not found"（WorkBuddy 的会话已不存在原文）
//	revoked 且（code 12153 / HTTP 401）
//
// 其余情况都不是终态，返回非 SessionDead 的类别让上层冷却/稍后重试：
//
//	5xx / 408 / 网络外的服务故障 → ErrServer（稍后重试，token 保留）
//	429                         → ErrSoftRate
//	裸 401（无 gone 文案）       → ErrClient（WorkBuddy 对健康 sign-in 的某些路径也回裸 401）
//	12153 无 revoked            → ErrClient（通用失败码，不是吊销）
func refreshFailureKind(status int, body string) provider.ErrKind {
	lower := strings.ToLower(body)
	gone := strings.Contains(lower, "invalid_grant") ||
		strings.Contains(lower, "offline user session not found")
	if !gone && strings.Contains(lower, "revoked") {
		gone = status == http.StatusUnauthorized || provider.CodeMarker(lower, "12153")
	}
	if gone {
		return ErrSessionDead
	}
	switch {
	case status == http.StatusTooManyRequests:
		return ErrSoftRate
	case status >= 500:
		return ErrServer
	default:
		return ErrClient
	}
}

// reclassifyRefreshError 用续期端点专用判据重判一次错误类别。
//
// 为什么不能直接复用 Classify：它对 body 里出现 12153 就判 ErrSessionDead。续期路径上
// 这个判定会把「另一个进程刚花掉同一个 refresh token」「后端 5xx 包了 12153」这类
// **可恢复**失败当成登录失效 ⇒ 账号被停用/标记重登，正是 magpie 0.2.89 修掉的那类掉线。
//
// 非 *Error（网络错误、解析失败）原样返回：它们本来就不会被判死。
func reclassifyRefreshError(err error) error {
	var ue *Error
	if !errors.As(err, &ue) {
		return err
	}
	ue.Kind = refreshFailureKind(ue.Status, ue.Msg)
	return err
}

// errKindOf 取错误类别（非 *Error 时为 ErrNone），只用于日志。
func errKindOf(err error) ErrKind {
	var ue *Error
	if errors.As(err, &ue) {
		return ue.Kind
	}
	return ErrNone
}

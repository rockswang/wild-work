package provider

import (
	"time"

	"wild-work/internal/auth"
)

// 提前续期窗口（refresh lead）。
//
// # 为什么需要渠道声明
//
// 所有渠道共用一条请求前检查：「本地 expiresAt 距现在不足 N 分钟就先续期」。
// N 默认 10 分钟，对短寿命 token 足够；但 WorkBuddy 的浏览器登录是**长寿命 sign-in**
// （access token 28 天、refresh token 30 天），官方客户端在剩余不足 10 天、或 token
// 满一天时就提前续期 —— 每次续期都会换发新的 refresh token 并重开 ≥30 天窗口，
// 于是「一个月内用过一次」的账号永远不会被登出（magpie plugins#1598）。
//
// 只按最后 10 分钟续期有两个问题：
//   - 刷新失败的容错窗口只有 10 分钟：一次网络抖动/上游抖动后，下一次请求就拿着过期
//     token 撞 401，账号被标记「需重新登录」；
//   - refresh token 的窗口不会随使用滚动，直到最后一刻才续期 ⇒ 长期低频使用时
//     refresh token 可能先过期（forced sign-out）。
//
// 该接口只表达「提前量」，不改续期本身；没有长寿命 sign-in 的渠道不实现它即可。

// RefreshLeadProvider 由「提前续期窗口比默认更宽」的渠道实现（当前 workbuddy）。
type RefreshLeadProvider interface {
	// RefreshLead 返回本账号请求前应开始续期的提前量；0 表示按调用方默认值。
	RefreshLead(a *auth.Auth) time.Duration
}

// AgedRefreshProvider 由「长寿命 sign-in 满一天就该续期」的渠道实现（当前 workbuddy）。
//
// 官方客户端不是等 token 快过期才续期，而是在上次续期满一天后再续一次；
// 一天内多次续期会把同一 sign-in 的 refresh token 反复花掉，magpie 因此对
// 「只剩年龄到期」的续期做了 5 分钟错峰。这里先表达「是否因年龄到期」，
// 错峰由调度方按账号逐个执行。
type AgedRefreshProvider interface {
	AgedRefresh(a *auth.Auth) bool
}

// RefreshLead 返回某账号应提前续期的窗口：渠道声明的更长窗口优先，否则用 def。
func RefreshLead(a *auth.Auth, up Upstream, def time.Duration) time.Duration {
	if p, ok := up.(RefreshLeadProvider); ok {
		if d := p.RefreshLead(a); d > def {
			return d
		}
	}
	return def
}

// NeedsRenewal 报告「发请求前应先续期」：本地 expiresAt 已进入续期窗口，
// 或长寿命 sign-in 的 access token 已满一天（AgedRefreshProvider）。
//
// 调用方拿到 true 后仍要走 RefreshOnce 并在 fn 内用同样的判据重检一次
// （等待者醒来时可能已被并发的另一次刷新刷过）。
func NeedsRenewal(a *auth.Auth, up Upstream, def time.Duration) bool {
	if a == nil {
		return false
	}
	if a.NeedsRefresh(RefreshLead(a, up, def)) {
		return true
	}
	if p, ok := up.(AgedRefreshProvider); ok {
		return p.AgedRefresh(a)
	}
	return false
}

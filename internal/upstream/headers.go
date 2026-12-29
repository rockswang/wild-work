// Package headers 构造三类上游请求头（common / chat / billing / refresh）。
// 规则来自 docs/api-reference.md §0/§4/§6。
package upstream

import (
	"net/http"
	"runtime"

	"wild-work/internal/auth"
)

// 官方 WorkBuddy 桌面客户端身份（2026-12-20 对齐 magpie 0.2.92 的取证）：
//
//	UA           = "WorkBuddy/<app> WorkBuddy/<app> CLI/<cli>"
//	X-IDE-Version= <app>（桌面版本）
//	X-Product    = product.json 的 deploymentType（SaaS）
//
// WorkBuddy 5.13.2（内嵌 @genie/agent-cli 2.185.0）是国内版更新源当时的
// 最新构建；旧值 5.8.3 / 2.161.0 已落后多个版本，登录和聊天都带同一套
// 旧身份，容易被上游按过期客户端处理。
const (
	clientUA              = "WorkBuddy/5.13.2 WorkBuddy/5.13.2 CLI/2.185.0"
	defaultClientVer      = "5.13.2"
	defaultCLIVer         = "2.185.0"
	defaultAPINode        = "v22.21.1"
	defaultOpenAISDK      = "7.39.0"
	defaultChatTimeoutSec = "1200"
	apiHostCN             = "copilot.tencent.com"
	apiHostGlobal         = "www.workbuddy.ai"
)

// apiHostFor 返回请求实际使用的 API host；账号自带 domain（企业/云托管）时优先。
// magpie 的 domainOf 也是这个口径：personal 账号发的是 API host，不是占位头。
func apiHostFor(a *auth.Auth) string {
	if a != nil && a.Domain != "" {
		return a.Domain
	}
	if a != nil && a.Region() == "global" {
		return apiHostGlobal
	}
	return apiHostCN
}

// CommonHeaders 设置所有 API 共享的请求头。
func CommonHeaders(req *http.Request, a *auth.Auth) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("User-Agent", clientUA)
	req.Header.Set("Accept-Language", acceptLanguageFor(a))
}

// ChatHeaders 在 common 之上加 chat 专属的账号头。
//
// 头集合按 WorkBuddy 桌面 CLI 的实际请求：Authorization / X-User-Id /
// X-Domain / X-Enterprise-Id + X-Tenant-Id / 客户端归属头 / OpenAI SDK 头。
// 不再发 X-No-* 占位头和 Origin/Referer——那些是网页端形态，和 CLI 身份混用
// 反而会形成可识别的异常特征。
func ChatHeaders(req *http.Request, a *auth.Auth, conv, turn string) {
	CommonHeaders(req, a)
	if at := a.AccessTokenValue(); at != "" {
		req.Header.Set("Authorization", "Bearer "+at)
	} else {
		req.Header.Set("X-No-Authorization", "1")
	}
	if a.UID != "" {
		req.Header.Set("X-User-Id", a.UID)
	} else {
		req.Header.Set("X-No-User-Id", "1")
	}
	// 安全红线：绝不在 chat 请求里携带 X-Refresh-Token。
	req.Header.Set("X-Domain", apiHostFor(a))
	if a.EnterpriseID != "" {
		req.Header.Set("X-Enterprise-Id", a.EnterpriseID)
		req.Header.Set("X-Tenant-Id", a.EnterpriseID)
	}
	injectAttribution(req, a)
	injectChatHeaders(req)
	injectConversationHeaders(req, a, conv, turn)
}

// BillingHeaders billing 接口请求头。
//
// 旧实现只带 Authorization/UID/Domain，没有 User-Agent，Go 会补默认的
// Go-http-client/1.1；magpie 的账单请求带 WorkBuddy/<app> + X-Product +
// X-IDE-Type + Accept-Language，缺失这些会把余额/签到请求暴露成非客户端流量。
func BillingHeaders(req *http.Request, a *auth.Auth) {
	req.Header.Set("Authorization", "Bearer "+a.AccessTokenValue())
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "WorkBuddy/"+defaultClientVer)
	req.Header.Set("X-Product", "SaaS")
	req.Header.Set("X-IDE-Type", "WorkBuddy")
	req.Header.Set("Accept-Language", acceptLanguageFor(a))
	if a.UID != "" {
		req.Header.Set("X-User-Id", a.UID)
	}
	if a.EnterpriseID != "" {
		req.Header.Set("X-Enterprise-Id", a.EnterpriseID)
		req.Header.Set("X-Tenant-Id", a.EnterpriseID)
	}
	req.Header.Set("X-Domain", apiHostFor(a))
}

// CheckinHeaders 签到接口专用头：5.12.0 起桌面端签到走 Electron 自身 UA，
// 不是余额查询的 WorkBuddy/<app>。沿用 BillingHeaders 的鉴权与归属头，只换 UA。
func CheckinHeaders(req *http.Request, a *auth.Auth) {
	BillingHeaders(req, a)
	req.Header.Set("User-Agent", checkinAgent())
}

// ModelHeaders 模型目录 / 费率接口头，与 magpie 的 liveModels 同形：
// 完整 CLI UA + 鉴权 + 归属头，但不带 chat 的会话头族与 X-Private-Data。
func ModelHeaders(req *http.Request, a *auth.Auth) {
	CommonHeaders(req, a)
	req.Header.Set("Authorization", "Bearer "+a.AccessTokenValue())
	if a.UID != "" {
		req.Header.Set("X-User-Id", a.UID)
	}
	req.Header.Set("X-Domain", apiHostFor(a))
	if a.EnterpriseID != "" {
		req.Header.Set("X-Enterprise-Id", a.EnterpriseID)
		req.Header.Set("X-Tenant-Id", a.EnterpriseID)
	}
	req.Header.Set("X-Product", "SaaS")
	req.Header.Set("X-IDE-Type", "WorkBuddy")
	req.Header.Set("X-IDE-Name", "WorkBuddy")
	req.Header.Set("X-IDE-Version", defaultClientVer)
	req.Header.Set("X-Agent-Intent", "craft")
	req.Header.Set("X-Agent-Purpose", "conversation")
}

func checkinAgent() string {
	osPart := "Windows NT 10.0; Win64; x64"
	if runtime.GOOS == "darwin" {
		osPart = "Macintosh; Intel Mac OS X 10_15_7"
	}
	return "Mozilla/5.0 (" + osPart + ") AppleWebKit/537.36 (KHTML, like Gecko) WorkBuddy/" +
		defaultClientVer + " Chrome/138.0.7204.251 Electron/37.10.3 Safari/537.36"
}

// RefreshHeaders refresh 端点专属头（X-Refresh-Token 只允许出现在这里）。
// **调用方必须持有 a.Lock()**（本函数直接读 a.RefreshToken，不加锁——
// 若调用方未持锁，与 keepalive 刷新写回构成数据竞争）。
//
// 头集合与官方客户端（及其插件）发往 /v2/plugin/auth/token/refresh 的一致：
//   - X-Domain：账号 domain；个人账号发实际 API host（magpie 同口径）。
//   - X-Enterprise-Id + X-Tenant-Id：企业账号两个都发（官方 auth interceptor 对所有请求
//     同值双写；缺 Tenant-Id 时上游按个人账号处理，magpie #75 在 /v3/config 上实测）。
//   - X-Auth-Refresh-Source: plugin：声明这次续期来自插件，与桌面端自己的续期区分。
//
// 这些头不影响返回值形状，但它们决定上游把这次续期归到哪条链路；
// 缺 X-Domain/X-Tenant-Id 的续期请求与官方客户端不是同一形态。
func RefreshHeaders(req *http.Request, a *auth.Auth) {
	CommonHeaders(req, a)
	req.Header.Set("X-Refresh-Token", a.RefreshToken)
	req.Header.Set("X-Domain", apiHostFor(a))
	if a.EnterpriseID != "" {
		req.Header.Set("X-Enterprise-Id", a.EnterpriseID)
		req.Header.Set("X-Tenant-Id", a.EnterpriseID)
	}
	req.Header.Set("X-Auth-Refresh-Source", "plugin")
}

// injectChatHeaders 注入 CLI 的模型请求专属头（magpie chatHeaders 同口径）。
// 这些头不影响鉴权，但上游会按它们把请求归到 WorkBuddy 客户端；
// 缺 X-Agent-Type/X-Agent-Runtime 时请求不像桌面 CLI 发出的。
func injectChatHeaders(req *http.Request) {
	req.Header.Set("X-Agent-Type", "main")
	req.Header.Set("X-Agent-Runtime", "local-agent")
	req.Header.Set("X-Stainless-Retry-Count", "0")
	req.Header.Set("X-Stainless-Timeout", defaultChatTimeoutSec)
	req.Header.Set("X-Stainless-Lang", "js")
	req.Header.Set("X-Stainless-Package-Version", defaultOpenAISDK)
	req.Header.Set("X-Stainless-OS", stainlessOS())
	req.Header.Set("X-Stainless-Arch", stainlessArch())
	req.Header.Set("X-Stainless-Runtime", "node")
	req.Header.Set("X-Stainless-Runtime-Version", defaultAPINode)
}

func stainlessOS() string {
	switch runtime.GOOS {
	case "windows":
		return "Windows"
	case "darwin":
		return "MacOS"
	case "linux":
		return "Linux"
	default:
		return "Other:" + runtime.GOOS
	}
}

func stainlessArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "arm64":
		return "arm64"
	case "386":
		return "x32"
	default:
		return "other:" + runtime.GOARCH
	}
}

// injectAttribution 注入归属头——按官方桌面客户端的实际取值（R117）：
// X-Product 取 product.json 的 deploymentType（SaaS），X-Private-Data 默认 true，
// X-Agent-Intent 缺省 craft（cli.mjs: meta["codebuddy.ai/mode"] ?? "craft"）。
func injectAttribution(req *http.Request, a *auth.Auth) {
	req.Header.Set("X-Agent-Intent", "craft")
	req.Header.Set("X-Agent-Purpose", "conversation")
	req.Header.Set("X-IDE-Name", "WorkBuddy")
	req.Header.Set("X-IDE-Type", "WorkBuddy")
	req.Header.Set("X-IDE-Version", defaultClientVer)
	req.Header.Set("X-Product", "SaaS")
	req.Header.Set("X-Private-Data", "true")
}

// injectConversationHeaders 注入会话头族（X-Conversation-* / B3 链路）。
//
// 语义与形态见同目录 convheaders.go：会话级恒定、轮级一次 user send（工具回调/重试复用）、
// 调用级每请求新生成；X-Root-Request-ID 取本轮 id（官方主对话同形）。
// B3 是每请求链路头，仍跟调用级 id 走。
func injectConversationHeaders(req *http.Request, a *auth.Auth, conv, turn string) {
	uid := ""
	if a != nil {
		uid = a.UID
	}
	msgID := newMessageID()
	turnID := turnIDOf(uid, conv, turn)
	req.Header.Set("X-Conversation-ID", conversationID(uid, conv))
	req.Header.Set("X-Conversation-Request-ID", turnID)
	req.Header.Set("X-Conversation-Message-ID", msgID)
	req.Header.Set("X-Request-ID", msgID)
	req.Header.Set("X-Root-Request-ID", turnID)
	req.Header.Set("X-B3-TraceId", msgID)
	req.Header.Set("X-B3-SpanId", msgID[:16])
	req.Header.Set("X-B3-Sampled", "1")
}

func acceptLanguageFor(a *auth.Auth) string {
	if a != nil && a.Region() == "global" {
		return "en-US"
	}
	return "zh-CN"
}

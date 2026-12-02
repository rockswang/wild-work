// Package teleagent 接入 TeleAgent（中国电信 TeleAI「超级 Cowork」网页/桌面助手）的
// OpenAI 兼容对话面。
//
// 协议要点（证据层级见 docs/决议项.md R177）：
//   - 业务接口（额度/签到/模型目录）只靠 X-Token + X-Timestamp/X-Nonce 鉴权，
//     形如 GET /superCowork/sapi/user/portal/...；
//   - 对话接口 POST /superCowork/sapi/api/v1/chat/completions **必须**用 X-SuperAgent v1
//     HMAC 签名（密钥由 token 第三段派生），详见 sign.go；
//   - 对话面是标准 OpenAI 形状（SSE `data: {...}` + 末帧 `[DONE]`），可直接复用
//     internal/upstream 的聚合与转发；
//   - token 是与官方桌面端**共用**的登录凭据：/cowork/auth/token-refresh 会立刻轮换。
//     owner 明确要求由本工具负责续期、不再迁就官方桌面端 ⇒ 本渠道按官方节奏自动
//     refresh 并落盘；官方客户端若同时运行会被顶下线，属预期行为。
package teleagent

import "time"

const (
	// KindName 渠道标识，同时也是模型名前缀（`teleagent/chat-pro`）。
	KindName = "teleagent"

	// DefaultBaseURL 上游站点根（不含 /superCowork/sapi 前缀）。
	DefaultBaseURL = "https://agent.teleai.com.cn"
	// APIPrefix 业务/对话接口的公共前缀。
	APIPrefix = "/superCowork/sapi"

	// ChatPath 对话端点（签名覆盖的 path 必须逐字是这一段，不含 host）。
	ChatPath = APIPrefix + "/api/v1/chat/completions"
	// TokenRefreshPath 轮换 access token（空 body，响应 data.token）。
	TokenRefreshPath = APIPrefix + "/cowork/auth/token-refresh"
	// ModelOptionsPath 模型目录（含 capabilities / points_multiplier）。
	ModelOptionsPath = APIPrefix + "/api/v1/model-options"
	// UserCenterPath 账号中心（套餐名、当前积分、并发数、活动列表）。
	UserCenterPath = APIPrefix + "/user/portal/companyStore/userCenter"
	// PointsDetailPath 积分明细（按活动拆分到 subItems，带逐笔到期时刻）。
	PointsDetailPath = APIPrefix + "/user/portal/points/detail"
	// CheckDayTaskPath 今日任务列表（每日登录活动的 action_status 在此）。
	CheckDayTaskPath = APIPrefix + "/user/portal/companyStore/v3/checkDayTask"
	// DailyLoginTaskType 每日登录任务的 type 查询参数值。
	DailyLoginTaskType = "daily_login"

	// DefaultAppVersion 出站声明的客户端版本。**这是快照**：官方桌面升级后需复核
	// （本机 3.1.1 实测通过；业务接口不校验版本，对话签名把版本串纳入签名原文）。
	DefaultAppVersion = "3.1.1"
	// DefaultOS 出站声明的操作系统（与参考实现一致）。
	DefaultOS = "macOS"

	// ExtraInstallID / ExtraDeviceID / ExtraAppVersion 是持久化在 auth.extra 里的
	// 客户端标识：签名需要 installId 稳定（读不到本机值就生成 UUID 并落盘，重贴时保留）；
	// deviceId 与官方客户端不一致会触发风控（40105）⇒ 只抄本机真实值，读不到就不发。
	ExtraInstallID  = "install_id"
	ExtraDeviceID   = "device_id"
	ExtraAppVersion = "app_version"

	// defaultRequestTimeout 非流式请求总超时（main 会用 upstream.timeout_seconds 覆盖）。
	defaultRequestTimeout = 120 * time.Second
	// minHeaderTimeout 「等响应头」硬下限（R110/R118 同口径）：长思考首字节天然慢，
	// 这一段只允许放宽、不允许被总超时压低。
	minHeaderTimeout = 180 * time.Second
	// defaultIdleTimeout 拿到响应头之后的流中空闲上限（R35/R58）。
	defaultIdleTimeout = 90 * time.Second
	// modelsTTL 模型目录缓存时间。/models 与 /pricing 两个入口在同一轮刷新里共用一次出站。
	modelsTTL = 5 * time.Minute
	// maxErrBody 错误体读取上限。
	maxErrBody = 1 << 20
)

// creditLoc 上游所有额度时刻都是 UTC+8 墙钟（`2026-11-30 23:59:59`），
// 解析/格式化统一用固定时区，绝不依赖运行机器的本地时区。
var creditLoc = time.FixedZone("CST", 8*3600)

package login_loomy

// accountBase 讯飞账号服务基址。
//
// ⚠️ 它是**变量**而不是常量，唯一原因：回归测试要把它指向本机 httptest 假上游
// （AGENTS.md §0.1 严禁对真实上游做批量/穷举探测）。生产代码不得修改它，
// 除测试外没有任何赋值点。
var accountBase = "https://account.xfinfr.com"

// 讯飞 CAccount（账号服务）协议常量。
//
// 全部取自参考实现 `dsh-our-free-model/vendor/channel-pack/src/loomy-product.ts:118-129`
// 与 `loomy-oauth.ts:10-21`；它们在 ofm 里又被注明「取自 Loomy 客户端资源里的
// `.env.prod`（VITE_XFYUN_ACCESS_KEY_ID / _SECRET / _APP_ID）」，即官方随客户端分发的公开值。
//
// ⚠️ AccessKey 的定位（ofm loomy-product.ts:19-23 原话）：它**只**用于
// 讯飞账号端点（account.xfinfr.com）的 HMAC-SHA1 签名（短信验证码登录）。
// 业务与推理端点用的是用户登录后的 session，与 AccessKey 无关；
// 故它不是本工具新增的秘密，也没有新增泄露面。

const (
	// LoginURL 上游网页版工作台的网址（**仅作文案与文档锚点**，不是登录入口）。
	//
	// Loomy 没有 OAuth 授权页，它的网页版工作台登录态也不会交给本工具：
	// 本工具的登录是「短信验证码 + 签名协议」，表单由面板承载（R180），
	// 没有任何需要 window.open 的地址（Start 返回空串）。
	LoginURL = "https://loomy.xunfei.cn/"

	// apiDomain / apiHost 写进 auth 文件，供 internal/loomy 组装出站请求。
	// 与 internal/loomy/constants.go 的 GatewayBase + APIPrefix 同值（此处重复是为
	// 避免让登录包反向依赖渠道包，从而在 import_local.go 之外多一条依赖边）。
	apiHost   = "https://loomyad.xunfei.cn"
	apiDomain = "/api/v1"

	// 讯飞 appId（账号请求体 base.appid）。
	accessKeyAppID = "GM3LOOMY"
	// 讯飞 AccessKeyId / Secret（HMAC-SHA1 签名的 `account {ak}:{sig}`）。
	accessKeyID     = "2thryby66wxi53sk"
	accessKeySecret = "zsak6eadrbawz683wf5r3m2snrwj868r"

	// 账号端点路径（相对 accountBase）。
	epSendCode  = "/login/phone/sendMsgCode"
	epCheckCode = "/login/phone/checkCode"

	// smsCodeTTLSeconds 短信验证码有效期（秒）。
	smsCodeTTLSeconds = 300
	// sessionTTLSeconds 登录请求里向服务端**声明**的会话有效期（秒）= 14 天。
	//
	// 依据 ofm loomy-oauth.ts:32-39：`session` 是向服务端声明 expire 得来的
	// （客户端 account-service.js:391 的 `expire: 14 * 24 * 3600`）。
	// ⚠️ 该值仅用于**登录请求体**（见 http.go 的 `"expire"` 字段）；响应里**不带**到期
	// 时间戳，凭据的 `expiresAt` **不再**由此推算 —— Loomy 无 refresh 端点，任何短期
	// 估算值到期都会触发必然失败的刷新，故凭据一律写远期哨兵（见 http.go / SaveAuth）。
	sessionTTLSeconds = 1_209_600

	// accountModelID / accountVersion / accountDeviceID 账号请求体 base 段。
	accountModelID  = "Web"
	accountVersion  = "1.0.0"
	accountDeviceID = "web"
	// accountUA **硬编码 macOS**：客户端在 Windows 上发的也是这个值，照抄不要改
	// （ofm loomy-oauth.ts:65-66 原话）。
	accountUA = "Loomy|Desktop|Electron|macOS"
)

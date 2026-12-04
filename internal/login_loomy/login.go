// Package login_loomy 实现 Loomy（讯飞）的「浏览器登录」。
//
// # 与其它渠道的根本差异：Loomy 没有 OAuth 授权页
//
// 其余渠道都是「返回 loginUrl → 用户在浏览器里授权 → 本机回调 / 轮询收 code」。
// Loomy 的登录入口是**讯飞 CAccount 账号服务**，只有两条路：
//
//	① 短信验证码：POST /login/phone/sendMsgCode → 用户输码 → POST /login/phone/checkCode
//	② 微信扫码：微信长轮询拿 code → /login/thirdAccount/bind/* 四步换 session
//
// 两条路都靠 **HMAC-SHA1 签名**（`Authorization: account {ak}:{sig}`）鉴权，
// 而签名密钥是随客户端分发的公开值（见 constants.go 的 accessKeySecret）。
// 因此「浏览器登录」在本渠道的落地形态是**面板里的短信表单**（R180）：
//
//	Start()      → 只建会话并置 pending，**不监听任何端口**（网关可能在手机/无桌面主机上，
//	               用户在自己电脑上打开面板，本机 loopback 页面在他那边必然打不开）
//	SendCode()   → 向讯飞账号服务下发短信验证码（真实验证码，发到用户手机），msgid 由服务端持有
//	SubmitCode() → 用「手机号 + 验证码 + 服务端持有的 msgid」换 session
//	Poll()       → 登录成功返回 Result（ErrPending 表示还在等）
//	SaveAuth()   → 落盘 auths/loomy-<uid>.json（与「从本机客户端导入」同一形态）
//
// # 为什么不照抄 ofm 的做法
//
// 参考实现（dsh-our-free-model）起一个含**内联微信二维码**的本地服务器。本工具不这么做，
// 因为：微信 `redirect_uri` 必须是官方地址（`https://loomy.xunfei.cn/oauth/wechat/callback`，
// 微信校验域名白名单），而这个回调页**实测 404**；官方 Electron 客户端是靠 `BrowserWindow`
// 的 `will-redirect` 在导航前截获 code 的，普通浏览器做不到。
// 故本实现**只走短信验证码**这条官方真实可用的路（ofm 的短信路径同样是它的主推荐路径），
// 并保留「从本机客户端导入」作为替代路径（internal/app/import_local.go）。
//
// # 为什么表单在面板里，而不是网关机上的 loopback 页面（R180）
//
// 短信验证码只能在本工具内发起（签名密钥与协议都在本工具里），官网登录页的验证码
// 不会交给本工具 ⇒ 表单必须是「我们的」UI。R180 之前这个 UI 是网关机上的
// `127.0.0.1:<随机端口>` 引导页，隐含假设「面板与网关同机」；手机 Termux 网关 +
// 电脑浏览器这个组合下用户必然打不开（127.0.0.1 指用户自己的电脑）。
// 现在表单由面板承载、后端只暴露两个面板 API（`internal/app` 的 /api/login/loomy/*），
// 面板本来就可达，于是任何部署形态都能用；也**不再有第二个 UI 路径**。
//
// 与调用方（internal/app）的契约（与 login_trae 同形）：
//
//	NewClient()                    → 登录用 HTTP client
//	Start(client, statePath)       → 建会话（返回值恒为空串：没有可打开的 URL）
//	SendCode(client, phone)        → 下发短信验证码，返回 msgid（仅服务端用）
//	SubmitCode(client, phone, code)→ 换 session（成功即进入 success）
//	Poll(client, statePath)        → ErrPending / Result / 终态 error
//	Shutdown()                     → 作废会话（幂等）
//	SaveAuth(authDir, r)           → 落盘
package login_loomy

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"wild-work/internal/auth"
)

// ErrPending 表示登录尚未完成（用户还没提交验证码，或验证码还没通过）。
// 与 login_trae / login_lobsterai / login_raccoon 同名同义，app.pollLogin 用 errors.Is 判定。
var ErrPending = errors.New("login pending")

// flowTTL 是一条登录流程的最长寿命。
//
// ⚠️ 必须**小于** app 的 loginTimeout（5 分钟，app.go:63）：否则 app 会先以
// 「登录超时」收尾，而本包的引导页还在监听，用户此时提交验证码会得到
// 「流程已结束」的困惑提示（登录其实已成功但没人收）。
const flowTTL = 4 * time.Minute

// Poll 的结果只取一次：取走后再 Poll 回到 ErrPending，避免同一账号被重复落盘。

// Result 登录成功后拿到的凭据与账号信息（与「从本机客户端导入」落盘形态一致）。
//
// Loomy 的凭据只有 `session`（32 位 hex，向服务端声明 14 天有效期），
// **没有任何 refresh 端点**，故 RefreshToken 恒为空、ExpiresAt 写**远期哨兵**
// （不由 expiresAt 驱动刷新；真正失效由请求 401 兜底）。
type Result struct {
	// AccessToken 即 Loomy 的 session（推理与积分接口都用它）。
	AccessToken string
	// RefreshToken 恒为空：Loomy 无续期机制（留空还能让 scheduler 跳过无意义的保活）。
	RefreshToken string
	// ExpiresAt 是 session 的到期时刻（**Unix 秒**）。Loomy 恒为**远期哨兵**
	// （见 http.go 登录处）：无续期端点时，短期估算值只会触发必然失败的刷新。
	ExpiresAt int64
	// Domain / ApiHost 写进 auth 文件，供 internal/loomy 组装出站请求。
	Domain  string
	ApiHost string
	// UID 是账号池去重/排序标识。上游只在登录响应里给 userid；
	// 缺省时由 SessionUID 从 session 派生（见 deriveUID 的说明）。
	UID string
	// Phone 是登录手机号（展示用，可为空：微信路径拿不到手机号）。
	Phone string
	// Nickname 展示名（上游不下发时用手机号/UID 兜底）。
	Nickname string
}

// LogFields 返回可安全写进日志的摘要（**绝不含 token**，AGENTS.md §0.2 零 token 落盘）。
func (r Result) LogFields() string {
	return fmt.Sprintf("uid=%s phone=%s expires_at=%d", r.UID, maskPhone(r.Phone), r.ExpiresAt)
}

// SendCode 向讯飞账号服务下发短信验证码，返回 msgid（验证码登录时必须原样带回）。
//
// 这是「浏览器登录」链路里**唯一触达上游**的写操作之一 —— 故：
//   - 手机号先在本地校验（非法号码不发请求，不浪费用户的上游配额/风控额度）；
//   - 失败是**终态**：网络抖动/限频重试只会放大风控风险，也让用户看不出「没收到短信」的原因。
func SendCode(client *http.Client, phone string) (string, error) {
	s := currentSession()
	if s == nil {
		return "", errors.New("没有进行中的 Loomy 登录流程，请先在面板点「登录 Loomy」")
	}
	phone = strings.TrimSpace(phone)
	if !phonePattern.MatchString(phone) {
		return "", errors.New("手机号格式不正确：请填 11 位中国大陆手机号")
	}
	return s.sendCode(client, phone)
}

// SubmitCode 用「手机号 + 验证码」换 session；msgid 由服务端自持，调用方不必知道它。
//
// 这是面板弹层「登录」按钮的动作（R180 之前是引导页表单提交）。msgid 的三级兜底
// 与「本次流程已结束」守卫都收在这里 —— UI 侧不做任何判定（它既看不到跨会话留存，
// 也分不清「真没发过」与「服务端换了会话」）。
//
// 失败**不终止**流程（用户可能只是验证码输错）：把原因回给 UI 让用户就地重试；
// 只有上游明确说 msgid 无效时才丢掉跨会话留存（留着只会每次撞同一个错）。
func SubmitCode(client *http.Client, phone, code string) (Result, error) {
	s := currentSession()
	if s == nil {
		return Result{}, errors.New("没有进行中的 Loomy 登录流程，请先在面板点「登录 Loomy」")
	}
	phone = strings.TrimSpace(phone)
	code = strings.TrimSpace(code)
	if !phonePattern.MatchString(phone) {
		return Result{}, errors.New("手机号格式不正确：请填 11 位中国大陆手机号")
	}
	if code == "" {
		return Result{}, errors.New("请填写短信验证码")
	}

	// msgid 三级兜底：① 本会话（同一流程内正常路径） ② 同一手机号跨会话留存
	// （面板取消后重新发起、4 分钟 flowTTL 到点 —— 短信仍躺在用户手机上）。
	msgid := s.storedMsgID()
	if strings.TrimSpace(msgid) == "" {
		msgid = lookupMsgID(phone)
	}
	if strings.TrimSpace(msgid) == "" {
		return Result{}, errors.New("本机没有查到这次验证码的下发记录，请点「获取验证码」重新获取")
	}

	// 面板已放弃本流程（Poll 取到失败/取消后 Shutdown 把 cur 置 nil）时，
	// 弹层可能还开着。此时提交会真的换到可用 session，却再没人取走落盘 ——
	// 「UI 说成功、账号没入库」，所以必须当场说清。
	if !s.isCurrent() {
		return Result{}, errors.New("本次登录流程已结束，请回面板重新点「添加账号 → Loomy」再试一次")
	}

	r, err := s.login(client, phone, code, msgid)
	if err != nil {
		if strings.Contains(err.Error(), "msgid") {
			forgetMsgID(phone)
		}
		return Result{}, err
	}
	return r, nil
}

// ===========================================================================
// 会话编排
// ===========================================================================

// phase 是登录流程的阶段。
type phase string

const (
	// PhasePending 已 Start，等待用户提交验证码。
	PhasePending phase = "pending"
	// PhaseSuccess 已换到 session，等待 Poll 取走。
	PhaseSuccess phase = "success"
	// PhaseFailed 终态失败（登录超时 / 引导页起不来等「流程已无法继续」的硬失败）。
	//
	// ⚠️ 下发短信验证码失败**不再**归到这里（#173）：它曾把会话钉成终态，
	// 用户再点一次拿到验证码后，`login` 虽然上游成功却被终态守卫丢弃，
	// 页面回「登录成功」、面板 Poll 恒报旧错 —— 两边说法相反且无法自愈。
	PhaseFailed phase = "failed"
	// PhaseCancelled 被 Shutdown 取消。
	PhaseCancelled phase = "cancelled"
)

// Status 是供面板展示的只读状态（**不含任何 token**）。
type Status struct {
	Phase phase
	// Phone 已请求过验证码的手机号（脱敏）。
	Phone string
	// HasSession 是否已登录成功（仅布尔，不给 token）。
	HasSession bool
	// Err 终态失败原因。
	Err string
	// SendErr 是**非终态**的「上一次验证码下发失败」提示（仍可就地重试）。
	// 不把它做成终态的理由见 PhaseFailed 注释；但完全不透出又会让面板以为一切正常。
	SendErr string
}

// String 便于日志与测试断言。
func (s Status) String() string {
	if s.Err != "" {
		return fmt.Sprintf("phase=%s phone=%s has_session=%t err=%s", s.Phase, s.Phone, s.HasSession, s.Err)
	}
	return fmt.Sprintf("phase=%s phone=%s has_session=%t", s.Phase, s.Phone, s.HasSession)
}

// session 是一条登录流程的运行时状态。
// 全部字段由 mu 保护：引导页 handler 在 server goroutine 里写，Poll / Shutdown 在主流程读。
type session struct {
	mu sync.Mutex

	ph       phase
	errMsg   string
	phone    string // 已脱敏
	result   Result
	hasRes   bool // result 是否可被取走
	sendDone bool // 本次流程是否已成功下发过验证码
	// msgid 上一次成功下发的短信业务 id；**只存活在 UI 侧时，刷新即丢**（#173 缺陷 B），
	// 故服务端留一份（它不是凭据，也**不再回给 UI**：面板弹层提交时不带 msgid，见 R180）。
	msgid   string
	sendErr string // 非终态的「上次下发失败」提示

	// createdAt 用于 flowTTL 判定。
	createdAt time.Time
}

// CurrentStatus 供面板展示的只读状态（**不含任何 token**）。
//
// 命名带 Current 前缀而不是 `Status()`：`Status` 已是类型名，Go 不允许
// 同名类型与函数并存。
func CurrentStatus() Status {
	s := currentSession()
	if s == nil {
		return Status{}
	}
	return s.status()
}

// status 读一次状态。
func (s *session) status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Status{Phase: s.ph, Phone: s.phone, HasSession: s.hasRes, Err: s.errMsg, SendErr: s.sendErr}
}

// noteSendFail 记录一次「验证码下发失败」但**保持 pending**，让用户能在同一页面重试。
//
// 为什么不置终态（#173 缺陷 A）：短信下发失败大多是**可恢复**的（点太快撞上间隔限制、
// 讯飞侧瞬时抖动），而一旦置了 PhaseFailed，后续真正的成功会被 `login` 的终态守卫吃掉，
// 同时面板 Poll 拿到的是旧错误 —— 用户看到「页面说成功了但账号加不进去」且无法自愈。
func (s *session) noteSendFail(msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sendErr = msg
}

// storedMsgID 取上一次成功下发得到的 msgid（页面刷新后据此可继续提交）。
func (s *session) storedMsgID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.msgid
}

// ===========================================================================
// 跨会话的 msgid 留存
// ===========================================================================

// sentMsg 是一条「已经真实下发过」的验证码记录。
//
// 为什么 msgid 不能只存在 session 里：session 的寿命由**面板流程**决定
// （取消 / 重新发起 / 4 分钟 flowTTL 都会换掉或销毁它），而短信里的验证码
// 有效期是 smsCodeTTLSeconds（5 分钟）且**已经躺在用户手机上**。
// 两者一旦错位，用户拿着有效验证码提交，服务端却答「本机没有查到下发记录」——
// 用户唯一能做的就是再发一条短信，而这还会撞上上游的发送间隔限制。
type sentMsg struct {
	msgid string
	at    time.Time
}

var (
	sentMu sync.Mutex
	// sentByPhone 以**完整手机号**为键（不是脱敏值：脱敏后不同号码会撞键）。
	// 只在内存里，进程退出即丢；键与值是「已发出的验证码关联信息」，不是凭据。
	sentByPhone = map[string]sentMsg{}
)

// rememberMsgID 记下一次成功下发，供后续会话（同一手机号）提交时补用。
func rememberMsgID(phone, msgid string) {
	phone = strings.TrimSpace(phone)
	if phone == "" || msgid == "" {
		return
	}
	now := time.Now()
	sentMu.Lock()
	defer sentMu.Unlock()
	// 顺手清理过期项：条目量极小（一次登录一条），不必另起清理协程。
	for k, v := range sentByPhone {
		if now.Sub(v.at) > smsCodeTTLSeconds*time.Second {
			delete(sentByPhone, k)
		}
	}
	sentByPhone[phone] = sentMsg{msgid: msgid, at: now}
}

// lookupMsgID 取该手机号最近一次**仍在有效期内**的下发记录。
func lookupMsgID(phone string) string {
	phone = strings.TrimSpace(phone)
	if phone == "" {
		return ""
	}
	sentMu.Lock()
	defer sentMu.Unlock()
	v, ok := sentByPhone[phone]
	if !ok {
		return ""
	}
	// 验证码过期后再拿去登录，上游只会回「验证码已失效」，不如让用户重新获取。
	if time.Since(v.at) > smsCodeTTLSeconds*time.Second {
		delete(sentByPhone, phone)
		return ""
	}
	return v.msgid
}

// forgetMsgID 丢掉该手机号的记录（上游判定 msgid 无效时调用：留着只会重复失败）。
func forgetMsgID(phone string) {
	phone = strings.TrimSpace(phone)
	if phone == "" {
		return
	}
	sentMu.Lock()
	defer sentMu.Unlock()
	delete(sentByPhone, phone)
}

// isCurrent 判断本会话是否仍是全局进行中的那一条。
//
// 面板 Poll 拿到失败/取消后会 Shutdown()（cur 置 nil），但**引导页标签页还开着**。
// 此时页面再提交，上游会真的返回一个可用 session，却再也没人取走落盘 ——
// 于是又是一次「页面成功、软件没入库」。所以提交前必须问一句。
func (s *session) isCurrent() bool { return currentSession() == s }

// setFailed 置终态失败（已 success 时不降级）。
func (s *session) setFailed(msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ph == PhaseSuccess {
		return
	}
	s.ph, s.errMsg = PhaseFailed, msg
}

var (
	// curMu 保护 cur（仅 Start / Shutdown / Poll 的入口临界区）。
	curMu sync.Mutex
	cur   *session
)

// currentSession 取当前会话。
func currentSession() *session {
	curMu.Lock()
	defer curMu.Unlock()
	return cur
}

// NewClient 返回登录用 HTTP 客户端（与 login_trae / login_lobsterai 同形：30s 总超时兜底）。
func NewClient() *http.Client { return &http.Client{Timeout: 30 * time.Second} }

// Start 发起一条登录流程并**立即**返回。
//
// 返回值恒为空串：表单由面板承载（R180），本包不监听任何端口，没有可打开的 URL。
// 调用方（internal/app）据此让前端打开弹层，而不是 window.open。
//
// 重复调用是**幂等**的：已有一条进行中的流程时复用同一会话而不是报错。
// 原因：前端在用户连点「登录 Loomy」时不该拿到报错（那会让人以为流程坏了），
// 也不该因此丢掉一个仍然有效的会话（msgid 与失败提示都挂在它身上）。
//
// statePath 与其它渠道一致用于落一次性登录状态；但本渠道的协议**不依赖**它
// （没有回调里的 code 要跨进程比对），故只做「清掉上一轮残留」这一件事。
func Start(_ *http.Client, statePath string) (string, error) {
	curMu.Lock()
	if cur != nil {
		curMu.Unlock()
		return "", nil
	}
	curMu.Unlock()

	// 清掉上一轮残留的 state（其它渠道的 Poll 会读它；残留会让排查时误判）。
	if statePath != "" {
		_ = os.Remove(statePath)
	}

	s := &session{ph: PhasePending, createdAt: time.Now()}

	curMu.Lock()
	cur = s
	curMu.Unlock()

	// 到点自关：不让会话比 app 的 loginTimeout 活得久（见 flowTTL 的注释）。
	go func() {
		t := time.NewTimer(flowTTL)
		defer t.Stop()
		<-t.C
		if currentSession() == s {
			s.setFailed("登录超时（4 分钟内未完成验证码登录），请重新发起")
			Shutdown()
		}
	}()

	log.Printf("loomy 登录：会话已建立，等待用户在面板里完成短信验证码登录")
	return "", nil
}

// Poll 取一次登录结果：未完成返回 ErrPending；成功返回 Result（**只返回一次**）；失败返回终态错误。
//
// 取消后返回 ErrPending 而非「已取消」错误 —— 与 login_lobsterai / login_gemini /
// login_codearts 的既有约定一致（它们 Shutdown 后 cur 置 nil，Poll 同样返回 ErrPending）：
// 取消的文案由 app.pollLogin 的 ctx.Done() 分支统一给出（「登录已取消」），
// 这里再报一次只会让用户看到两条重复提示。
func Poll(_ *http.Client, _ string) (Result, error) {
	s := currentSession()
	if s == nil {
		return Result{}, ErrPending
	}
	if s.createdAt.After(time.Time{}) && time.Since(s.createdAt) > flowTTL {
		s.setFailed("登录超时（4 分钟内未完成验证码登录），请重新发起")
	}
	st := s.status()
	switch st.Phase {
	case PhaseSuccess:
		s.mu.Lock()
		r, ok := s.result, s.hasRes
		s.hasRes = false // 只交一次
		s.mu.Unlock()
		if !ok {
			return Result{}, ErrPending
		}
		return r, nil
	case PhaseFailed:
		msg := st.Err
		if msg == "" {
			msg = "Loomy 登录失败"
		}
		return Result{}, errors.New(msg)
	case PhaseCancelled:
		// 见方法注释：取消由 app 层的 ctx.Done() 分支表述。
		return Result{}, ErrPending
	default:
		return Result{}, ErrPending
	}
}

// Shutdown 作废会话（幂等：无会话、已结束都不报错）。
func Shutdown() {
	curMu.Lock()
	s := cur
	cur = nil
	curMu.Unlock()
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.ph == PhasePending {
		s.ph = PhaseCancelled
	}
	s.mu.Unlock()
}

// ===========================================================================
// 落盘
// ===========================================================================

// SaveAuth 以嵌套形原子写盘 `auths/loomy-<uid>.json`。
//
// 刻意**不手写 map**，而是构造 auth.Auth 后调 SaveAtomic()：这样落盘字节形态
// 与 auth.Parse / auth.LoadLoomyDir / 将来刷新路径的写回**完全同源**
// （不变式 3：auth 文件嵌套格式必须与 Parse 一致）。
//
// 前缀必须是 `loomy-`：auth.LoadLoomyDir 用 `loadPrefixed(dir, "loomy")`，
// 即 glob `loomy-*.json`；换个前缀账号就直接不出现在池里。
func SaveAuth(authDir string, r Result) (string, error) {
	uid := strings.TrimSpace(r.UID)
	if uid == "" {
		return "", errors.New("missing uid in result")
	}
	if strings.TrimSpace(r.AccessToken) == "" {
		// 防御：login 已硬校验，这里再挡一次 —— 半成品凭据落盘后不可用且会污染账号池。
		return "", errors.New("missing accessToken in result")
	}
	domain, host := r.Domain, r.ApiHost
	if domain == "" {
		domain = apiDomain
	}
	if host == "" {
		host = apiHost
	}
	nick := strings.TrimSpace(r.Nickname)
	if nick == "" {
		nick = maskPhone(r.Phone)
	}
	if nick == "" {
		nick = uid
	}
	a := &auth.Auth{
		Kind:        "loomy",
		AccessToken: r.AccessToken,
		// Loomy 无 refresh 端点：留空能让 scheduler 跳过必然失败的保活。
		RefreshToken: "",
		ExpiresAt:    r.ExpiresAt,
		Domain:       domain,
		ApiHost:      host,
		UID:          uid,
		Nickname:     nick,
	}
	if err := os.MkdirAll(authDir, 0o700); err != nil {
		return "", err
	}
	a.FilePath = filepath.Join(authDir, "loomy-"+sanitizeUID(uid)+".json")
	if err := a.SaveAtomic(); err != nil {
		return "", err
	}
	return a.FilePath, nil
}

// phonePattern 中国大陆手机号（1 开头 11 位）。
var phonePattern = regexp.MustCompile(`^1[3-9]\d{9}$`)

// maskPhone 手机号脱敏（日志与面板只展示这个形态）。
func maskPhone(phone string) string {
	phone = strings.TrimSpace(phone)
	if len(phone) < 7 {
		return ""
	}
	return phone[:3] + "****" + phone[len(phone)-4:]
}

// sanitizeUID 过滤文件名里的危险字符。
//
// 比 app.sanitizeUID 更严一档：除了字符白名单，还**折叠连续的 `.`**。
// 原因：`../..` 经字符白名单后仍剩 `....`，虽然它不构成路径穿越（文件名里没有分隔符），
// 但会生成 `loomy-....evil.json` 这种既难读、又容易让人误判「是不是被穿越了」的名字。
// 上游的 userid 本来就不会含点，故折叠不会伤到正常账号。
func sanitizeUID(uid string) string {
	var sb strings.Builder
	for _, r := range uid {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			// 连续点折叠成一个（含跨 rune 的连续，故按已写入的最后一个字符判断）。
			if r == '.' && strings.HasSuffix(sb.String(), ".") {
				continue
			}
			sb.WriteRune(r)
		}
	}
	out := strings.Trim(sb.String(), ".")
	if out == "" {
		return "default"
	}
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

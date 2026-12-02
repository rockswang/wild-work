// Package loginteleagent 实现 TeleAgent 的「网页版自动登录」。
//
// 流程（上游登录页为参考实现，浏览器交互本身未在本机实盘验证）：
//
//	① 拉起独立 profile 的 Edge/Chrome（带 CDP 调试端口），打开官方网页登录页
//	② 用户在真实浏览器里完成登录（扫码 / 手机号等均可）
//	③ 登录成功后上游把网页会话写进 Cookie operationToken（域 teleai.com.cn）
//	④ 本工具经 CDP 轮询 Cookie，捕获 operationToken
//	⑤ App 层统一做身份解析 + 一次只读 userCenter 校验，通过后落盘 auths/teleagent-<uid>.json
//
// 为什么不是「从桌面端导入」：官方桌面端的 token 用 Electron safeStorage
// （AES-CBC + Keychain 主密钥）加密，解密需要用户点系统钥匙串弹窗；网页登录
// 不碰钥匙串，且不要求本机安装桌面端。粘贴桌面端 X-Token 的入口保留为兜底。
//
// 与调用方（internal/app）的契约（与其余 login_* 包签名一致）：
//
//	Start(_ *http.Client, _ string) → 拉起浏览器并返回登录页地址，后台开始等待
//	Poll(_ *http.Client, _ string)  → 轮询结果：ErrPending / Result / 终态 error
//	Shutdown()                      → 取消并关闭浏览器（幂等）
//
// 两个用不上的参数（http client / state 文件路径）仍保留：本包走 CDP 捕获
// Cookie，不走 HTTP 轮询、也不落 state 文件，但签名必须与其它包同构，
// 否则 internal/app 的 loginFlows 表无法把本包当普通一员处理。
//
// 会话状态存于包级变量（App 已用 loginBusy 保证同一时刻只有一次登录）。
package loginteleagent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"wild-work/internal/cdp"
)

// ErrPending 表示登录尚未完成（用户在浏览器里还没走完）。
var ErrPending = errors.New("login pending")

const (
	// WebLoginURL 官方网页登录页。source=03 是官方前端约定的 WEB 渠道
	// （01=桌面端，02=云电脑，03=网页）；redirect_url 登录成功后回到网页版。
	WebLoginURL = "https://agent.teleai.com.cn/meter/teleagent-login/login" +
		"?source=03&redirect_url=https%3A%2F%2Fagent.teleai.com.cn%2Fteleagent"

	// CookieName 官方网页登录成功后写入的会话 Cookie。官方桌面 main 进程请求层
	// 注释写明「Manager 不认 Bearer，只认 X-Token 或会过期的 operationToken Cookie」；
	// 本工具把捕获到的值按 X-Token 使用（参考实现，未实测）。
	CookieName = "operationToken"
	// CookieDomain 只接受 teleai.com.cn 及其子域，避免抓到同名第三方 Cookie。
	CookieDomain = "teleai.com.cn"

	// LoginTimeout 用户在浏览器里完成登录的时间上限。
	LoginTimeout = 10 * time.Minute
	// pollEvery 轮询 Cookie 的间隔。
	pollEvery = 2 * time.Second
)

// Result 网页登录成功后捕获到的凭据。
type Result struct {
	// Token 官方网页会话的 operationToken（即业务接口的 X-Token）。
	Token string
}

// 包级当前会话（App 层 loginBusy 已保证串行）。
var (
	mu      sync.Mutex
	current *WebSession
)

// Start 发起网页版登录：拉起独立 profile 的浏览器并打开官方登录页。
// 返回值即登录页地址（面板可展示，无需再 window.open——浏览器已由本函数拉起）。
func Start(_ *http.Client, _ string) (string, error) {
	mu.Lock()
	if current != nil {
		if st, _ := current.Status(); st == "pending" {
			mu.Unlock()
			return "", errors.New("已有 TeleAgent 登录流程进行中，请先在浏览器完成登录或取消")
		}
	}
	current = nil
	mu.Unlock()

	sess, err := StartWebLogin()
	if err != nil {
		return "", err
	}
	mu.Lock()
	current = sess
	mu.Unlock()
	return WebLoginURL, nil
}

// Poll 单次检查登录结果：未完成返回 ErrPending；完成返回 Result；失败返回错误。
//
// 无会话（如已被 Shutdown 取消）时返回 ErrPending 而非硬错误——与其它渠道一致：
// 取消后由 pollLogin 的 ctx.Done() 分支给出「已取消」文案，而不是把取消报成登录失败。
func Poll(_ *http.Client, _ string) (Result, error) {
	mu.Lock()
	sess := current
	mu.Unlock()
	if sess == nil {
		return Result{}, ErrPending
	}
	status, serr := sess.Status()
	switch status {
	case "success":
		if r, ok := sess.Result(); ok {
			return r, nil
		}
		return Result{}, errors.New("登录状态异常：成功但无凭据")
	case "failed":
		if serr == nil {
			serr = errors.New("登录失败")
		}
		return Result{}, serr
	case "cancelled":
		return Result{}, errors.New("登录已取消")
	default:
		return Result{}, ErrPending
	}
}

// Shutdown 取消登录并关闭浏览器（幂等：无会话、已结束都不报错）。
func Shutdown() {
	mu.Lock()
	sess := current
	current = nil
	mu.Unlock()
	if sess == nil {
		return
	}
	if st, _ := sess.Status(); st == "pending" {
		sess.Cancel()
		log.Printf("teleagent 网页版登录：已取消并关闭浏览器")
	}
}

// PollTimeout 供 loginFlows 表的 pollTimeout 字段使用。必须长于通用
// loginTimeout（5m），否则 App 的轮询会先超时并关掉浏览器。
func PollTimeout() time.Duration { return LoginTimeout + 30*time.Second }

// WebSession 一次网页登录的会话状态。
type WebSession struct {
	cancel context.CancelFunc

	mu     sync.Mutex
	status string // pending / success / failed / cancelled
	err    error
	result Result
}

// StartWebLogin 拉起浏览器并后台等待 Cookie。
func StartWebLogin() (*WebSession, error) {
	ctx, cancel := context.WithCancel(context.Background())
	b, err := cdp.Launch(ctx, cdp.Options{StartURL: WebLoginURL})
	if err != nil {
		cancel()
		return nil, err
	}
	s := &WebSession{cancel: cancel, status: "pending"}
	go s.run(ctx, b)
	return s, nil
}

func (s *WebSession) run(ctx context.Context, b *cdp.Browser) {
	defer b.Close()
	defer s.cancel()

	deadline := time.Now().Add(LoginTimeout)
	var lastErr error

	for {
		if time.Now().After(deadline) {
			msg := fmt.Sprintf("等待登录超时（%s）", LoginTimeout)
			if lastErr != nil {
				msg += "；最后一次错误: " + lastErr.Error()
			}
			s.fail(errors.New(msg))
			return
		}
		select {
		case <-ctx.Done():
			s.canceled()
			return
		case <-time.After(pollEvery):
		}

		tok, terr := tokenFromBrowser(ctx, b)
		if terr != nil {
			lastErr = terr
			continue
		}
		if tok = strings.TrimSpace(tok); tok == "" {
			continue
		}
		// 只负责捕获；身份解析与 userCenter 校验统一在 App 层落盘路径做一次，
		// 避免登录过程重复请求用户中心（§0.1 最小请求数）。
		s.succeed(Result{Token: tok})
		return
	}
}

func (s *WebSession) Status() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status, s.err
}

func (s *WebSession) Result() (Result, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status != "success" {
		return Result{}, false
	}
	return s.result, true
}

// Cancel 取消登录。浏览器由 run 的 defer 关闭。
func (s *WebSession) Cancel() {
	if s == nil || s.cancel == nil {
		return
	}
	s.cancel()
}

func (s *WebSession) succeed(r Result) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status != "pending" {
		return
	}
	s.status = "success"
	s.result = r
}

func (s *WebSession) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status != "pending" {
		return
	}
	s.status = "failed"
	s.err = err
}

func (s *WebSession) canceled() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status != "pending" {
		return
	}
	s.status = "cancelled"
	s.err = errors.New("登录已取消")
}

func tokenFromBrowser(ctx context.Context, b *cdp.Browser) (string, error) {
	cookies, err := b.AllCookies(ctx, CookieDomain)
	if err != nil {
		return "", err
	}
	return tokenFromCookies(cookies), nil
}

// tokenFromCookies 从 Cookie 列表中挑出官方 operationToken。
// 域名按「等于或后缀匹配」判断，避免 evilteleai.com.cn 这类同名域。
func tokenFromCookies(cookies []cdp.Cookie) string {
	for _, c := range cookies {
		if c.Name != CookieName || !domainMatches(c.Domain, CookieDomain) {
			continue
		}
		if v := strings.TrimSpace(c.Value); v != "" {
			return v
		}
	}
	return ""
}

func domainMatches(domain, want string) bool {
	d := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(domain)), ".")
	w := strings.ToLower(strings.TrimSpace(want))
	if d == "" || w == "" {
		return false
	}
	return d == w || strings.HasSuffix(d, "."+w)
}

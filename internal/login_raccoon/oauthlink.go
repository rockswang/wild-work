// oauthlink.go 小浣熊「授权链接 + 粘贴回调」登录（A2A oauth.rs 同协议）。
//
// 流程（对齐 A2A `crates/providers/src/providers/raccoon/oauth.rs`，逐字同协议）：
//
//	① 本工具生成一次性 state（uuid v4 形态随机串），拼授权页 URL：
//	   {主站}/code/authorize?login_source=desktop&appname=办公小浣熊客户端&state=<state>
//	② 用户把 URL 复制到【任意浏览器实例】打开并登录（每个实例独立会话 →
//	   多账号添加互不挤登录态，这是本路径存在的理由）
//	③ 登录成功 → 官方页面跳转 office-raccoon://auth/callback?code=…&state=…
//	   （装了官方客户端的机器会被协议处理器拦走；没拦住就显示在地址栏）
//	④ 用户把整条回调 URL 复制回面板粘贴提交
//	⑤ 本工具逐字比对 state → POST {authApi}/login_with_authorization_code
//	   body {"authorization_code": code} 换 access+refresh_token
//
// ── 为什么 state 必须本地生成、回调时逐字比对（与 A2A 同一结论）─────
// state 回答「这次带 code 跳回来的页面，是不是本进程刚刚发起的那次登录」。
// 回调是一次性授权码，不校验 state 等于把「用别人的 code 换来的凭证写进账号库」
// 敞开。code 单次有效（上游 200035 = 已失效），重放无价值。
//
// 与旧桌面协议回调（protocol.go）的区别：那条路靠 HKCU 协议处理器**自动**接收
// 深链（仅 Windows + 装官方客户端）；本路径**人工**粘贴回调地址，全平台可用、
// 且登录发生在用户自己挑的浏览器实例里（多账号互不挤）。
package login_raccoon

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"wild-work/internal/raccoon"
)

// pasteSession 一次「授权链接登录」的进行中会话。
type pasteSession struct {
	state     string    // 本地生成的一次性 state（回调时逐字比对）
	createdAt time.Time // 超时判据
}

var (
	pasteMu       sync.Mutex
	pasteCurrent  *pasteSession // nil = 没有进行中的链接登录
	pasteTTL      = 15 * time.Minute
	pasteHTTPTime = 15 * time.Second
)

// NewAuthorizeLink 生成一条新的授权链接（旧会话作废，同一时刻只有一条）。
// 返回 (授权URL, state)。
func NewAuthorizeLink() (string, string) {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40 // uuid v4
	b[8] = (b[8] & 0x3f) | 0x80
	state := fmt.Sprintf("%s-%s-%s-%s-%s",
		hex.EncodeToString(b[0:4]), hex.EncodeToString(b[4:6]),
		hex.EncodeToString(b[6:8]), hex.EncodeToString(b[8:10]),
		hex.EncodeToString(b[10:16]))

	pasteMu.Lock()
	pasteCurrent = &pasteSession{state: state, createdAt: time.Now()}
	pasteMu.Unlock()

	// 授权页形态与 A2A build_authorize_url 逐字一致（login_source=desktop 走
	// 官方「桌面端登录」分支 → 成功后跳 office-raccoon:// 深链）。
	return raccoon.MainSite + "/code/authorize?login_source=desktop&appname=" +
		"办公小浣熊客户端&state=" + state, state
}

// HasPendingPasteLink 是否有等待回调的链接登录。
func HasPendingPasteLink() bool {
	pasteMu.Lock()
	defer pasteMu.Unlock()
	return pasteCurrent != nil && time.Since(pasteCurrent.createdAt) < pasteTTL
}

// exchangeCodeResp /login_with_authorization_code 的响应（A2A oauth.rs 同形）。
type exchangeCodeResp struct {
	Code    int64  `json:"code"`
	Message string `json:"message"`
	Data    struct {
		AccessToken    string `json:"access_token"`
		RefreshToken   string `json:"refresh_token"`
		ExpiresIn      int64  `json:"expires_in"`
		OfficeIdentity string `json:"office_identity"`
		OfficeOrgName  string `json:"office_org_name"`
		OfficeOrgRole  string `json:"office_org_role"`
	} `json:"data"`
}

// codeExpired 上游业务码：授权码已失效（单次有效，重放/超时）。
const codeExpired = 200035

// stripBearer 粘贴 token 可能自带 Bearer 前缀，剥掉再拼（与 A2A jwt::strip_bearer 同口径）。
func stripBearer(tok string) string {
	t := strings.TrimSpace(tok)
	if len(t) >= 7 && strings.EqualFold(t[:7], "Bearer ") {
		return strings.TrimSpace(t[7:])
	}
	return t
}

// ExchangeCallback 用粘贴回来的回调 URL 换取凭据（state 逐字比对 + code 兑换）。
// 成功返回 Result（与网页登录同一落盘通道），失败返回带原因的 error。
func ExchangeCallback(rawCallback string) (Result, error) {
	pasteMu.Lock()
	sess := pasteCurrent
	pasteMu.Unlock()
	if sess == nil || time.Since(sess.createdAt) >= pasteTTL {
		return Result{}, errors.New("没有进行中的授权链接登录（或已超时），请先点「生成登录链接」")
	}

	// 深链形态校验复用 raccoon.ParseCallbackURL（scheme/host/path 逐项比对，
	// 与官方客户端同口径；错误文案不含 code 可安全展示）。
	payload, err := raccoon.ParseCallbackURL(rawCallback)
	if err != nil {
		// 回落：装了官方客户端的机器会把 office-raccoon:// 深链拦走（地址栏里
		// 根本没有回调 URL 可复制），用户能拿到的是浏览器 Cookie 里的 xhx_token
		//（= refresh token，与 CDP 网页登录捕获的是同一个值）。允许直接粘贴它。
		if tok := extractXhxToken(rawCallback); tok != "" {
			return exchangeRefreshToken(tok)
		}
		return Result{}, fmt.Errorf("%v；或改贴浏览器 Cookie 里的 xhx_token 值（F12 → Application → Cookies → xiaohuanxiong.com）", err)
	}
	// state 逐字比对（深度防御：上游 code 兑换不校验 state，必须本地把关）。
	if payload.State != sess.state {
		return Result{}, errors.New("回调 state 与本次登录不匹配：请确认粘贴的是这次登录跳转回来的那条地址")
	}

	return exchangeAuthorizationCode(payload.Code)
}

// extractXhxToken 从粘贴内容里提取 xhx_token 的值（refresh token JWT）。
// 接受三种形态：裸 JWT / `xhx_token=<JWT>` / 整段 Cookie 串（含其它 cookie）。
// 判据 = eyJ 开头且三段式（JWT 形态），从原文里抓第一个匹配。
func extractXhxToken(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	// 先试显式键名（大小写不敏感，URL/cookie 串都认）
	lower := strings.ToLower(raw)
	for _, key := range []string{"xhx_token=", "xhx_token:"} {
		if i := strings.Index(lower, key); i >= 0 {
			rest := raw[i+len(key):]
			rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
			end := strings.IndexAny(rest, ";'\" &")
			if end < 0 {
				end = len(rest)
			}
			if tok := strings.TrimSpace(rest[:end]); looksLikeJWT(tok) {
				return tok
			}
		}
	}
	// 再试整段就是裸 JWT
	if looksLikeJWT(raw) {
		return raw
	}
	return ""
}

// looksLikeJWT 三段式 base64url JWT 的粗判据。
func looksLikeJWT(s string) bool {
	if !strings.HasPrefix(s, "eyJ") {
		return false
	}
	return strings.Count(strings.TrimSpace(s), ".") == 2
}

// exchangeRefreshToken 用 xhx_token（refresh token）换完整凭据 —— 与 CDP 网页登录
// （web.go 的 waitForRaccoonLogin）同一条验证链：RefreshWithToken 换出新 access+refresh
// 即证明该 token 有效；失败则如实报错（token 过期/被上游作废）。
func exchangeRefreshToken(tok string) (Result, error) {
	access, refresh, err := raccoon.New().RefreshWithToken(tok)
	if err != nil {
		return Result{}, fmt.Errorf("换取凭据失败（token 可能已过期或已被其它会话顶掉）：%v", err)
	}
	return Result{
		AccessToken:  access,
		RefreshToken: refresh,
		ExpiresAt:    jwtExp(access),
	}, nil
}

// exchangeAuthorizationCode 用一次性授权码换凭据（A2A oauth.rs exchange_code 同协议）。
func exchangeAuthorizationCode(code string) (Result, error) {
	if strings.TrimSpace(code) == "" {
		return Result{}, errors.New("缺少授权码")
	}
	body := `{"authorization_code":` + jsonQuote(code) + `}`
	req, err := http.NewRequest(http.MethodPost,
		raccoon.MainSite+raccoon.EpAuthCodeWeb,
		strings.NewReader(body))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	client := &http.Client{Timeout: pasteHTTPTime}
	resp, err := client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("网页登录换取凭证失败: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var out exchangeCodeResp
	if jerr := json.Unmarshal(raw, &out); jerr != nil {
		return Result{}, fmt.Errorf("换取凭证响应解析失败（HTTP %d）: %s", resp.StatusCode, truncateStr(string(raw), 200))
	}
	access := stripBearer(out.Data.AccessToken)
	refresh := stripBearer(out.Data.RefreshToken)
	if out.Code == codeExpired {
		return Result{}, errors.New("授权码已失效，请重新生成登录链接再登录一次")
	}
	if out.Code != 0 || access == "" {
		msg := out.Message
		if msg == "" || msg == "internal_server_error" {
			msg = fmt.Sprintf("网页登录换取凭证失败（HTTP %d）", resp.StatusCode)
		}
		return Result{}, errors.New(msg)
	}
	// IAM token（新版 OIDC）无 refresh 段是正常形态；非 IAM 必须有 refresh。
	if refresh == "" && !isIAMToken(access) {
		return Result{}, errors.New("换取的凭据缺 refresh_token，请重新生成登录链接")
	}
	return Result{
		AccessToken:    access,
		RefreshToken:   refresh,
		OfficeIdentity: strings.TrimSpace(out.Data.OfficeIdentity),
		OfficeOrgName:  strings.TrimSpace(out.Data.OfficeOrgName),
		ExpiresAt:      jwtExp(access),
	}, nil
}

// isIAMToken 新版标准 OIDC JWT（与 raccoon.JWTUID 同判据：三段且 payload 可解出 sub）。
// 有 sub 即视为合法形态 —— 这种 token 无 refresh 段是正常形态。
func isIAMToken(tok string) bool {
	parts := strings.Split(strings.TrimSpace(tok), ".")
	if len(parts) != 3 {
		return false
	}
	claims := jwtClaims(tok)
	sub, _ := claims["sub"].(string)
	return strings.TrimSpace(sub) != ""
}

// jsonQuote 极简 JSON 字符串编码（code 是 URL 参数值，只会是 ASCII 安全字符，
// 但仍走 encoding/json 保证转义正确）。
func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// truncateStr 日志/错误信息用截断（与 raccoon.truncate 语义一致，独立小函数避免导出）。
func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

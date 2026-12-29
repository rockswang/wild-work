// Package upstream 封装对 CodeBuddy 上游（chat / billing / auth）的全部 HTTP 调用，
// 以及错误分类（驱动 pool 冷却状态机）。
package upstream

import (
	"bytes"
	"compress/gzip"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"wild-work/internal/auth"
	"wild-work/internal/idle"
	"wild-work/internal/provider"
	"wild-work/internal/sanitize"
)

// ErrKind 错误分类，pool 据此决定冷却时长。
type ErrKind = provider.ErrKind

const (
	ErrNone           = provider.ErrNone           // 成功
	ErrHardCredit     = provider.ErrHardCredit     // 余额/权益不足 → 长冷却
	ErrSoftRate       = provider.ErrSoftRate       // 429 软限流 → 短冷却
	ErrSessionDead    = provider.ErrSessionDead    // 登录态失效 → 禁用
	ErrNotFound       = provider.ErrNotFound       // 404 上游偶发 → 短冷却不累计 errCount
	ErrServer         = provider.ErrServer         // 5xx 上游故障
	ErrClient         = provider.ErrClient         // 其他 4xx / 业务错误
	ErrContentBlocked = provider.ErrContentBlocked // 内容拦截
	ErrPromptTooLong  = provider.ErrPromptTooLong  // 上下文超限
	ErrWafBlock       = provider.ErrWafBlock       // WAF 拦截
	ErrAccountFault   = provider.ErrAccountFault   // 账号级故障
	ErrModelBlocked   = provider.ErrModelBlocked   // 模型不存在
)

// Error 带分类的上游错误。
type Error = provider.Error

// hardMarkers 余额不足关键词（小写比较 + 中文原文比较双通道）。
var hardMarkers = []string{
	"insufficient credit", "no credit", "credit exhausted", "out of credit",
	"quota exceeded", "quota exhaust", "payment required", "credit not enough",
	"not enough credit",
	"积分不足", "额度不足", "余额不足", "积分用完", "额度用尽", "没有积分",
}

// sessionDeadMarkers 是 WorkBuddy 明确说「sign-in 回不来了」的原文。
//
// 12153 单独出现不算：它是「本次刷新失败」的通用码，正文可能是任何后端
// 服务的答复（magpie 0.2.92 实测）。只有 invalid_grant / revoked /
// Offline user session not found 这类措辞才是终态。
var sessionDeadMarkers = []string{
	"Offline user session not found",
	"invalid_grant",
	"invalid_token",
}

// Classify 按 HTTP 状态码 + body 判定错误类别。
// 内容拦截 marker（小写子串匹配）。
var contentBlockedMarkers = []string{
	"blocked by security policy",
	"unapproved channel",
	"illegal api invocation",
}

// Classify 按 HTTP 状态码 + body 判定错误类别。
// 429 必须在 hardMarkers 之前——限流 body 高频带 "quota exceeded"，先判 hardRule 会误归 12h 硬冷却。
func Classify(status int, body string) ErrKind {
	if status == http.StatusPaymentRequired {
		return ErrHardCredit
	}
	// 401 不是「一律登录失效」：APISIX 对健康 sign-in 的某些路径也回裸 401
	// （HTML Authorization Required，没有 WWW-Authenticate: invalid_token），
	// 那是前台/WAF/限流的拒绝，账号仍可续期（magpie 0.2.92 实测）。只有续期
	// 端点明确说 invalid_grant / revoked / Offline user session not found，
	// 或正文声明 invalid_token 时，才判 ErrSessionDead。
	if status == http.StatusUnauthorized {
		if refreshFailureKind(status, body) == ErrSessionDead ||
			strings.Contains(strings.ToLower(body), "invalid_token") {
			return ErrSessionDead
		}
		return ErrClient
	}
	lower := strings.ToLower(body)
	for _, m := range sessionDeadMarkers {
		if strings.Contains(body, m) {
			return ErrSessionDead
		}
	}
	if status == http.StatusTooManyRequests {
		// 例外：积分耗尽（14018 "Credits exhausted"，复数 s 漏配 hardMarkers）是账号级
		// 余额问题而非限流——误判软限流只冷 60s 且降级链永不触发，客户端死循环吃 429。
		// 与 workbuddyai/models.go Classify 同构特判（预防性：国内 workbuddy 渠道暂无
		// 14018 实录，但两份 Classify 语义须同步演进）。归 hard_credit：账号级 12h
		// 硬冷却（充值后 ReenableIfCredits 自动解冻），下一请求入口降级链正常顶替。
		// 匹配防前缀误伤："code":140180 含子串 "code":14018——命中后下一字符须非
		// 数字，防未来 14xxxx 新码误归 12h 账号硬冷却。
		if idx := strings.Index(body, `"code":14018`); idx >= 0 {
			if end := idx + len(`"code":14018`); end >= len(body) || body[end] < '0' || body[end] > '9' {
				return ErrHardCredit
			}
		}
		if strings.Contains(lower, "credits exhausted") {
			return ErrHardCredit
		}
		return ErrSoftRate
	}
	for _, m := range hardMarkers {
		if strings.Contains(lower, strings.ToLower(m)) || strings.Contains(body, m) {
			return ErrHardCredit
		}
	}
	// 非 429 但 body 含限流文案（200+11140/400）→ 软限流
	if strings.Contains(lower, "rate limit") || strings.Contains(lower, "rate-limiting") ||
		strings.Contains(lower, "too many requests") || strings.Contains(lower, "usage limit") ||
		strings.Contains(lower, "请求过于频繁") || strings.Contains(lower, "限流") {
		return ErrSoftRate
	}
	if status == http.StatusNotFound {
		return ErrNotFound
	}
	if status >= 500 {
		return ErrServer
	}
	if status >= 400 {
		// 专项分类在通用 4xx 之前：区分「请求问题」与「账号问题」。
		if status == http.StatusBadRequest || status == http.StatusNotFound {
			if strings.Contains(lower, "prompt is too long") || strings.Contains(lower, `"code":11115`) {
				return ErrPromptTooLong
			}
			if strings.Contains(body, `"code":11101`) || strings.Contains(body, "Unmarshal chat params failed") {
				return ErrClient // BadParams：不罚号但仍轮转
			}
		}
		// 会话头族缺失（11128 "conversation id missing"）是上游**按账号灰度**的渠道校验，
		// 属账号级问题（补头后仍撞 ⇒ 该号被灰度到别的口径）：软冷却 + 换号。必须排在
		// contentBlocked 之前——同一个 11128 的另一形态 "Illegal API invocation from an
		// unapproved channel" 才是请求级指纹问题（改提示词就能过）。R116。
		if strings.Contains(lower, "conversation id missing") {
			return ErrAccountFault
		}
		for _, m := range contentBlockedMarkers {
			if strings.Contains(lower, m) {
				return ErrContentBlocked
			}
		}
		// WAF 403：无业务信封的拦截形态
		if status == http.StatusForbidden && !strings.Contains(body, `"code":`) && strings.TrimSpace(body) != "" {
			return ErrWafBlock
		}
		// 账号级故障（11140/14017）
		if strings.Contains(lower, "request illegal") || strings.Contains(lower, "trial not activated") {
			return ErrAccountFault
		}
		return ErrClient
	}
	// HTTP 200 但业务 code 非 0 且含余额关键词的情况已被上面 hardMarkers 捕获。
	return ErrNone
}

// apiEnvelope 上游统一信封。
type apiEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

// Client 上游 HTTP 客户端。Base 字段可覆盖便于测试。
type Client struct {
	HTTP *http.Client
	// BillingHTTP 供账单/签到接口使用（短超时，慢网络下避免面板操作长时间假死）。
	// 为 nil 时回退到 HTTP。
	BillingHTTP *http.Client
	// StreamHTTP 用于对话流（SSE）：不设整体 Timeout，避免长回答在超时点被掐断
	// 且无终止帧（R35 / issue #42）。
	StreamHTTP *http.Client
	// IdleTimeout 聊天 SSE 流中空闲超时（StreamHTTP 无总时长上限，靠本字段兜底
	// 「上游中途卡死」）。<=0 表示禁用（测试用）。
	IdleTimeout time.Duration

	ChatBaseCN      string
	BillingBaseCN   string
	ChatBaseGlobal  string
	BillingBaseGlob string

	refreshMu sync.Mutex
	renewed   map[string]renewedToken
	refused   map[string]refusedToken
}

// renewedToken 是最近一次成功续期的结果。Key 同时记录旧、新 refresh token，
// 使并发 401 自愈在 60 秒内不会把刚换发的 token 再花一次。
type renewedToken struct {
	access    string
	refresh   string
	domain    string
	expiresAt int64
	at        time.Time
}

type refusedToken struct {
	status int
	body   string
	at     time.Time
}

const renewedKeep = 60 * time.Second

// New 生产默认值。Transport 加固：禁 h2 + Dial 超时/keepalive + TLS 握手超时 + ResponseHeaderTimeout。
func New() *Client {
	tr := newTransport()
	return &Client{
		HTTP:            &http.Client{Timeout: 120 * time.Second, Transport: tr},
		BillingHTTP:     &http.Client{Timeout: 30 * time.Second, Transport: tr},
		StreamHTTP:      &http.Client{Transport: tr}, // 共用 Transport，不设 Timeout
		IdleTimeout:     idle.DefaultTimeout,         // 流中空闲监控兜底（见 internal/idle）
		ChatBaseCN:      "https://copilot.tencent.com",
		BillingBaseCN:   "https://www.codebuddy.cn",
		ChatBaseGlobal:  "https://www.workbuddy.ai",
		BillingBaseGlob: "https://www.workbuddy.ai",
	}
}

func newTransport() *http.Transport {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second}
	return &http.Transport{
		DialContext:           dialer.DialContext,
		TLSNextProto:          make(map[string]func(string, *tls.Conn) http.RoundTripper),
		TLSHandshakeTimeout:   10 * time.Second,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   20,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
	}
}

// billingClient 返回账单接口用的 HTTP 客户端。
func (c *Client) billingClient() *http.Client {
	if c.BillingHTTP != nil {
		return c.BillingHTTP
	}
	return c.HTTP
}

func (c *Client) chatBase(a *auth.Auth) string {
	if a != nil && a.Region() == "global" {
		return c.ChatBaseGlobal
	}
	return c.ChatBaseCN
}

func (c *Client) billingBase(a *auth.Auth) string {
	if a != nil && a.Region() == "global" {
		return c.BillingBaseGlob
	}
	return c.BillingBaseCN
}

// modelsPath 返回模型/定价接口路径：国际版走 /v2/enterprises/personal/models
// （CN 的 /console/enterprises/personal/models 路径在国际版网关返回 500）。
func (c *Client) modelsPath(a *auth.Auth) string {
	if a != nil && a.Region() == "global" {
		return "/v2/enterprises/personal/models"
	}
	return "/console/enterprises/personal/models"
}

// doJSON 发请求并解信封；HTTP 非 2xx 或业务 code != 0 时返回带 body 片段的 *Error。
func (c *Client) doJSON(req *http.Request) (json.RawMessage, error) {
	return c.doJSONWith(c.HTTP, req)
}

// doJSONBilling 用短超时账单客户端发请求。
func (c *Client) doJSONBilling(req *http.Request) (json.RawMessage, error) {
	return c.doJSONWith(c.billingClient(), req)
}

func (c *Client) doJSONWith(client *http.Client, req *http.Request) (json.RawMessage, error) {
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		kind := Classify(resp.StatusCode, string(raw))
		return nil, &Error{Kind: kind, Status: resp.StatusCode, Msg: truncate(string(raw), 200)}
	}
	var env apiEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("parse failed: %w (body: %s)", err, truncate(string(raw), 120))
	}
	if env.Code != 0 {
		kind := Classify(resp.StatusCode, env.Msg)
		if kind == ErrNone {
			kind = ErrClient
		}
		return nil, &Error{Kind: kind, Status: resp.StatusCode, Msg: fmt.Sprintf("code=%d msg=%s", env.Code, truncate(env.Msg, 160))}
	}
	return env.Data, nil
}

// RefreshToken 刷新 access token；成功时更新 a 的字段（缺省值保留旧值），
// 调用方负责 SaveAtomic。全程持 a 锁，防止并发 SaveAtomic 读半更新 token。
//
// 与 magpie 0.2.92 对齐的两条保护：
//   - 最近 60 秒内同一 refresh token 的续期结果直接复用，避免多个 401 自愈
//     在锁外排队后把刚换发的新 token 再花一次；
//   - 已被上游明确判定 session_dead 的 refresh token 不再重复消费。日志里
//     00:38:40 同一秒两次 refresh 都拿 revoked，就是缺少这层抑制。
func (c *Client) RefreshToken(a *auth.Auth) error {
	a.Lock()
	defer a.Unlock()
	oldRefresh := a.RefreshToken
	log.Printf("workbuddy refresh start uid=%s", a.UID)
	if strings.TrimSpace(oldRefresh) == "" {
		err := fmt.Errorf("no refreshToken")
		log.Printf("workbuddy refresh failed uid=%s err=%v", a.UID, err)
		return err
	}
	if hit, ok := c.renewedToken(oldRefresh); ok {
		c.applyRenewed(a, hit)
		log.Printf("workbuddy refresh reused uid=%s age=%s expires_at=%d", a.UID, time.Since(hit.at).Round(time.Second), a.ExpiresAt)
		return nil
	}
	if r, ok := c.refusedToken(oldRefresh); ok {
		err := &Error{Kind: ErrSessionDead, Status: r.status, Msg: "refresh token already refused: " + r.body}
		log.Printf("workbuddy refresh skipped uid=%s kind=session_dead reason=already_refused", a.UID)
		return err
	}
	url := c.chatBase(a) + "/v2/plugin/auth/token/refresh"
	// 官方插件发的是空 JSON 对象，不是无 body；两者在网关侧的请求形态不同。
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader("{}"))
	if err != nil {
		return err
	}
	RefreshHeaders(req, a)
	data, err := c.doJSON(req)
	if err != nil {
		// 续期端点专用判据：只有 invalid_grant / revoked 才是登录失效（见 renewal.go）。
		err = reclassifyRefreshError(err)
		if errKindOf(err) == ErrSessionDead {
			c.rememberRefused(oldRefresh, err)
		}
		log.Printf("workbuddy refresh failed uid=%s kind=%v err=%v", a.UID, errKindOf(err), err)
		return err
	}
	var tok struct {
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken"`
		ExpiresIn    int64  `json:"expiresIn"`
		Domain       string `json:"domain"`
	}
	if err := json.Unmarshal(data, &tok); err != nil || tok.AccessToken == "" {
		err := fmt.Errorf("refresh_failed: no accessToken in response — re-login required")
		log.Printf("workbuddy refresh failed uid=%s err=%v", a.UID, err)
		return err
	}
	a.AccessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		a.RefreshToken = tok.RefreshToken
	}
	if tok.Domain != "" {
		a.Domain = tok.Domain
	}
	// preserveExpiry：响应缺 expiresIn 时保留旧过期时间，避免刷新风暴。
	if tok.ExpiresIn > 0 {
		a.ExpiresAt = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second).Unix()
	}
	c.rememberRenewed(oldRefresh, a)
	log.Printf("workbuddy refresh success uid=%s refresh_rotated=%t expires_at=%d", a.UID, a.RefreshToken != oldRefresh, a.ExpiresAt)
	return nil
}

func (c *Client) applyRenewed(a *auth.Auth, t renewedToken) {
	a.AccessToken = t.access
	if t.refresh != "" {
		a.RefreshToken = t.refresh
	}
	if t.domain != "" {
		a.Domain = t.domain
	}
	if t.expiresAt > 0 {
		a.ExpiresAt = t.expiresAt
	}
}

func (c *Client) renewedToken(key string) (renewedToken, bool) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	t, ok := c.renewed[key]
	if !ok || time.Since(t.at) >= renewedKeep {
		if ok {
			delete(c.renewed, key)
		}
		return renewedToken{}, false
	}
	return t, true
}

func (c *Client) rememberRenewed(old string, a *auth.Auth) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if c.renewed == nil {
		c.renewed = map[string]renewedToken{}
	}
	t := renewedToken{access: a.AccessToken, refresh: a.RefreshToken, domain: a.Domain, expiresAt: a.ExpiresAt, at: time.Now()}
	c.renewed[old] = t
	if a.RefreshToken != "" {
		c.renewed[a.RefreshToken] = t
	}
	for len(c.renewed) > 64 {
		for k := range c.renewed {
			delete(c.renewed, k)
			break
		}
	}
}

func (c *Client) refusedToken(key string) (refusedToken, bool) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	r, ok := c.refused[key]
	return r, ok
}

func (c *Client) rememberRefused(key string, err error) {
	body := "session dead"
	var ue *Error
	if errors.As(err, &ue) {
		body = truncate(ue.Msg, 160)
	}
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if c.refused == nil {
		c.refused = map[string]refusedToken{}
	}
	c.refused[key] = refusedToken{status: http.StatusUnauthorized, body: body, at: time.Now()}
	for len(c.refused) > 64 {
		for k := range c.refused {
			delete(c.refused, k)
			break
		}
	}
}

// ChatStream 发 chat 请求并返回原始 SSE body 流（调用方负责 Close）。
// 非 2xx 时 rc 为 nil、body 为上游响应体（供调用方 Classify(status, string(body))）、err 为 nil；
// 只有传输层失败才返回 err。
func (c *Client) ChatStream(a *auth.Auth, body []byte) (rc io.ReadCloser, status int, respBody []byte, err error) {
	rc, status, respBody, _, err = c.ChatStreamAuth(a, body)
	return rc, status, respBody, err
}

// ChatStreamAuth 与 ChatStream 相同，额外返回上游响应头。
// 聊天路径据此看 401 的 WWW-Authenticate: invalid_token —— 裸 401 是前台
// 拒绝，不是登录态失效（magpie 0.2.92 实测）。其他渠道不实现这个可选接口。
func (c *Client) ChatStreamAuth(a *auth.Auth, body []byte) (io.ReadCloser, int, []byte, http.Header, error) {
	url := c.chatBase(a) + "/v2/chat/completions"
	// prepared：脱敏后的最终请求体（ChatStream 级保留一份，ErrContentBlocked 时
	// 供 diag 落盘——落的是发往上游的真实字节，不是调用方原始 body）。
	prepared := PrepareBody(body)
	// 官方桌面 CLI 的 chat body 走 gzip（magpie gzipped() 同口径）；不带这个
	// 头是与真实客户端最明显的形态差之一。
	wire, gz := gzipBody(prepared)
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(wire))
	if err != nil {
		return nil, 0, nil, nil, err
	}
	if gz {
		req.Header.Set("Content-Encoding", "gzip")
	}
	conv, turn := conversationAnchors(body)
	ChatHeaders(req, a, conv, turn)
	req, cancel := idle.WithCancel(req)
	hc := c.HTTP
	if c.StreamHTTP != nil {
		hc = c.StreamHTTP
	}
	resp, err := hc.Do(req)
	if err != nil {
		cancel()
		log.Printf("chat_stream uid=%s: transport error: %v", a.UID, err)
		return nil, 0, nil, nil, err
	}
	if resp.StatusCode >= 400 {
		cancel()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		kind := Classify(resp.StatusCode, string(raw))
		log.Printf("chat_stream uid=%s: upstream %d %s challenge=%q body=%s",
			a.UID, resp.StatusCode, kind, truncate(resp.Header.Get("Www-Authenticate"), 120), truncate(string(raw), 200))
		// diag：渠道指纹拦截时落盘 prepared body（零 token 口径：body 不含凭据头），
		// 供 scripts/bisect-blocked.py 分层重放定位。仅 ErrContentBlocked，正常请求零 IO。
		if kind == ErrContentBlocked {
			log.Printf("[diag] content_blocked system_head=%q", sanitize.SystemHead(prepared, 120))
			DumpBlocked(prepared)
		}
		return nil, resp.StatusCode, raw, resp.Header, nil
	}
	// 成功分支：cancel 所有权交给 idle.Monitor（其 Close 会 cancel；静默超时也会 cancel）。
	return idle.Monitor(resp.Body, c.IdleTimeout, cancel), resp.StatusCode, nil, resp.Header, nil
}

// gzipBody 压缩 chat 请求体；空体或压缩失败时保持原样。
func gzipBody(src []byte) ([]byte, bool) {
	if len(src) == 0 {
		return src, false
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(src); err != nil {
		return src, false
	}
	if err := zw.Close(); err != nil {
		return src, false
	}
	return buf.Bytes(), true
}

// ModelInfo 动态模型信息（含 maxInputTokens/maxOutputTokens）。
type ModelInfo = provider.ModelInfo

// catalogModel 目录接口的原始模型条目（含能力字段）。
type catalogModel struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	MaxInputTokens  int64  `json:"maxInputTokens"`
	MaxOutputTokens int64  `json:"maxOutputTokens"`
	Disabled        bool   `json:"disabled"`
	// 能力字段（上游目录返回）
	SupportsImages     bool `json:"supportsImages"`
	SupportsReasoning  bool `json:"supportsReasoning"`
	SupportsToolCall   bool `json:"supportsToolCall"`
	DisabledMultimodal bool `json:"disabledMultimodal"`
	// reasoning 档位声明（issue #96；形状对齐 Buddy2api/dsh-connect 实测）。
	// 上游仅对可调档模型给 supportedEfforts；deepseek 系只有单独 effort
	//（默认档）没有列表 —— 两者都透传，缺失不编造。
	Reasoning *catalogReasoning `json:"reasoning"`
}

// catalogReasoning 目录 reasoning 对象（仅取可透传的权威字段）。
type catalogReasoning struct {
	SupportedEfforts []string `json:"supportedEfforts"`
	DefaultEffort    string   `json:"defaultEffort"`
	// Effort 老式默认档字段（上游 deepseek 系实测：reasoning:{effort:"high"}）；
	// DefaultEffort 为空时回退取它。
	Effort             string `json:"effort"`
	CanDisableThinking bool   `json:"canDisableThinking"`
}

// FetchModels 调上游动态模型接口。
// 字段名与上游实际返回对齐：maxInputTokens（非 contextWindow）、maxOutputTokens（非 maxTokens）。
func (c *Client) FetchModels(a *auth.Auth) ([]ModelInfo, error) {
	url := c.chatBase(a) + c.modelsPath(a)
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	ModelHeaders(req, a)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		// 必须返回**类型化**错误（而非裸 fmt.Errorf）：上层靠 errors.As 取分类
		// 才能走「refresh + 重试」自愈（不变量 19）。裸错误会让模型列表的
		// 401 自愈永远不生效——本地 expiresAt 仍在未来而上游已拒绝时，
		// 费率/模型面板只能一直陈旧（见 R79）。
		return nil, &Error{Kind: Classify(resp.StatusCode, string(raw)), Status: resp.StatusCode,
			Msg: fmt.Sprintf("models api: %s", truncate(string(raw), 200))}
	}
	var env struct {
		Code int `json:"code"`
		Data struct {
			Models []struct {
				ID              string `json:"id"`
				Name            string `json:"name"`
				MaxInputTokens  int64  `json:"maxInputTokens"`
				MaxOutputTokens int64  `json:"maxOutputTokens"`
				Disabled        bool   `json:"disabled"`
				// 能力字段（国内版目录同样返回，实测可用）
				SupportsImages     bool              `json:"supportsImages"`
				SupportsReasoning  bool              `json:"supportsReasoning"`
				SupportsToolCall   bool              `json:"supportsToolCall"`
				DisabledMultimodal bool              `json:"disabledMultimodal"`
				Reasoning          *catalogReasoning `json:"reasoning"`
			} `json:"models"`
			Agents []struct {
				Name   string   `json:"name"`
				Models []string `json:"models"`
			} `json:"agents"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("models parse: %w", err)
	}
	if env.Code != 0 {
		return nil, fmt.Errorf("models api code=%d", env.Code)
	}
	var cliIDs []string
	for _, ag := range env.Data.Agents {
		if ag.Name == "cli" {
			cliIDs = ag.Models
			break
		}
	}
	if len(cliIDs) == 0 {
		return nil, fmt.Errorf("no cli agent models found")
	}
	dynMap := make(map[string]catalogModel, len(env.Data.Models))
	for _, m := range env.Data.Models {
		dynMap[m.ID] = m
	}
	out := make([]ModelInfo, 0, len(cliIDs))
	for _, id := range cliIDs {
		m, ok := dynMap[id]
		if !ok || m.Disabled {
			continue
		}
		mi := ModelInfo{
			ID:             m.ID,
			Name:           m.Name,
			ContextWindow:  m.MaxInputTokens,
			ContextFromAPI: true, // 目录接口真实返回
			MaxTokens:      m.MaxOutputTokens,
			// 上游显式声明 supportsImages 且未被 disabledMultimodal 关闭
			SupportsImages:    m.SupportsImages && !m.DisabledMultimodal,
			SupportsReasoning: m.SupportsReasoning,
			SupportsTools:     m.SupportsToolCall,
		}
		// 思考档位（issue #96）：目录 reasoning 对象原样透传，缺失不编造
		mi.ReasoningEfforts, mi.DefaultReasoningEffort, mi.CanDisableThinking = applyCatalogReasoning(&m)
		out = append(out, mi)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("models api returned empty list")
	}
	return out, nil
}

// applyCatalogReasoning 把目录 reasoning 对象投影进 ModelInfo（供任一渠道复用，
// 字段形状对齐 Buddy2api model_reasoning.py / dsh-connect upstream.ts 实测）。
// 全部字段缺失时不留任何痕迹（nil/空串），消费方不得把「未声明」当「不支持」。
func applyCatalogReasoning(m *catalogModel) (efforts []string, def string, canDisable *bool) {
	if m == nil || m.Reasoning == nil {
		return nil, "", nil
	}
	r := m.Reasoning
	efforts = provider.CleanEfforts(r.SupportedEfforts)
	def = strings.TrimSpace(r.DefaultEffort)
	if def == "" {
		def = strings.TrimSpace(r.Effort) // 老式默认档字段回退
	}
	if efforts == nil && def == "" {
		return nil, "", nil // reasoning 对象存在但无任何档位信息：整体视为未声明
	}
	cd := r.CanDisableThinking
	return efforts, def, &cd
}

// UserResource 查询账号当前可花费积分余额（所有套餐 CycleCapacity 聚合，负值钳 0）。
func (c *Client) UserResource(a *auth.Auth) (remain int64, err error) {
	resp, err := c.getUserResource(a)
	if err != nil {
		return 0, err
	}
	for _, acct := range resp.Response.Data.Accounts {
		remain += acct.remain()
	}
	return remain, nil
}

// UserResourceDetail 查询账号积分明细（所有套餐条目）。
func (c *Client) UserResourceDetail(a *auth.Auth) (int64, []provider.ResourceItem, error) {
	resp, err := c.getUserResource(a)
	if err != nil {
		return 0, nil, err
	}
	var total int64
	items := make([]provider.ResourceItem, 0, len(resp.Response.Data.Accounts))
	for _, acct := range resp.Response.Data.Accounts {
		tot, used, remain := acct.bill()
		total += remain
		items = append(items, provider.ResourceItem{
			Name:     acct.PackageName,
			Total:    tot,
			Used:     used,
			Remain:   remain,
			ExpireAt: acct.expireAt(),
			// 套餐名+到期日组合伪键：上游无显式 ID，同名录包靠周期结束时间区分
			Key:    fmt.Sprintf("%s|%s", acct.PackageName, acct.expireDay()),
			Usable: true, // 国内版无端点分区，所有套餐均可被本工具消耗
		})
	}
	return total, items, nil
}

// softRateResetLoc 上游墙钟时间口径：固定按 UTC+8 解释。
// 上游下发的 CycleEndTime 等时间串均为国内时区墙钟；用 time.Local 解析会在
// 非 UTC+8 机器上把到期日算错一天。
var softRateResetLoc = time.FixedZone("UTC+8", 8*60*60)

// resourceAccount get-user-resource 单套餐条目（UserResource 与 UserResourceDetail 共用）。
type resourceAccount struct {
	PackageName         string `json:"PackageName"`
	CapacitySize        int64  `json:"CapacitySize"`
	CapacityRemain      int64  `json:"CapacityRemain"`
	CapacityUsed        int64  `json:"CapacityUsed"`
	CycleCapacitySize   int64  `json:"CycleCapacitySize"`
	CycleCapacityRemain int64  `json:"CycleCapacityRemain"`
	CycleCapacityUsed   int64  `json:"CycleCapacityUsed"`
	// CycleEndTime 周期结束时间（"2006-01-02 15:04:05"，UTC+8 墙钟）。
	// 上游不提供 PackageEndTime（R-A/R-B 实测两域 42 字段均无），到期判据即此字段。
	CycleEndTime string `json:"CycleEndTime"`
}

// bill 按周期口径优先返回 (总额, 已用, 剩余)；剩余负值钳 0。
func (r resourceAccount) bill() (tot, used, remain int64) {
	switch {
	case r.CycleCapacitySize > 0:
		tot, used, remain = r.CycleCapacitySize, r.CycleCapacityUsed, r.CycleCapacityRemain
	case r.CycleCapacityRemain > 0 || r.CycleCapacityUsed > 0:
		tot, used, remain = r.CycleCapacityRemain+r.CycleCapacityUsed, r.CycleCapacityUsed, r.CycleCapacityRemain
	default:
		tot, used, remain = r.CapacitySize, r.CapacityUsed, r.CapacityRemain
	}
	if remain < 0 {
		remain = 0
	}
	return tot, used, remain
}

// remain 单套餐剩余额度（bill 的 remain 分量）。
func (r resourceAccount) remain() int64 {
	_, _, remain := r.bill()
	return remain
}

// expireAt 把 CycleEndTime 墙钟串转为 **RFC3339 精确时刻**（UTC+8）；缺失/不可解析时返回空串。
//
// 历史：旧实现返回 "YYYY-MM-DD"，丢了时分秒（上游格式本身是 "2006-01-02 15:04:05"，
// 时分秒是有的）。面板要按「N 小时内到期」分桶，必须拿精确时刻
// （2026-10-19 实测：按日期桶会把今晚失效的包报成「明日到期」）。
//
// ⚠ 伪键不要用本函数（会带时刻）：Key 必须用 expireDay() 取日期前缀，否则升级瞬间
// 每个包一对 expire+earn 假流水（单账号 28 个包 ⇒ 56 条）。
func (r resourceAccount) expireAt() string {
	ts := strings.TrimSpace(r.CycleEndTime)
	if ts == "" {
		return ""
	}
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", ts, softRateResetLoc); err == nil {
		return t.Format(time.RFC3339)
	}
	return ""
}

// expireDay 取到期日的**日期前缀**（"YYYY-MM-DD"），专供 ledger 伪键使用。
// 与 expireAt() 分开的原因见其注释：键要稳定（不含时刻），值要精确（含时刻）。
func (r resourceAccount) expireDay() string {
	return provider.ExpireDate(r.expireAt())
}

// userResourceResp get-user-resource 响应信封。
type userResourceResp struct {
	Response struct {
		Data struct {
			Accounts []resourceAccount `json:"Accounts"`
		} `json:"Data"`
	} `json:"Response"`
}

// getUserResource 发 get-user-resource 请求并解析响应（两个消费方共享请求体与解析）。
func (c *Client) getUserResource(a *auth.Auth) (*userResourceResp, error) {
	url := c.billingBase(a) + "/v2/billing/meter/get-user-resource"
	now := time.Now()
	body := map[string]any{
		"PageNumber":               1,
		"PageSize":                 100,
		"ProductCode":              "p_tcaca",
		"Status":                   []int{0, 3},
		"PackageEndTimeRangeBegin": now.Format("2006-01-02 15:04:05"),
		"PackageEndTimeRangeEnd":   now.Add(365 * 101 * 24 * time.Hour).Format("2006-01-02 15:04:05"),
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	BillingHeaders(req, a)
	data, err := c.doJSONBilling(req)
	if err != nil {
		return nil, err
	}
	var resp userResourceResp
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("resource parse: %w", err)
	}
	return &resp, nil
}

// DailyCheckin 执行每日签到。已签到（业务 code 非 0）也返回错误，调用方按 msg 区分。
func (c *Client) DailyCheckin(a *auth.Auth) error {
	_, err := c.DailyCheckinGrant(a)
	return err
}

// dailyCheckinGrant 执行签到并解析上游回执的发放额：credit/today_credit 字段
// （权威值，见 ref/Buddy2api 同款实现）。供 provider.CheckinGranter 能力接口
// （issue #67：签到包落在明日到期 key 上且提前 r=0 建档，差分在「发放即消耗」
// 场景会把当日 earn 抵消为 0；回执值不依赖差分）。解析失败/未回填返回 0，
// 调用方降级回快照差分口径，不影响签到主流程。
func (c *Client) DailyCheckinGrant(a *auth.Auth) (granted int64, err error) {
	log.Printf("workbuddy checkin start uid=%s", a.UID)
	url := c.billingBase(a) + "/v2/billing/meter/daily-checkin"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader([]byte("{}")))
	if err != nil {
		return 0, err
	}
	CheckinHeaders(req, a)
	data, err := c.doJSONBilling(req)
	if err != nil {
		log.Printf("workbuddy checkin failed uid=%s err=%v", a.UID, err)
		return 0, err
	}
	// 容忍响应形状差异：credit 字段可能在 data 层或带 today_credit 别名；
	// JSON 数字可能带小数（Buddy2api 实测 float）。失败吞掉——记账是锦上添花。
	var env struct {
		Credit         json.Number `json:"credit"`
		TodayCredit    json.Number `json:"today_credit"`
		TodayCheckedIn bool        `json:"today_checked_in"`
	}
	if json.Unmarshal(data, &env) == nil {
		v := env.Credit
		if v == "" {
			v = env.TodayCredit
		}
		if f, perr := v.Float64(); perr == nil && f > 0 {
			granted = int64(f) // 积分是整数口径，小数部分是上游表示误差
		}
	}
	log.Printf("workbuddy checkin success uid=%s granted=%d", a.UID, granted)
	return granted, nil
}

// Classify 实现 provider.Upstream。
func (c *Client) Classify(status int, body string) provider.ErrKind { return Classify(status, body) }

// Stream 实现 provider.Upstream（WorkBuddy 上游已是 OpenAI SSE，直接透传）。
// 返回值为末帧捕获的 usage（供记账，上游未返回时为 nil）。
func (c *Client) Stream(w http.ResponseWriter, r io.Reader, model string) (map[string]any, error) {
	var usage map[string]any
	err := StreamCapture(w, r, func(u map[string]any) { usage = u })
	return usage, err
}

// Aggregate 实现 provider.Upstream（WorkBuddy OpenAI SSE 聚合）。
func (c *Client) Aggregate(r io.Reader, model string) (map[string]any, error) { return Aggregate(r) }

// FetchModelPricing 从 /console/enterprises/personal/models 拉取模型积分倍率。
// 返回全量模型定价（含 credits 字段），不受 cli agent 过滤限制。
func (c *Client) FetchModelPricing(a *auth.Auth) ([]provider.ModelPricing, error) {
	url := c.chatBase(a) + c.modelsPath(a)
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	ModelHeaders(req, a)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		// 同上：类型化错误，否则 RefreshPricing 里的 refreshIfSessionDead 拿不到分类。
		return nil, &Error{Kind: Classify(resp.StatusCode, string(raw)), Status: resp.StatusCode,
			Msg: fmt.Sprintf("pricing api: %s", truncate(string(raw), 200))}
	}
	var env struct {
		Code int `json:"code"`
		Data struct {
			Models []struct {
				ID      string   `json:"id"`
				Name    string   `json:"name"`
				Credits string   `json:"credits"` // "x0.79 credits"
				Tags    []string `json:"tags"`
			} `json:"models"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("pricing parse: %w", err)
	}
	if env.Code != 0 {
		return nil, fmt.Errorf("pricing api code=%d", env.Code)
	}
	out := make([]provider.ModelPricing, 0, len(env.Data.Models))
	for _, m := range env.Data.Models {
		rate := parseCredits(m.Credits)
		if rate <= 0 && m.ID != "auto" {
			continue // hunyuan-chat 等非计费模型
		}
		note, color := parseBadge(m.Tags)
		// auto 调度器无 credits 字段：标记为非显式倍率，
		// 避免费率面板把「缺失→0」误显示为 Free。
		explicit := strings.TrimSpace(m.Credits) != ""
		out = append(out, provider.ModelPricing{
			Model:    m.ID,
			Channel:  "workbuddy",
			Rate:     rate,
			Note:     note,
			Color:    color,
			Explicit: &explicit,
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("pricing api returned empty models")
	}
	return out, nil
}

// parseCredits 解析 "x0.08 credits" → 0.08。
func parseCredits(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	// 去掉 "x" 前缀和 " credits" 后缀
	s = strings.TrimPrefix(s, "x")
	s = strings.TrimSuffix(s, " credits")
	s = strings.TrimSpace(s)
	var v float64
	fmt.Sscanf(s, "%f", &v)
	return v
}

// parseBadge 从上流 tags 中提取促销标签与颜色。
// 上流格式为 "badge:<文案>:<#颜色>"（如 "badge:独家优惠:#FF0000"），
// 颜色部分必须剥离，否则会原样显示在 UI 上。
// 兼容无颜色后缀（"badge:限时免费"）的情形。
func parseBadge(tags []string) (label, color string) {
	const prefix = "badge:"
	for _, tag := range tags {
		if !strings.HasPrefix(tag, prefix) {
			continue
		}
		body := strings.TrimPrefix(tag, prefix)
		// 颜色取最后一个 ':' 之后的 #RRGGBB/#RGB；无则视为纯文案
		if i := strings.LastIndex(body, ":"); i >= 0 {
			c := strings.TrimSpace(body[i+1:])
			if strings.HasPrefix(c, "#") && len(c) >= 4 && len(c) <= 9 {
				return strings.TrimSpace(body[:i]), c
			}
		}
		return strings.TrimSpace(body), ""
	}
	return "", ""
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}

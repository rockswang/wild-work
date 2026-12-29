package loomy

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"wild-work/internal/auth"
	"wild-work/internal/provider"
)

// Client 讯飞 Loomy 上游客户端。
// 与既有渠道不同，本渠道不做登录编排（凭据由「从本机客户端导入」得到），
// 且**无 refresh 端点**：session 到期需重新导入。
type Client struct {
	HTTP *http.Client
	// StreamHTTP 专供对话流式请求：**无总超时**。
	//
	// 为什么必须分开：http.Client.Timeout 是整请求上限（计时器在 Do() 返回后继续跑，
	// 直到 body 读完），而 SSE 整个生成期都在读 body —— 长思考请求会被从流中间掐断。
	// 2026-09-24 实测两次中断都恰好 120.00s（= config.upstream.timeout_seconds），
	// 客户端表现为「突然无响应」。空闲兜底改由 IdleReader 承担。
	StreamHTTP *http.Client
	// IdleTimeout 流式空闲超时：连续该时长读不到任何字节即判上游卡死。
	// 0 = 用 DefaultIdleTimeout。⚠️ 目前**没有配置项**（main 不注入），实际恒为默认值。
	IdleTimeout time.Duration

	// liveMu 保护 liveIDs（动态目录缓存）——与 raccoon 同款缺陷的修复：
	// ChatStream 本地校验模型名时若**只查静态表**，上游新增的模型会被误拒，
	// 而它正被 /v1/models 正常透出（后者读动态目录）⇒「面板列出却调不动」。
	// 用户需要它是因为：静态表基于 2026-09 实测，上游随时新增/下线模型。
	liveMu  sync.RWMutex
	liveIDs map[string]bool

	// Base 网关基址（默认 GatewayBase）；测试注入 httptest 假上游用，生产不设。
	Base string
	// WorkspaceBase 工作区 API 基址（默认 WorkspaceBase 常量）；测试注入用，生产不设。
	// 与 Base 分开是因为两者是不同 host：签到在 loomy.xunfei.cn，推理/宠物打工在
	// loomyad.xunfei.cn。
	WorkspaceBase string
}

// baseURL 生效的网关基址。
func (c *Client) baseURL() string {
	if b := strings.TrimRight(strings.TrimSpace(c.Base), "/"); b != "" {
		return b
	}
	return GatewayBase
}

// workspaceBaseURL 生效的工作区基址。
func (c *Client) workspaceBaseURL() string {
	if b := strings.TrimRight(strings.TrimSpace(c.WorkspaceBase), "/"); b != "" {
		return b
	}
	return WorkspaceBase
}

// DefaultIdleTimeout 流式空闲超时默认值。
//
// 实测正常请求 8~13s 完成（同一模型），故 90s 足够宽松——只拦「真的一个字节都不出」。
const DefaultIdleTimeout = 90 * time.Second

// New 默认 180s 超时（仅作用于非流式调用；流式见 StreamHTTP）。
func New() *Client { return NewWithTimeout(180 * time.Second) }

// NewWithTimeout 指定非流式超时。
func NewWithTimeout(timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	return &Client{
		HTTP:       &http.Client{Timeout: timeout, Transport: newTransport()},
		StreamHTTP: &http.Client{Transport: newTransport()},
	}
}

// newTransport 出厂 Transport：禁 h2 + Dial/keepalive + TLS 握手 + ResponseHeaderTimeout。
//
// ⚠️ 此前本包 `&http.Client{Timeout: ...}` 未设 Transport，实际在共用 http.DefaultTransport
// （h2 开启、无 ResponseHeaderTimeout）。StreamHTTP 无总超时后**必须**有
// ResponseHeaderTimeout 兜底，否则连响应头都等不到就会无限挂住。
func newTransport() *http.Transport {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second}
	return &http.Transport{
		DialContext:           dialer.DialContext,
		TLSNextProto:          make(map[string]func(string, *tls.Conn) http.RoundTripper), // 强制 HTTP/1.1
		TLSHandshakeTimeout:   10 * time.Second,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   20,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
	}
}

// httpClient 返回非流式调用用的客户端（models/points/refresh 的 do()）。
// 仍有总超时：这些是短请求，总超时是恰当的兜底。
func (c *Client) httpClient() *http.Client {
	if c.HTTP == nil {
		c.HTTP = &http.Client{Timeout: 180 * time.Second, Transport: newTransport()}
	}
	return c.HTTP
}

// streamClient 返回流式调用用的客户端（无总超时，回落 HTTP 保证 nil 安全）。
func (c *Client) streamClient() *http.Client {
	if c.StreamHTTP == nil {
		c.StreamHTTP = &http.Client{Transport: newTransport()}
	}
	return c.StreamHTTP
}

// idleTimeout 生效的空闲超时（未注入时用默认值）。
func (c *Client) idleTimeout() time.Duration {
	if c.IdleTimeout <= 0 {
		return DefaultIdleTimeout
	}
	return c.IdleTimeout
}

// sessionOf 读取凭据里的 session（nil 安全）。
//
// nil Auth 必须安全：签到/余额这类路径可能在「账号刚被移除」时被调度器调用，
// 旧写法 `a.AccessTokenValue()` 会直接空指针 panic（2026-10-17 由 checkin 测试抓到）。
func sessionOf(a *auth.Auth) string {
	if a == nil {
		return ""
	}
	return strings.TrimSpace(a.AccessTokenValue())
}

func session(a *auth.Auth) string { return sessionOf(a) }

// traceparent 生成 W3C traceparent；官方源码注释实测：**缺这个头 chat/completions 会挂死到超时**。
func traceparent() string {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "00-" + strings.Repeat("0", 32) + "-" + strings.Repeat("0", 16) + "-01"
	}
	return "00-" + hex.EncodeToString(b[:16]) + "-" + hex.EncodeToString(b[16:]) + "-01"
}

// applyAuthTrace 写**推理网关**的鉴权与链路头：Authorization + token 双写、
// traceparent、loomy-version、Accept（前三项与官方客户端 chat 链路逐项一致；
// Accept 官方由 fetch 默认补 */*，这里固定 application/json）。
//
// tp == "" 时现生成；非空则原样使用。存在的理由：重试循环需要让同一次逻辑请求的
// 多次尝试共用同一个链路标识，而 traceparent 原本是「发请求时现生成」，循环接不上。
func applyAuthTrace(req *http.Request, a *auth.Auth, tp string) {
	tok := session(a)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("token", tok)
	if tp == "" {
		tp = traceparent()
	}
	req.Header.Set("traceparent", tp)
	req.Header.Set("loomy-version", AppVersion)
	req.Header.Set("Accept", "application/json")
}

// applySessionAuth 写「只发 token」的鉴权头。
//
// 官方客户端目录面/积分面就是单发 token：model-service.js 的同步路径 authMode='token'、
// points-service.js:123-125 只有 token。Authorization 双写与 traceparent/loomy-version
// 都只出现在推理网关，照抄到这两面反而多出客户端没有的头。
func applySessionAuth(req *http.Request, a *auth.Auth) {
	req.Header.Set("token", session(a))
}

// ---------------------------------------------------------------------------
// 对话归因头（官方客户端 chat 链路）
// ---------------------------------------------------------------------------

// chatAnchor 取请求体**首条 user 消息**的文本作为会话锚点（与 R116 同口径）。
//
// 为什么是首条而不是末条：官方 ChatId 是「一个会话一个」（前端 createChatId 在新建
// 对话时生成、整段对话复用），首条 user 消息在整段对话里不变，正好当锚点；末条会
// 随每轮变化，用它等于每轮换一个会话。工具回调追加的是 assistant/tool 消息，首条
// user 同样不变。
//
// 只看文本：分片 content 里拼接 text 段，图片等非文本段忽略。解析失败 / 没有 user
// 消息 / 文本为空 → 空串（调用方退化为随机 ChatId）。
func chatAnchor(body []byte) string {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return ""
	}
	var messages []map[string]json.RawMessage
	if err := json.Unmarshal(payload["messages"], &messages); err != nil {
		return ""
	}
	for _, m := range messages {
		var role string
		_ = json.Unmarshal(m["role"], &role)
		if role != "user" {
			continue
		}
		if text := messageText(m["content"]); text != "" {
			return text
		}
	}
	return ""
}

// messageText 取一条消息 content 的文本（裸串或分片数组）。
func messageText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(s)
	}
	var parts []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return ""
	}
	var b strings.Builder
	for _, p := range parts {
		var typ, text string
		_ = json.Unmarshal(p["type"], &typ)
		_ = json.Unmarshal(p["text"], &text)
		if typ == "" || typ == "text" || typ == "input_text" {
			b.WriteString(text)
		}
	}
	return strings.TrimSpace(b.String())
}

// chatIdentity 生成一次逻辑对话请求的 ChatId / MsgId。
//
// 官方形态（前端 dist 的 createChatId/createMsgId）：ChatId = "chat-" + UUIDv4，
// MsgId = "msg-" + UUIDv4。语义分层：
//   - ChatId 会话级稳定：按「账号 uid + 会话锚点」派生（掺 uid 的理由同 R116——
//     同一段对话被多个账号服务时不得共用会话 id）。重试与多轮复用同一个。
//   - MsgId 调用级：每次逻辑请求新生成、重试复用（与 traceparent 同生命周期）。
//
// 无锚点（无 user 消息/解析失败）时退化为随机 ChatId：仍合法，只是这一请求自成
// 一个会话。
func chatIdentity(a *auth.Auth, body []byte) (chatID, msgID string) {
	uid := ""
	if a != nil {
		uid = a.UID
	}
	if anchor := chatAnchor(body); anchor != "" {
		chatID = "chat-" + deterministicUUID("loomy|"+uid+"|"+anchor)
	} else {
		chatID = "chat-" + randomUUID()
	}
	return chatID, "msg-" + randomUUID()
}

// deterministicUUID 把种子哈希成 UUIDv4 形态（版本/变体位按 RFC 4122 置位）。
func deterministicUUID(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	var b [16]byte
	copy(b[:], sum[:16])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return formatUUID(b)
}

// randomUUID 生成 UUIDv4 文本（官方前端用的 crypto.randomUUID 同形态）。
func randomUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// 与 traceparent 同款退化：crypto/rand 不可用时给零值而不是 panic。
		return "00000000-0000-4000-8000-000000000000"
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return formatUUID(b)
}

func formatUUID(b [16]byte) string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// applyChatAttribution 写官方客户端的归因头族。
//
// TurnId 刻意不发：官方客户端该头可缺（本机 chat-headers 日志里就没有），且网关
// 没有「轮次」概念，编造一个值反而偏离客户端形态。
func applyChatAttribution(req *http.Request, chatID, msgID string) {
	req.Header.Set("ChatId", chatID)
	req.Header.Set("MsgId", msgID)
	req.Header.Set("InvokeOrigin", InvokeOriginUser)
	req.Header.Set("X-Loomy-Request-Purpose", RequestPurposeChatMessage)
}

// do 发一次带鉴权的非流式请求。
func (c *Client) do(method, url string, a *auth.Auth, body []byte) (*http.Response, []byte, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		return nil, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	// 目录面/积分面官方只发 token：不带 Authorization / traceparent / loomy-version
	//（Accept 是保留的无害头：官方目录面显式要求 application/json）。
	req.Header.Set("Accept", "application/json")
	applySessionAuth(req, a)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp, raw, rerr
}

// ---------------------------------------------------------------------------
// 凭据
// ---------------------------------------------------------------------------

// RefreshToken 实现 provider.Upstream。
// 上游**没有 refresh 端点**（客户端登录时请求 14 天有效期的 session，见 docs 备忘）：
// `utils/remote-keepalive.js` 经查是电源保活，与登录态无关。因此这里返回明确错误，
// 让调用方走 session_dead 分支提示用户重新导入，而不是发出一个必然失败的请求。
func (c *Client) RefreshToken(a *auth.Auth) error {
	return &provider.Error{
		Kind: provider.ErrSessionDead, Status: 0,
		Msg: "loomy: 上游无 refresh 端点（session 有效期 14 天），请在面板重新「从本机客户端导入」",
	}
}

// ---------------------------------------------------------------------------
// 推理
// ---------------------------------------------------------------------------

// ChatStream 实现 provider.Upstream。
//
// 结构 = 「校验一次 → 重试循环 → 单次请求函数」三段：
//   - 本地模型校验与拒绝文案、档位投影与 logReasoningOnce 留在入口（模型面行为不变）；
//   - 重试循环负责判据、退避、总预算、逐次判定与日志（策略见 retry.go）；
//   - chatStreamOnce 只负责「发一次」，不含任何重试判断。
//
// 上游瞬时失败（502/503 + 快速传输层抖动）在**本函数内**被吸收：固定同一账号、
// 不计账号错误、不轮换、不触发降级链（对 handler / 挑号 / 粘性路由完全无感）。
// 预算耗尽后把**最后一次**尝试的上游错误原样返回（既有透传语义，不包装）。
func (c *Client) ChatStream(a *auth.Auth, body []byte) (rc io.ReadCloser, status int, respBody []byte, err error) {
	// 校验集合 = 静态表 ∪ 已拉取到的动态目录（见 knownModel）。
	if m := modelOf(body); m != "" && !c.knownModel(m) {
		return nil, http.StatusBadRequest, []byte(unknownModelBody(m)), nil
	}
	projected := projectEffort(body)
	logReasoningOnce(body, projected)

	// traceparent / ChatId / MsgId 在入口生成一次：同一次逻辑请求的多次尝试共用
	// 同一组标识（D8；官方客户端重试同样复用）。
	tp := traceparent()
	chatID, msgID := chatIdentity(a, projected)
	uid, model := "", modelOf(projected)
	if a != nil {
		uid = a.UID
	}
	start := time.Now()
	deadline := start.Add(chatRetryDeadline)

	attempts := 0
	for {
		attempts++
		rc, status, respBody, err = c.chatStreamOnce(a, projected, tp, chatID, msgID)
		// 逐次独立判定：任何非重试结果（成功 / 429 / 4xx / 500 / 504）立即返回。
		if !chatRetryable(status, err) || attempts >= chatMaxAttempts {
			break
		}
		wait := chatBackoff(attempts)
		// 死线前置检查：越线即放弃，不睡半个退避、不再发起尝试。
		if time.Now().Add(wait).After(deadline) {
			break
		}
		log.Printf("loomy chat_stream retry: uid=%s model=%s attempt=%d/%d cause=%q wait=%v",
			uid, model, attempts, chatMaxAttempts, chatAttemptReason(status, respBody, err), wait.Round(time.Millisecond))
		time.Sleep(wait)
	}
	if chatRetryable(status, err) {
		log.Printf("loomy chat_stream retry-exhausted: uid=%s model=%s attempts=%d elapsed=%v last=%q",
			uid, model, attempts, time.Since(start).Round(time.Millisecond), chatAttemptReason(status, respBody, err))
	}
	return rc, status, respBody, err
}

// chatStreamOnce 发一次对话请求，并按既有 ChatStream 契约返回。
//
// 无任何重试判断；返回签名与 ChatStream 对外契约一致：
//   - 成功：非 nil 流（已包空闲看门狗）+ 200 + nil 响应体 + nil 错误
//   - 上游非 2xx：nil 流 + 该状态码 + 响应体（≤64KiB）+ nil 错误
//   - 传输层失败：nil + 0 + nil + 原始错误
//
// projected 是**已投影**后的请求体：每次尝试都用同一个字节切片重建 reader，
// 故不复用「已被消费过的 reader」。
func (c *Client) chatStreamOnce(a *auth.Auth, projected []byte, tp, chatID, msgID string) (io.ReadCloser, int, []byte, error) {
	req, err := http.NewRequest(http.MethodPost, c.baseURL()+EpChat, bytes.NewReader(projected))
	if err != nil {
		return nil, 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	applyAuthTrace(req, a, tp)
	applyChatAttribution(req, chatID, msgID)
	// 用无总超时的 client：长思考请求不受整请求上限约束（见 Client.StreamHTTP）。
	resp, err := c.streamClient().Do(req)
	if err != nil {
		return nil, 0, nil, err
	}
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		return nil, resp.StatusCode, raw, nil
	}
	// 空闲看门狗兜底：连续 idleTimeout 读不到字节即判上游卡死并关掉 body。
	// 流式与 stream:false 的聚合路径共用这一层（聚合时由「总时长硬上限」
	// 变为「空闲上限」，长而持续输出的响应不再被误杀）。
	return provider.NewIdleReader(resp.Body, c.idleTimeout()), resp.StatusCode, nil, nil
}

// loomyEfforts 上游 /models 声明的档位（2026-09-22 实测 8 个模型一致，default=low）。
var loomyEfforts = []string{"none", "low", "medium", "high", "xhigh"}

// effortRank 档位从低到高。off 与 none 同档（都表示关闭）；minimal/max/ultra 是
// 客户端可能发但上游不认的档位，只参与比较、不会下发。
var effortRank = map[string]int{
	"off": 0, "none": 0, "minimal": 1, "low": 2, "medium": 3,
	"high": 4, "xhigh": 5, "max": 6, "ultra": 7,
}

// clampEffort 把请求档位降到 loomyEfforts 内「≤ 请求」的最高档。
// 未知档位与「关闭」原样返回，交调用方按原语义处理。
func clampEffort(effort string) string {
	wantIdx, known := effortRank[strings.ToLower(strings.TrimSpace(effort))]
	if !known || wantIdx == 0 {
		return effort
	}
	best, bestIdx := "", -1
	for _, s := range loomyEfforts {
		if idx, ok := effortRank[s]; ok && idx <= wantIdx && idx > bestIdx {
			best, bestIdx = s, idx
		}
	}
	return best
}

// projectEffort 把顶层 `reasoning_effort` 投影成官方客户端的三件套方言，并按模型能力降级档位。
//
// 官方形态（桌面版 `llm-completion.js` 实测）：
//
//	{ reasoning_effort, enable_thinking, chat_template_kwargs: { enable_thinking } }
//
// 档位降级：上游 `/models` 为每个模型声明 `reasoning_efforts`（实测 8 个模型一致，均为
// none/low/medium/high/xhigh，default=low）。客户端可能发上游不认的档位（minimal/max/ultra），
// 上游虽不报错，但会静默按默认档处理，让用户以为档位生效 —— 故先 clampEffort 到该表内的档位。
//
// 只在客户端确实表达了档位时才补字段（未表达时保持原样，不替客户端做决定）。
func projectEffort(body []byte) []byte {
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		return body
	}
	raw, ok := obj["reasoning_effort"]
	if !ok {
		return body
	}
	effort, _ := raw.(string)
	effort = strings.TrimSpace(effort)
	if effort == "" {
		return body
	}
	effort = clampEffort(effort)
	on := effort != "none"
	obj["reasoning_effort"] = effort
	obj["enable_thinking"] = on
	if _, exists := obj["chat_template_kwargs"]; !exists {
		obj["chat_template_kwargs"] = map[string]any{"enable_thinking": on}
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return body
	}
	return out
}

// logReasoningOnce 记一行档位日志（对齐 qoder 三渠道的排障约定）。
//
// 动机：Loomy 的档位此前完全静默 —— 实测时无法从 app.log 判断
// 「客户端表达了什么 / 投影后下发什么」，只能靠抓包。这里补上最终生效值。
func logReasoningOnce(orig, projected []byte) {
	var before, after struct {
		Model           string `json:"model"`
		ReasoningEffort string `json:"reasoning_effort"`
	}
	if err := json.Unmarshal(orig, &before); err != nil {
		return
	}
	if err := json.Unmarshal(projected, &after); err != nil {
		return
	}
	if before.ReasoningEffort == "" && after.ReasoningEffort == "" {
		return // 客户端未表达且投影不动：无信息量，不打日志
	}
	log.Printf("loomy reasoning: model=%q in=%q out=%q", before.Model, before.ReasoningEffort, after.ReasoningEffort)
}

// modelOf 取请求体里的 model。
func modelOf(body []byte) string {
	var probe struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return ""
	}
	return strings.TrimSpace(probe.Model)
}

// unknownModelBody 未知模型的本地 400（上游会静默回落默认模型，故本地拒绝）。
func unknownModelBody(m string) string {
	b, _ := json.Marshal(map[string]any{"error": map[string]any{
		"message": fmt.Sprintf("loomy: 未知模型 %q。上游对未知模型会静默回落到默认模型，故本地直接拒绝；可用模型见 GET /v1/models", m),
		"type":    "invalid_request_error",
		"code":    "model_not_found",
	}})
	return string(b)
}

// ---------------------------------------------------------------------------
// 模型与费率
// ---------------------------------------------------------------------------

type loomyModel struct {
	ID                     string   `json:"id"`
	Name                   string   `json:"name"`
	ContextLength          int64    `json:"context_length"`
	MaxOutputTokens        int64    `json:"max_output_tokens"`
	ReasoningEfforts       []string `json:"reasoning_efforts"`
	DefaultReasoningEffort string   `json:"default_reasoning_effort"`
	Capabilities           struct {
		Reasoning       bool     `json:"reasoning"`
		Vision          bool     `json:"vision"`
		FunctionCalling bool     `json:"function_calling"`
		InputModalities []string `json:"input_modalities"`
	} `json:"capabilities"`
}

// modelsResp /models 信封：只保留被消费的字段。
type modelsResp struct {
	Data []loomyModel `json:"data"`
}

// fetchModels 拉取上游模型目录。
func (c *Client) fetchModels(a *auth.Auth) (*modelsResp, error) {
	resp, raw, err := c.do(http.MethodGet, c.baseURL()+EpModels, a, nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &provider.Error{
			Kind: Classify(resp.StatusCode, string(raw)), Status: resp.StatusCode, Msg: truncate(string(raw), 300),
		}
	}
	var out modelsResp
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("loomy 模型目录解析失败: %w (%s)", err, truncate(string(raw), 200))
	}
	if len(out.Data) == 0 {
		return nil, fmt.Errorf("loomy 模型目录为空")
	}
	// 记下目录里的模型名，供 ChatStream 的本地校验取并集（同 raccoon）。
	ids := make([]string, 0, len(out.Data))
	for _, m := range out.Data {
		if id := strings.TrimSpace(m.ID); id != "" {
			ids = append(ids, id)
		}
	}
	c.rememberLiveModels(ids...)
	return &out, nil
}

// knownModel 模型名是否可接受（ChatStream 的本地校验入口）。
//
// 判据 = KnownModel（静态表） ∪ 已拉取到的动态目录。
// 动态部分**必须**参与：/v1/models 透出的是动态目录（FetchModels 的结果），
// 只认静态表会导致「面板列出却调不动」。
func (c *Client) knownModel(id string) bool {
	if KnownModel(id) {
		return true
	}
	c.liveMu.RLock()
	ok := c.liveIDs[id]
	c.liveMu.RUnlock()
	return ok
}

// rememberLiveModels 记下动态目录里的模型名（单调扩大，只增不减）。
func (c *Client) rememberLiveModels(ids ...string) {
	c.liveMu.Lock()
	defer c.liveMu.Unlock()
	if c.liveIDs == nil {
		c.liveIDs = make(map[string]bool, len(ids))
	}
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			c.liveIDs[id] = true
		}
	}
}

// FetchModels 实现 provider.Upstream（档位直接取上游 reasoning_efforts —— 权威值）。
func (c *Client) FetchModels(a *auth.Auth) ([]provider.ModelInfo, error) {
	resp, err := c.fetchModels(a)
	if err != nil {
		return nil, err
	}
	out := make([]provider.ModelInfo, 0, len(resp.Data))
	for _, m := range resp.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		name := cleanName(m.Name)
		if name == "" {
			name = id
		}
		info := provider.ModelInfo{
			ID:                id,
			Name:              name,
			ContextWindow:     m.ContextLength,
			MaxTokens:         m.MaxOutputTokens,
			ContextFromAPI:    m.ContextLength > 0,
			SupportsImages:    m.Capabilities.Vision,
			SupportsReasoning: m.Capabilities.Reasoning,
			SupportsTools:     m.Capabilities.FunctionCalling,
			// 思考档位（issue #96）：上游 /models 的 reasoning_efforts 是权威值，
			// 原样透传（实测 8 模型均为 none/low/medium/high/xhigh，default=low）
			ReasoningEfforts:       provider.CleanEfforts(m.ReasoningEfforts),
			DefaultReasoningEffort: strings.TrimSpace(m.DefaultReasoningEffort),
		}
		out = append(out, info)
	}
	return out, nil
}

// FetchModelPricing 实现 provider.Upstream：倍率写在模型显示名里（`（x3.0）`），需解析。
func (c *Client) FetchModelPricing(a *auth.Auth) ([]provider.ModelPricing, error) {
	resp, err := c.fetchModels(a)
	if err != nil {
		return nil, err
	}
	out := make([]provider.ModelPricing, 0, len(resp.Data))
	for _, m := range resp.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		rate := priceFromName(m.Name)
		// ⚠️ 每轮必须取**新的**变量地址（2026-10-17 修复）：旧实现把 `explicit` 声明在循环外、
		// 每轮 `&explicit` 后又在末尾复位为 true ⇒ 所有条目共享同一个 bool 且末值恒 true，
		// 于是「解析不到倍率 → 面板显示未知而不是免费」（R5 约定）**静默失效**。
		// 现在按本条自己的解析结果取值：解析不到倍率即为 false。
		explicit := rate > 0
		out = append(out, provider.ModelPricing{
			Model:    id,
			Channel:  ChannelName,
			Rate:     rate,
			Explicit: &explicit,
		})
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// 额度 / 签到
// ---------------------------------------------------------------------------

type pointsRecord struct {
	Balance *int64 `json:"balance"`
	Points  *int64 `json:"points"`
	Data    struct {
		Balance *int64 `json:"balance"`
		// DailyBalance 每日积分池余量（按 dailyCycleDate 每日循环，扣分优先消耗该池）。
		DailyBalance *int64 `json:"dailyBalance"`
		// AvailableBalance 上游给出的可用总额 = Balance + DailyBalance（**仅 v1 面下发**）。
		AvailableBalance *int64 `json:"availableBalance"`

		CurrentBalance *int64 `json:"currentBalance"`
		RemainPoints   *int64 `json:"remainPoints"`
		TotalPoints    *int64 `json:"totalPoints"`
	} `json:"data"`
}

// UserResource 实现 provider.Upstream：读积分记录接口的余额字段。
//
// 上游积分以「积分」为单位（推理响应里的 `usage.points_consumed` 即扣减量）。
// 端点在阶段 A 静态取证确认、字段名按宽松多候选解析；解析不到一律返回 0（宁缺勿错）。
func (c *Client) UserResource(a *auth.Auth) (int64, error) {
	remain, _, err := c.UserResourceDetail(a)
	return remain, err
}

// UserResourceDetail 实现 provider.Upstream。
//
// 余额口径 = 上游 `availableBalance`（常规池 + 每日池），**不能只取 `balance`** ——
// 2026-09-23 实测该账号 `balance=15000 / dailyBalance=4800 / availableBalance=19800`，
// 只读 balance 会把每日积分整块漏掉（面板少显示、pool 路由口径偏低）。
func (c *Client) UserResourceDetail(a *auth.Auth) (int64, []provider.ResourceItem, error) {
	resp, raw, err := c.do(http.MethodGet, c.baseURL()+EpPointsV1, a, nil)
	if err != nil {
		return 0, nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return 0, nil, &provider.Error{
			Kind: Classify(resp.StatusCode, string(raw)), Status: resp.StatusCode, Msg: truncate(string(raw), 300),
		}
	}
	// 上游可能返回 HTTP 200 + 业务错误码（同 100002 的形态）。
	if k := businessErrKind(string(raw)); k != provider.ErrNone {
		return 0, nil, &provider.Error{Kind: k, Status: resp.StatusCode, Msg: truncate(string(raw), 300)}
	}
	var rec pointsRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return 0, nil, fmt.Errorf("loomy 额度响应解析失败: %w（body: %s）", err, truncate(string(raw), 200))
	}
	remain, items := parsePoints(rec)
	if len(items) == 0 {
		// 没有任何可识别的余额字段：**绝不能当 0 返回**。
		// 上游偶发回 HTTP 200 + 不含余额字段的响应（{"code":0,"data":{}} 一类），
		// 当 0 返回会让余额一步归零、账本记成 expire，下一轮回正常再记一条 earn。
		// 真正的 0 余额仍带字段（balance=0/dailyBalance=0），items 非空，不受此拦。
		return 0, nil, fmt.Errorf("loomy 额度响应缺少余额字段（上游协议可能已变化，body: %s）", truncate(string(raw), 200))
	}
	return remain, items, nil
}

// parsePoints 把上游积分响应拆成 (可消耗余额, 明细条目)。
//
// 上游把积分分成两个池：
//
//	balance       常规池（注册奖励 / 新手任务 / 充值，长期有效）
//	dailyBalance  每日池（每日循环发放，扣分优先消耗；ledger 里的 consumeSource=daily）
//
// 可用总额优先取上游的 `availableBalance`；该字段缺失（v2 面）时按两池相加兜底。
// 抽成纯函数便于单测（Client 的 baseURL 是常量，不便在测试里换 host）。
func parsePoints(rec pointsRecord) (int64, []provider.ResourceItem) {
	base := firstInt(rec.Data.Balance, rec.Balance, rec.Points,
		rec.Data.CurrentBalance, rec.Data.RemainPoints, rec.Data.TotalPoints)
	daily := rec.Data.DailyBalance
	if base == nil && daily == nil {
		return 0, nil
	}
	items := make([]provider.ResourceItem, 0, 2)
	if base != nil {
		items = append(items, provider.ResourceItem{Name: "积分", Total: *base, Remain: *base, Usable: true})
	}
	if daily != nil {
		// 每日池「当日有效」：上游**只下发数值、不下发到期时间**。
		//
		// 历史：旧实现用 provider.ExpireDateToday() 静态补今天，等于编造一个到期时刻
		// （用户 2026-10-19 明确要求：上游没给就不显示，不要造）。现在留空串，
		// 前端「有效期」列自动隐藏该行，且不进「N 小时内到期」分桶（ExpireInstant
		// 对空串返回 ok=false，调用方自然跳过）。
		//
		// 影响面：ledger 差分对 ExpireAt="" 的条目下降时恒归 spend（poolShrankExpiry
		// 门槛 1 要求 ExpireAt 非空），这正是历史行为（ExpireDateToday() 当日不会
		// 触发 expired()），故口径不变。
		items = append(items, provider.ResourceItem{
			Name:   "每日积分",
			Total:  *daily,
			Remain: *daily,
			Usable: true,
		})
	}
	if v := rec.Data.AvailableBalance; v != nil {
		return *v, items
	}
	var sum int64
	if base != nil {
		sum += *base
	}
	if daily != nil {
		sum += *daily
	}
	return sum, items
}

func firstInt(vals ...*int64) *int64 {
	for _, v := range vals {
		if v != nil {
			return v
		}
	}
	return nil
}

// DailyCheckin 实现 provider.Upstream（**无业务日**的窄接口）。
//
// 本渠道的真实领取是 PET-WORK 领奖，请求体**必须**带服务端业务日 + 配置版本 + 档位
// （见 checkin.go）。本方法拿不到业务日，故**永远返回错误**，绝不假成功：
// 返回 nil 会让调度器记一次「已签到」，而实际一分钱没领到。
//
// 正确的入口是 DailyCheckinReport（带业务日），调度器在拿到快照后用业务日调用它。
func (c *Client) DailyCheckin(a *auth.Auth) error {
	return &provider.Error{
		Kind: provider.ErrClient,
		Msg: "loomy: 宠物打工领奖需要服务端业务日（/api/v1/pet-work 快照里的 businessDate），" +
			"不能走无参签到入口；请改用 DailyCheckinReport 或面板的「领取每日积分」",
	}
}

// ---------------------------------------------------------------------------
// 错误分类
// ---------------------------------------------------------------------------

// Classify 实现 provider.Upstream。
func (c *Client) Classify(status int, body string) provider.ErrKind { return Classify(status, body) }

// businessErrKind 识别"HTTP 200 + 业务码"形态的失败（Loomy 的鉴权失效就是这样返回的）。
// 返回 ErrNone 表示不是已知业务错误。
func businessErrKind(body string) provider.ErrKind {
	lower := strings.ToLower(body)
	// 100002 登录态失效；020002 会话校验失败（源码 AUTH_ERROR_CODES）。
	// CodeMarker 的第一个参数要求是**已小写化**的 body。
	if provider.CodeMarker(lower, "100002") || provider.CodeMarker(lower, "020002") {
		return provider.ErrSessionDead
	}
	if strings.Contains(lower, "model_not_found") {
		return provider.ErrBadParams
	}
	return provider.ErrNone
}

// Classify 包级分类。
//
// ⚠️ 顺序关键：上游把**鉴权失效塞在 HTTP 200** 里（{"code":"100002"}），
// 所以业务码判定必须排在状态码判定之前（对齐 AGENTS §6.25）。
func Classify(status int, body string) provider.ErrKind {
	if k := businessErrKind(body); k != provider.ErrNone {
		return k
	}
	lower := strings.ToLower(body)

	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return provider.ErrSessionDead
	}
	if status == http.StatusPaymentRequired {
		return provider.ErrHardCredit
	}
	// 429 优先于 hardMarkers（§6.15）。
	if status == http.StatusTooManyRequests {
		return provider.ErrSoftRate
	}
	for _, m := range hardMarkers {
		if strings.Contains(lower, m) {
			return provider.ErrHardCredit
		}
	}
	if strings.Contains(lower, "rate limit") || strings.Contains(lower, "too many requests") || strings.Contains(lower, "请求过于频繁") {
		return provider.ErrSoftRate
	}
	if status == http.StatusNotFound {
		return provider.ErrNotFound
	}
	if status >= 500 {
		return provider.ErrServer
	}
	if status >= 400 {
		switch {
		case strings.Contains(body, "messages 不能为空"):
			return provider.ErrBadParams
		case strings.Contains(lower, "context length"), strings.Contains(lower, "too long"), strings.Contains(lower, "tokens exceed"):
			return provider.ErrPromptTooLong
		case strings.Contains(lower, "invalid image"), strings.Contains(lower, "image_url"):
			return provider.ErrImageInvalid
		case strings.Contains(lower, "content policy"), strings.Contains(lower, "sensitive"):
			return provider.ErrContentBlocked
		}
		return provider.ErrBadParams
	}
	return provider.ErrNone
}

// hardMarkers 余额/积分不足关键词。
var hardMarkers = []string{
	"积分不足", "额度不足", "余额不足", "积分用完", "额度用尽",
	"insufficient credit", "no credit", "credit exhausted", "out of credit",
	"quota exceeded", "quota exhaust", "payment required",
}

// truncate rune 安全截断。
func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n])
}

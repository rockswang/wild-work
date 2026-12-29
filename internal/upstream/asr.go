// asr.go WorkBuddy 语音转写（ASR）上游调用：把 audio 字节以 multipart 上传到
// {billingBase}/agenttool/v1/asr，返回识别文本。
//
// 协议来源（实测 2026-12-15，见 workbuddy2api-hub gateway/cmd/wb-gateway/deep_media_audio.go）：
//   - POST {origin}/agenttool/v1/asr，multipart/form-data，字段名 audio，文件 audio.wav / audio/wav；
//   - 头带 Authorization: Bearer <accessToken>（与 chat 同一套 token）；
//   - 200 返回 JSON {"text":"...","audio_duration_ms":N,"voice_format":"wav",...}。
//
// 不按分钟计费：用已有 WorkBuddy 账号的 token 直接调即可（免费）。
package upstream

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"

	"wild-work/internal/auth"
	"wild-work/internal/provider"
)

// asrEndpoint 是 WorkBuddy 语音转写端点（相对 billingBase：国内版 www.codebuddy.cn；
// 实测 copilot.tencent.com 与 www.workbuddy.cn 同样返回 200）。
const asrEndpoint = "/agenttool/v1/asr"

// escapeQuotedParam 把客户端传来的 filename 消毒成可安全嵌进带引号参数的形式：
// 丢掉 CR/LF 与其它控制字符（头注入载体），并转义反斜杠与双引号。
func escapeQuotedParam(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\r' || r == '\n' || r < 0x20 || r == 0x7f {
			continue
		}
		switch r {
		case '\\', '"':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// sanitizeHeaderValue 清除头值里的 CR/LF（防头注入），其余原样保留。
func sanitizeHeaderValue(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	return strings.NewReplacer("\r", "", "\n", "").Replace(s)
}

// asrResponse 是 /agenttool/v1/asr 的返回形状（只取需要的字段）。
type asrResponse struct {
	Text string `json:"text"`
}

// Transcribe 把音频字节上传到 WorkBuddy ASR 并返回识别文本。
// 成功后返回文本（可为空串）；失败返回 *provider.Error（已按上游状态分类）。
func (c *Client) Transcribe(a *auth.Auth, audio []byte, filename, contentType string) (string, error) {
	if filename == "" {
		filename = "audio.wav"
	}
	if contentType == "" {
		contentType = "audio/wav"
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	// 手写 part 头：filename/contentType 来自客户端上传，必须先消毒（去 CR/LF 与控制字符）
	// 并转义引号/反斜杠，否则 `a.wav"\r\nX-Evil: 1` 能向 part 头注入任意行。
	hdr := make(textproto.MIMEHeader)
	hdr.Set("Content-Disposition", `form-data; name="audio"; filename="`+escapeQuotedParam(filename)+`"`)
	hdr.Set("Content-Type", sanitizeHeaderValue(contentType))
	part, err := mw.CreatePart(hdr)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(audio); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}

	url := c.billingBase(a) + asrEndpoint
	req, err := http.NewRequest(http.MethodPost, url, &buf)
	if err != nil {
		return "", err
	}
	// ASR 走与 chat 相同的账号头族，但不发会话头（它不是对话请求）。
	CommonHeaders(req, a)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Del("X-Requested-With")
	if at := a.AccessTokenValue(); at != "" {
		req.Header.Set("Authorization", "Bearer "+at)
	}
	if a.UID != "" {
		req.Header.Set("X-User-Id", a.UID)
	}
	if a.EnterpriseID != "" {
		req.Header.Set("X-Enterprise-Id", a.EnterpriseID)
		req.Header.Set("X-Tenant-Id", a.EnterpriseID)
	}
	req.Header.Set("X-Domain", apiHostFor(a))
	injectAttribution(req, a)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		kind := Classify(resp.StatusCode, string(raw))
		return "", &provider.Error{Kind: kind, Status: resp.StatusCode, Msg: truncate(string(raw), 200)}
	}
	var out asrResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", &provider.Error{Kind: ErrServer, Status: resp.StatusCode,
			Msg: "asr: parse response failed: " + truncate(string(raw), 160)}
	}
	return out.Text, nil
}

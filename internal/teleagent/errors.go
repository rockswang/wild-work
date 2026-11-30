package teleagent

import (
	"encoding/json"
	"strings"

	"wild-work/internal/provider"
)

// Classify 把上游 HTTP 状态 + 响应体归成账号处置口径。
//
// 判据来源：
//   - 401 + `UserInfo JWT 解析失败`（实测：无效 token 单发业务接口）；
//   - 40105 风控/频控（参考实现 README：等待数分钟）；
//   - 4001/40101/40108 登录态失效（参考实现 ta_api.py 的 check_code）；
//   - 本地模型校验用 `teleagent_model_not_found` 标记，必须先于通用 4xx 判定，
//     否则会被归成可轮换错误、把一个纯请求错误记到账号头上（comate 11:04 事故同款）。
func Classify(status int, body string) provider.ErrKind {
	b := strings.ToLower(body)
	switch {
	case strings.Contains(b, "teleagent_model_not_found"):
		return provider.ErrBadParams
	case strings.Contains(b, "40105"),
		strings.Contains(b, "风控"),
		strings.Contains(b, "请求过于频繁"),
		strings.Contains(b, "操作过于频繁"):
		return provider.ErrSoftRate
	case strings.Contains(b, "userinfo jwt"),
		strings.Contains(b, "jwt 解析失败"),
		strings.Contains(b, "\"code\":\"4001\""),
		strings.Contains(b, "\"code\":4001"),
		strings.Contains(b, "40101"),
		strings.Contains(b, "40108"),
		strings.Contains(b, "登录已过期"),
		strings.Contains(b, "未登录"),
		status == 401:
		return provider.ErrSessionDead
	case status == 402,
		strings.Contains(b, "积分不足"),
		strings.Contains(b, "余额不足"),
		strings.Contains(b, "insufficient"):
		return provider.ErrHardCredit
	}
	switch {
	case status == 404:
		return provider.ErrNotFound
	case status == 429:
		return provider.ErrSoftRate
	case status >= 500:
		return provider.ErrServer
	case status >= 400:
		// 400 多为请求体/签名问题，换号必复现 ⇒ 不轮换、不罚号（R109 的 account-transparent）。
		return provider.ErrBadParams
	default:
		return provider.ErrClient
	}
}

// apiError 构造类型化错误：目录/额度接口遇 ≥400 必须返回 *provider.Error，
// 否则 errors.As 取不到分类，401 自愈与面板提示都会失效（R79）。
func apiError(status int, raw []byte) error {
	return &provider.Error{
		Kind:   Classify(status, string(raw)),
		Status: status,
		Msg:    errorMessage(raw),
	}
}

// errorMessage 从 OpenAI / 业务信封里尽量取一条可读文案；取不到就截断原文。
func errorMessage(raw []byte) string {
	var env struct {
		Message string `json:"message"`
		Msg     string `json:"msg"`
		Error   struct {
			Message string `json:"message"`
			Code    any    `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &env) == nil {
		for _, s := range []string{env.Error.Message, env.Message, env.Msg} {
			if strings.TrimSpace(s) != "" {
				return s
			}
		}
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	if s == "" {
		s = "（上游未返回错误体）"
	}
	return s
}

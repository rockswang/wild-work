package teleagent

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"wild-work/internal/auth"
	"wild-work/internal/provider"
)

// refreshTokenPayload 是 /cowork/auth/token-refresh 的 data.token（也兼容 data 直接就是 token）。
type refreshTokenPayload struct {
	AccessToken       string          `json:"accessToken"`
	RefreshToken      string          `json:"refreshToken"`
	ExpiresIn         json.RawMessage `json:"expiresIn"`
	AbsoluteExpiresAt json.RawMessage `json:"absoluteExpiresAt"`
}

// RefreshToken 用当前 X-Token 调用上游轮换接口，并更新内存里的 access token/到期时刻。
//
// 本渠道的凭据就是 access token 本身（官方桌面端也只保存这一枚），没有独立的
// refresh token；因此请求头继续用旧的 X-Token，空 body。上游会立即轮换旧 token，
// 调用方必须紧跟 SaveAtomic（scheduler/handler 已统一按不变量 20 落盘）。
//
// 响应形状（参考实现 ta_api.py，证据层级=参考实现）：
//
//	{"code":0,"data":{"token":{"accessToken":"...","expiresIn":7200,"absoluteExpiresAt":...}}}
//
// 到期时刻优先取新 JWT 的 exp；没有 JWT 时回退 absoluteExpiresAt（绝对时刻，秒或毫秒），
// 再回退 expiresIn（秒）。都不给时保留原 ExpiresAt，绝不自造一个「永不过期」值。
func (c *Client) RefreshToken(a *auth.Auth) error {
	if a == nil {
		return &provider.Error{Kind: provider.ErrSessionDead, Msg: "teleagent：没有账号"}
	}
	if c == nil || c.HTTP == nil {
		return fmt.Errorf("teleagent：HTTP client 未初始化")
	}
	if strings.TrimSpace(a.AccessTokenValue()) == "" {
		return &provider.Error{Kind: provider.ErrSessionDead, Msg: "teleagent：账号没有 X-Token"}
	}

	req, err := http.NewRequest(http.MethodPost, c.base()+TokenRefreshPath, http.NoBody)
	if err != nil {
		return err
	}
	req.Header = c.apiHeaders(a)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrBody))
	if resp.StatusCode >= 400 {
		return apiError(resp.StatusCode, raw)
	}
	data, err := unwrapData(raw)
	if err != nil {
		return err
	}
	tok, err := parseRefreshPayload(data)
	if err != nil {
		return fmt.Errorf("teleagent：token 刷新响应解析失败：%w", err)
	}
	exp := tokenExpiry(tok, c.nowTime())

	a.Lock()
	a.AccessToken = tok.AccessToken
	if exp > 0 {
		a.ExpiresAt = exp
	}
	a.Unlock()
	return nil
}

func parseRefreshPayload(raw []byte) (refreshTokenPayload, error) {
	var outer struct {
		Token json.RawMessage `json:"token"`
	}
	if err := json.Unmarshal(raw, &outer); err != nil {
		return refreshTokenPayload{}, fmt.Errorf("不是合法 JSON")
	}
	if len(outer.Token) > 0 && string(outer.Token) != "null" {
		raw = outer.Token
	}
	var p refreshTokenPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return refreshTokenPayload{}, fmt.Errorf("不是合法 token 对象")
	}
	p.AccessToken = strings.TrimSpace(p.AccessToken)
	if p.AccessToken == "" {
		return refreshTokenPayload{}, fmt.Errorf("响应缺 accessToken")
	}
	return p, nil
}

func tokenExpiry(p refreshTokenPayload, now time.Time) int64 {
	if id, err := ParseIdentity(p.AccessToken); err == nil && !id.ExpiresAt.IsZero() {
		return id.ExpiresAt.Unix()
	}
	if n := jsonEpoch(p.AbsoluteExpiresAt); n > 0 {
		return n
	}
	if n := jsonInt64(p.ExpiresIn); n > 0 {
		// 常见口径是秒；若上游误发毫秒，按十年以上视为毫秒，避免把「已过期」算成未来。
		if n > 10*365*24*3600 {
			n /= 1000
		}
		if n > 0 {
			return now.Add(time.Duration(n) * time.Second).Unix()
		}
	}
	return 0
}

func jsonInt64(raw json.RawMessage) int64 {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0
	}
	if len(s) >= 2 && s[0] == '"' {
		var v string
		if json.Unmarshal(raw, &v) != nil {
			return 0
		}
		s = strings.TrimSpace(v)
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func jsonEpoch(raw json.RawMessage) int64 {
	if n := jsonInt64(raw); n > 0 {
		if n > 1_000_000_000_000 { // 毫秒时间戳
			n /= 1000
		}
		if n > 1_000_000_000 { // 2001 年之后，排除误把 duration 当绝对时刻
			return n
		}
	}
	s := strings.Trim(strings.TrimSpace(string(raw)), "\"")
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Unix()
	}
	return 0
}

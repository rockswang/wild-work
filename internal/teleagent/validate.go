package teleagent

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wild-work/internal/auth"
)

// Identity 是从 token 里解出的账号身份（零成本、不请求上游）。
type Identity struct {
	UID       string
	Nickname  string
	ExpiresAt time.Time
}

// ParseIdentity 解 JWT payload 的 accountId / accountName / exp。
// token 形态异常或 payload 无身份字段时返回错误（不猜 uid，也不退回 token 哈希）。
func ParseIdentity(token string) (Identity, error) {
	parts := splitToken(strings.TrimSpace(token))
	if len(parts) != 3 {
		return Identity{}, errors.New("token 不是三段式 JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Identity{}, fmt.Errorf("token payload 不是合法 base64url: %w", err)
	}
	var claims struct {
		AccountID   string `json:"accountId"`
		UserID      string `json:"userId"`
		AccountName string `json:"accountName"`
		UserName    string `json:"userName"`
		Exp         int64  `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return Identity{}, fmt.Errorf("token payload 解析失败: %w", err)
	}
	uid := claims.AccountID
	if uid == "" {
		uid = claims.UserID
	}
	if uid == "" {
		return Identity{}, errors.New("token 里没有 accountId/userId")
	}
	nick := claims.AccountName
	if nick == "" {
		nick = claims.UserName
	}
	var exp time.Time
	if claims.Exp > 0 {
		exp = time.Unix(claims.Exp, 0)
	}
	return Identity{UID: uid, Nickname: nick, ExpiresAt: exp}, nil
}

// Validate 用用户中心端点做一次零成本探针（GET 不改变任何状态）。
// 失败时返回类型化错误：401 会被 Classify 归成 ErrSessionDead，导入界面能直接说
// 「token 无效/过期」，而不是把坏凭据写进 auths/。
func (c *Client) Validate(a *auth.Auth) (Identity, error) {
	id, err := ParseIdentity(a.AccessTokenValue())
	if err != nil {
		return Identity{}, err
	}
	if !id.ExpiresAt.IsZero() && !id.ExpiresAt.After(time.Now()) {
		return Identity{}, fmt.Errorf("token 已于 %s 过期，请在官方客户端重新登录后复制新 token",
			id.ExpiresAt.In(creditLoc).Format("2006-01-02 15:04:05"))
	}
	if _, err := c.getData(a, UserCenterPath); err != nil {
		return Identity{}, err
	}
	return id, nil
}

// DetectLocalIDs 从本机官方客户端读取 deviceId / installId。
// 找不到（未装客户端/其它机器）时返回空串，由 CredentialExtras 兜底。
func DetectLocalIDs() (deviceID, installID string) {
	for _, p := range localMetaPaths() {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var meta struct {
			DeviceID  string `json:"deviceId"`
			InstallID string `json:"installId"`
		}
		if json.Unmarshal(raw, &meta) != nil {
			continue
		}
		if deviceID == "" {
			deviceID = strings.TrimSpace(meta.DeviceID)
		}
		if installID == "" {
			installID = strings.TrimSpace(meta.InstallID)
		}
		if deviceID != "" && installID != "" {
			return deviceID, installID
		}
	}
	// 旧版/精简安装只有 desktop-device-id.json（没有 installId）；只补 deviceId，
	// installId 仍走「生成并持久化」路径。
	if deviceID != "" {
		return deviceID, installID
	}
	for _, p := range localDevicePaths() {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var doc struct {
			DeviceID string `json:"deviceId"`
		}
		if json.Unmarshal(raw, &doc) == nil && strings.TrimSpace(doc.DeviceID) != "" {
			return strings.TrimSpace(doc.DeviceID), installID
		}
	}
	return "", installID
}

func localBaseDirs() []string {
	var out []string
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out,
			filepath.Join(home, ".local", "share", "TeleAgent"),
			filepath.Join(home, "Library", "Application Support", "TeleAgent"),
		)
	}
	if appData := os.Getenv("APPDATA"); appData != "" {
		out = append(out, filepath.Join(appData, "TeleAgent"))
	}
	return out
}

func localMetaPaths() []string {
	var out []string
	for _, dir := range localBaseDirs() {
		out = append(out, filepath.Join(dir, "app-auth", "device-meta.json"))
	}
	return out
}

func localDevicePaths() []string {
	var out []string
	for _, dir := range localBaseDirs() {
		out = append(out, filepath.Join(dir, "desktop-device-id.json"))
	}
	return out
}

// CredentialExtras 构造要持久化到 auth.extra 的客户端标识：
// installId 缺失时生成一个并落盘（签名需要稳定值），deviceId 缺失就留空（不发头，
// 避免与官方客户端取值不一致触发 40105）。
func CredentialExtras() map[string]string {
	device, install := DetectLocalIDs()
	if install == "" {
		install = newUUID()
	}
	extra := map[string]string{
		ExtraInstallID:  install,
		ExtraAppVersion: DefaultAppVersion,
	}
	if device != "" {
		extra[ExtraDeviceID] = device
	}
	return extra
}

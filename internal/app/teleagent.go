package app

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wild-work/internal/auth"
	loginteleagent "wild-work/internal/login_teleagent"
	"wild-work/internal/provider"
	"wild-work/internal/teleagent"
)

// SubmitTeleAgentToken 提交用户从官方桌面端复制的 X-Token（浏览器登录的兜底入口）。
func (a *App) SubmitTeleAgentToken(token string) (string, error) {
	return a.saveTeleAgentToken(token, "粘贴 X-Token")
}

// completeTeleAgentLogin 浏览器登录捕获到 operationToken 后落成账号。
//
// 登录包只负责从 Cookie 捕获 token；身份解析、过期判断与 userCenter 校验
// 统一走 saveTeleAgentToken，和粘贴路径共用同一套落盘纪律。
func (a *App) completeTeleAgentLogin(r loginteleagent.Result) error {
	if strings.TrimSpace(r.Token) == "" {
		return fmt.Errorf("浏览器登录未捕获到 token")
	}
	_, err := a.saveTeleAgentToken(r.Token, "浏览器登录")
	return err
}

// saveTeleAgentToken 解析 JWT 取身份 → 调一次零成本用户中心探针 → 落盘 → 重载账号池。
//
// source 只用于日志区分入口（浏览器登录 / 粘贴 X-Token），不改变凭据形态。
//
// 落盘前把 install_id/device_id 写进 auth.extra：签名覆盖 installId，必须跨重启稳定；
// deviceId 与官方客户端不一致会触发风控 40105，故只抄本机 device-meta.json，读不到就不发。
func (a *App) saveTeleAgentToken(token, source string) (string, error) {
	tok := strings.TrimSpace(token)
	if tok == "" {
		return "", fmt.Errorf("token 不能为空")
	}
	id, err := teleagent.ParseIdentity(tok)
	if err != nil {
		return "", fmt.Errorf("token 格式不正确：%w", err)
	}
	if !id.ExpiresAt.IsZero() && !id.ExpiresAt.After(time.Now()) {
		return "", fmt.Errorf("token 已于 %s 过期，请重新登录或复制新 token",
			id.ExpiresAt.Format("2006-01-02 15:04:05"))
	}

	extras := teleagent.CredentialExtras()
	name := id.Nickname
	// 重贴凭据不冲掉用户手工改过的展示名（R137 同款纪律）；同时保住首次导入时
	// 生成的 installId，避免每次重贴都变成「新设备」。
	if existing, lerr := auth.LoadTeleAgentDir(a.cfg.AuthDir); lerr == nil {
		for _, e := range existing {
			if e.UID != id.UID {
				continue
			}
			if e.Nickname != "" {
				name = e.Nickname
			}
			if v := e.Extra[teleagent.ExtraInstallID]; v != "" {
				extras[teleagent.ExtraInstallID] = v
			}
			if extras[teleagent.ExtraDeviceID] == "" {
				if v := e.Extra[teleagent.ExtraDeviceID]; v != "" {
					extras[teleagent.ExtraDeviceID] = v
				}
			}
		}
	}
	if name == "" {
		tail := id.UID
		if len(tail) > 6 {
			tail = tail[len(tail)-6:]
		}
		name = "TeleAgent " + tail
	}

	_ = os.MkdirAll(a.cfg.AuthDir, 0o755)
	// UID 来自 token，可能含路径分隔符；文件名必须过滤（同名 UID 仍稳定）。
	// 无 exp 的 token 保持 0（= 不按过期处理），不能写成 time.Time 零值的负数。
	exp := id.ExpiresAt.Unix()
	if id.ExpiresAt.IsZero() {
		exp = 0
	}
	ca := &auth.Auth{
		Kind:        "teleagent",
		UID:         id.UID,
		Nickname:    name,
		AccessToken: tok,
		ExpiresAt:   exp,
		Extra:       extras,
		FilePath:    filepath.Join(a.cfg.AuthDir, "teleagent-"+sanitizeUID(id.UID)+".json"),
	}
	// 用户中心是只读 GET，零积分消耗、不改变上游任何状态。
	if _, err := teleagent.NewWithTimeout(30 * time.Second).Validate(ca); err != nil {
		return "", fmt.Errorf("验证 TeleAgent token 失败：%w", err)
	}
	if err := ca.SaveAtomic(); err != nil {
		return "", fmt.Errorf("保存 TeleAgent 凭据失败：%w", err)
	}
	log.Printf("teleagent 账号已添加（%s）uid=%s name=%s", source, id.UID, name)
	a.reloadAccounts()
	a.afterAccountAdded(provider.TeleAgent)
	return id.UID, nil
}

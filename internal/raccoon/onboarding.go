// onboarding.go 小浣熊新手任务：首次电脑端/手机端登录奖励的查询与领取。
//
// 上游契约（A2A 参考实现 Agent2Providers raccoon/onboarding.rs，2026-10 实测）：
// 小浣熊没有「任务表 + 逐项上报」的新手任务接口，新手福利是两条**各领一次**的
// 首次登录奖励，电脑端与手机端各有一条专属端点：
//
//	POST {主站}/api/web/desktop/v1/login/points/grant   桌面端身份头
//	POST {主站}/api/web/mobile/v1/login/points/grant    手机端身份头（app-android）
//	  头: Authorization: Bearer <token>（两端同一把，token 无平台绑定）
//	  → {code:0, data:{ granted: true|false, popup?:{ source, points, expire_at } }}
//
// 官方客户端每次启动/回前台都会打它；服务端对**首次**登录的账号发放一笔积分
// （名义各 3000，实际数额以响应 popup.points 为准），已发放过的账号返回
// granted=false（幂等，不重复加分）。两条端点互不共享额度：桌面端已领过的账号，
// 手机端那条照样能拿满（A2A 实测确认）。
//
// ── 「已领取」状态的真实性来源 ────────────────────────────────
// 上游没有「领没领过」的只读判定口。与 A2A 同口径：领取一步无论 granted 真假
// （两种都代表奖励已落定）都在**本地**落一条台账（auth 文件旁的独立 JSON，
// R143 同款：不塞 state 文件，避免 pool.saveLocked 整文件覆写把它抹掉），
// 此后查询恒报「已领取」。台账没落之前状态未知、如实显示「待领取」。
//
// ⚠️ 风控口径（AGENTS §0.1 / R32）：这两条端点是官方客户端启动即打的
// 「登录入账」接口，不是「模拟 App 登录去触发额度发放」——token 本来就是
// 官方登录签发的，身份头只决定走哪条端点（与 R148 的出站身份对齐同思路）。
package raccoon

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"
	"wild-work/internal/auth"
	"wild-work/internal/provider"
)

// timeNowUnix 台账时刻（独立小函数，方便测试注入）。
func timeNowUnix() int64 { return time.Now().Unix() }

// desktopPlatform 桌面端身份头平台值（与 A2A headers.rs 同表）。
func desktopPlatform() string {
	return "desktop-" + runtime.GOOS
}

// EpDesktopLoginGrant 首次电脑端登录奖励端点。
const EpDesktopLoginGrant = "/api/web/desktop/v1/login/points/grant"

// EpMobileLoginGrant 首次手机端登录奖励端点。
const EpMobileLoginGrant = "/api/web/mobile/v1/login/points/grant"

// OnboardingTaskKeyDesktop 桌面端首登奖励的任务 key。
const OnboardingTaskKeyDesktop = "desktop_login_grant"

// OnboardingTaskKeyMobile 手机端首登奖励的任务 key。
const OnboardingTaskKeyMobile = "mobile_login_grant"

// OnboardingTaskPoints 单条奖励的名义分值（实际以响应 popup.points 为准）。
const OnboardingTaskPoints = 3000

// raccoonOnboardingFile 新手任务结算台账文件名（data/ 目录，独立文件，
// 不进 state-raccoon.json —— pool.saveLocked 整文件覆写会抹掉非自有键，R143）。
const raccoonOnboardingFile = "onboarding-raccoon.json"

// OnboardingTaskRow 一条任务行（前端直接渲染）。
type OnboardingTaskRow struct {
	Key    string `json:"key"`
	Title  string `json:"title"`
	Points int64  `json:"points"`
	Done   bool   `json:"done"`
}

// OnboardingStatus 任务面板快照（形状对齐 Loomy 的任务响应）。
type OnboardingStatus struct {
	Tasks     []OnboardingTaskRow `json:"tasks"`
	Total     int64               `json:"total"`
	Unclaimed int                 `json:"unclaimed"`
}

var onboardingTasks = []struct {
	key      string
	title    string
	endpoint string
}{
	{OnboardingTaskKeyDesktop, "首次电脑端登录奖励", EpDesktopLoginGrant},
	{OnboardingTaskKeyMobile, "首次手机端登录奖励", EpMobileLoginGrant},
}

// onboardingLedger 单个账号的结算台账：{taskKey: unix 秒时刻}。
type onboardingLedger map[string]int64

// onboardingStore 台账文件的真实形状：**按 uid 分桶** —— 首登奖励是**每账号各一次**，
// 全局一份会把 A 号的领取记录错标到 B 号头上（2026-12-07 实测 bug：新号显示"已全部领取"）。
type onboardingStore map[string]onboardingLedger

// loadOnboardingStore 读台账（缺文件/坏 JSON → 空台账，不报错）。
// 兼容迁移：旧格式是全局一份 {taskKey: 时刻}——无法归属到具体账号（旧数据本身
// 就是因为这个 bug 写下的错误记录），直接丢弃，让各账号回到「待领取」的真实状态。
func loadOnboardingStore(dataDir string) onboardingStore {
	raw, err := os.ReadFile(filepath.Join(dataDir, raccoonOnboardingFile))
	if err != nil {
		return onboardingStore{}
	}
	var probe map[string]json.RawMessage
	if json.Unmarshal(raw, &probe) != nil {
		return onboardingStore{}
	}
	// 旧格式判据：顶层值是数字（{taskKey: 时刻}），而非对象（{uid: {…}}）。
	for _, v := range probe {
		if len(v) > 0 && v[0] != '{' {
			return onboardingStore{} // 旧格式：丢弃错误的全局记录
		}
		break
	}
	var store onboardingStore
	if json.Unmarshal(raw, &store) != nil {
		return onboardingStore{}
	}
	return store
}

// saveOnboardingStore 原子写台账。
func saveOnboardingStore(dataDir string, store onboardingStore) error {
	raw, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dataDir, raccoonOnboardingFile+".tmp")
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dataDir, raccoonOnboardingFile))
}

// OnboardingStatusOf 组装任务面板快照（只读本地台账，零上游请求）。
// uid 决定看哪一桶：台账是每账号独立的。
func OnboardingStatusOf(dataDir, uid string) OnboardingStatus {
	store := loadOnboardingStore(dataDir)
	led := store[uid]
	out := OnboardingStatus{Total: int64(len(onboardingTasks)) * OnboardingTaskPoints}
	for _, t := range onboardingTasks {
		out.Tasks = append(out.Tasks, OnboardingTaskRow{
			Key:    t.key,
			Title:  t.title,
			Points: OnboardingTaskPoints,
			Done:   led[t.key] > 0,
		})
		if led[t.key] <= 0 {
			out.Unclaimed++
		}
	}
	return out
}

// onboardingGrantResp /login/points/grant 的响应。
type onboardingGrantResp struct {
	Code int `json:"code"`
	Data struct {
		Granted bool `json:"granted"`
		Popup   *struct {
			Source string `json:"source"`
			Points int64  `json:"points"`
		} `json:"popup"`
	} `json:"data"`
}

// ClaimOnboardingTask 领取一条新手任务（幂等；granted=false 也算已落定）。
// 返回（本轮是否新入账, 入账分值, 任务行, error）。
func (c *Client) ClaimOnboardingTask(a *auth.Auth, taskKey, dataDir string) (bool, int64, OnboardingTaskRow, error) {
	var task struct {
		key, title, endpoint string
		mobile               bool
	}
	for _, t := range onboardingTasks {
		if t.key == taskKey {
			task = struct {
				key, title, endpoint string
				mobile               bool
			}{t.key, t.title, t.endpoint, t.key == OnboardingTaskKeyMobile}
			break
		}
	}
	if task.key == "" {
		return false, 0, OnboardingTaskRow{}, fmt.Errorf("未知的小浣熊新手任务: %s", taskKey)
	}

	store := loadOnboardingStore(dataDir)
	led := store[a.UID]
	if led == nil {
		led = onboardingLedger{} // 新账号首桶：nil map 不能直接写
	}
	if led[task.key] > 0 {
		return false, 0, OnboardingTaskRow{Key: task.key, Title: task.title, Points: OnboardingTaskPoints, Done: true}, nil
	}

	// 端点路径的/desktop|/mobile 段就是上游区分端的判据；身份头按 A2A 的实测形态：
	// 桌面端 raccoon-work + desktop-<os>（v1.1.5 是官方客户端快照版本）；
	// 手机端 app-android v1.0.3。两端认同一把 Bearer token。
	req, err := http.NewRequest(http.MethodPost, c.authBaseURL()+task.endpoint, nil)
	if err != nil {
		return false, 0, OnboardingTaskRow{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken(a))
	if task.mobile {
		req.Header.Set("X-Client-Platform", "app-android")
		req.Header.Set("X-Client-Version", "v1.0.3")
	} else {
		req.Header.Set("X-Client-Name", "raccoon-work")
		req.Header.Set("X-Client-Platform", desktopPlatform())
		req.Header.Set("X-Client-Version", "v1.1.5")
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return false, 0, OnboardingTaskRow{}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return false, 0, OnboardingTaskRow{}, &provider.Error{Kind: provider.ErrSessionDead, Status: resp.StatusCode, Msg: truncate(string(raw), 300)}
	}
	if resp.StatusCode != http.StatusOK {
		return false, 0, OnboardingTaskRow{}, fmt.Errorf("raccoon onboarding %s: HTTP %d (%s)", task.key, resp.StatusCode, truncate(string(raw), 200))
	}
	var out onboardingGrantResp
	if err := json.Unmarshal(raw, &out); err != nil {
		return false, 0, OnboardingTaskRow{}, fmt.Errorf("raccoon onboarding 响应解析失败: %w (%s)", err, truncate(string(raw), 200))
	}
	if out.Code != 0 {
		return false, 0, OnboardingTaskRow{}, fmt.Errorf("raccoon onboarding 业务错误 code=%d (%s)", out.Code, truncate(string(raw), 200))
	}

	// 无论 granted 真假（两种都代表奖励已落定——false 是「早已领过」），
	// 都落台账，此后查询恒报「已领取」（与 A2A 同口径）。
	led[task.key] = timeNowUnix()
	store[a.UID] = led
	if serr := saveOnboardingStore(dataDir, store); serr != nil {
		// 台账写失败不吞掉领取结果：奖励上游已结算，下次查询会再显示「待领取」，
		// 再点一次领取即幂等收敛（granted=false）。记日志，返回成功。
		log.Printf("raccoon onboarding: 台账写失败（下次查询会显示待领取，重试领取即收敛） key=%s err=%v", task.key, serr)
	}
	row := OnboardingTaskRow{Key: task.key, Title: task.title, Points: OnboardingTaskPoints, Done: true}
	points := int64(0)
	if out.Data.Granted {
		points = OnboardingTaskPoints
		if out.Data.Popup != nil && out.Data.Popup.Points > 0 {
			points = out.Data.Popup.Points
		}
		return true, points, row, nil
	}
	return false, 0, row, nil
}

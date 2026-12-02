package teleagent

import (
	"encoding/json"
	"net/url"
	"strings"

	"wild-work/internal/auth"
	"wild-work/internal/provider"
)

// checkDayTask 今日任务（实测 2026-11-30）：
//
//	{"activity_data":[{"action_text":"立即签到","action_status":"incomplete",
//	                    "action_type":"...","jump_url":".../checkTask?type=daily_login"}]}
//
// action_status：incomplete（可领）/ completed（已领）/ fixed（固定展示，不可领）。
type checkDayTask struct {
	Activities []struct {
		ActionText   string `json:"action_text"`
		ActionStatus string `json:"action_status"`
		ActionType   string `json:"action_type"`
		JumpURL      string `json:"jump_url"`
	} `json:"activity_data"`
}

// DailyCheckinReport 实现 provider.CheckinReporter。
//
// 三态判据全部来自**实测**：
//   - `completed` ⇒ 今日已领（幂等）；
//   - `incomplete` ⇒ GET jump_url 里的 checkTask（实测幂等，返回 `data: []`）⇒ 已领；
//   - 没有 daily_login 任务 ⇒ 今日无活动（可重试，可能是发奖窗口未到）。
//
// 金额恒为 0、只写文案：本渠道积分入账走 ledger 差分，再报 Amount 会重复记一笔 earn
// （modelscope 同款取舍）。
func (c *Client) DailyCheckinReport(a *auth.Auth) (provider.CheckinReport, error) {
	data, err := c.getData(a, CheckDayTaskPath+"?theme=light")
	if err != nil {
		return provider.CheckinReport{Status: provider.CheckinError}, err
	}
	var task checkDayTask
	if len(data) > 0 && string(data) != "null" {
		if err := json.Unmarshal(data, &task); err != nil {
			return provider.CheckinReport{Status: provider.CheckinError},
				&provider.Error{Kind: provider.ErrUpstream, Status: 200, Msg: "解析 checkDayTask 失败: " + err.Error()}
		}
	}
	for _, act := range task.Activities {
		if !isDailyLoginTask(act.JumpURL, act.ActionType) {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(act.ActionStatus)) {
		case "completed", "done", "received", "fixed":
			return provider.CheckinReport{Status: provider.CheckinAlready, Msg: "今日每日登录积分已领取"}, nil
		case "incomplete", "pending", "todo", "":
			path := claimPath(act.JumpURL)
			if path == "" {
				return provider.CheckinReport{Status: provider.CheckinNoCampaign, Msg: "活动未提供领取入口"}, nil
			}
			if _, err := c.getData(a, path); err != nil {
				return provider.CheckinReport{Status: provider.CheckinError}, err
			}
			return provider.CheckinReport{Status: provider.CheckinClaimed, Msg: "每日登录积分领取成功"}, nil
		default:
			return provider.CheckinReport{Status: provider.CheckinNoCampaign,
				Msg: "每日登录任务状态未知：" + act.ActionStatus}, nil
		}
	}
	return provider.CheckinReport{Status: provider.CheckinNoCampaign, Msg: "今日暂无每日登录积分活动"}, nil
}

// DailyCheckin 实现 provider.Upstream：调度器主路径走 DailyCheckinReport，
// 这里只保留接口兼容。
func (c *Client) DailyCheckin(a *auth.Auth) error {
	rep, err := c.DailyCheckinReport(a)
	if err != nil {
		return err
	}
	if rep.Status == provider.CheckinClaimed || rep.Status == provider.CheckinAlready {
		return nil
	}
	return &provider.Error{Kind: provider.ErrUpstream, Status: 200, Msg: rep.Msg}
}

func isDailyLoginTask(jump, actionType string) bool {
	if strings.Contains(jump, DailyLoginTaskType) {
		return true
	}
	t := strings.ToLower(actionType)
	return strings.Contains(t, "daily_login") || t == "login" || strings.Contains(t, "checkin")
}

// claimPath 从 jump_url 里取「本工具 base URL 之后」的路径。
func claimPath(jump string) string {
	jump = strings.TrimSpace(jump)
	if jump == "" {
		return ""
	}
	if strings.HasPrefix(jump, "http://") || strings.HasPrefix(jump, "https://") {
		u, err := url.Parse(jump)
		if err != nil {
			return ""
		}
		jump = u.RequestURI()
	}
	if !strings.HasPrefix(jump, "/") {
		jump = "/" + jump
	}
	if !strings.HasPrefix(jump, APIPrefix) {
		jump = APIPrefix + jump
	}
	return jump
}

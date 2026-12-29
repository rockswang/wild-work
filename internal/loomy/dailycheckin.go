// dailycheckin.go Loomy 工作区「每日积分签到」（2026-12-29 接入）。
//
// # 与宠物打工的关系（两个独立入口，不要合并理解）
//
//	每日积分签到  本文件：GET /api/workspace/auth/points-summary -> POST /api/workspace/points/daily-check-in
//	              2000 分/天（2026-12-29 实测，不在此硬编码），个人账号才有；
//	宠物每日打工  checkin.go：/api/v1/pet-work 快照 + rewards，0~1000 分/天，按官方客户端轮次分档。
//
// 两者业务日、状态、发放互不影响；一个账号可能同时拿到两份。故 DailyCheckinReport
// 会先领签到、再领宠物打工，把两份结果合并上报（见 checkin.go 的 mergeDailyReports）。
//
// # 为什么走工作区 API 而不是网关
//
// 签到的两个端点在官方客户端的 workspace API 上（loomy.xunfei.cn/api/workspace），
// 不在推理网关 loomyad.xunfei.cn/api/v1 下；信封也不同：
//
//	成功 {"success":true,"data":{...}}
//	失败 {"success":false,"code":"...","error":"..."}（或非 2xx）
//
// 鉴权仍是同一个会话的 token 头（不是 Authorization）。证据：2026-12-29 本机已安装的
// magpie 插件 opencode-cn-ai-auth 的 src/vendors/loomy/api.ts（workspaceRead /
// businessHeaders / fetchDailyCheckIn / claimDailyCheckIn）与 docs/vendors.md。
//
// # 状态机（照抄官方客户端语义，宁可少领也不假成功）
//
//	读状态失败                    -> 不领取（没有可信 businessDate），如实上报
//	summary 里没有 dailyCheckIn   -> 无此活动（个人账号才有），不发写请求
//	status=inactive               -> 活动未开启，不发写请求
//	status=claimed                -> 今日已领（金额为上游口径），不发写请求
//	status=available 且无日期      -> 不领取（不猜日期），如实上报
//	写请求回执 claimed 且同日      -> 领取成功（金额按回执 amount，其次状态 amount）
//	写请求 100002 / 401           -> 登录失效（ErrSessionDead，调度器自愈）
//	FREE_REWARD_VERIFICATION_REQUIRED -> 需要主窗口安全验证，如实提示，不重试
package loomy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"

	"wild-work/internal/auth"
	"wild-work/internal/provider"
)

// dailyCheckIn 工作区签到的当日状态（data.dailyCheckIn）。
type dailyCheckIn struct {
	Status       string `json:"status"` // available | claimed | inactive
	Amount       int64  `json:"amount"`
	BusinessDate string `json:"businessDate"`
}

// known 报告状态值是否在本包认识的三态内（未知状态值按「没有此活动」处理）。
func (d dailyCheckIn) known() bool {
	switch d.Status {
	case "available", "claimed", "inactive":
		return true
	}
	return false
}

// workspaceEnvelope 工作区信封。code 在失败时可能是字符串也可能是数字，故用 RawMessage。
type workspaceEnvelope struct {
	Success bool            `json:"success"`
	Code    json.RawMessage `json:"code"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// codeText 信封 code 的可读形态（去掉引号；缺失为 ""）。
func (e workspaceEnvelope) codeText() string {
	s := strings.Trim(strings.TrimSpace(string(e.Code)), `"`)
	return strings.TrimSpace(s)
}

// why 失败信封的可读原因（error 优先，其次 message）。
func (e workspaceEnvelope) why() string {
	if s := strings.TrimSpace(e.Error); s != "" {
		return s
	}
	return strings.TrimSpace(e.Message)
}

// dailyCheckInOf 从 summary 的 data 段取 dailyCheckIn。
// 返回 ok=false 表示该账号没有这个活动（字段缺失/不是对象/状态值未知）。
func dailyCheckInOf(data json.RawMessage) (dailyCheckIn, bool) {
	if len(data) == 0 {
		return dailyCheckIn{}, false
	}
	var wrapper struct {
		DailyCheckIn json.RawMessage `json:"dailyCheckIn"`
	}
	if err := json.Unmarshal(data, &wrapper); err != nil || len(wrapper.DailyCheckIn) == 0 {
		return dailyCheckIn{}, false
	}
	var d dailyCheckIn
	if err := json.Unmarshal(wrapper.DailyCheckIn, &d); err != nil || !d.known() {
		return dailyCheckIn{}, false
	}
	d.BusinessDate = strings.TrimSpace(d.BusinessDate)
	return d, true
}

// workspaceRequest 发一次工作区请求（只发 token 头，与官方客户端一致）。
func (c *Client) workspaceRequest(method, path string, a *auth.Auth, body []byte) (*http.Response, []byte, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, c.workspaceBaseURL()+path, rdr)
	if err != nil {
		return nil, nil, err
	}
	// 官方工作区请求头只有 Accept + token（businessHeaders），
	// 不带 Authorization / traceparent / loomy-version（那是推理网关的形态）。
	req.Header.Set("token", session(a))
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp, raw, rerr
}

// workspaceEnvelopeOf 解析工作区信封并做鉴权失效判定。
//
// 返回 (env, nil)：信封可读（成功与否看 env.Success）；
// 返回 (_, err)：这是登录失效或响应不可解析——调用方不得继续领。
func workspaceEnvelopeOf(status int, raw []byte) (workspaceEnvelope, error) {
	var env workspaceEnvelope
	body := string(raw)
	if k := businessErrKind(body); k == provider.ErrSessionDead {
		return env, &provider.Error{Kind: k, Status: status, Msg: truncate(body, 200)}
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return env, &provider.Error{Kind: provider.ErrSessionDead, Status: status, Msg: truncate(body, 200)}
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return env, fmt.Errorf("loomy workspace：响应不是 JSON（HTTP %d）：%s", status, truncate(body, 160))
	}
	if !env.Success {
		if code := env.codeText(); code == "100002" || code == "020002" {
			return env, &provider.Error{Kind: provider.ErrSessionDead, Status: status, Msg: truncate(body, 200)}
		}
		return env, nil
	}
	return env, nil
}

// fetchDailyCheckIn 读今日签到状态。
//
// ok=false 表示账号没有这个活动；err 非 nil 表示读失败（网络/信封/鉴权）。
// 两者都**不允许**发起领取：没有可信状态就不写。
func (c *Client) fetchDailyCheckIn(a *auth.Auth) (dailyCheckIn, bool, error) {
	resp, raw, err := c.workspaceRequest(http.MethodGet, EpPointsSummary, a, nil)
	if err != nil {
		return dailyCheckIn{}, false, fmt.Errorf("读每日签到状态失败：%w", err)
	}
	env, eerr := workspaceEnvelopeOf(resp.StatusCode, raw)
	if eerr != nil {
		return dailyCheckIn{}, false, eerr
	}
	if resp.StatusCode != http.StatusOK {
		return dailyCheckIn{}, false, fmt.Errorf("读每日签到状态失败 HTTP %d：%s", resp.StatusCode, truncate(string(raw), 160))
	}
	if !env.Success {
		return dailyCheckIn{}, false, fmt.Errorf("读每日签到状态被拒绝（业务码 %s）：%s",
			env.codeText(), truncate(env.why(), 160))
	}
	d, ok := dailyCheckInOf(env.Data)
	return d, ok, nil
}

// claimDailyCheckInState 发一次领取请求并校验回执。
func (c *Client) claimDailyCheckInState(a *auth.Auth, businessDate string) (dailyCheckIn, error) {
	body, _ := json.Marshal(map[string]string{"businessDate": businessDate})
	resp, raw, err := c.workspaceRequest(http.MethodPost, EpDailyCheckIn, a, body)
	if err != nil {
		return dailyCheckIn{}, fmt.Errorf("每日签到请求失败：%w", err)
	}
	env, eerr := workspaceEnvelopeOf(resp.StatusCode, raw)
	if eerr != nil {
		return dailyCheckIn{}, eerr
	}
	if !env.Success {
		if code := env.codeText(); code == "FREE_REWARD_VERIFICATION_REQUIRED" {
			return dailyCheckIn{}, errDailyCheckInVerification
		}
		return dailyCheckIn{}, fmt.Errorf("每日签到领取被拒绝（业务码 %s）：%s",
			env.codeText(), truncate(env.why(), 160))
	}
	if resp.StatusCode != http.StatusOK {
		return dailyCheckIn{}, fmt.Errorf("每日签到领取失败 HTTP %d：%s", resp.StatusCode, truncate(string(raw), 160))
	}
	return dailyCheckInReceipt(env.Data, businessDate)
}

// errDailyCheckInVerification 上游要求客户端安全验证（code=FREE_REWARD_VERIFICATION_REQUIRED）。
// 这不是可重试失败：重试只会再被拒一次，必须让用户去主窗口领。
var errDailyCheckInVerification = errors.New("每日签到需要完成安全验证，请在 Loomy 主窗口中领取")

// dailyCheckInReceipt 校验领取回执：必须 status=claimed 且业务日与请求一致。
func dailyCheckInReceipt(data json.RawMessage, businessDate string) (dailyCheckIn, error) {
	d, ok := dailyCheckInOf(data)
	if !ok {
		return dailyCheckIn{}, errCheckinShape("daily-check-in.dailyCheckIn", string(data))
	}
	if d.Status != "claimed" || d.BusinessDate != businessDate {
		return dailyCheckIn{}, fmt.Errorf("每日签到回执未确认（status=%s businessDate=%s，请求 %s）",
			d.Status, d.BusinessDate, businessDate)
	}
	return d, nil
}

// ClaimDailyCheckIn 领取今天的每日签到积分；读状态失败/无此活动/已领时**不发写请求**。
//
// 状态映射（provider.CheckinStatus）：
//
//	summary 无 dailyCheckIn / status=inactive -> CheckinNoCampaign（个人账号之外没有这个活动）
//	status=claimed                            -> CheckinAlready（Amount=上游口径金额）
//	available 且领取成功                       -> CheckinClaimed（Amount=本次发放额）
//	available 但缺 businessDate / 回执未确认    -> CheckinError（不得猜日期、不得假成功）
//	FREE_REWARD_VERIFICATION_REQUIRED         -> CheckinError（提示去主窗口，不重试）
//	100002 / 401                              -> *provider.Error{ErrSessionDead}
func (c *Client) ClaimDailyCheckIn(a *auth.Auth) (provider.CheckinReport, error) {
	uid := ""
	if a != nil {
		uid = a.UID
	}
	ret := func(st provider.CheckinStatus, amount int64, msg string, err error) (provider.CheckinReport, error) {
		log.Printf("loomy daily-checkin uid=%s status=%s amount=%d msg=%s err=%v",
			uid, st, amount, msg, err)
		return provider.CheckinReport{Status: st, Msg: msg, Amount: amount}, err
	}

	if session(a) == "" {
		return ret(provider.CheckinNoToken, 0, "账号缺少 session，无法领取每日签到（请重新登录或从本机客户端导入）", nil)
	}
	current, ok, err := c.fetchDailyCheckIn(a)
	if err != nil {
		return ret(provider.CheckinError, 0, "读每日签到状态失败，本轮跳过："+truncate(err.Error(), 120), err)
	}
	if !ok {
		return ret(provider.CheckinNoCampaign, 0, "该账号没有每日签到活动（个人账号才有；也可能尚未开放）", nil)
	}
	switch current.Status {
	case "inactive":
		return ret(provider.CheckinNoCampaign, 0, "每日签到活动当前未开启", nil)
	case "claimed":
		msg := "每日签到今日已领取"
		if current.Amount > 0 {
			msg = fmt.Sprintf("每日签到今日已领取（%d 分）", current.Amount)
		}
		return ret(provider.CheckinAlready, 0, msg, nil)
	}
	// available：业务日必须来自上游状态，不能用本机时钟猜。
	if current.BusinessDate == "" {
		return ret(provider.CheckinError, 0, "每日签到状态里没有 businessDate，本轮不领取",
			fmt.Errorf("loomy：每日签到 available 但缺 businessDate（不猜日期）"))
	}
	grant, cerr := c.claimDailyCheckInState(a, current.BusinessDate)
	if cerr != nil {
		if kerr := asSessionDead(cerr); kerr != nil {
			return ret(provider.CheckinError, 0, "session 已失效，待重新登录后重试", kerr)
		}
		if errors.Is(cerr, errDailyCheckInVerification) {
			return ret(provider.CheckinError, 0, cerr.Error(), cerr)
		}
		return ret(provider.CheckinError, 0, "每日签到领取失败："+truncate(cerr.Error(), 120), cerr)
	}
	points := grant.Amount
	if points <= 0 {
		points = current.Amount
	}
	msg := "每日签到成功"
	if points > 0 {
		msg = fmt.Sprintf("每日签到 +%d 分", points)
	}
	return ret(provider.CheckinClaimed, points, msg, nil)
}

// asSessionDead 把「带分类的登录失效」取出来；其它错误返回 nil。
func asSessionDead(err error) error {
	var pe *provider.Error
	if err != nil && errors.As(err, &pe) && pe.Kind == provider.ErrSessionDead {
		return pe
	}
	return nil
}

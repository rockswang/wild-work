package teleagent

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"wild-work/internal/auth"
	"wild-work/internal/provider"
)

type pointsDetail struct {
	PointsBalance flexFloat `json:"pointsBalance"`
	Groups        []struct {
		TypeName string       `json:"typeName"`
		Active   []pointsItem `json:"active"`
		Invalid  []pointsItem `json:"invalid"`
	} `json:"groups"`
}

type pointsItem struct {
	Name         string       `json:"name"`
	Status       string       `json:"status"`
	StatusName   string       `json:"statusName"`
	TotalQuota   flexFloat    `json:"totalQuota"`
	UsedQuota    flexFloat    `json:"usedQuota"`
	Balance      flexFloat    `json:"balance"`
	EffectiveEnd string       `json:"effectiveEnd"`
	IsExpired    bool         `json:"isExpired"`
	IsAggregated bool         `json:"isAggregated"`
	SubItems     []pointsItem `json:"subItems"`
}

// UserResource 实现 provider.Upstream：返回当前积分余额（整数四舍五入）。
// 面板的「积分」是本渠道唯一适用口径；`pointsBalance` 实测是小数（如 9291.12）。
func (c *Client) UserResource(a *auth.Auth) (int64, error) {
	d, err := c.fetchPointsDetail(a)
	if err != nil {
		return 0, err
	}
	return int64(math.Round(float64(d.PointsBalance))), nil
}

// UserResourceDetail 实现 provider.Upstream：把 `groups[].active[].subItems[]`
// 摊平成逐笔积分条目，带上各自 `effectiveEnd`（改成 RFC3339 +08:00，R105）。
//
// 三条不变量（R107 同款）：
//   - 同名条目（如多笔「每日登录积分」）合并成一条、不设 Key ⇒ 账本按 Name 聚回
//     一条，不会因为逐笔拆分产生假流水；
//   - 合并时余额/总额相加、到期取**最早**那笔 ⇒ 「每日类额度」终于有到期判据；
//   - `invalid` 组只作展示（InfoOnly=true），不参与余额小计与账本消耗。
func (c *Client) UserResourceDetail(a *auth.Auth) (int64, []provider.ResourceItem, error) {
	d, err := c.fetchPointsDetail(a)
	if err != nil {
		return 0, nil, err
	}
	active := map[string]*provider.ResourceItem{}
	invalid := map[string]*provider.ResourceItem{}
	for _, g := range d.Groups {
		collectPointsItems(g.Active, false, active)
		collectPointsItems(g.Invalid, true, invalid)
	}
	// 失效条目与同名有效条目**不能合并**：把过期余额加进可用包会虚增余量，
	// 让明细合计超过 pointsBalance。同名时给失效条目加后缀，仍保留展示。
	for name, it := range invalid {
		if _, ok := active[name]; ok {
			it.Name = name + "（已失效）"
			for n := 2; ; n++ {
				if _, ok := active[it.Name]; !ok {
					break
				}
				it.Name = fmt.Sprintf("%s（已失效%d）", name, n)
			}
		}
		active[it.Name] = it
	}
	items := make([]provider.ResourceItem, 0, len(active))
	for _, it := range active {
		items = append(items, *it)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].ExpireAt != items[j].ExpireAt {
			if items[i].ExpireAt == "" {
				return false
			}
			if items[j].ExpireAt == "" {
				return true
			}
			return items[i].ExpireAt < items[j].ExpireAt
		}
		return items[i].Name < items[j].Name
	})
	primary := int64(math.Round(float64(d.PointsBalance)))
	if primary <= 0 {
		for _, it := range items {
			if it.Usable && !it.InfoOnly {
				primary += it.Remain
			}
		}
	}
	return primary, items, nil
}

func (c *Client) fetchPointsDetail(a *auth.Auth) (*pointsDetail, error) {
	data, err := c.getData(a, PointsDetailPath)
	if err != nil {
		return nil, err
	}
	var d pointsDetail
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, &provider.Error{Kind: provider.ErrUpstream, Status: 200, Msg: "解析 points/detail 失败: " + err.Error()}
	}
	return &d, nil
}

// collectPointsItems 递归摊平（聚合条目只取叶子，避免父子重复计数）。
func collectPointsItems(items []pointsItem, invalid bool, merged map[string]*provider.ResourceItem) {
	for i := range items {
		it := items[i]
		if len(it.SubItems) > 0 {
			collectPointsItems(it.SubItems, invalid || it.IsExpired, merged)
			continue
		}
		if it.Balance == 0 && it.TotalQuota == 0 {
			continue
		}
		name := strings.TrimSpace(it.Name)
		if name == "" {
			name = "积分"
		}
		usable := !invalid && !it.IsExpired && it.Status != "invalid" && it.Status != "expired" && it.Balance > 0
		item := provider.ResourceItem{
			Name:     name,
			Total:    int64(math.Round(float64(it.TotalQuota))),
			Used:     int64(math.Round(float64(it.UsedQuota))),
			Remain:   int64(math.Round(float64(it.Balance))),
			ExpireAt: parseCreditExpire(it.EffectiveEnd),
			Usable:   usable,
			InfoOnly: !usable,
		}
		if invalid {
			// 契约：InfoOnly 条目同时置 Usable=true（只作展示，既不进小计，也不显示成
			// 「官方客户端专用」）。
			item.Usable, item.InfoOnly = true, true
		}
		if prev, ok := merged[name]; ok {
			prev.Total += item.Total
			prev.Used += item.Used
			prev.Remain += item.Remain
			prev.Usable = prev.Usable || item.Usable
			prev.InfoOnly = prev.InfoOnly && item.InfoOnly
			if prev.ExpireAt == "" || (item.ExpireAt != "" && item.ExpireAt < prev.ExpireAt) {
				prev.ExpireAt = item.ExpireAt
			}
			continue
		}
		copy := item
		merged[name] = &copy
	}
}

// parseCreditExpire 把上游 `2026-11-30 23:59:59`（UTC+8 墙钟）转成 RFC3339。
func parseCreditExpire(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02", time.RFC3339} {
		if t, err := time.ParseInLocation(layout, s, creditLoc); err == nil {
			return t.Format(time.RFC3339)
		}
	}
	return ""
}

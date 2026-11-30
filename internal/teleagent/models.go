package teleagent

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"wild-work/internal/auth"
	"wild-work/internal/provider"
)

// flexFloat 容忍上游把数字写成字符串（`"0.6"`）或 null。
type flexFloat float64

func (f *flexFloat) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), "\"")
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	*f = flexFloat(v)
	return nil
}

type modelOption struct {
	Model            string    `json:"model"`
	DisplayName      string    `json:"display_name"`
	CategoryName     string    `json:"category_name"`
	Description      string    `json:"description"`
	PointsMultiplier flexFloat `json:"points_multiplier"`
	Capabilities     struct {
		Input struct {
			Image bool `json:"image"`
		} `json:"input"`
	} `json:"capabilities"`
}

// 三个静态兜底模型：动态目录拉不到时仍能路由（R42 的「静态 ∪ 动态」并集）。
// 名称/倍率来自 2026-11-30 实测 `/api/v1/model-options`（证据层级=实测）。
var staticModels = []provider.ModelInfo{
	{ID: "chat-pro", Name: "智能"},
	{ID: "chat-flagship", Name: "旗舰"},
	{ID: "chat-flash", Name: "极速"},
}

// StaticModels 返回静态兜底目录（每次返回副本，调用方不得改动共享表）。
func StaticModels() []provider.ModelInfo {
	out := make([]provider.ModelInfo, len(staticModels))
	copy(out, staticModels)
	return out
}

// FetchModels 实现 provider.Upstream：动态目录优先，失败时退回（可能过期的）缓存，
// 再失败才报错。缓存与原错都用类型化错误（R79）。
func (c *Client) FetchModels(a *auth.Auth) ([]provider.ModelInfo, error) {
	infos, _, err := c.catalog(a)
	if err != nil {
		return nil, err
	}
	out := make([]provider.ModelInfo, len(infos))
	copy(out, infos)
	return out, nil
}

// FetchModelPricing 实现 provider.Upstream：倍率就是上游 `points_multiplier`
// （实测 chat-pro=0.6 / chat-flagship=1.0 / chat-flash=0.2），Explicit=true。
func (c *Client) FetchModelPricing(a *auth.Auth) ([]provider.ModelPricing, error) {
	_, pricing, err := c.catalog(a)
	if err != nil {
		return nil, err
	}
	out := make([]provider.ModelPricing, len(pricing))
	copy(out, pricing)
	return out, nil
}

func (c *Client) catalog(a *auth.Auth) ([]provider.ModelInfo, []provider.ModelPricing, error) {
	c.mu.Lock()
	if len(c.models) > 0 && time.Since(c.modelAt) < modelsTTL {
		infos := append([]provider.ModelInfo(nil), c.models...)
		pricing := append([]provider.ModelPricing(nil), c.pricing...)
		c.mu.Unlock()
		return infos, pricing, nil
	}
	c.mu.Unlock()

	data, err := c.getData(a, ModelOptionsPath+"?language=zh-CN")
	if err != nil {
		// 上游抖动时宁可给旧目录，也不要把模型面清空（费率页/路由都靠它）。
		c.mu.Lock()
		defer c.mu.Unlock()
		if len(c.models) > 0 {
			return append([]provider.ModelInfo(nil), c.models...), append([]provider.ModelPricing(nil), c.pricing...), nil
		}
		return nil, nil, err
	}
	options, perr := parseModelOptions(data)
	if perr != nil {
		return nil, nil, perr
	}
	infos := make([]provider.ModelInfo, 0, len(options))
	pricing := make([]provider.ModelPricing, 0, len(options))
	for _, o := range options {
		if strings.TrimSpace(o.Model) == "" {
			continue
		}
		name := strings.TrimSpace(o.DisplayName)
		if name == "" {
			name = o.Model
		}
		if cat := strings.TrimSpace(o.CategoryName); cat != "" {
			name += "（" + cat + "）"
		}
		infos = append(infos, provider.ModelInfo{
			ID:             o.Model,
			Name:           name,
			SupportsImages: o.Capabilities.Input.Image,
		})
		mult := float64(o.PointsMultiplier)
		note := strings.TrimSpace(o.Description)
		if note == "" {
			note = fmt.Sprintf("上游积分倍率 ×%g", mult)
		}
		explicit := true
		pricing = append(pricing, provider.ModelPricing{
			Model:    o.Model,
			Channel:  KindName,
			Rate:     mult,
			Note:     note,
			Explicit: &explicit,
		})
	}
	if len(infos) == 0 {
		return nil, nil, fmt.Errorf("teleagent: model-options 返回空目录")
	}

	c.mu.Lock()
	c.models = infos
	c.pricing = pricing
	c.modelAt = time.Now()
	c.mu.Unlock()
	return append([]provider.ModelInfo(nil), infos...), append([]provider.ModelPricing(nil), pricing...), nil
}

func parseModelOptions(data json.RawMessage) ([]modelOption, error) {
	if len(data) == 0 || string(data) == "null" {
		return nil, fmt.Errorf("teleagent: model-options 无数据")
	}
	var wrapped struct {
		Models []modelOption `json:"models"`
	}
	if err := json.Unmarshal(data, &wrapped); err == nil && wrapped.Models != nil {
		return wrapped.Models, nil
	}
	var arr []modelOption
	if err := json.Unmarshal(data, &arr); err != nil {
		return nil, fmt.Errorf("teleagent: 解析 model-options 失败: %w", err)
	}
	return arr, nil
}

// knownModel 本地模型校验：静态表 ∪ 已拉到的动态目录（R42）。
// 目录尚未拉到时不放行任意模型——本上游对未知 model **不报错**（实测：
// `model=no-such-model` 会被静默路由到默认后端并照常计费），fail-open 等于
// 让拼错的模型名悄悄烧积分。
func (c *Client) knownModel(id string) bool {
	for _, m := range staticModels {
		if m.ID == id {
			return true
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, m := range c.models {
		if m.ID == id {
			return true
		}
	}
	return false
}

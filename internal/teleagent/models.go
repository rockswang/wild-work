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

// 2026-12-01 用户另一窗口实测（单账号探针，非本机重复压测）：
//   - 三个 chat-* 的 prompt 85,375 均通过，400K 声明明显小于真实窗口；
//   - chat-pro / chat-flagship 的 max_tokens 393,217 被接受，取 384K 边界 393,216；
//   - chat-flash 的 max_tokens 131,072 是硬上限（131,073 被拒 1210）；
//   - xing4.1-preview 未压测，沿用官方声明 1M / 128K。
//
// `/api/v1/model-options` 不下发 context/output，所以这里写死探测值，
// 并用 ContextFromProbe 标记来源（不冒充本次接口返回，也不冒充面板手填）。
// max output 取「API 实测可接受值」，不取模型侧理论值（如 chat-pro 的 ~944K）：
// 宁可少报，避免客户端按理论值请求后被上游截断/拒绝。
type modelCaps struct {
	contextWindow int64
	maxTokens     int64
}

var probedCaps = map[string]modelCaps{
	"chat-pro":        {1_000_000, 393_216},
	"chat-flagship":   {1_000_000, 393_216},
	"chat-flash":      {1_000_000, 131_072},
	"xing4.1-preview": {1_024_000, 128_000},
}

func withProbedCaps(mi provider.ModelInfo) provider.ModelInfo {
	if mi.ContextWindow != 0 || mi.MaxTokens != 0 {
		return mi
	}
	caps, ok := probedCaps[mi.ID]
	if !ok {
		return mi
	}
	mi.ContextWindow = caps.contextWindow
	mi.MaxTokens = caps.maxTokens
	mi.ContextFromProbe = true
	return mi
}

// 三个静态兜底模型：动态目录拉不到时仍能路由（R42 的「静态 ∪ 动态」并集）。
// 名称/倍率来自 2026-11-30 实测 `/api/v1/model-options`（证据层级=实测）；
// 上下文/最大输出来自 2026-12-01 边界探测（见 probedCaps 注释）。
var staticModels = []provider.ModelInfo{
	withProbedCaps(provider.ModelInfo{ID: "chat-pro", Name: "智能"}),
	withProbedCaps(provider.ModelInfo{ID: "chat-flagship", Name: "旗舰"}),
	withProbedCaps(provider.ModelInfo{ID: "chat-flash", Name: "极速"}),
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
		infos = append(infos, withProbedCaps(provider.ModelInfo{
			ID:             o.Model,
			Name:           name,
			SupportsImages: o.Capabilities.Input.Image,
		}))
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

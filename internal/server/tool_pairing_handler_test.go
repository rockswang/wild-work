package server

// R179：悬空 tool_call 修补在**真实 handler 路径**上的行为。
//
// 修补本体（FIFO 配对判据）的用例在 internal/upstream/tool_pair_repair_test.go；
// 本文件只锁 server 侧的接线语义：
//   - 开关打开：残缺历史在转发给上游之前被修补（上游收到的体已是完整配对）；
//   - 开关关闭：字节级原样转发（用户显式关掉就必须真的什么都没做）；
//   - 热更新：SetRepairToolPairing 之后下一个请求即按新值，不需要重启；
//   - 干净历史：转发体与原请求语义等价（不因修补引入额外字段/丢字段）。

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"wild-work/internal/auth"
	"wild-work/internal/pool"
	"wild-work/internal/provider"
)

// pairFakeUp 记录上游实际收到的请求体。
type pairFakeUp struct {
	mu   sync.Mutex
	body string
}

func (u *pairFakeUp) RefreshToken(*auth.Auth) error { return nil }

func (u *pairFakeUp) ChatStream(_ *auth.Auth, body []byte) (io.ReadCloser, int, []byte, error) {
	u.mu.Lock()
	u.body = string(body)
	u.mu.Unlock()
	return io.NopCloser(strings.NewReader("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n")),
		http.StatusOK, nil, nil
}

func (u *pairFakeUp) FetchModels(*auth.Auth) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "m"}}, nil
}
func (u *pairFakeUp) FetchModelPricing(*auth.Auth) ([]provider.ModelPricing, error) { return nil, nil }
func (u *pairFakeUp) UserResource(*auth.Auth) (int64, error)                        { return 0, nil }
func (u *pairFakeUp) UserResourceDetail(*auth.Auth) (int64, []provider.ResourceItem, error) {
	return 0, nil, nil
}
func (u *pairFakeUp) DailyCheckin(*auth.Auth) error { return nil }
func (u *pairFakeUp) Classify(status int, _ string) provider.ErrKind {
	if status == http.StatusOK {
		return provider.ErrNone
	}
	return provider.ErrPassthrough
}
func (u *pairFakeUp) Stream(w http.ResponseWriter, r io.Reader, _ string) (map[string]any, error) {
	_, _ = io.Copy(io.Discard, r)
	_, err := w.Write([]byte("data: [DONE]\n\n"))
	return nil, err
}
func (u *pairFakeUp) Aggregate(r io.Reader, _ string) (map[string]any, error) {
	_, _ = io.Copy(io.Discard, r)
	return map[string]any{"choices": []any{}}, nil
}

func (u *pairFakeUp) gotBody() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.body
}

// newPairTestHandler 用 workbuddy 渠道（多账号、非单账号）搭一个最小 handler。
func newPairTestHandler(t *testing.T, repair bool) (*Handler, *pairFakeUp) {
	t.Helper()
	p := pool.New(t.TempDir() + "/state-workbuddy.json")
	p.Add(&auth.Auth{
		Kind:        provider.WorkBuddy.String(),
		AccessToken: "fake-token",
		ExpiresAt:   4102444800, // 远期：不触发 refresh
		UID:         "pair-test-uid",
	})
	up := &pairFakeUp{}
	h := NewHandler(Config{
		Runtimes: map[provider.Kind]*Runtime{
			provider.WorkBuddy: {Kind: provider.WorkBuddy, Pool: p, Upstream: up,
				StaticModels: []provider.ModelInfo{{ID: "m"}}},
		},
		HardCooldown:      60_000_000_000,
		SoftCooldown:      60_000_000_000,
		ErrThreshold:      3,
		ErrCooldown:       60_000_000_000,
		RepairToolPairing: repair,
	})
	return h, up
}

// danglingBody 一段带悬空 tool_call 的历史（声明了 call_X 但没有结果）。
const danglingBody = `{"model":"workbuddy/m","stream":true,"temperature":0.3,"messages":[` +
	`{"role":"user","content":"hi"},` +
	`{"role":"assistant","tool_calls":[{"id":"call_X","type":"function","function":{"name":"f","arguments":"{}"}}]}]}`

// doChat 发一次真实 HTTP 请求（非流式聚合路径最简单，走的仍是同一段修补代码）。
func doPairChat(t *testing.T, h *Handler, body string) {
	t.Helper()
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, err := http.Post(srv.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("请求失败：%v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d body=%s", resp.StatusCode, raw)
	}
}

// TestRepairToolPairingOnHandlerPath 开关打开：残缺历史在转发前被修补，
// 且修补只动 messages（temperature 等其它字段必须原样保留）。
func TestRepairToolPairingOnHandlerPath(t *testing.T) {
	h, up := newPairTestHandler(t, true)
	doPairChat(t, h, danglingBody)

	var got struct {
		Temperature float64 `json:"temperature"`
		Messages    []struct {
			Role       string `json:"role"`
			ToolCallID string `json:"tool_call_id"`
			Content    string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(up.gotBody()), &got); err != nil {
		t.Fatalf("上游收到的体不是合法 JSON：%v\n%s", err, up.gotBody())
	}
	if len(got.Messages) != 3 {
		t.Fatalf("上游收到 %d 条消息，期望 3（原 2 条 + 1 条合成结果）：%s", len(got.Messages), up.gotBody())
	}
	if last := got.Messages[2]; last.Role != "tool" || last.ToolCallID != "call_X" || !strings.Contains(last.Content, "上游中断") {
		t.Fatalf("上游收到的合成结果不对：%+v", last)
	}
	if got.Temperature != 0.3 {
		t.Fatalf("temperature 被改动：%v", got.Temperature)
	}
}

// TestRepairToolPairingOffPassesRawBody 开关关闭：字节级原样转发（不得有任何修补）。
func TestRepairToolPairingOffPassesRawBody(t *testing.T) {
	h, up := newPairTestHandler(t, false)
	doPairChat(t, h, danglingBody)
	if !strings.Contains(up.gotBody(), "call_X") || strings.Contains(up.gotBody(), "上游中断") {
		t.Fatalf("关闭开关后仍发生了修补（不该出现合成结果）：%s", up.gotBody())
	}
	var got struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal([]byte(up.gotBody()), &got); err != nil {
		t.Fatalf("上游收到的体不是合法 JSON：%v", err)
	}
	if len(got.Messages) != 2 {
		t.Fatalf("关闭开关后消息条数被改动：%d，期望 2", len(got.Messages))
	}
}

// TestRepairToolPairingHotReload 面板保存后热生效：同一个 handler 先关后开，
// 第二个请求即按新值修补（不必重启进程）。
func TestRepairToolPairingHotReload(t *testing.T) {
	h, up := newPairTestHandler(t, false)

	doPairChat(t, h, danglingBody)
	if n := countMsgs(t, up.gotBody()); n != 2 {
		t.Fatalf("关闭态下消息条数=%d，期望 2", n)
	}

	h.SetRepairToolPairing(true) // 面板保存 → main.go 推给内层 handler
	doPairChat(t, h, danglingBody)
	if n := countMsgs(t, up.gotBody()); n != 3 {
		t.Fatalf("开启后消息条数=%d，期望 3（应已热生效）", n)
	}

	h.SetRepairToolPairing(false)
	doPairChat(t, h, danglingBody)
	if n := countMsgs(t, up.gotBody()); n != 2 {
		t.Fatalf("再次关闭后消息条数=%d，期望 2（热关闭也必须生效）", n)
	}
}

func countMsgs(t *testing.T, body string) int {
	t.Helper()
	var got struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("上游收到的体不是合法 JSON：%v\n%s", err, body)
	}
	return len(got.Messages)
}

// TestRepairToolPairingCleanBodyUntouched 干净历史：消息条数与 tool 配对不变。
func TestRepairToolPairingCleanBodyUntouched(t *testing.T) {
	h, up := newPairTestHandler(t, true)
	clean := `{"model":"workbuddy/m","messages":[{"role":"user","content":"hi"},` +
		`{"role":"assistant","tool_calls":[{"id":"call_A","type":"function","function":{"name":"f","arguments":"{}"}}]},` +
		`{"role":"tool","tool_call_id":"call_A","content":"ok"}]}`
	doPairChat(t, h, clean)
	got := up.gotBody()
	if n := countMsgs(t, got); n != 3 {
		t.Fatalf("干净历史被改动：消息条数=%d，期望 3", n)
	}
	if strings.Contains(got, "上游中断") {
		t.Fatalf("干净历史被塞了合成结果：%s", got)
	}
}

// TestRepairToolPairingSkipsToolFreeBody 无工具流量的请求走快筛、不解析：
// 大体积纯文本请求体必须原样到达上游（内容一字不差）。
func TestRepairToolPairingSkipsToolFreeBody(t *testing.T) {
	h, up := newPairTestHandler(t, true)
	big := strings.Repeat("上下文内容。", 20000) // ≈ 120KB
	body := `{"model":"workbuddy/m","messages":[{"role":"user","content":"` + big + `"}]}`
	doPairChat(t, h, body)
	if !strings.Contains(up.gotBody(), big) {
		t.Fatal("大体积纯文本请求体在转发过程中被破坏")
	}
}

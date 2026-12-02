package upstream

// R179：悬空 tool_call 修补的全量用例（FIFO 顺序感知判据）。
//
// 与 tool_pairing_test.go 的分工：那边锁死 repack/cleanup 两个兜底函数的语义，
// 这里锁死 RepairToolPairing 这一份真源——server 层转发前与 PrepareBody 都只认它。

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func mustJSONT(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func msgsBodyT(t *testing.T, msgs ...map[string]any) []byte {
	t.Helper()
	return mustJSONT(t, map[string]any{"model": "m", "messages": msgs})
}

func tcalls(ids ...string) []any {
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, map[string]any{
			"id":       id,
			"type":     "function",
			"function": map[string]any{"name": "f_" + id, "arguments": "{}"},
		})
	}
	return out
}

type outMsg struct {
	Role       string `json:"role"`
	ToolCallID string `json:"tool_call_id"`
	Content    string `json:"content"`
}

func decodeMsgs(t *testing.T, body []byte) []outMsg {
	t.Helper()
	var out struct {
		Messages []outMsg `json:"messages"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("unmarshal repaired body: %v\n%s", err, body)
	}
	return out.Messages
}

// 悬空：assistant 声明两个调用但只有 A 有结果 ⇒ 补合成 B，且插在连续 tool 段末尾。
func TestRepairDanglingToolCall(t *testing.T) {
	body := msgsBodyT(t,
		map[string]any{"role": "user", "content": "hi"},
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_A", "call_B")},
		map[string]any{"role": "tool", "tool_call_id": "call_A", "content": "ok"},
	)
	fixed, changed, nd, no, _ := RepairToolPairing(body)
	if !changed || nd != 1 || no != 0 {
		t.Fatalf("changed=%v dangling=%d orphan=%d, want true/1/0", changed, nd, no)
	}
	msgs := decodeMsgs(t, fixed)
	if len(msgs) != 4 {
		t.Fatalf("messages=%d, want 4", len(msgs))
	}
	if last := msgs[3]; last.Role != "tool" || last.ToolCallID != "call_B" || !strings.Contains(last.Content, "上游中断") {
		t.Fatalf("synthetic tool msg wrong: %+v", last)
	}
}

// 悬空且无任何结果 ⇒ 紧随 assistant 插入。
func TestRepairDanglingNoResults(t *testing.T) {
	body := msgsBodyT(t,
		map[string]any{"role": "user", "content": "hi"},
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_X")},
	)
	fixed, _, nd, no, _ := RepairToolPairing(body)
	if nd != 1 || no != 0 {
		t.Fatalf("dangling=%d orphan=%d, want 1/0", nd, no)
	}
	msgs := decodeMsgs(t, fixed)
	if len(msgs) != 3 || msgs[2].ToolCallID != "call_X" {
		t.Fatalf("insert position wrong: %+v", msgs)
	}
}

// 孤儿：结果 id 从未被声明 ⇒ 删除。
func TestRepairOrphanToolResult(t *testing.T) {
	body := msgsBodyT(t,
		map[string]any{"role": "user", "content": "hi"},
		map[string]any{"role": "tool", "tool_call_id": "call_ghost", "content": "stale"},
	)
	fixed, _, nd, no, _ := RepairToolPairing(body)
	if nd != 0 || no != 1 {
		t.Fatalf("dangling=%d orphan=%d, want 0/1", nd, no)
	}
	if msgs := decodeMsgs(t, fixed); len(msgs) != 1 {
		t.Fatalf("orphan not removed: %+v", msgs)
	}
}

// 配对完整 ⇒ 字节级原样返回（零开销路径）。
func TestRepairCleanPairingUntouched(t *testing.T) {
	body := msgsBodyT(t,
		map[string]any{"role": "user", "content": "hi"},
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_A")},
		map[string]any{"role": "tool", "tool_call_id": "call_A", "content": "ok"},
		map[string]any{"role": "assistant", "content": "done"},
	)
	fixed, changed, nd, no, mv := RepairToolPairing(body)
	if changed || nd != 0 || no != 0 || mv != 0 {
		t.Fatalf("clean body changed: changed=%v %d/%d/%d", changed, nd, no, mv)
	}
	if !bytes.Equal(fixed, body) {
		t.Fatalf("clean body modified:\norig=%s\nfixed=%s", body, fixed)
	}
}

// 历史中段悬空：合成结果插在其 assistant 之后、后续消息之前，顺序不乱。
func TestRepairMidHistoryDangling(t *testing.T) {
	body := msgsBodyT(t,
		map[string]any{"role": "user", "content": "q1"},
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_M")},
		map[string]any{"role": "user", "content": "q2"},
	)
	fixed, _, nd, _, _ := RepairToolPairing(body)
	if nd != 1 {
		t.Fatalf("dangling=%d, want 1", nd)
	}
	msgs := decodeMsgs(t, fixed)
	if len(msgs) != 4 {
		t.Fatalf("messages=%d, want 4", len(msgs))
	}
	if msgs[2].ToolCallID != "call_M" || msgs[3].Role != "user" {
		t.Fatalf("order wrong: %+v", msgs)
	}
}

// 同一 id 重复结果：首个配对，其余按孤儿删除。
func TestRepairDuplicateToolResult(t *testing.T) {
	body := msgsBodyT(t,
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_A")},
		map[string]any{"role": "tool", "tool_call_id": "call_A", "content": "first"},
		map[string]any{"role": "tool", "tool_call_id": "call_A", "content": "dup"},
	)
	_, _, nd, no, _ := RepairToolPairing(body)
	if nd != 0 || no != 1 {
		t.Fatalf("dangling=%d orphan=%d, want 0/1", nd, no)
	}
}

// 同一 id 被两条 assistant 重复声明（断流重试把消息记重），结果只有一份
// ⇒ 第二处声明为悬空，补合成结果（集合口径会漏检此形态，FIFO 才修得了）。
func TestRepairDuplicateDeclaration(t *testing.T) {
	body := msgsBodyT(t,
		map[string]any{"role": "user", "content": "q1"},
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_A")},
		map[string]any{"role": "tool", "tool_call_id": "call_A", "content": "ok"},
		map[string]any{"role": "assistant", "content": "跟进"},
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_A")},
		map[string]any{"role": "user", "content": "q2"},
	)
	fixed, _, nd, no, _ := RepairToolPairing(body)
	if nd != 1 || no != 0 {
		t.Fatalf("dangling=%d orphan=%d, want 1/0", nd, no)
	}
	msgs := decodeMsgs(t, fixed)
	if len(msgs) != 7 {
		t.Fatalf("messages=%d, want 7", len(msgs))
	}
	if msgs[5].ToolCallID != "call_A" || msgs[6].Role != "user" {
		t.Fatalf("insert position wrong: %+v", msgs)
	}
}

// 结果出现在声明之前（乱序历史）⇒ 按孤儿删除，声明仍悬空补合成结果。
func TestRepairResultBeforeDeclaration(t *testing.T) {
	body := msgsBodyT(t,
		map[string]any{"role": "tool", "tool_call_id": "call_A", "content": "early"},
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_A")},
	)
	_, _, nd, no, _ := RepairToolPairing(body)
	if nd != 1 || no != 1 {
		t.Fatalf("dangling=%d orphan=%d, want 1/1", nd, no)
	}
}

// 结果被排队输入的 user 消息与 assistant 隔开（实锤形态：workbuddy 11148）
// ⇒ 重排：结果按声明顺序紧跟 assistant，user 消息移到结果块之后。
func TestRepairInterleavedUserMessage(t *testing.T) {
	body := msgsBodyT(t,
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_A", "call_B")},
		map[string]any{"role": "user", "content": "插队"},
		map[string]any{"role": "tool", "tool_call_id": "call_A", "content": "ra"},
		map[string]any{"role": "tool", "tool_call_id": "call_B", "content": "rb"},
	)
	fixed, _, nd, no, mv := RepairToolPairing(body)
	if nd != 0 || no != 0 || mv != 2 {
		t.Fatalf("nd=%d no=%d moved=%d, want 0/0/2", nd, no, mv)
	}
	msgs := decodeMsgs(t, fixed)
	if len(msgs) != 4 || msgs[0].Role != "assistant" ||
		msgs[1].ToolCallID != "call_A" || msgs[2].ToolCallID != "call_B" || msgs[3].Role != "user" {
		t.Fatalf("order wrong: %+v", msgs)
	}
}

// 修补只动 messages，请求体的其它字段（tools/stream/temperature）必须原样保留——
// 否则一次修补会连客户端的能力声明一起丢掉。
func TestRepairKeepsOtherFields(t *testing.T) {
	body := mustJSONT(t, map[string]any{
		"model":       "workbuddy/glm-5.2",
		"stream":      true,
		"temperature": 0.7,
		"tools":       []any{map[string]any{"type": "function", "function": map[string]any{"name": "f"}}},
		"messages": []any{
			map[string]any{"role": "user", "content": "hi"},
			map[string]any{"role": "assistant", "tool_calls": tcalls("call_A")},
		},
	})
	fixed, changed, nd, _, _ := RepairToolPairing(body)
	if !changed || nd != 1 {
		t.Fatalf("changed=%v dangling=%d, want true/1", changed, nd)
	}
	var got struct {
		Model       string           `json:"model"`
		Stream      bool             `json:"stream"`
		Temperature float64          `json:"temperature"`
		Tools       []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(fixed, &got); err != nil {
		t.Fatalf("repaired body invalid: %v", err)
	}
	if got.Model != "workbuddy/glm-5.2" || !got.Stream || got.Temperature != 0.7 || len(got.Tools) != 1 {
		t.Fatalf("other fields lost: %+v", got)
	}
}

// 非 JSON / 无 messages / 单条消息解析失败 ⇒ 一律原样放行（修补绝不是新的故障点）。
func TestRepairMalformedPassesThrough(t *testing.T) {
	for _, body := range [][]byte{
		[]byte(`not json at all`),
		[]byte(`{"model":"m"}`),
		[]byte(`{"messages":[]}`),
		[]byte(`{"messages":[{"role":"assistant","tool_calls":"not-an-array"}]}`),
	} {
		fixed, changed, nd, no, mv := RepairToolPairing(body)
		if changed || nd != 0 || no != 0 || mv != 0 {
			t.Fatalf("malformed body touched: %s → changed=%v %d/%d/%d", body, changed, nd, no, mv)
		}
		if !bytes.Equal(fixed, body) {
			t.Fatalf("malformed body modified: %s → %s", body, fixed)
		}
	}
}

// MeasureToolPairing 与 RepairToolPairing 必须给出同一组计数（同一份判据）。
func TestMeasureMatchesRepair(t *testing.T) {
	body := msgsBodyT(t,
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_A", "call_B")},
		map[string]any{"role": "user", "content": "插队"},
		map[string]any{"role": "tool", "tool_call_id": "call_A", "content": "ra"},
		map[string]any{"role": "tool", "tool_call_id": "call_ghost", "content": "orphan"},
	)
	md, mo, mm := MeasureToolPairing(body)
	_, _, rd, ro, rm := RepairToolPairing(body)
	if md != rd || mo != ro || mm != rm {
		t.Fatalf("measure %d/%d/%d != repair %d/%d/%d", md, mo, mm, rd, ro, rm)
	}
}

// QuickToolPairing 预筛：无 tool 流量的体必须判 false（省掉整包解析）；
// 含 tool 关键字的体判 true（宁可多解析一次，也不能漏修补）。
func TestQuickToolPairingPrefilter(t *testing.T) {
	noTool := msgsBodyT(t, map[string]any{"role": "user", "content": "纯聊天"})
	if QuickToolPairing(noTool) {
		t.Fatal("plain body should skip repair")
	}
	withCall := msgsBodyT(t, map[string]any{"role": "assistant", "tool_calls": tcalls("c1")})
	if !QuickToolPairing(withCall) {
		t.Fatal("tool_calls body must not be skipped")
	}
	withResult := msgsBodyT(t, map[string]any{"role": "tool", "tool_call_id": "c1", "content": "ok"})
	if !QuickToolPairing(withResult) {
		t.Fatal("tool_call_id body must not be skipped")
	}
}

// 大体积无工具请求：预筛必须挡掉，且 RepairToolPairing 本身对干净体零改动。
// （性能护栏：R114 场景下单请求可达数十 MiB，不能每轮都全量反序列化两遍。）
func TestQuickToolPairingLargeCleanBody(t *testing.T) {
	big := strings.Repeat("这是一段很长的上下文内容。", 60000) // ≈ 780KB 文本
	body := msgsBodyT(t,
		map[string]any{"role": "user", "content": big},
		map[string]any{"role": "assistant", "content": "ok"},
	)
	if QuickToolPairing(body) {
		t.Fatal("large clean body must skip repair")
	}
}

// 串联一致性：server 层修补过的体再进 PrepareBody（渠道侧兜底）必须零改动。
// 两条路径共用同一份判据，若哪天判据分叉，这里会红——修补过的体被二次改动
// 意味着「今天修好的会话，明天可能被另一层改坏」。
func TestRepairThenPrepareBodyIsIdempotent(t *testing.T) {
	raw := `{"model":"m","messages":[` +
		`{"role":"user","content":"hi"},` +
		`{"role":"assistant","tool_calls":[{"id":"call_A","type":"function","function":{"name":"f","arguments":"{}"}}]},` +
		`{"role":"user","content":"插队"},` +
		`{"role":"tool","tool_call_id":"call_ghost","content":"orphan"}]}`
	fixed, changed, _, _, _ := RepairToolPairing([]byte(raw))
	if !changed {
		t.Fatal("残缺体应被修补")
	}
	// 修补结果再进一次修补：必须零改动（幂等，不会反复新增合成结果）
	again, changed2, nd2, no2, mv2 := RepairToolPairing(fixed)
	if changed2 || nd2 != 0 || no2 != 0 || mv2 != 0 {
		t.Fatalf("修补结果不幂等：changed=%v %d/%d/%d\n%s", changed2, nd2, no2, mv2, again)
	}
	// 再进渠道侧兜底（PrepareBody 含 repack+cleanup）：消息条数不得再变
	viaChannel := PrepareBody(fixed)
	if n1, n2 := len(decodeMsgs(t, fixed)), len(decodeMsgs(t, viaChannel)); n1 != n2 {
		t.Fatalf("渠道侧兜底改动了已修补的体：%d → %d", n1, n2)
	}
}

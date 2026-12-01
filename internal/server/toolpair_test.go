package server

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func msgsBody(t *testing.T, msgs ...map[string]any) []byte {
	t.Helper()
	return mustJSON(t, map[string]any{"model": "m", "messages": msgs})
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

// 悬空：assistant 声明两个调用但只有 A 有结果 ⇒ 补合成 B，且插在连续 tool 段末尾。
func TestRepairDanglingToolCall(t *testing.T) {
	body := msgsBody(t,
		map[string]any{"role": "user", "content": "hi"},
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_A", "call_B")},
		map[string]any{"role": "tool", "tool_call_id": "call_A", "content": "ok"},
	)
	fixed, nd, no, _ := repairToolPairing(body)
	if nd != 1 || no != 0 {
		t.Fatalf("dangling=%d orphan=%d, want 1/0", nd, no)
	}
	var out struct {
		Messages []struct {
			Role       string `json:"role"`
			ToolCallID string `json:"tool_call_id"`
			Content    string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(fixed, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Messages) != 4 {
		t.Fatalf("messages=%d, want 4", len(out.Messages))
	}
	last := out.Messages[3]
	if last.Role != "tool" || last.ToolCallID != "call_B" || !strings.Contains(last.Content, "上游中断") {
		t.Fatalf("synthetic tool msg wrong: %+v", last)
	}
}

// 悬空且无任何结果 ⇒ 紧随 assistant 插入。
func TestRepairDanglingNoResults(t *testing.T) {
	body := msgsBody(t,
		map[string]any{"role": "user", "content": "hi"},
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_X")},
	)
	fixed, nd, no, _ := repairToolPairing(body)
	if nd != 1 || no != 0 {
		t.Fatalf("dangling=%d orphan=%d, want 1/0", nd, no)
	}
	var out struct {
		Messages []map[string]any `json:"messages"`
	}
	_ = json.Unmarshal(fixed, &out)
	if len(out.Messages) != 3 || out.Messages[2]["tool_call_id"] != "call_X" {
		t.Fatalf("insert position wrong: %v", out.Messages)
	}
}

// 孤儿：结果 id 从未被声明 ⇒ 删除。
func TestRepairOrphanToolResult(t *testing.T) {
	body := msgsBody(t,
		map[string]any{"role": "user", "content": "hi"},
		map[string]any{"role": "tool", "tool_call_id": "call_ghost", "content": "stale"},
	)
	fixed, nd, no, _ := repairToolPairing(body)
	if nd != 0 || no != 1 {
		t.Fatalf("dangling=%d orphan=%d, want 0/1", nd, no)
	}
	var out struct {
		Messages []map[string]any `json:"messages"`
	}
	_ = json.Unmarshal(fixed, &out)
	if len(out.Messages) != 1 {
		t.Fatalf("orphan not removed: %v", out.Messages)
	}
}

// 配对完整 ⇒ 字节级原样返回（零开销路径）。
func TestRepairCleanPairingUntouched(t *testing.T) {
	body := msgsBody(t,
		map[string]any{"role": "user", "content": "hi"},
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_A")},
		map[string]any{"role": "tool", "tool_call_id": "call_A", "content": "ok"},
		map[string]any{"role": "assistant", "content": "done"},
	)
	fixed, nd, no, _ := repairToolPairing(body)
	if nd != 0 || no != 0 {
		t.Fatalf("dangling=%d orphan=%d, want 0/0", nd, no)
	}
	if !bytes.Equal(fixed, body) {
		t.Fatalf("clean body modified:\norig=%s\nfixed=%s", body, fixed)
	}
}

// 历史中段悬空：合成结果插在其 assistant 之后、后续消息之前，顺序不乱。
func TestRepairMidHistoryDangling(t *testing.T) {
	body := msgsBody(t,
		map[string]any{"role": "user", "content": "q1"},
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_M")},
		map[string]any{"role": "user", "content": "q2"},
	)
	fixed, nd, _, _ := repairToolPairing(body)
	if nd != 1 {
		t.Fatalf("dangling=%d, want 1", nd)
	}
	var out struct {
		Messages []map[string]any `json:"messages"`
	}
	_ = json.Unmarshal(fixed, &out)
	if len(out.Messages) != 4 {
		t.Fatalf("messages=%d, want 4", len(out.Messages))
	}
	if out.Messages[2]["tool_call_id"] != "call_M" || out.Messages[3]["role"] != "user" {
		t.Fatalf("order wrong: %v", out.Messages)
	}
}

// 同一 id 重复结果：首个配对，其余按孤儿删除。
func TestRepairDuplicateToolResult(t *testing.T) {
	body := msgsBody(t,
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_A")},
		map[string]any{"role": "tool", "tool_call_id": "call_A", "content": "first"},
		map[string]any{"role": "tool", "tool_call_id": "call_A", "content": "dup"},
	)
	_, nd, no, _ := repairToolPairing(body)
	if nd != 0 || no != 1 {
		t.Fatalf("dangling=%d orphan=%d, want 0/1", nd, no)
	}
}

// 非 11148 体原样透传；11148 体改写为中文提示并保留 code。
func TestHumanize11148(t *testing.T) {
	plain := []byte(`{"error":{"message":"boom","code":"6004"}}`)
	if got := humanize11148(plain); !bytes.Equal(got, plain) {
		t.Fatalf("plain body rewritten: %s", got)
	}
	bad := []byte(`{"error":{"message":"tool calls and tool results do not match","code":"11148"}}`)
	got := humanize11148(bad)
	var out struct {
		Error struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(got, &out); err != nil {
		t.Fatalf("humanized body invalid JSON: %s", got)
	}
	if out.Error.Code != "11148" || !strings.Contains(out.Error.Message, "重试") {
		t.Fatalf("humanized wrong: %s", got)
	}
}

// 同一 id 被两条 assistant 重复声明（断流重试把消息记重），结果只有一份
// ⇒ 第二处声明为悬空，补合成结果（旧全局集合逻辑漏检此形态）。
func TestRepairDuplicateDeclaration(t *testing.T) {
	body := msgsBody(t,
		map[string]any{"role": "user", "content": "q1"},
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_A")},
		map[string]any{"role": "tool", "tool_call_id": "call_A", "content": "ok"},
		map[string]any{"role": "assistant", "content": "跟进"},
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_A")},
		map[string]any{"role": "user", "content": "q2"},
	)
	fixed, nd, no, _ := repairToolPairing(body)
	if nd != 1 || no != 0 {
		t.Fatalf("dangling=%d orphan=%d, want 1/0", nd, no)
	}
	var out struct {
		Messages []map[string]any `json:"messages"`
	}
	_ = json.Unmarshal(fixed, &out)
	if len(out.Messages) != 7 {
		t.Fatalf("messages=%d, want 7", len(out.Messages))
	}
	if out.Messages[5]["tool_call_id"] != "call_A" || out.Messages[6]["role"] != "user" {
		t.Fatalf("insert position wrong: %v", out.Messages)
	}
}

// 结果出现在声明之前（乱序历史）⇒ 按孤儿删除，声明仍悬空补合成结果。
func TestRepairResultBeforeDeclaration(t *testing.T) {
	body := msgsBody(t,
		map[string]any{"role": "tool", "tool_call_id": "call_A", "content": "early"},
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_A")},
	)
	_, nd, no, _ := repairToolPairing(body)
	if nd != 1 || no != 1 {
		t.Fatalf("dangling=%d orphan=%d, want 1/1", nd, no)
	}
}

// 结果被排队输入的 user 消息与 assistant 隔开（实锤形态：workbuddy 11148）
// ⇒ 重排：结果按声明顺序紧跟 assistant，user 消息移到结果块之后。
func TestRepairInterleavedUserMessage(t *testing.T) {
	body := msgsBody(t,
		map[string]any{"role": "assistant", "tool_calls": tcalls("call_A", "call_B")},
		map[string]any{"role": "user", "content": "插队"},
		map[string]any{"role": "tool", "tool_call_id": "call_A", "content": "ra"},
		map[string]any{"role": "tool", "tool_call_id": "call_B", "content": "rb"},
	)
	fixed, nd, no, moved := repairToolPairing(body)
	if nd != 0 || no != 0 || moved != 2 {
		t.Fatalf("nd=%d no=%d moved=%d, want 0/0/2", nd, no, moved)
	}
	var out struct {
		Messages []map[string]any `json:"messages"`
	}
	_ = json.Unmarshal(fixed, &out)
	if len(out.Messages) != 4 {
		t.Fatalf("messages=%d, want 4", len(out.Messages))
	}
	if out.Messages[0]["role"] != "assistant" ||
		out.Messages[1]["tool_call_id"] != "call_A" ||
		out.Messages[2]["tool_call_id"] != "call_B" ||
		out.Messages[3]["role"] != "user" {
		t.Fatalf("order wrong: %v", out.Messages)
	}
}

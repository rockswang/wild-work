package server

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"wild-work/internal/ledger"
)

// 悬空 tool_call 修补（repair_tool_pairing）。
//
// 背景：上游断流/客户端中断会让会话历史留下畸形工具调用记录，上游直接整体拒收
// （workbuddy 国际版返回 11148「tool calls and tool results do not match」），
// qodercom 等宽松渠道则表现为流秒断，且换模型无效（坏的是历史不是模型），用户只能
// 弃会话重来。实测定位于三种形态（2026-10-17 完整体快照确认）：
//
//  1. 悬空：assistant 声明了 id 但从未收到结果（断流截断）→ 补合成结果；
//  2. 孤儿：tool 结果的 id 无对应声明（含同一 id 重复结果、结果先于声明）→ 删除；
//  3. 隔断：结果存在且 id 配对完整，但被非 tool 消息（排队输入的 user 等）与
//     assistant 隔开或块内乱序——严格校验的上游照样 11148 → 重排：结果按声明
//     顺序紧跟 assistant，被隔开的消息保持相对顺序后移。
//
// 修补策略（转发前、保守）：
//   - 历史完全干净 → 返回原 body 字节（零改动零开销）；
//   - 任何解析失败 → 原样放行（修补绝不能成为新的故障点）。

const repairPlaceholder = "[gateway] 上游中断，该工具调用未返回结果，此记录由网关自动补全；如需结果请重新调用工具。"

// repairToolPairing 扫描 body.messages 并修补工具调用配对/邻接/顺序。
// 返回（可能的）新 body 与修复统计：dangling=补全数、orphan=删除数、moved=重排结果数。
func repairToolPairing(body []byte) ([]byte, int, int, int) {
	var req struct {
		Messages []json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil || len(req.Messages) == 0 {
		return body, 0, 0, 0
	}
	type scan struct {
		role       string
		callIDs    []string // assistant: tool_calls[].id（跳过空 id，供配对逻辑）
		callIDsRaw []string // 含空 id 的原始 id 列表（仅诊断输出）
		toolCallID string   // tool: tool_call_id（可为空）
	}
	msgs := make([]scan, len(req.Messages))
	for i, raw := range req.Messages {
		var m struct {
			Role      string `json:"role"`
			ToolCalls []struct {
				ID string `json:"id"`
			} `json:"tool_calls"`
			ToolCallID string `json:"tool_call_id"`
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			return body, 0, 0, 0 // 单条解析不动 ⇒ 整体不碰（保守）
		}
		s := scan{role: m.Role, toolCallID: m.ToolCallID}
		if m.Role == "assistant" {
			for _, tc := range m.ToolCalls {
				s.callIDsRaw = append(s.callIDsRaw, tc.ID)
				if tc.ID != "" {
					s.callIDs = append(s.callIDs, tc.ID)
				}
			}
		}
		msgs[i] = s
	}

	if ledger.BodyTraceEnabled() { // 诊断：id 级骨架（11148 定位用，临时手段）
		var sb strings.Builder
		for i := range msgs {
			fmt.Fprintf(&sb, " | %d:%s", i, msgs[i].role)
			if len(msgs[i].callIDsRaw) > 0 {
				fmt.Fprintf(&sb, "(calls:[%s])", strings.Join(msgs[i].callIDsRaw, ","))
			}
			if msgs[i].role == "tool" {
				fmt.Fprintf(&sb, "(res:%q)", msgs[i].toolCallID)
			}
		}
		log.Printf("pairing scan:%s", sb.String())
	}

	// 顺序感知配对：结果与「最近一个未匹配的同 id 声明」消费（FIFO）。
	type pendingDecl struct {
		id string
		at int // 声明所在 assistant 消息下标
	}
	var pending []pendingDecl
	resultsOf := map[string][]int{} // id → 匹配到的结果消息下标（到达顺序）
	orphanIdx := []int{}
	for i := range msgs {
		for _, id := range msgs[i].callIDs {
			pending = append(pending, pendingDecl{id: id, at: i})
		}
		if msgs[i].role == "tool" && msgs[i].toolCallID != "" {
			idx := -1
			for j := range pending {
				if pending[j].id == msgs[i].toolCallID {
					idx = j
					break
				}
			}
			if idx >= 0 {
				id := pending[idx].id
				resultsOf[id] = append(resultsOf[id], i)
				pending = append(pending[:idx], pending[idx+1:]...)
			} else {
				orphanIdx = append(orphanIdx, i)
			}
		}
	}
	dangling := len(pending)
	orphan := len(orphanIdx)

	// 邻接/顺序校验：每个带调用的 assistant 的结果必须紧随其后且按声明顺序排列。
	moved := 0
	for i := range msgs {
		calls := msgs[i].callIDs
		if msgs[i].role != "assistant" || len(calls) == 0 {
			continue
		}
		for k, cid := range calls {
			p := i + 1 + k
			if p >= len(req.Messages) || msgs[p].role != "tool" || msgs[p].toolCallID != cid {
				moved++
			}
		}
	}
	if dangling == 0 && orphan == 0 && moved == 0 {
		return body, 0, 0, 0
	}

	// 重建：遍历原消息；遇到带调用的 assistant 即按声明顺序紧跟输出其结果
	//（无结果则补合成），孤儿删除——隔断/乱序/悬空一并消除，其余消息保持相对顺序。
	consumed := map[int]bool{}
	for _, ri := range orphanIdx {
		consumed[ri] = true // 孤儿不输出
	}
	appendSynth := func(dst []json.RawMessage, id string) []json.RawMessage {
		syn, err := json.Marshal(map[string]string{
			"role":         "tool",
			"tool_call_id": id,
			"content":      repairPlaceholder,
		})
		if err != nil {
			return dst // map[string]string 必可序列化；防御
		}
		return append(dst, syn)
	}
	out := make([]json.RawMessage, 0, len(req.Messages)+dangling)
	for i, raw := range req.Messages {
		if consumed[i] {
			continue
		}
		out = append(out, raw)
		if msgs[i].role != "assistant" || len(msgs[i].callIDs) == 0 {
			continue
		}
		for _, cid := range msgs[i].callIDs {
			take := -1
			for _, ri := range resultsOf[cid] {
				if !consumed[ri] {
					take = ri
					break
				}
			}
			if take >= 0 {
				consumed[take] = true
				out = append(out, req.Messages[take])
			} else {
				out = appendSynth(out, cid)
			}
		}
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return body, 0, 0, 0
	}
	mv, err := json.Marshal(out)
	if err != nil {
		return body, 0, 0, 0
	}
	top["messages"] = mv
	fixed, err := json.Marshal(top)
	if err != nil {
		return body, 0, 0, 0
	}
	return fixed, dangling, orphan, moved
}

// humanize11148 将上游「工具调用与结果不配对」拒收（workbuddy 11148）改写为可
// 操作的中文提示。正常路径 repairToolPairing 已在转发前消除历史污染，能到这里
// 说明遇到的是修补规则未覆盖的形态（或修补已关闭）——兜底给一句能照着做的话，
// 替代裸 11148。非 11148 体原样返回。
func humanize11148(body []byte) []byte {
	if len(body) == 0 {
		return body
	}
	s := string(body)
	if !strings.Contains(s, "11148") && !strings.Contains(s, "tool calls and tool results do not match") {
		return body
	}
	out, err := json.Marshal(map[string]any{"error": map[string]string{
		"message": "上游拒收：会话历史中的工具调用与结果不配对（多为上游断流残留）。请直接重试上一步，网关会自动修补历史；若重试 2-3 次仍失败，再考虑新开会话，并可开启网关 body_log 定位（code 11148）。",
		"type":    "invalid_request_error",
		"code":    "11148",
	}})
	if err != nil {
		return body
	}
	return out
}

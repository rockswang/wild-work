// tool_pairing.go 出站请求体的孤儿 tool_call↔tool 配对清理 + tool 结果块重排
// （吸收参考仓库 sse.ts:91-123 resolveToolPairing 语义，适配网关的 OpenAI wire 消息形态）。
//
// 背景：OpenAI 兼容协议要求带 tool_calls 的 assistant 消息，其每一个 tool_call id
// 都必须有对应的一条 role:tool 结果消息；反之 role:tool 消息也必须有对应的前置
// tool_call。缺任一侧，上游都会以 HTTP 400 拒绝整个请求。
//
// 工具执行失败时（参数非法、超时、工具不存在……）客户端会把 assistant 的 tool_calls
// 持久化进会话历史，却写不回结果消息。这条坏历史随后被每次请求原样重放——上游对之后
// 每一条用户消息都返回 400，整条会话报废。网关是最后一道防线：发出请求前剔除无法配对
// 的条目让会话自愈，宁可丢一轮工具上下文，也好过整条会话死亡。
package upstream

import (
	"encoding/json"
	"strings"
)

// repairPlaceholder 悬空 tool_call 补的合成结果正文（如实说明是网关补的）。
// 「上游中断」是事实描述而非猜测：能进到修补层就说明这条声明的结果从未到达。
const repairPlaceholder = "[gateway] 上游中断，该工具调用未返回结果，此记录由网关自动补全；如需结果请重新调用工具。"

// MeasureToolPairing 只做扫描、不改字节：返回三种残缺形态的计数
// （dangling=悬空声明数、orphan=孤儿结果数、moved=位置/顺序不对的结果数）。
//
// 用途：billing/诊断类调用方（server 层）先 `QuickToolPairing(body)` 预筛，
// 命中后再调 RepairToolPairing，两者共用同一份判据，不会出现「统计说有问题、
// 修补说没问题」的分叉。
func MeasureToolPairing(body []byte) (dangling, orphan, moved int) {
	_, d, o, m := scanToolPairing(body)
	return d, o, m
}

// RepairToolPairing 扫描 body.messages 并修补工具调用配对/邻接/顺序，返回
// （是否改动, 新 body, dangling, orphan, moved）。历史干净时 changed=false 且
// body 原样返回（零拷贝）。
//
// 这是本仓对该问题的**唯一真源**：`internal/server` 在转发前调它（覆盖全部渠道，
// 含完全不走 PrepareBody 的自定义渠道），`PrepareBody` 也调它（兜底，管到
// 只走渠道侧管线、id 为空的边角形态）。两条路径同一份判据，不会打架。
func RepairToolPairing(body []byte) (out []byte, changed bool, dangling, orphan, moved int) {
	out, d, o, m := scanToolPairing(body)
	if out == nil {
		return body, false, 0, 0, 0
	}
	return out, true, d, o, m
}

// QuickToolPairing 预筛：请求体里没有 tool 流量就直接跳过（避免对 100MiB 的
// 多图请求做两轮全量反序列化）。判据是子串而非解析——宁可多放行几次，
// 不能漏掉真正需要修补的体（漏判=会话报废，误判=一次白解析）。
func QuickToolPairing(body []byte) bool {
	return strings.Contains(string(body), "tool_calls") || strings.Contains(string(body), "tool_call_id")
}

// scanToolPairing 是配对判定的核心：解析 → 计数 → 需要时重建。
// 返回 nil 表示「无需修补」（原样放行），否则返回重建后的 body。
// 任何解析失败都返回 nil（修补绝不能成为新的故障点）。
func scanToolPairing(body []byte) ([]byte, int, int, int) {
	var req struct {
		Messages []json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil || len(req.Messages) == 0 {
		return nil, 0, 0, 0
	}
	type scan struct {
		role       string
		callIDs    []string // assistant: tool_calls[].id（跳过空 id，供配对逻辑用）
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
			return nil, 0, 0, 0 // 单条解析不动 ⇒ 整体不碰（保守）
		}
		s := scan{role: m.Role, toolCallID: m.ToolCallID}
		if m.Role == "assistant" {
			for _, tc := range m.ToolCalls {
				if tc.ID != "" {
					s.callIDs = append(s.callIDs, tc.ID)
				}
			}
		}
		msgs[i] = s
	}

	// 顺序感知配对：结果与「最近一个未匹配的同 id 声明」消费（FIFO）。
	// 为什么不是集合比对：同一 id 被两条 assistant 重复声明时（断流重试把消息记重），
	// 集合口径会认为「这个 id 有结果」而漏掉第二处悬空；FIFO 才能发现第二处仍缺结果。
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
		return nil, 0, 0, 0
	}

	// 重建：遍历原消息；遇到带调用的 assistant 即按声明顺序紧跟输出其结果
	//（无结果则补合成），孤儿删除——隔断/乱序/悬空一并消除，其余消息保持相对顺序。
	// 副作用：修补一旦触发就会重排消息，上游的 prompt cache 前缀必然失效一次。
	// 这是刻意的取舍——坏历史不修等于整条会话报废，缓存失效只是多花一次钱。
	consumed := map[int]bool{}
	for _, ri := range orphanIdx {
		consumed[ri] = true // 孤儿不输出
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
				continue
			}
			syn, err := json.Marshal(map[string]string{
				"role":         "tool",
				"tool_call_id": cid,
				"content":      repairPlaceholder,
			})
			if err != nil {
				return nil, 0, 0, 0 // map[string]string 必可序列化；防御
			}
			out = append(out, syn)
		}
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return nil, 0, 0, 0
	}
	mv, err := json.Marshal(out)
	if err != nil {
		return nil, 0, 0, 0
	}
	top["messages"] = mv
	fixed, err := json.Marshal(top)
	if err != nil {
		return nil, 0, 0, 0
	}
	return fixed, dangling, orphan, moved
}

// repackToolResultBlocks 把插在 assistant.tool_calls 与其 tool 结果之间的非 tool 消息
// 挪到整组之后，保证同一批 tool_call 的结果在 wire 上连续。
//
// 背景：Codex 的 image_resize_notice 特性会把 <image_resize_notice> 作为一条
// developer/system 消息插在 tool 输出后面。并行调用时它插在两份 tool 结果中间：
//
//	assistant tool_calls=[c00 c01]
//	tool c00
//	developer <image_resize_notice>   <- 插在中间
//	tool c01
//
// OpenAI 兼容协议要求 tool 结果紧跟 assistant，中间插任何消息都算配对断裂，上游判
// 11148（tool_call_sequence_broken）并顶死整条会话。这里只调顺序、不改内容：
//
//	assistant tool_calls=[c00 c01] | tool c00 | X | tool c01
//	→ assistant tool_calls=[c00 c01] | tool c00 | tool c01 | X
//
// 结果顺序保持不变（同批 tool_call 的原相对顺序 = 结果顺序），不引入新的顺序敏感
// 问题。无插入消息时零改动零分配（返回原 slice）。
//
// ⚠️ 与 RepairToolPairing 的分工：RepairToolPairing 是全量修补（含补合成结果、
// 删孤儿、重排），这里是**兜底**——只处理「结果都在、但中间插了别的消息」这一形态，
// 用于 id 为空（RepairToolPairing 跳过空 id）等它管不到的边角。两者判据一致，
// 先后执行不会互相破坏（Repair 先做，repack 面对已规整的输入原样返回）。
func repackToolResultBlocks(messages []any) ([]any, bool) {
	if len(messages) < 3 {
		return messages, false
	}
	out := make([]any, 0, len(messages))
	changed := false
	i := 0
	for i < len(messages) {
		m, ok := messages[i].(map[string]any)
		if !ok || m["role"] != "assistant" {
			out = append(out, messages[i])
			i++
			continue
		}
		tcs, hasCalls := m["tool_calls"].([]any)
		if !hasCalls || len(tcs) == 0 {
			out = append(out, messages[i])
			i++
			continue
		}
		want := map[string]bool{}
		for _, tci := range tcs {
			if tc, ok := tci.(map[string]any); ok {
				if id, _ := tc["id"].(string); id != "" {
					want[id] = true
				}
			}
		}
		// 收集紧随其后（允许被其他消息打断）的同批 tool 结果，按原相对顺序。
		out = append(out, messages[i])
		i++
		var results []any
		var between []any
		sawNonTool := false
		for i < len(messages) {
			mm, ok := messages[i].(map[string]any)
			if !ok {
				break
			}
			role, _ := mm["role"].(string)
			if role == "tool" {
				id, _ := mm["tool_call_id"].(string)
				if !want[id] {
					break
				}
				results = append(results, messages[i])
				if sawNonTool {
					changed = true
				}
				i++
				continue
			}
			if len(results) == 0 {
				break // assistant 后没有结果：交由 cleanupOrphanToolCalls 处理
			}
			// 下一组 assistant.tool_calls 是新的组头，绝不能当插入物吞掉：一旦被收进
			// between，它永远不再被外层循环当作组头处理，它自己那批结果也就永远得不
			// 到重排（真实会话 msg[181] 正是这样漏掉的）。必须 break 交还外层循环。
			if role == "assistant" {
				if next, _ := mm["tool_calls"].([]any); len(next) > 0 {
					break
				}
			}
			// 同批结果尚未收齐时，中间消息视为插入物，暂存待后移。
			between = append(between, messages[i])
			sawNonTool = true
			i++
		}
		out = append(out, results...)
		out = append(out, between...)
	}
	if !changed {
		return messages, false
	}
	return out, true
}

// cleanupOrphanToolCalls 剔除无法配对的 tool_call 与 tool 结果（所有模型，独立于
// deepseek-only 的 sanitize 开关）。语义对齐参考仓库 resolveToolPairing：
//
//   - 收集全线 role:tool 消息的 tool_call_id（结果集）与 assistant.tool_calls[].id（调用集）；
//   - 一批 assistant.tool_calls 按 keepCalls 对称裁剪：只留有结果配对的调用（部分保留
//     不会留下无结果的 tool_call），过滤后为空才删掉整个 tool_calls 键；
//   - role:tool 只在对应 tool_call 被保留时才保留，否则删除整条消息；
//   - 无任何工具流量 → 原 slice 原样返回，changed=false（零分配零改动）。
//
// 这是「让请求通过」的安全网：只要存在合法配对就整段保留这些字段，绝不吞掉正确配对。
// 返回清理后的 slice（无改动时等于原 slice，勿依赖其是否新分配）及是否发生删除。
func cleanupOrphanToolCalls(messages []any) ([]any, bool) {
	if len(messages) == 0 {
		return messages, false
	}
	callIDs := map[string]bool{}
	resultIDs := map[string]bool{}
	hasTraffic := false
	for _, m := range messages {
		msg, ok := m.(map[string]any)
		if !ok {
			continue
		}
		switch msg["role"] {
		case "tool":
			if id, ok := msg["tool_call_id"].(string); ok && id != "" {
				resultIDs[id] = true
				hasTraffic = true
			}
		case "assistant":
			if tcs, ok := msg["tool_calls"].([]any); ok {
				for _, tci := range tcs {
					tc, ok := tci.(map[string]any)
					if !ok {
						continue
					}
					if id, ok := tc["id"].(string); ok && id != "" {
						callIDs[id] = true
						hasTraffic = true
					}
				}
			}
		}
	}
	if !hasTraffic {
		return messages, false
	}
	// keepCalls：调用 id 是否双侧齐全（调用存在且结果存在）。重复 id 与乱序均按集合处理。
	keepCalls := map[string]bool{}
	for id := range callIDs {
		if resultIDs[id] {
			keepCalls[id] = true
		}
	}
	changed := false
	// 1) assistant.tool_calls：按 keepCalls 对称裁剪——只留有结果的调用，过滤后为空则删键。
	//
	// 历史实现是「批内每个 id 都齐才整批保留，否则删掉整个 tool_calls 键」。那会留下
	// 无主结果：批 [c1,c2] 只回了 c1 时，调用侧整批被删，而 tool{c1} 仍按 id 命中
	// keepCalls 得以保留 —— 出站载荷于是变成「无 tool_calls 的 assistant + 孤儿 tool」，
	// 上游判 11148（tool calls and tool results do not match）并顶死整条会话。
	// 现在两侧共用同一份 keepCalls 按 id 对称裁剪（与 2) 的删除侧同口径），
	// 任何输入都不会再产生半截配对。
	for _, m := range messages {
		msg, ok := m.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := msg["role"].(string); role != "assistant" {
			continue
		}
		tcs, ok := msg["tool_calls"].([]any)
		if !ok || len(tcs) == 0 {
			continue
		}
		keptCalls := make([]any, 0, len(tcs))
		for _, tci := range tcs {
			tc, ok := tci.(map[string]any)
			if !ok {
				continue
			}
			if id, _ := tc["id"].(string); keepCalls[id] {
				keptCalls = append(keptCalls, tc)
			}
		}
		if len(keptCalls) == len(tcs) {
			continue // 整批齐全：零改动
		}
		changed = true
		if len(keptCalls) == 0 {
			delete(msg, "tool_calls")
			continue
		}
		msg["tool_calls"] = keptCalls
	}
	// 2) role:tool 结果：只有对应 tool_call 被保留才保留；孤儿结果整条删除。
	kept := make([]any, 0, len(messages))
	for _, m := range messages {
		msg, ok := m.(map[string]any)
		if !ok {
			kept = append(kept, m)
			continue
		}
		if role, _ := msg["role"].(string); role == "tool" {
			id, _ := msg["tool_call_id"].(string)
			if !keepCalls[id] {
				changed = true
				continue
			}
		}
		kept = append(kept, m)
	}
	if !changed {
		return messages, false
	}
	return kept, true
}

package login_loomy

// issue #173 + R180 的回归护栏：Loomy 短信验证码登录。
//
// 定位到的两个确定性缺陷与对应锁死点：
//
//	A. 下发验证码失败被置成**终态**，于是后续真正的登录成功被 `login` 的终态守卫静默丢弃：
//	   UI 回「登录成功」，而面板 Poll 恒报旧的「下发失败」，两边说法相反且无法自愈。
//	   ⇒ 下发失败改为「非终态、可就地重试」（session.noteSendFail），并允许被后续成功覆盖。
//	B. msgid 只存活在 UI 侧（R180 之前是引导页的 JS 变量），服务端不保存 ⇒ 页面一刷新就丢，
//	   提交必然命中「请先点「获取验证码」」，用户只好再发一次短信（还会撞上发送间隔限制）。
//	   ⇒ 服务端保留最近一次 msgid（**只在服务端**，不再回传给 UI）+ 提交时三级兜底。
//
// 另有一条同源风险：面板 Poll 已因失败/取消而 Shutdown（cur 置 nil）后，弹层还开着，
// 用户再提交会真的换到一个可用 session，却再没人取走落盘 ⇒ UI 说成功、账号没入库。
// SubmitCode 现在会当场拒绝并给出可执行的下一步。
//
// R180 之后登录表单由**面板**承载（不再有本机 loopback 引导页），故这些用例直接驱动
// 导出函数 SendCode / SubmitCode —— 与面板 API 走的是同一条路径。
//
// 全部走本机假上游（见 fakeUpstream 的注释与 AGENTS.md §0.1）：绝不真发短信。

import (
	"fmt"
	"strings"
	"testing"
)

// startFlow 起一条流程（返回值只有 statePath：R180 起 Start 不再给任何可打开的地址）。
func startFlow(t *testing.T) string {
	t.Helper()
	statePath := isolate(t)
	if u, err := Start(NewClient(), statePath); err != nil {
		t.Fatalf("Start 失败：%v", err)
	} else if u != "" {
		t.Fatalf("Start 不得再返回任何 UI 地址（表单由面板承载），实际 %q", u)
	}
	t.Cleanup(Shutdown)
	return statePath
}

// mustSend 发验证码并要求成功。
func mustSend(t *testing.T, phone string) string {
	t.Helper()
	msgid, err := SendCode(NewClient(), phone)
	if err != nil {
		t.Fatalf("SendCode 失败：%v", err)
	}
	return msgid
}

// 缺陷 A：下发失败一次（讯飞侧频率限制）之后，同一条流程必须还能走通。
func TestSendFailureIsRecoverableInSameFlow(t *testing.T) {
	f := newFake(t, func(f *fakeUpstream) { f.sendFailLeft = 1 })
	statePath := startFlow(t)

	if _, err := SendCode(NewClient(), "13800138000"); err == nil {
		t.Fatal("首次下发应失败")
	} else if !strings.Contains(err.Error(), "频繁") {
		t.Errorf("失败原因应透传上游 desc，实际：%q", err.Error())
	}
	// 关键：不能就此终态。
	if _, err := Poll(NewClient(), statePath); err != ErrPending {
		t.Fatalf("下发失败后流程应仍 pending（可就地重试），实际 %v", err)
	}
	if st := CurrentStatus(); st.Phase != PhasePending || st.SendErr == "" {
		t.Fatalf("失败原因要可见但不得终态：%s", st.String())
	}

	// 用户再点一次「获取验证码」→ 成功 → 直接提交，必须能入库。
	mustSend(t, "13800138000")
	if st := CurrentStatus(); st.SendErr != "" {
		t.Errorf("一次成功下发应洗掉失败提示，实际残留 %q", st.SendErr)
	}
	if _, err := SubmitCode(NewClient(), "13800138000", "123456"); err != nil {
		t.Fatalf("登录应成功（缺陷 A 的现场就是这里 UI/面板说法相反）：%v", err)
	}
	r, err := Poll(NewClient(), statePath)
	if err != nil {
		t.Fatalf("Poll 必须取到结果，实际 %v", err)
	}
	if r.AccessToken != testSession || f.checkCount != 1 {
		t.Fatalf("结果/上游调用次数不符：res=%+v checkCount=%d", r, f.checkCount)
	}
}

// 缺陷 B：提交时调用方**不提供** msgid（面板弹层只发手机号 + 验证码），
// 服务端必须自己补上并原样带回上游。
func TestSubmitUsesServerHeldMsgID(t *testing.T) {
	f := newFake(t, nil)
	statePath := startFlow(t)

	sent := mustSend(t, "13800138000")
	if sent != testMsgID {
		t.Fatalf("SendCode 返回的 msgid 不符：%q", sent)
	}
	if _, err := SubmitCode(NewClient(), "13800138000", "123456"); err != nil {
		t.Fatalf("提交应被服务端补回 msgid 并成功：%v", err)
	}
	f.mu.Lock()
	param, _ := f.lastBody["param"].(map[string]any)
	f.mu.Unlock()
	if got, _ := param["msgid"].(string); got != testMsgID {
		t.Fatalf("带回上游的 msgid 不符：%q want %q", got, testMsgID)
	}
	if _, err := Poll(NewClient(), statePath); err != nil {
		t.Fatalf("Poll 应取到结果：%v", err)
	}
}

// msgid 是服务端内部状态：面板只读的状态里绝不能出现它（更不能出现凭据与手机号明文）。
func TestStatusHasNoMsgIDNorCredentials(t *testing.T) {
	newFake(t, nil)
	startFlow(t)
	mustSend(t, "13800138000")

	raw := fmt.Sprintf("%+v", CurrentStatus())
	if strings.Contains(raw, testMsgID) {
		t.Fatalf("状态里不得出现 msgid（它只在服务端内部使用）：%s", raw)
	}
	for _, leak := range []string{testSession, "13800138000"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("状态泄露敏感值 %q：%s", leak, raw)
		}
	}
	if !strings.Contains(raw, "138****8000") {
		t.Errorf("状态应展示脱敏手机号，实际：%s", raw)
	}
}

// 面板已收尾（Shutdown 把 cur 置 nil）后，残留弹层的提交必须被当场拒绝，
// 而不是「上游换到 session → 没人取走 → UI 却说登录成功」。
func TestSubmitAfterShutdownIsRefused(t *testing.T) {
	f := newFake(t, nil)
	statePath := startFlow(t)
	mustSend(t, "13800138000")

	Shutdown() // 面板侧收尾（失败/取消都会走到这里）

	_, err := SubmitCode(NewClient(), "13800138000", "123456")
	if err == nil {
		t.Fatal("流程已结束后不得回成功")
	}
	if !strings.Contains(err.Error(), "没有进行中的") && !strings.Contains(err.Error(), "已结束") {
		t.Errorf("应给出可行动提示（重新发起），实际：%q", err.Error())
	}
	if f.checkCount != 0 {
		t.Fatalf("拒绝必须发生在上游调用之前（不该白换一次 session），实际 checkCount=%d", f.checkCount)
	}
	if _, err := Poll(NewClient(), statePath); err != ErrPending {
		t.Fatalf("收尾后 Poll 应回 ErrPending，实际 %v", err)
	}
}

// 服务端侧：同一手机号**跨会话**的 msgid 必须能补上。
//
// 现场：面板取消 / 重新发起 / 4 分钟 flowTTL 到点后，用户手里的短信验证码 5 分钟内仍有效。
// 旧实现只认 session.msgid，于是答「本机没有查到这次验证码的下发记录」——
// 用户手上明明有有效验证码，只能再发一条。
func TestSubmitUsesCrossSessionMsgID(t *testing.T) {
	f := newFake(t, nil)
	statePath := startFlow(t)

	// 第一次流程：发码成功。
	mustSend(t, "13800138000")

	// 换一个会话（模拟面板取消后重新发起）：新会话没有 session.msgid。
	// 这里必须直接调 Start 而**不能**再走 startFlow —— 后者会清空跨会话留存，
	// 那正是本用例要验证的东西。
	Shutdown()
	if _, err := Start(NewClient(), statePath); err != nil {
		t.Fatalf("重新 Start 失败：%v", err)
	}

	if _, err := SubmitCode(NewClient(), "13800138000", "123456"); err != nil {
		t.Fatalf("跨会话的下发记录应被补上并登录成功：%v", err)
	}
	if f.checkCount != 1 {
		t.Fatalf("应真实调用一次 checkCode，实际 %d", f.checkCount)
	}
}

// 真的从没下发过时，仍必须给出可行动提示，且**不得**白打上游。
func TestSubmitWithoutAnyRecordIsRejectedLocally(t *testing.T) {
	f := newFake(t, nil)
	startFlow(t)

	// 换一个没用过的手机号，避免与其它用例的留存互相影响。
	_, err := SubmitCode(NewClient(), "13900139000", "123456")
	if err == nil {
		t.Fatal("没有下发记录不得回成功")
	}
	if !strings.Contains(err.Error(), "没有查到") {
		t.Errorf("应提示重新获取验证码，实际：%q", err.Error())
	}
	if f.checkCount != 0 {
		t.Fatalf("拒绝必须发生在上游调用之前，实际 checkCount=%d", f.checkCount)
	}
}

// msgid 字段名变体必须都能取到：取不到就等于「短信发出去了但报发送失败」，
// 用户只能再发一条（还会撞上发送间隔限制）。
func TestExtractMsgIDAcceptsFieldVariants(t *testing.T) {
	for _, field := range []string{"msgid", "msgId", "msg_id", "MsgID", "MsgId"} {
		raw := []byte(`{"` + field + `":"m-1"}`)
		got, hit := extractMsgID(raw)
		if got != "m-1" || hit != field {
			t.Errorf("字段 %q 应被识别，实际 msgid=%q field=%q", field, got, hit)
		}
	}
	// 数字形态的 id 也要能用（少数服务端不按字符串发）。
	if got, _ := extractMsgID([]byte(`{"msgid":12345}`)); got != "12345" {
		t.Errorf("数字 msgid 应被接受，实际 %q", got)
	}
	// 空值 / 缺字段 / 非对象：一律取不到（交给上层报错，不把垃圾串当 id）。
	for _, raw := range []string{`{"msgid":""}`, `{"msgid":"  "}`, `{}`, `[]`, `"x"`} {
		if got, _ := extractMsgID([]byte(raw)); got != "" {
			t.Errorf("%s 不应取到 msgid，实际 %q", raw, got)
		}
	}
}

// 上游的成功码不在 `{"0", ""}` 白名单里时，**不得**把已下发的短信判成失败。
//
// 现场（2026-10-25 用户复现）：点「获取验证码」短信真实到达手机、UI 显示「成功」，
// 但 send_error 是「下发短信验证码失败：成功」——上游 `desc="成功"` 而 code 另有取值。
// 故此例锁死「判据必须是 msgid」，而不是信封 code。
func TestSendCodeSucceedsWhenUpstreamCodeNotWhitelisted(t *testing.T) {
	newFake(t, func(f *fakeUpstream) {
		f.sendOKCode = "10000"
		f.sendOKDesc = "成功"
	})
	statePath := startFlow(t)

	if got := mustSend(t, "13800138000"); got != testMsgID {
		t.Fatalf("msgid 不符：%q", got)
	}
	if st := CurrentStatus(); st.SendErr != "" {
		t.Fatalf("下发成功不得留下失败提示（本次报障的可见症状）：%q", st.SendErr)
	}
	// 用户接着点「登录」必须能走通（旧实现走到这里必然报「没有查到」）。
	if _, err := SubmitCode(NewClient(), "13800138000", "123456"); err != nil {
		t.Fatalf("发码成功后登录应成功：%v", err)
	}
	if _, err := Poll(NewClient(), statePath); err != nil {
		t.Fatalf("Poll 应取到结果：%v", err)
	}
}

// msgid 发在响应顶层（而不是 data 里）时也必须取到：拿不到就等于「短信已发但报失败」。
func TestSendCodeAcceptsMsgIDAtTopLevel(t *testing.T) {
	newFake(t, func(f *fakeUpstream) { f.sendMsgIDAtTop = true })
	startFlow(t)

	if got := mustSend(t, "13800138000"); got != testMsgID {
		t.Fatalf("顶层 msgid 应被识别，实际 %q", got)
	}
}

// 信封自称成功却完全没有 msgid：这才是真正的「上游协议变了」，要给协议级提示，
// 而不是把 desc「成功」当错误文案甩给用户（旧实现的症状）。
func TestSendCodeWithoutMsgIDReportsProtocolChange(t *testing.T) {
	newFake(t, func(f *fakeUpstream) { f.msgid = "" })
	startFlow(t)

	_, err := SendCode(NewClient(), "13800138000")
	if err == nil {
		t.Fatal("没有 msgid 不可能换到 session，不得回成功")
	}
	msg := err.Error()
	if !strings.Contains(msg, "缺少 msgid") {
		t.Errorf("应报协议级原因，实际：%q", msg)
	}
	if strings.Contains(msg, "失败：成功") {
		t.Errorf("不得再把 desc「成功」当错误文案：%q", msg)
	}
}

// 真正的业务失败（频率限制）仍必须透传上游 desc，不能因为放宽判据就吞掉错误。
func TestSendCodeStillSurfacesUpstreamError(t *testing.T) {
	newFake(t, func(f *fakeUpstream) { f.sendRejectMsg = "短信发送过于频繁，请稍后再试" })
	startFlow(t)

	_, err := SendCode(NewClient(), "13800138000")
	if err == nil {
		t.Fatal("上游明确失败不得回成功")
	}
	if !strings.Contains(err.Error(), "频繁") {
		t.Errorf("失败原因应透传 desc，实际：%q", err.Error())
	}
}

// 同一仓库里的另一个入口：直接调 `s.login`（不走 SubmitCode）时，已取消的会话不得被复活，
// 否则 Poll/落盘会拿到一个面板已放弃的凭据（与上面拒绝路径共用一个守卫）。
func TestLoginDoesNotReviveCancelledSession(t *testing.T) {
	newFake(t, nil)
	startFlow(t)
	s := currentSession()
	mustSend(t, "13800138000")
	Shutdown()

	if _, err := s.login(NewClient(), "13800138000", "123456", testMsgID); err != nil {
		t.Fatalf("上游本身是成功的（不应在协议层报错）：%v", err)
	}
	if st := s.status(); st.Phase == PhaseSuccess || st.HasSession {
		t.Fatalf("已取消的会话不得被写回成功：%s", st.String())
	}
}

package app

import (
	"testing"
	"time"

	loginteleagent "wild-work/internal/login_teleagent"
	"wild-work/internal/provider"
)

// 浏览器登录必须是真流程（Start/Poll/Shutdown 三件套），不能退回 noFlowReason：
// 退回后 ⟳ 会落到「无浏览器登录流程」提示，用户只能手工粘贴。
func TestTeleAgentBrowserLoginFlowRegistered(t *testing.T) {
	f, ok := loginFlows[provider.TeleAgent]
	if !ok {
		t.Fatal("loginFlows 未登记 provider.TeleAgent")
	}
	if f.noFlowReason != "" {
		t.Fatalf("TeleAgent 不应再有 noFlowReason，got %q", f.noFlowReason)
	}
	if f.Start == nil || f.Poll == nil || f.Shutdown == nil {
		t.Fatalf("TeleAgent 登录流程不完整：Start=%v Poll=%v Shutdown=%v", f.Start != nil, f.Poll != nil, f.Shutdown != nil)
	}
	if f.pollTimeout == nil {
		t.Fatal("TeleAgent 缺少 pollTimeout：用户 10 分钟内完成登录会被通用 5m 超时提前关掉浏览器")
	}
	if got, want := f.pollTimeout(), loginteleagent.PollTimeout(); got != want {
		t.Fatalf("pollTimeout=%v, want %v", got, want)
	}
	if f.pollTimeout() <= 5*time.Minute {
		t.Fatalf("pollTimeout=%v 必须长于通用 5m", f.pollTimeout())
	}
}

func TestCompleteTeleAgentLoginRejectsEmptyOrMalformedToken(t *testing.T) {
	a := &App{}
	if err := a.completeTeleAgentLogin(loginteleagent.Result{}); err == nil {
		t.Fatal("空 token 应被拒绝")
	}
	if err := a.completeTeleAgentLogin(loginteleagent.Result{Token: "not-a-jwt"}); err == nil {
		t.Fatal("非 JWT token 应被拒绝，且不得发起网络请求")
	}
}

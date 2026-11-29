package loomy

// 与官方客户端 chat 链路对齐的归因头回归：
//   - ChatId 会话级稳定（同账号同会话多轮不变、跨会话/跨账号隔离）；
//   - MsgId 调用级（每次逻辑请求新生成，重试复用）；
//   - InvokeOrigin / X-Loomy-Request-Purpose 固定主对话取值；
//   - 目录面/积分面只发 token（不带 Authorization / traceparent / loomy-version）。
//
// 证据：app.asar.unpacked/electron/opencode/stream-coordinator.js:832-847（主对话
// 强制 chat.message + user）、utils/request-headers.js（头族）、前端 dist 的
// createChatId/createMsgId（chat-/msg- + crypto.randomUUID）、
// points-service.js:123-125 与 model-service.js 的 authMode=token。

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"testing"

	"wild-work/internal/auth"
)

var (
	chatIDPattern = regexp.MustCompile(`^chat-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	msgIDPattern  = regexp.MustCompile(`^msg-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
)

type chatHeaders struct {
	chatID, msgID, origin, purpose, version, authorization, token, tp string
}

// TestChatStreamSendsAttributionHeaders 端到端：同一会话两轮请求 ChatId 相同、
// MsgId 不同，且四个归因头与官方客户端取值逐字一致。
func TestChatStreamSendsAttributionHeaders(t *testing.T) {
	var mu sync.Mutex
	var seen []chatHeaders
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, chatHeaders{
			chatID:        r.Header.Get("ChatId"),
			msgID:         r.Header.Get("MsgId"),
			origin:        r.Header.Get("InvokeOrigin"),
			purpose:       r.Header.Get("X-Loomy-Request-Purpose"),
			version:       r.Header.Get("loomy-version"),
			authorization: r.Header.Get("Authorization"),
			token:         r.Header.Get("token"),
			tp:            r.Header.Get("traceparent"),
		})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: {\"choices\":[]}\n\n")
	}))
	defer srv.Close()

	c := New()
	c.Base = srv.URL
	a := &auth.Auth{AccessToken: "tok-123", UID: "uid-1"}
	bodies := []string{
		`{"model":"` + DefaultModel + `","messages":[{"role":"user","content":"同一个会话"},{"role":"assistant","content":"答"},{"role":"user","content":"第二轮"}]}`,
		`{"model":"` + DefaultModel + `","messages":[{"role":"user","content":"同一个会话"},{"role":"assistant","content":"答"},{"role":"user","content":"第三轮"}]}`,
	}
	for _, body := range bodies {
		rc, status, _, err := c.ChatStream(a, []byte(body))
		if err != nil || status != http.StatusOK || rc == nil {
			t.Fatalf("status=%d rc=%v err=%v, want 200 + 非 nil 流", status, rc, err)
		}
		_, _ = io.ReadAll(rc)
		_ = rc.Close()
	}

	if len(seen) != 2 {
		t.Fatalf("请求数 = %d, want 2", len(seen))
	}
	for i, h := range seen {
		if !chatIDPattern.MatchString(h.chatID) {
			t.Fatalf("第 %d 轮 ChatId 形态不对: %q", i+1, h.chatID)
		}
		if !msgIDPattern.MatchString(h.msgID) {
			t.Fatalf("第 %d 轮 MsgId 形态不对: %q", i+1, h.msgID)
		}
		if h.origin != InvokeOriginUser {
			t.Fatalf("第 %d 轮 InvokeOrigin = %q, want %q", i+1, h.origin, InvokeOriginUser)
		}
		if h.purpose != RequestPurposeChatMessage {
			t.Fatalf("第 %d 轮 X-Loomy-Request-Purpose = %q, want %q", i+1, h.purpose, RequestPurposeChatMessage)
		}
		if h.version != AppVersion {
			t.Fatalf("第 %d 轮 loomy-version = %q, want %q", i+1, h.version, AppVersion)
		}
		if h.authorization != "Bearer tok-123" || h.token != "tok-123" {
			t.Fatalf("第 %d 轮鉴权头不对: Authorization=%q token=%q", i+1, h.authorization, h.token)
		}
		if h.tp == "" {
			t.Fatalf("第 %d 轮缺 traceparent", i+1)
		}
	}
	if seen[0].chatID != seen[1].chatID {
		t.Fatalf("同一会话两轮 ChatId 应相同: %q vs %q", seen[0].chatID, seen[1].chatID)
	}
	if seen[0].msgID == seen[1].msgID {
		t.Fatalf("不同轮次 MsgId 应不同，got %q", seen[0].msgID)
	}
}

// TestChatIdentityStableAndScoped 纯函数层：锚点/账号决定 ChatId，MsgId 每次新生成。
func TestChatIdentityStableAndScoped(t *testing.T) {
	a := &auth.Auth{AccessToken: "tok", UID: "uid-1"}
	bodyA := []byte(`{"messages":[{"role":"user","content":"同一个会话"},{"role":"assistant","content":"答"}]}`)
	bodyA2 := []byte(`{"messages":[{"role":"user","content":"同一个会话"},{"role":"user","content":"追问"}]}`)
	bodyB := []byte(`{"messages":[{"role":"user","content":"另一个会话"}]}`)

	c1, m1 := chatIdentity(a, bodyA)
	c2, m2 := chatIdentity(a, bodyA2)
	if c1 != c2 {
		t.Fatalf("同一会话 ChatId 应稳定: %q vs %q", c1, c2)
	}
	if m1 == m2 {
		t.Fatalf("两次调用 MsgId 应不同，got %q", m1)
	}
	if cB, _ := chatIdentity(a, bodyB); cB == c1 {
		t.Fatalf("不同会话不得共用 ChatId: %q", cB)
	}
	if cOther, _ := chatIdentity(&auth.Auth{UID: "uid-2"}, bodyA); cOther == c1 {
		t.Fatalf("不同账号不得共用 ChatId（掺 uid）: %q", cOther)
	}

	// 无 user 消息 → 仍合法，但退化为随机（两次不同）。
	noAnchor := []byte(`{"messages":[{"role":"system","content":"x"}]}`)
	n1, _ := chatIdentity(a, noAnchor)
	n2, _ := chatIdentity(a, noAnchor)
	if n1 == n2 {
		t.Fatalf("无锚点应退化为随机 ChatId，got %q twice", n1)
	}
	for _, id := range []string{c1, m1, n1} {
		if !chatIDPattern.MatchString(id) && !msgIDPattern.MatchString(id) {
			t.Fatalf("id 形态不对: %q", id)
		}
	}

	// 分片 content 只看 text 段；图片段不参与锚点。
	parts1 := []byte(`{"messages":[{"role":"user","content":[{"type":"text","text":"图片会话"},{"type":"image_url","image_url":{"url":"a"}}]}]}`)
	parts2 := []byte(`{"messages":[{"role":"user","content":[{"type":"text","text":"图片会话"},{"type":"image_url","image_url":{"url":"b"}}]}]}`)
	p1, _ := chatIdentity(a, parts1)
	p2, _ := chatIdentity(a, parts2)
	if p1 != p2 {
		t.Fatalf("同一文本锚点应同 ChatId: %q vs %q", p1, p2)
	}

	// nil Auth 不得 panic。
	if got, _ := chatIdentity(nil, bodyA); got == "" {
		t.Fatal("nil Auth 也应生成 ChatId")
	}
}

// TestNonChatRequestsTokenOnly 目录面/积分面只发 token：不带推理面的三个头。
func TestNonChatRequestsTokenOnly(t *testing.T) {
	var mu sync.Mutex
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = r.Header.Clone()
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"code":"000000","data":{}}`)
	}))
	defer srv.Close()

	c := New()
	c.Base = srv.URL
	if _, _, err := c.do(http.MethodGet, srv.URL+EpModels, &auth.Auth{AccessToken: "tok-456"}, nil); err != nil {
		t.Fatalf("do: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if got.Get("token") != "tok-456" {
		t.Fatalf("token = %q", got.Get("token"))
	}
	for _, k := range []string{"Authorization", "traceparent", "loomy-version"} {
		if v := got.Get(k); v != "" {
			t.Fatalf("目录面不应发 %s，got %q", k, v)
		}
	}
}

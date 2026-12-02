package teleagent

import (
	"strings"
	"testing"

	"wild-work/internal/auth"
)

func TestSignMatchesReference(t *testing.T) {
	// 期望值由参考实现 ta_sign.build() 离线计算（同一组输入）。
	got := signRequest("aa.bb.cc", "install-1", "1700000000", "nonce-1", "3.1.1",
		ChatPath, []byte(`{"model":"chat-pro"}`))
	want := "e466970970cc9896e18c86e3affd41c59178daa7b4e9f50eeef862256dd4aee8"
	if got != want {
		t.Fatalf("signature mismatch\n got=%s\nwant=%s", got, want)
	}
}

func TestSignFallsBackToWholeToken(t *testing.T) {
	// 非三段式 token：seg3 必须取整串，而不是空串/最后一段。
	// 期望值由参考实现同算法离线计算（token=not-a-jwt, install=i, ts=1, nonce=n,
	// appVersion=v, path=/p, body={}）。
	want := "bd3cc67962b4491a9cd112b3eed92da4fe1f5f3ff1d1c00f05ee585c631326a9"
	if got := signRequest("not-a-jwt", "i", "1", "n", "v", "/p", []byte("{}")); got != want {
		t.Fatalf("fallback signature mismatch\n got=%s\nwant=%s", got, want)
	}
}

func TestClassify(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"local model 400", 400, `{"error":{"code":"teleagent_model_not_found"}}`, "bad_params"},
		{"invalid jwt", 401, `{"code":"4001","message":"UserInfo JWT 解析失败"}`, "session_dead"},
		{"risk control", 200, `{"code":40105,"message":"操作过于频繁"}`, "soft_rate"},
		{"insufficient", 402, `{"message":"积分不足"}`, "hard_credit"},
		{"not found", 404, `{}`, "not_found"},
		{"rate", 429, `{}`, "soft_rate"},
		{"server", 503, `{}`, "server"},
		{"client", 400, `{}`, "bad_params"},
	}
	for _, c := range cases {
		if got := Classify(c.status, c.body).String(); got != c.want {
			t.Errorf("%s: got %s want %s", c.name, got, c.want)
		}
	}
}

func TestParseIdentity(t *testing.T) {
	// header.payload.sig，payload = {"accountId":"42","accountName":"u","exp":1700000000}
	token := "eyJhbGciOiJub25lIn0.eyJhY2NvdW50SWQiOiI0MiIsImFjY291bnROYW1lIjoidSIsImV4cCI6MTcwMDAwMDAwMH0.sig"
	id, err := ParseIdentity(token)
	if err != nil {
		t.Fatal(err)
	}
	if id.UID != "42" || id.Nickname != "u" || id.ExpiresAt.Unix() != 1700000000 {
		t.Fatalf("unexpected identity: %+v", id)
	}
}

func TestModelRejectIs400Not404(t *testing.T) {
	c := New()
	_, status, body, err := c.ChatStream(&auth.Auth{AccessToken: "a.b.c"}, []byte(`{"model":"no-such-model"}`))
	if err != nil {
		t.Fatal(err)
	}
	if status != 400 {
		t.Fatalf("local model rejection must be 400, got %d", status)
	}
	if !strings.Contains(string(body), "teleagent_model_not_found") {
		t.Fatalf("missing local model marker: %s", body)
	}
}

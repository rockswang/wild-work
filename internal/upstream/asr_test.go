package upstream

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wild-work/internal/auth"
	"wild-work/internal/provider"
)

// TestTranscribeSuccess 走真实 HTTP 链路（假上游）：multipart 字段名 audio、
// Authorization Bearer、返回 {"text":"..."} 解析成文本。
func TestTranscribeSuccess(t *testing.T) {
	var gotPath, gotAuth, gotCT, gotFile, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotCT = r.Header.Get("Content-Type")
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			t.Errorf("server parse multipart: %v", err)
			http.Error(w, "bad multipart", 400)
			return
		}
		part, fh, err := r.FormFile("audio")
		if err != nil {
			t.Errorf("missing audio field: %v", err)
			http.Error(w, "no audio", 400)
			return
		}
		defer part.Close()
		gotFile = fh.Filename
		b, _ := io.ReadAll(part)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"你好世界","audio_duration_ms":1000,"voice_format":"wav"}`)
	}))
	defer srv.Close()

	c := &Client{
		HTTP:          srv.Client(),
		BillingBaseCN: srv.URL,
	}
	a := &auth.Auth{Kind: "workbuddy", AccessToken: "tok-asr", UID: "uid-1", Domain: "www.codebuddy.cn"}
	text, err := c.Transcribe(a, []byte("RIFFfakeaudio"), "clip.wav", "audio/wav")
	if err != nil {
		t.Fatalf("Transcribe error: %v", err)
	}
	if text != "你好世界" {
		t.Errorf("text = %q, want 你好世界", text)
	}
	if gotPath != "/agenttool/v1/asr" {
		t.Errorf("path = %q, want /agenttool/v1/asr", gotPath)
	}
	if gotAuth != "Bearer tok-asr" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if !strings.HasPrefix(gotCT, "multipart/form-data; boundary=") {
		t.Errorf("Content-Type = %q, want multipart", gotCT)
	}
	if gotFile != "clip.wav" {
		t.Errorf("filename = %q, want clip.wav", gotFile)
	}
	if gotBody != "RIFFfakeaudio" {
		t.Errorf("audio bytes roundtrip mismatch: %q", gotBody)
	}
}

// TestTranscribeDefaultsAudioName 缺省 filename/contentType 时用 audio.wav / audio/wav。
func TestTranscribeDefaultsAudioName(t *testing.T) {
	var gotFile string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(4 << 20); err == nil {
			if _, fh, err := r.FormFile("audio"); err == nil {
				gotFile = fh.Filename
			}
		}
		_, _ = io.WriteString(w, `{"text":""}`)
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BillingBaseCN: srv.URL}
	a := &auth.Auth{Kind: "workbuddy", AccessToken: "t", Domain: "www.codebuddy.cn"}
	if _, err := c.Transcribe(a, []byte("x"), "", ""); err != nil {
		t.Fatalf("Transcribe error: %v", err)
	}
	if gotFile != "audio.wav" {
		t.Errorf("default filename = %q, want audio.wav", gotFile)
	}
}

// TestTranscribeUpstreamErrorIsTyped 401 必须返回 *provider.Error；
// 裸 401 不是登录态失效（账号保留），只有正文说 invalid_grant/revoked 才是。
func TestTranscribeUpstreamErrorIsTyped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BillingBaseCN: srv.URL}
	a := &auth.Auth{Kind: "workbuddy", AccessToken: "bad", Domain: "www.codebuddy.cn"}
	_, err := c.Transcribe(a, []byte("x"), "a.wav", "audio/wav")
	if err == nil {
		t.Fatal("expected error for 401, got nil")
	}
	pe, ok := err.(*provider.Error)
	if !ok {
		t.Fatalf("error type = %T, want *provider.Error", pe)
	}
	if pe.Kind != ErrClient {
		t.Errorf("kind = %v, want ErrClient（裸 401 不判登录态死亡）", pe.Kind)
	}
	if pe.Status != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", pe.Status)
	}

	gone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"code":12153,"msg":"refresh token failed: invalid_grant: Invalid refresh token"}`)
	}))
	defer gone.Close()
	c2 := &Client{HTTP: gone.Client(), BillingBaseCN: gone.URL}
	if _, err := c2.Transcribe(a, []byte("x"), "a.wav", "audio/wav"); err == nil {
		t.Fatal("expected error for invalid_grant, got nil")
	} else if pe, ok := err.(*provider.Error); !ok || pe.Kind != ErrSessionDead {
		t.Errorf("invalid_grant kind = %v, want ErrSessionDead", err)
	}
}

// TestTranscribeRejectsMalformedJSON 200 但返回非 JSON 时给 ErrServer（不是裸 error）。
func TestTranscribeRejectsMalformedJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `<html>gateway</html>`)
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BillingBaseCN: srv.URL}
	a := &auth.Auth{Kind: "workbuddy", AccessToken: "t", Domain: "www.codebuddy.cn"}
	_, err := c.Transcribe(a, []byte("x"), "a.wav", "audio/wav")
	if err == nil {
		t.Fatal("expected parse error")
	}
	pe, ok := err.(*provider.Error)
	if !ok || pe.Kind != ErrServer {
		t.Errorf("error = %#v, want *provider.Error ErrServer", err)
	}
}

// 客户端传来的 filename/contentType 含 CR/LF 时不得向 part 头注入额外行。
func TestTranscribeSanitizesPartHeaders(t *testing.T) {
	var gotDisp, gotEvilHdr string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 原始 part 头不可直接读；用 ParseMultipartForm 后看解析出的 part 头是否带注入键
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			t.Errorf("parse multipart: %v", err)
		}
		_, fh, err := r.FormFile("audio")
		if err != nil {
			t.Errorf("missing audio: %v", err)
			http.Error(w, "no audio", 400)
			return
		}
		gotDisp = fh.Filename
		gotEvilHdr = fh.Header.Get("X-Evil")
		_, _ = io.WriteString(w, `{"text":"ok"}`)
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), BillingBaseCN: srv.URL}
	a := &auth.Auth{Kind: "workbuddy", AccessToken: "t", Domain: "www.codebuddy.cn"}
	_, err := c.Transcribe(a, []byte("x"), "a.wav\"\r\nX-Evil: 1\r\n\"", "audio/wav\r\nX-Evil: 1")
	if err != nil {
		t.Fatalf("Transcribe error: %v", err)
	}
	if gotEvilHdr != "" {
		t.Errorf("part header injection succeeded: X-Evil=%q", gotEvilHdr)
	}
	if strings.ContainsAny(gotDisp, "\r\n") {
		t.Errorf("filename still has CR/LF: %q", gotDisp)
	}
}

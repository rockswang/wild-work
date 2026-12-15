// handler_audio_test.go /v1/audio/transcriptions 端点的单元测试：
// multipart 解析、字段名（file / audio）、response_format、渠道路由、错误映射。
package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"wild-work/internal/auth"
	"wild-work/internal/pool"
	"wild-work/internal/provider"
)

// fakeTranscriber 实现 provider.AudioTranscriber，记录收到的字节与调用次数。
type fakeTranscriber struct {
	echoUpstream
	mu      sync.Mutex
	calls   int
	lastRaw []byte
	lastFn  string
	lastCT  string
	text    string
	err     error
}

func (f *fakeTranscriber) Transcribe(a *auth.Auth, audio []byte, filename, contentType string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.lastRaw = append([]byte(nil), audio...)
	f.lastFn = filename
	f.lastCT = contentType
	if f.err != nil {
		return "", f.err
	}
	return f.text, nil
}

func newAudioHandler(t *testing.T, up provider.Upstream) *Handler {
	t.Helper()
	p := pool.New(t.TempDir() + "/state-wb.json")
	p.Add(&auth.Auth{UID: "wb-uid", AccessToken: "AT", ExpiresAt: time.Now().Add(time.Hour).Unix()})
	return NewHandler(Config{
		Runtimes: map[provider.Kind]*Runtime{
			provider.WorkBuddy: {Kind: provider.WorkBuddy, Pool: p, Upstream: up},
		},
		SoftCooldown: time.Minute, ErrThreshold: 3, ErrCooldown: time.Minute,
	})
}

// buildAudioMultipart 构造上传请求体：field 指定字段名，model 空则不带。
func buildAudioMultipart(t *testing.T, field, model string, audio []byte, extra map[string]string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if model != "" {
		_ = mw.WriteField("model", model)
	}
	for k, v := range extra {
		_ = mw.WriteField(k, v)
	}
	part, err := mw.CreateFormFile(field, "clip.wav")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	_, _ = part.Write(audio)
	_ = mw.Close()
	return buf.Bytes(), mw.FormDataContentType()
}

func TestAudioTranscriptionsSuccess(t *testing.T) {
	f := &fakeTranscriber{text: "你好世界"}
	h := newAudioHandler(t, f)

	body, ct := buildAudioMultipart(t, "file", "workbuddy/deepseek-v4.1-flash", []byte("RIFF"), nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", bytes.NewReader(body))
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if out.Text != "你好世界" {
		t.Errorf("text = %q, want 你好世界", out.Text)
	}
	if f.calls != 1 {
		t.Errorf("transcribe calls = %d, want 1", f.calls)
	}
	if string(f.lastRaw) != "RIFF" {
		t.Errorf("audio bytes = %q, want RIFF", f.lastRaw)
	}
}

// audio 字段（workbuddy2api-hub 同款）也要能收。
func TestAudioTranscriptionsAcceptsAudioField(t *testing.T) {
	f := &fakeTranscriber{text: "ok"}
	h := newAudioHandler(t, f)
	body, ct := buildAudioMultipart(t, "audio", "workbuddy/m", []byte("WAV"), nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", bytes.NewReader(body))
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if f.calls != 1 {
		t.Errorf("calls = %d, want 1", f.calls)
	}
}

// 省略 model 时默认路由到 workbuddy。
func TestAudioTranscriptionsDefaultsToWorkBuddy(t *testing.T) {
	f := &fakeTranscriber{text: "ok"}
	h := newAudioHandler(t, f)
	body, ct := buildAudioMultipart(t, "file", "", []byte("WAV"), nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", bytes.NewReader(body))
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if f.calls != 1 {
		t.Errorf("calls = %d, want 1", f.calls)
	}
}

// response_format=text 返回纯文本。
func TestAudioTranscriptionsResponseFormatText(t *testing.T) {
	f := &fakeTranscriber{text: "纯文本"}
	h := newAudioHandler(t, f)
	body, ct := buildAudioMultipart(t, "file", "workbuddy/m", []byte("WAV"),
		map[string]string{"response_format": "text"})
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", bytes.NewReader(body))
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != "纯文本" {
		t.Errorf("body = %q, want 纯文本", got)
	}
}

// 缺 file/audio 字段 → 400 invalid_request。
func TestAudioTranscriptionsMissingFile(t *testing.T) {
	f := &fakeTranscriber{text: "ok"}
	h := newAudioHandler(t, f)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("model", "workbuddy/m")
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

// 非 multipart → 400。
func TestAudioTranscriptionsNonMultipart(t *testing.T) {
	h := newAudioHandler(t, &fakeTranscriber{text: "ok"})
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", strings.NewReader(`{"model":"workbuddy/m"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

// 渠道不支持转写（上游未实现 AudioTranscriber）→ 400 invalid_model。
func TestAudioTranscriptionsUnsupportedChannel(t *testing.T) {
	h := newAudioHandler(t, echoUpstream{})
	body, ct := buildAudioMultipart(t, "file", "workbuddy/m", []byte("WAV"), nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", bytes.NewReader(body))
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400, body=%s", rec.Code, rec.Body.String())
	}
}

// 上游 401（ErrSessionDead）映射为 401。
func TestAudioTranscriptionsUpstreamSessionDead(t *testing.T) {
	f := &fakeTranscriber{err: &provider.Error{Kind: provider.ErrSessionDead, Status: 401, Msg: "bad token"}}
	h := newAudioHandler(t, f)
	body, ct := buildAudioMultipart(t, "file", "workbuddy/m", []byte("WAV"), nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", bytes.NewReader(body))
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401, body=%s", rec.Code, rec.Body.String())
	}
}

// 上游 429 软限流映射为 429。
func TestAudioTranscriptionsUpstreamSoftRate(t *testing.T) {
	f := &fakeTranscriber{err: &provider.Error{Kind: provider.ErrSoftRate, Status: 429, Msg: "slow down"}}
	h := newAudioHandler(t, f)
	body, ct := buildAudioMultipart(t, "file", "workbuddy/m", []byte("WAV"), nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", bytes.NewReader(body))
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429, body=%s", rec.Code, rec.Body.String())
	}
}

// 上游 401（ErrSessionDead）必须给账号打上 SessionDead 标记（不只是换号/透传）。
func TestAudioTranscriptionsMarksSessionDead(t *testing.T) {
	f := &fakeTranscriber{err: &provider.Error{Kind: provider.ErrSessionDead, Status: 401, Msg: "bad token"}}
	h := newAudioHandler(t, f)
	body, ct := buildAudioMultipart(t, "file", "workbuddy/m", []byte("WAV"), nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", bytes.NewReader(body))
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	st, ok := h.cfg.Runtimes[provider.WorkBuddy].Pool.Status("wb-uid")
	if !ok || !st.SessionDead {
		t.Fatalf("session dead not marked: ok=%v status=%+v", ok, st)
	}
}

// 上游 429（ErrSoftRate）必须给该模型打模型级冷却，且下一请求不再先打这个坏号。
func TestAudioTranscriptionsCoolsOnSoftRate(t *testing.T) {
	f := &fakeTranscriber{err: &provider.Error{Kind: provider.ErrSoftRate, Status: 429, Msg: "slow down"}}
	h := newAudioHandler(t, f)
	body, ct := buildAudioMultipart(t, "file", "workbuddy/m", []byte("WAV"), nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", bytes.NewReader(body))
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	st, ok := h.cfg.Runtimes[provider.WorkBuddy].Pool.Status("wb-uid")
	if !ok || st.ModelCooling == nil || !st.ModelCooling["workbuddy/m"].After(time.Now()) {
		t.Fatalf("model cooling not marked: ok=%v cool=%v", ok, st.ModelCooling)
	}
	// 第二轮：全部账号都该被跳过后 503，不再打上游
	calls := f.calls
	body, ct = buildAudioMultipart(t, "file", "workbuddy/m", []byte("WAV"), nil)
	req = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", bytes.NewReader(body))
	req.Header.Set("Content-Type", ct)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("2nd status = %d, want 503 body=%s", rec.Code, rec.Body.String())
	}
	if f.calls != calls {
		t.Errorf("2nd request hit upstream again: calls=%d -> %d", calls, f.calls)
	}
}

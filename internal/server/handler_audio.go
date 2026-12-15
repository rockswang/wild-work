// handler_audio.go OpenAI 兼容语音转写端点：POST /v1/audio/transcriptions。
//
// 形状对齐 OpenAI Whisper API：客户端 multipart 上传，字段名 file（也收 audio），
// 另可带 model / language / prompt / response_format；响应默认 {"text":"..."}，
// response_format=text 时返回纯文本。
//
// 路由到具体渠道的方式：`model` 决定渠道（沿用 /v1/chat/completions 的显式前缀
// 规则，如 `workbuddy/<model>`；省略 model 时默认 workbuddy 渠道——语音转写目前
// 只有该渠道实现）。实际转写走 provider.AudioTranscriber（当前仅 workbuddy）。
package server

import (
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"wild-work/internal/provider"
)

// transcriptionMaxAudio 单次上传音频上限（与 OpenAI Whisper 25MB 对齐）。
const transcriptionMaxAudio = 25 << 20

func (h *Handler) audioTranscriptions(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request",
			"content-type must be multipart/form-data")
		return
	}
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request", "parse multipart: "+err.Error())
		return
	}
	model := strings.TrimSpace(r.FormValue("model"))
	responseFormat := strings.TrimSpace(r.FormValue("response_format"))

	// 取音频：OpenAI 字段名 file；部分客户端用 audio（workbuddy2api-hub 同款）。
	var raw []byte
	var filename, contentType string
	for _, key := range []string{"file", "audio"} {
		fhs := r.MultipartForm.File[key]
		if len(fhs) == 0 {
			continue
		}
		fh := fhs[0]
		f, err := fh.Open()
		if err != nil {
			writeOpenAIError(w, http.StatusBadRequest, "invalid_request", "open audio part: "+err.Error())
			return
		}
		raw, err = io.ReadAll(io.LimitReader(f, transcriptionMaxAudio+1))
		f.Close()
		if err != nil {
			writeOpenAIError(w, http.StatusBadRequest, "invalid_request", "read audio part: "+err.Error())
			return
		}
		filename, contentType = fh.Filename, fh.Header.Get("Content-Type")
		break
	}
	if len(raw) == 0 {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request", "missing required field: file (or audio)")
		return
	}
	if len(raw) > transcriptionMaxAudio {
		writeOpenAIError(w, http.StatusRequestEntityTooLarge, "request_too_large",
			"audio exceeds 25MB limit")
		return
	}

	// 模型 → 渠道。省略 model 时默认 workbuddy（当前唯一实现音频转写的渠道）。
	if model == "" {
		model = provider.PublicModelID(provider.WorkBuddy, "workbuddy-asr")
	}
	rt, _, err := h.runtimeForModel(model)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_model", err.Error())
		return
	}
	tr, ok := rt.Upstream.(provider.AudioTranscriber)
	if !ok {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_model",
			"渠道 "+provider.DisplayName(rt.Kind)+" 不支持语音转写")
		return
	}
	platform := provider.DisplayName(rt.Kind)

	acct := h.pickWithSticky(rt, model)
	if acct == nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "no_healthy_account",
			platform+" 渠道无可用账号（全部冷却/登录态失效），请在面板检查账号状态")
		return
	}

	maxAttempts := len(rt.Pool.List())
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	tried := make(map[string]bool, maxAttempts)
	var firstErr error
	var text string
	done := false
	for attempt := 0; acct != nil && attempt < maxAttempts; attempt++ {
		out, terr := tr.Transcribe(acct, raw, filename, contentType)
		if terr == nil {
			rt.Pool.NoteSuccess(acct.UID)
			if attempt > 0 {
				h.stickyPin(rt, acct.UID)
			}
			h.stickySuccess(rt)
			text = out
			done = true
			break
		}
		tried[acct.UID] = true
		if firstErr == nil {
			firstErr = terr
		}
		h.stickyClear(rt)
		var pe *provider.Error
		if errors.As(terr, &pe) && pe != nil && pe.Kind.Rotatable() {
			next := rt.Pool.PickExcludingForModel(tried, model)
			if next == nil {
				break
			}
			log.Printf("audio rotate platform=%s model=%s from=%s to=%s reason=%v",
				platform, model, acct.UID, next.UID, terr)
			acct = next
			continue
		}
		break
	}
	if !done {
		if firstErr == nil {
			firstErr = errors.New("transcription failed")
		}
		h.writeAudioError(w, platform, firstErr)
		return
	}

	if responseFormat == "text" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(text))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": text})
}

// writeAudioError 把转写失败映射为 OpenAI 形状的错误响应。
func (h *Handler) writeAudioError(w http.ResponseWriter, platform string, err error) {
	var pe *provider.Error
	if errors.As(err, &pe) && pe != nil {
		status := http.StatusBadGateway
		switch pe.Kind {
		case provider.ErrSoftRate:
			status = http.StatusTooManyRequests
		case provider.ErrHardCredit:
			status = http.StatusPaymentRequired
		case provider.ErrSessionDead:
			status = http.StatusUnauthorized
		case provider.ErrClient:
			status = http.StatusBadRequest
		case provider.ErrServer:
			status = http.StatusBadGateway
		}
		writeOpenAIError(w, status, "upstream_error",
			platform+" 语音转写失败: "+pe.Msg)
		return
	}
	writeOpenAIError(w, http.StatusBadGateway, "upstream_error",
		platform+" 语音转写失败: "+err.Error())
}

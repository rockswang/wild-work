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

	"wild-work/internal/auth"
	"wild-work/internal/pool"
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
		model = provider.PublicModelID(provider.WorkBuddy, defaultASRModelID)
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
		if errors.As(terr, &pe) {
			// 账号级错误必须罚号（与 chat / 生图同口径）：只换号不冷却会让登录态失效或
			// 限流的坏号永远留在池里被挑中（生图路径同款 penalizeImage）。
			if !h.penalizeAudio(rt, platform, model, acct, terr) {
				break
			}
		} else {
			// 传输层错误：同一 host，与账号健康无关 ⇒ 不罚号不换号（R109 口径）。
			log.Printf("audio transport error platform=%s uid=%s err=%v", platform, acct.UID, terr)
			break
		}
		next := rt.Pool.PickExcludingForModel(tried, model)
		if next == nil {
			break
		}
		log.Printf("audio rotate platform=%s model=%s from=%s to=%s reason=%v",
			platform, model, acct.UID, next.UID, terr)
		acct = next
		continue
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

// penalizeAudio 按错误类别施加账号惩罚，返回**是否值得换号继续本请求**
// （与 penalizeImage 逐项同构：每个类别在惩罚表与响应表里一一对应）。
func (h *Handler) penalizeAudio(rt *Runtime, platform, model string, acct *auth.Auth, err error) bool {
	var pe *provider.Error
	if !errors.As(err, &pe) || pe == nil {
		return false
	}
	switch pe.Kind {
	case provider.ErrSessionDead:
		rt.Pool.MarkSessionDead(acct.UID, pe.Msg)
		log.Printf("audio session dead platform=%s uid=%s err=%s", platform, acct.UID, pe.Msg)
	case provider.ErrSoftRate:
		rt.Pool.CooldownModel(acct.UID, model, h.softRateCooldown(pe.Msg), "语音转写限流: "+pe.Msg)
		log.Printf("audio rate limited platform=%s uid=%s model=%s err=%s", platform, acct.UID, model, pe.Msg)
	case provider.ErrHardCredit:
		rt.Pool.Cooldown(acct.UID, pool.CoolHard, h.hardCooldown(), "语音转写余额/权益不足")
		log.Printf("audio hard credit platform=%s uid=%s err=%s", platform, acct.UID, pe.Msg)
	case provider.ErrWafBlock, provider.ErrAccountFault:
		rt.Pool.Cooldown(acct.UID, pool.CoolSoft, h.cfg.SoftCooldown, pe.Kind.String())
		log.Printf("audio waf/fault platform=%s uid=%s kind=%s err=%s", platform, acct.UID, pe.Kind, pe.Msg)
	case provider.ErrContentBlocked, provider.ErrPromptTooLong, provider.ErrBadParams, provider.ErrPassthrough:
		// 请求内容/形态问题：不罚号（但仍允许换号，与 chat 的 ErrClient 口径一致）
		log.Printf("audio request rejected platform=%s uid=%s kind=%s err=%s", platform, acct.UID, pe.Kind, pe.Msg)
	default:
		log.Printf("audio upstream error platform=%s uid=%s kind=%s err=%s", platform, acct.UID, pe.Kind, pe.Msg)
	}
	return pe.Kind.Rotatable()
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

// handler_models_audio_test.go /v1/models 里语音转写条目的行为锁定（R182）：
//   - 无账号 → 不出现（与其它模型同条件）
//   - 有 workbuddy 账号且实现了 AudioTranscriber → 出现一条 workbuddy/workbuddy-asr，
//     owned_by=workbuddy，带 capabilities:["audio_transcription"]
//   - 未实现 AudioTranscriber 的渠道 → 不出现
//   - 不受目录缓存与模型过滤影响：目录为空、静态表为空时仍出现
package server

import (
	"testing"

	"wild-work/internal/auth"
	"wild-work/internal/pool"
	"wild-work/internal/provider"
)

// asrModelsUpstream 在 modelsUpstream 基础上实现 AudioTranscriber，代表「能转写」的渠道。
type asrModelsUpstream struct {
	modelsUpstream
}

func (u *asrModelsUpstream) Transcribe(*auth.Auth, []byte, string, string) (string, error) {
	return "ok", nil
}

// newModelsAudioHandler 装配一个 workbuddy 渠道；withAccount 控制是否有账号，
// asr 控制上游是否实现 AudioTranscriber，infos 是目录/静态表内容。
func newModelsAudioHandler(t *testing.T, withAccount, asr bool, infos []provider.ModelInfo) *Handler {
	t.Helper()
	p := pool.New(t.TempDir() + "/state-ma.json")
	if withAccount {
		p.Add(&auth.Auth{UID: "ma-uid"})
	}
	var up provider.Upstream = &modelsUpstream{infos: infos}
	if asr {
		up = &asrModelsUpstream{modelsUpstream{infos: infos}}
	}
	return NewHandler(Config{
		Runtimes: map[provider.Kind]*Runtime{
			provider.WorkBuddy: {Kind: provider.WorkBuddy, Pool: p, Upstream: up, StaticModels: infos},
		},
		APIKey: "k",
	})
}

func findModel(t *testing.T, data []map[string]any, id string) map[string]any {
	t.Helper()
	for _, e := range data {
		if e["id"] == id {
			return e
		}
	}
	return nil
}

// 无账号：ASR 条目不出现（与其它模型同条件）。
func TestModelsAudioHiddenWithoutAccount(t *testing.T) {
	h := newModelsAudioHandler(t, false, true, nil)
	if e := findModel(t, getModels(t, h), "workbuddy/workbuddy-asr"); e != nil {
		t.Fatalf("无账号时不应出现 ASR 条目，却拿到 %v", e)
	}
}

// 有账号 + 实现 AudioTranscriber：出现且 id/owned_by 正确，带用途标记，不带未声明能力。
func TestModelsAudioAppearsWithAccount(t *testing.T) {
	h := newModelsAudioHandler(t, true, true, []provider.ModelInfo{{ID: "deepseek-v4.1-flash"}})
	e := findModel(t, getModels(t, h), "workbuddy/workbuddy-asr")
	if e == nil {
		t.Fatal("有账号且实现 AudioTranscriber 时应出现 workbuddy/workbuddy-asr")
	}
	if e["owned_by"] != "workbuddy" {
		t.Errorf("owned_by = %v, want workbuddy", e["owned_by"])
	}
	if e["object"] != "model" {
		t.Errorf("object = %v, want model", e["object"])
	}
	caps, ok := e["capabilities"].([]any)
	if !ok || len(caps) != 1 || caps[0] != "audio_transcription" {
		t.Errorf("capabilities = %v, want [audio_transcription]", e["capabilities"])
	}
	for _, k := range []string{"context_length", "max_output_tokens", "supports_tools",
		"supports_reasoning", "supports_image_generation", "reasoning", "supported_parameters"} {
		if _, has := e[k]; has {
			t.Errorf("ASR 条目不应声明未声明能力 %q，却出现（R49）", k)
		}
	}
}

// 未实现 AudioTranscriber 的渠道不出现。
func TestModelsAudioAbsentWhenNotTranscriber(t *testing.T) {
	h := newModelsAudioHandler(t, true, false, []provider.ModelInfo{{ID: "deepseek-v4.1-flash"}})
	data := getModels(t, h)
	if e := findModel(t, data, "workbuddy/workbuddy-asr"); e != nil {
		t.Fatalf("渠道未实现 AudioTranscriber 时不应出现 ASR 条目，却拿到 %v", e)
	}
	// 同时确认其它模型照常出现，不误伤。
	if findModel(t, data, "workbuddy/deepseek-v4.1-flash") == nil {
		t.Error("普通模型应照常出现在清单里")
	}
}

// 不受目录缓存与模型过滤影响：目录与静态表都为空时仍出现。
func TestModelsAudioSurvivesEmptyCatalog(t *testing.T) {
	h := newModelsAudioHandler(t, true, true, []provider.ModelInfo{})
	if e := findModel(t, getModels(t, h), "workbuddy/workbuddy-asr"); e == nil {
		t.Fatal("目录为空时 ASR 条目仍应出现（它是渠道能力，不是目录条目）")
	}
}

// 有模型过滤时也不摘掉 ASR 条目（过滤只针对对话模型）。
func TestModelsAudioNotFilteredOut(t *testing.T) {
	h := newModelsAudioHandler(t, true, true, []provider.ModelInfo{{ID: "deepseek-v4.1-flash"}})
	h.getRuntime(provider.WorkBuddy).ModelFilter = func(in []provider.ModelInfo) []provider.ModelInfo {
		return nil // 过滤掉全部对话模型
	}
	data := getModels(t, h)
	if e := findModel(t, data, "workbuddy/workbuddy-asr"); e == nil {
		t.Fatal("模型过滤不应摘掉 ASR 条目")
	}
	if findModel(t, data, "workbuddy/deepseek-v4.1-flash") != nil {
		t.Error("对话模型应按过滤条件被摘掉")
	}
}

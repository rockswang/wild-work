package config

// R179：repair_tool_pairing 的配置语义。
//
// 三个必须锁死的点：
//   - 老配置（没有该字段）⇒ 默认开启（与 Default() 一致，不因升级而静默关闭）；
//   - 显式 false ⇒ 保持关闭（omitempty 一旦加上去，false 会从文件里消失、
//     下次启动又变回 true —— 那样「关掉」这个动作就等于没做）；
//   - 环境变量覆盖与 loop_guard 同口径。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestRepairToolPairingDefaultsOn 新版默认开。
func TestRepairToolPairingDefaultsOn(t *testing.T) {
	if !Default().RepairToolPairing {
		t.Fatal("Default() 必须开启悬空 tool_call 修补")
	}
}

// TestRepairToolPairingLegacyConfigDefaultsOn 老配置缺该字段 ⇒ 仍然开启（不能因升级静默关掉）。
func TestRepairToolPairingLegacyConfigDefaultsOn(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	if err := os.WriteFile(p, []byte(`{"api_key":"k"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !c.RepairToolPairing {
		t.Fatal("老配置缺 repair_tool_pairing 时应回落到默认开启")
	}
}

// TestRepairToolPairingExplicitOffSurvives 显式关闭必须能落盘并在重新加载后保持关闭。
func TestRepairToolPairingExplicitOffSurvives(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	c := Default()
	c.RepairToolPairing = false
	if err := Save(c, p); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	// 字段必须真的写进文件：加了 omitempty 就会在这里消失，用户关掉后重启又变回开启。
	var shape map[string]json.RawMessage
	if err := json.Unmarshal(raw, &shape); err != nil {
		t.Fatal(err)
	}
	if _, ok := shape["repair_tool_pairing"]; !ok {
		t.Fatalf("关闭态未落盘（字段被 omitempty 吃掉）：%s", raw)
	}
	back, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if back.RepairToolPairing {
		t.Fatal("显式关闭后重新加载又变回开启")
	}
}

// TestRepairToolPairingEnvOverride 环境变量覆盖与 loop_guard 同口径。
func TestRepairToolPairingEnvOverride(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	if err := os.WriteFile(p, []byte(`{"api_key":"k"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"0", "false", "FALSE", "no"} {
		t.Setenv("WILDWORK_REPAIR_TOOL_PAIRING", v)
		c, err := Load(p)
		if err != nil {
			t.Fatalf("Load(%q): %v", v, err)
		}
		if c.RepairToolPairing {
			t.Fatalf("WILDWORK_REPAIR_TOOL_PAIRING=%q 应关闭修补", v)
		}
	}
	t.Setenv("WILDWORK_REPAIR_TOOL_PAIRING", "1")
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !c.RepairToolPairing {
		t.Fatal("WILDWORK_REPAIR_TOOL_PAIRING=1 应开启修补")
	}
}

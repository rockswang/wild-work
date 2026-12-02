package app

// R179：「悬空 tool_call 修补」开关在 app 层的两条接线。
//
//   - SetRepairToolPairing：写配置 + 落盘 + 推 syncer（面板保存后必须热生效，
//     否则面板显示「已关闭」而转发路径仍在修补）；
//   - State()：下发 repair_tool_pairing 回显，否则面板每次打开都渲染成默认值，
//     用户改过的关闭状态在界面上「自己变回开启」。

import (
	"path/filepath"
	"testing"

	"wild-work/internal/auth"
	"wild-work/internal/config"
	"wild-work/internal/pool"
	"wild-work/internal/provider"
)

func TestSetRepairToolPairingPersistsAndPushesSyncer(t *testing.T) {
	a, _ := newTestApp(t, provider.WorkBuddy, &fakeUpstream{remain: 1}, "uid-1")

	var pushed []bool
	a.SetRepairToolPairingSyncer(func(on bool) { pushed = append(pushed, on) })

	// 默认开 ⇒ State 回显必须为 true（面板据此渲染，缺省不能被读成 false）
	if st := a.GetState(); !st.RepairToolPairing {
		t.Fatal("默认态 State().repair_tool_pairing 应为 true")
	}

	if err := a.SetRepairToolPairing(false); err != nil {
		t.Fatalf("SetRepairToolPairing(false): %v", err)
	}
	if len(pushed) != 1 || pushed[0] != false {
		t.Fatalf("syncer 未被推送关闭态：%v", pushed)
	}
	if st := a.GetState(); st.RepairToolPairing {
		t.Fatal("关闭后 State().repair_tool_pairing 仍为 true（面板会显示成开启）")
	}

	// 落盘：重新加载配置必须保持关闭（否则重启后又自动开启）
	back, err := config.Load(filepath.Join(filepath.Dir(a.cfgPath), "config.json"))
	if err != nil {
		t.Fatalf("重新加载配置失败：%v", err)
	}
	if back.RepairToolPairing {
		t.Fatal("关闭态未落盘：重新加载又变成开启")
	}

	if err := a.SetRepairToolPairing(true); err != nil {
		t.Fatalf("SetRepairToolPairing(true): %v", err)
	}
	if len(pushed) != 2 || pushed[1] != true {
		t.Fatalf("syncer 未被推送开启态：%v", pushed)
	}
	if st := a.GetState(); !st.RepairToolPairing {
		t.Fatal("重新开启后 State() 仍为 false")
	}
}

// 未注入 syncer 时（例如测试/嵌入场景）不得 panic，配置照样落盘。
func TestSetRepairToolPairingWithoutSyncer(t *testing.T) {
	a, _ := newTestApp(t, provider.WorkBuddy, &fakeUpstream{remain: 1}, "uid-2")
	if err := a.SetRepairToolPairing(false); err != nil {
		t.Fatalf("无 syncer 时不应报错：%v", err)
	}
	if a.cfg.RepairToolPairing {
		t.Fatal("配置未更新")
	}
}

// 编译期护栏：Auth/pool 依赖保持（newTestApp 用），避免 import 被未来重构悄悄删掉。
var _ = auth.Auth{}
var _ = pool.New

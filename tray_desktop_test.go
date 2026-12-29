package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"keymote/internal/app"
	"keymote/internal/au05"
	"keymote/internal/config"
	"keymote/internal/targets"
)

func TestFormatTrayStatusHeader(t *testing.T) {
	cases := []struct {
		name string
		st   app.TraySummary
		want string
	}{
		{
			name: "online with battery and idle",
			st: app.TraySummary{
				DeviceConnected:  true,
				DeviceOnline:     true,
				DeviceTransport:  "iokit",
				BatteryLevel:     85,
				ActiveTargetName: "Antigravity",
				ActiveStatus:     targets.StatusIdle,
			},
			want: "AU05 在线 85% · 目标: Antigravity (空闲)",
		},
		{
			name: "online without battery and running",
			st: app.TraySummary{
				DeviceConnected:  true,
				DeviceOnline:     true,
				DeviceTransport:  "iokit",
				BatteryLevel:     0,
				ActiveTargetName: "Codex",
				ActiveStatus:     targets.StatusRunning,
			},
			want: "AU05 在线 · 目标: Codex (运行中)",
		},
		{
			name: "sleeping and waiting approval",
			st: app.TraySummary{
				DeviceConnected:  true,
				DeviceOnline:     false,
				DeviceTransport:  "iokit",
				BatteryLevel:     60,
				ActiveTargetName: "Claude Code",
				ActiveStatus:     targets.StatusWaitingApproval,
			},
			want: "AU05 休眠中 · 目标: Claude Code (待确认)",
		},
		{
			name: "disconnected and done",
			st: app.TraySummary{
				DeviceConnected: false,
				DeviceOnline:    false,
				DeviceTransport: "iokit",
				ActiveTargetID:  "cursor",
				ActiveStatus:    targets.StatusDone,
			},
			want: "AU05 未连接 · 目标: cursor (已完成)",
		},
		{
			name: "virtual and error",
			st: app.TraySummary{
				DeviceConnected:  true,
				DeviceOnline:     true,
				DeviceTransport:  "virtual",
				ActiveTargetName: "Cursor",
				ActiveStatus:     targets.StatusError,
			},
			want: "虚拟 AU05 · 目标: Cursor (出错)",
		},
		{
			name: "empty target and offline",
			st: app.TraySummary{
				DeviceConnected: false,
				ActiveStatus:    targets.StatusOffline,
			},
			want: "AU05 未连接 · 目标: 未选定 (离线)",
		},
		{
			name: "unknown status",
			st: app.TraySummary{
				DeviceConnected:  true,
				DeviceOnline:     true,
				ActiveTargetName: "Antigravity",
				ActiveStatus:     targets.AgentStatus("custom_state"),
			},
			want: "AU05 在线 · 目标: Antigravity (未知)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatTrayStatusHeader(tc.st)
			if got != tc.want {
				t.Fatalf("formatTrayStatusHeader() = %q, want %q", got, tc.want)
			}
			if strings.Contains(strings.ToLower(got), "idle") {
				t.Fatalf("header leaked raw English status: %q", got)
			}
		})
	}
}

func TestFormatTrayToolTip(t *testing.T) {
	st := app.TraySummary{
		DeviceConnected:  true,
		DeviceOnline:     true,
		DeviceTransport:  "iokit",
		BatteryLevel:     92,
		ActiveTargetName: "Antigravity",
		ActiveStatus:     targets.StatusIdle,
	}
	want := "Keymote v0.5.5 · AU05 在线 92% · 目标: Antigravity (空闲)"
	if got := formatTrayToolTip(st, "0.5.5"); got != want {
		t.Fatalf("formatTrayToolTip() = %q, want %q", got, want)
	}
}

func TestTraySignatureTracksAllVisibleFields(t *testing.T) {
	base := app.TraySummary{
		ActiveTargetID:   "antigravity",
		ActiveTargetName: "Antigravity",
		ActiveStatus:     targets.StatusIdle,
		RoutingMode:      config.RoutingAutoFollow,
		AutoJumpOnKey:    false,
		ActiveLayer:      0,
		LayerNames:       []string{"助手", "切换", "工作区"},
		DeviceConnected:  true,
		DeviceOnline:     true,
		DeviceTransport:  "iokit",
		BatteryLevel:     80,
		PTTJumpToTarget:  false,
	}
	baseSig := traySignature(base)

	mutations := []struct {
		name   string
		mutate func(*app.TraySummary)
	}{
		{"PTTJumpToTarget", func(s *app.TraySummary) { s.PTTJumpToTarget = true }},
		{"DeviceConnected", func(s *app.TraySummary) { s.DeviceConnected = false }},
		{"DeviceOnline", func(s *app.TraySummary) { s.DeviceOnline = false }},
		{"DeviceTransport", func(s *app.TraySummary) { s.DeviceTransport = "virtual" }},
		{"BatteryLevel", func(s *app.TraySummary) { s.BatteryLevel = 79 }},
		{"ActiveTargetID", func(s *app.TraySummary) { s.ActiveTargetID = "codex" }},
		{"ActiveTargetName", func(s *app.TraySummary) { s.ActiveTargetName = "Codex" }},
		{"ActiveStatus", func(s *app.TraySummary) { s.ActiveStatus = targets.StatusRunning }},
		{"RoutingMode", func(s *app.TraySummary) { s.RoutingMode = config.RoutingLocked }},
		{"AutoJumpOnKey", func(s *app.TraySummary) { s.AutoJumpOnKey = true }},
		{"ActiveLayer", func(s *app.TraySummary) { s.ActiveLayer = 1 }},
		{"LayerNames", func(s *app.TraySummary) { s.LayerNames = []string{"助手", "滚屏", "工作区"} }},
	}

	for _, m := range mutations {
		t.Run(m.name, func(t *testing.T) {
			cp := base
			cp.LayerNames = append([]string(nil), base.LayerNames...)
			m.mutate(&cp)
			if got := traySignature(cp); got == baseSig {
				t.Fatalf("mutation %s did not change traySignature (%q)", m.name, got)
			}
		})
	}
}

func TestBuildTrayMenuStructureAndWiring(t *testing.T) {
	rt := &desktopRuntime{}
	st := app.TraySummary{
		ActiveTargetID:   "antigravity",
		ActiveTargetName: "Antigravity",
		ActiveStatus:     targets.StatusIdle,
		RoutingMode:      config.RoutingAutoFollow,
		ActiveLayer:      1,
		LayerNames:       []string{"助手", "切换", "工作区"},
		DeviceConnected:  true,
		DeviceOnline:     true,
		DeviceTransport:  "iokit",
		BatteryLevel:     85,
		PTTJumpToTarget:  true,
	}

	menu := rt.buildTrayMenu(st)
	items := menu.Items()
	// Expected: header, sep, open, sep, layer-0..2, sep, auto-follow, ptt-jump-target, safe-disconnect, sep, quit
	if len(items) != 13 {
		t.Fatalf("got %d menu items, want 13", len(items))
	}

	if items[0].ID != "status-header" || !items[0].Disabled || items[0].Label != "AU05 在线 85% · 目标: Antigravity (空闲)" {
		t.Fatalf("unexpected status header item: %+v", items[0])
	}
	if items[1].Type != mygo.MenuItemSeparator || items[3].Type != mygo.MenuItemSeparator || items[7].Type != mygo.MenuItemSeparator || items[11].Type != mygo.MenuItemSeparator {
		t.Fatalf("expected separators at indices 1, 3, 7, 11")
	}
	if items[2].ID != "open" || items[2].Label != "打开 Keymote" || items[2].Click == nil {
		t.Fatalf("unexpected open item: %+v", items[2])
	}

	wantLayers := []struct {
		id      string
		label   string
		checked bool
	}{
		{"layer-0", "1 · 助手", false},
		{"layer-1", "2 · 切换", true},
		{"layer-2", "3 · 工作区", false},
	}
	for i, wl := range wantLayers {
		it := items[4+i]
		if it.ID != wl.id || it.Label != wl.label || it.Type != mygo.MenuItemRadio || it.Checked != wl.checked || it.Click == nil {
			t.Fatalf("layer item[%d] mismatch: got %+v, want %+v", i, it, wl)
		}
	}

	if items[8].ID != "auto-follow" || items[8].Type != mygo.MenuItemCheckbox || !items[8].Checked || items[8].Click == nil {
		t.Fatalf("unexpected auto-follow item: %+v", items[8])
	}
	if items[9].ID != "ptt-jump-target" || items[9].Label != "语音键按下跳转到目标应用" || items[9].Type != mygo.MenuItemCheckbox || !items[9].Checked || items[9].Click == nil {
		t.Fatalf("unexpected ptt-jump-target item: %+v", items[9])
	}
	if items[10].ID != "safe-disconnect" || items[10].Click == nil {
		t.Fatalf("unexpected safe-disconnect item: %+v", items[10])
	}
	if items[12].ID != "quit" || items[12].Label != "退出 Keymote" || items[12].Click == nil {
		t.Fatalf("unexpected quit item: %+v", items[12])
	}
}

func TestTogglePTTJumpToTargetPreservesOtherFields(t *testing.T) {
	svc, err := app.NewStudioService(app.ServiceOptions{
		Version:          "0.5.5-test",
		ConfigDir:        t.TempDir(),
		HookHomeDir:      t.TempDir(),
		InitialTransport: au05.ModeVirtual,
		DisablePolling:   true,
	})
	if err != nil {
		t.Fatalf("NewStudioService: %v", err)
	}
	defer func() { _ = app.CloseService(svc) }()

	orig := svc.GetSnapshot().PTT
	orig.TriggerKeys = []string{"right_opt"}
	orig.AutoFocusInput = true
	orig.ReleaseDelayMs = 180
	orig.JumpToTargetApp = false
	if _, err := svc.UpdatePTTConfig(orig); err != nil {
		t.Fatalf("UpdatePTTConfig seed: %v", err)
	}

	rt := &desktopRuntime{svc: svc}
	rt.togglePTTJumpToTarget(true)
	got := app.BuildTraySummary(svc)
	if !got.PTTJumpToTarget {
		t.Fatalf("expected TraySummary.PTTJumpToTarget = true after toggle on")
	}
	afterOn := svc.GetSnapshot().PTT
	if !afterOn.JumpToTargetApp || len(afterOn.TriggerKeys) != 1 || afterOn.TriggerKeys[0] != "right_opt" || !afterOn.AutoFocusInput || afterOn.ReleaseDelayMs != 180 {
		t.Fatalf("toggle on altered unrelated PTT fields: %+v", afterOn)
	}

	rt.togglePTTJumpToTarget(false)
	if app.BuildTraySummary(svc).PTTJumpToTarget {
		t.Fatalf("expected TraySummary.PTTJumpToTarget = false after toggle off")
	}
}

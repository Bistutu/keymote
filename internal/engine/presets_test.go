package engine

import (
	"context"
	"strings"
	"testing"

	"keymote/internal/au05"
	"keymote/internal/config"
	"keymote/internal/macos"
	"keymote/internal/targets"
)

func TestK3ModeSwitchWorkflowPresetClampingAndFocusToggle(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	mock.Running["com.google.Chrome"] = true

	// Apply k3_mode_switch preset explicitly (classic_three_layer remains default).
	if err := eng.ApplyKeymapPreset(config.PresetK3ModeSwitch); err != nil {
		t.Fatalf("ApplyKeymapPreset(k3_mode_switch): %v", err)
	}

	// 1. Knob press fires focus toggle-back: Chrome -> Antigravity -> back to Chrome!
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"}
	showEntry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureShortPress})
	if showEntry == nil || !showEntry.OK || showEntry.ActionID != targets.ActionFocus || !strings.Contains(showEntry.Message, "已显示") {
		t.Fatalf("expected knob press to show Antigravity, got %+v", showEntry)
	}
	// Simulate macOS bringing Antigravity to front, then press knob again -> restores Chrome.
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	backEntry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureShortPress})
	if backEntry == nil || !backEntry.OK || backEntry.ActionID != targets.ActionFocus || !strings.Contains(backEntry.Message, "Google Chrome") {
		t.Fatalf("expected second knob press to toggle back to Google Chrome, got %+v", backEntry)
	}

	// 2. K3 switches Scroll (0) -> Session (1) -> knob CW/CCW fires next_session/prev_session cleanly.
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	mgr.HandleFrontmostApp(mock.Frontmost)
	if !eng.IsScrollRotaryEvent(au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW}) {
		t.Fatalf("expected Layer 0 Knob CW to be recognized as scroll rotary event")
	}

	sw1 := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey3, Gesture: au05.GestureShortPress})
	if sw1 == nil || !sw1.OK || eng.ActiveLayer() != 1 || sw1.Message != "已切换：会话切换（旋转旋钮切上下会话）" {
		t.Fatalf("unexpected K3 switch to session mode: layer=%d entry=%+v", eng.ActiveLayer(), sw1)
	}
	if eng.IsScrollRotaryEvent(au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW}) {
		t.Fatalf("expected Layer 1 Knob CW (next_session) NOT to be scroll-coalesced")
	}

	cw1 := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
	cw2 := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
	if cw1 != nil || cw2 != nil {
		t.Fatalf("expected first 2 CW detents absorbed at default SessionSwitchDetents=3, got cw1=%+v cw2=%+v", cw1, cw2)
	}
	cw := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
	if cw == nil || !cw.OK || cw.ActionID != targets.ActionNextSession {
		t.Fatalf("expected next_session on 3rd session-mode CW detent, got %+v", cw)
	}
	assertLastShortcut(t, mock, []string{"opt", "down"})

	ccw1 := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCCW, Gesture: au05.GestureRotateCCW})
	ccw2 := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCCW, Gesture: au05.GestureRotateCCW})
	if ccw1 != nil || ccw2 != nil {
		t.Fatalf("expected first 2 CCW detents absorbed at default SessionSwitchDetents=3, got ccw1=%+v ccw2=%+v", ccw1, ccw2)
	}
	ccw := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCCW, Gesture: au05.GestureRotateCCW})
	if ccw == nil || !ccw.OK || ccw.ActionID != targets.ActionPrevSession {
		t.Fatalf("expected prev_session on 3rd session-mode CCW detent, got %+v", ccw)
	}
	assertLastShortcut(t, mock, []string{"opt", "up"})

	// 3. K3 switches Session (1) -> App (2), then ApplyKeymapPreset("k3_dual_mode") clamps ActiveLayer 2 -> 1!
	sw2 := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey3, Gesture: au05.GestureShortPress})
	if sw2 == nil || !sw2.OK || eng.ActiveLayer() != 2 || sw2.Message != "已切换：应用切换（旋转旋钮切应用）" {
		t.Fatalf("unexpected K3 switch to app mode: layer=%d entry=%+v", eng.ActiveLayer(), sw2)
	}

	syncCounts := map[au05.ControlID]bool{}
	eng.SetDoublePressSyncCallback(func(ctrl au05.ControlID, enabled bool) {
		syncCounts[ctrl] = enabled
	})
	if err := eng.ApplyKeymapPreset(config.PresetK3DualMode); err != nil {
		t.Fatalf("ApplyKeymapPreset(k3_dual_mode): %v", err)
	}
	if len(eng.Layers()) != 2 {
		t.Fatalf("expected 2 layers after applying k3_dual_mode, got %d", len(eng.Layers()))
	}
	if eng.ActiveLayer() != 1 {
		t.Fatalf("expected 3->2 preset switch to clamp ActiveLayer from 2 to 1, got %d", eng.ActiveLayer())
	}
	if syncCounts[au05.ControlKey1] || !syncCounts[au05.ControlKey2] || !syncCounts[au05.ControlKey3] || !syncCounts[au05.ControlKnobPress] {
		t.Fatalf("unexpected double-press sync state after preset apply: %+v", syncCounts)
	}

	// In dual mode, 1 tap of K3 toggles Session (1) -> Scroll (0) and 1 more tap toggles back to Session (1).
	back0 := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey3, Gesture: au05.GestureShortPress})
	if back0 == nil || !back0.OK || eng.ActiveLayer() != 0 {
		t.Fatalf("expected dual mode K3 to toggle 1->0, got layer=%d entry=%+v", eng.ActiveLayer(), back0)
	}
	back1 := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey3, Gesture: au05.GestureShortPress})
	if back1 == nil || !back1.OK || eng.ActiveLayer() != 1 {
		t.Fatalf("expected dual mode K3 to toggle 0->1, got layer=%d entry=%+v", eng.ActiveLayer(), back1)
	}

	// Unknown preset returns an error without mutating layers.
	if err := eng.ApplyKeymapPreset("nonexistent_preset"); err == nil {
		t.Fatalf("expected error for unknown keymap preset")
	}
}

// TestResetLayerRespectsActivePresetAndDoesNotExpand verifies ResetLayer restores the active preset layer
// and rejects out-of-range indices on 2-layer presets instead of appending classic layer 3.
func TestResetLayerRespectsActivePresetAndDoesNotExpand(t *testing.T) {
	eng, _, _ := setupTestEngine(t)

	for _, presetID := range []string{config.PresetK3DualMode, config.PresetDeepReadingFocus, config.PresetTerminalWorkflow} {
		// Step 1: 应用 2 层预设并篡改第 0 层与第 1 层按键。
		if err := eng.ApplyKeymapPreset(presetID); err != nil {
			t.Fatalf("ApplyKeymapPreset(%s): %v", presetID, err)
		}
		orig, ok := config.PresetLayers(presetID)
		if !ok || len(orig) != 2 {
			t.Fatalf("expected 2 layers for %s, ok=%v len=%d", presetID, ok, len(orig))
		}
		mutated := eng.Layers()
		mutated[0].Keys[1].Short = string(targets.ActionCommandPalette)
		mutated[1].Keys[2].Long = string(targets.ActionCommandPalette)
		if err := eng.UpdateLayers(mutated); err != nil {
			t.Fatalf("UpdateLayers(%s): %v", presetID, err)
		}

		// Step 2: 逐层执行 ResetLayer 应恢复为对应预设默认层，且层数始终保持为 2。
		if err := eng.ResetLayer(0); err != nil {
			t.Fatalf("ResetLayer(0) on %s: %v", presetID, err)
		}
		if got := eng.Layers(); len(got) != 2 || got[0].ID != orig[0].ID || got[0].Keys[1].Short != orig[0].Keys[1].Short {
			t.Fatalf("ResetLayer(0) on %s did not restore preset layer 0: got=%+v want=%+v", presetID, got, orig)
		}
		if err := eng.ResetLayer(1); err != nil {
			t.Fatalf("ResetLayer(1) on %s: %v", presetID, err)
		}
		if got := eng.Layers(); len(got) != 2 || got[1].ID != orig[1].ID || got[1].Keys[2].Long != orig[1].Keys[2].Long {
			t.Fatalf("ResetLayer(1) on %s did not restore preset layer 1: got=%+v want=%+v", presetID, got, orig)
		}

		// Step 3: 对 2 层预设调用 ResetLayer(2) 应报错且不得追加经典第 3 层。
		if err := eng.ResetLayer(2); err == nil {
			t.Fatalf("expected ResetLayer(2) error on 2-layer preset %s", presetID)
		}
		if got := len(eng.Layers()); got != 2 {
			t.Fatalf("expected layer count to remain 2 after rejected ResetLayer(2) on %s, got %d", presetID, got)
		}
	}
}

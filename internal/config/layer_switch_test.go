package config

import (
	"fmt"
	"testing"
)

func makeTestLayers(count int) []LayerConfig {
	out := make([]LayerConfig, 0, count)
	for i := 0; i < count; i++ {
		out = append(out, LayerConfig{
			ID:   fmt.Sprintf("mode-%d", i+1),
			Name: fmt.Sprintf("模式 %d", i+1),
			Keys: []KeySlotConfig{
				{Label: "语音", Mode: KeyModePushToTalk, Short: "voice_toggle", Double: "none", Long: "dictation"},
				{Label: "发送", Mode: KeyModeTapHold, Short: "smart_confirm", Double: "smart_cancel", Long: "new_chat"},
				{Label: "取消", Mode: KeyModeTapHold, Short: "smart_cancel", Double: "none", Long: "new_chat"},
			},
			Knob: KnobConfig{
				CW:          "scroll_down",
				CCW:         "scroll_up",
				Press:       "focus",
				DoublePress: "next_session",
				LongPress:   "next_layer",
			},
		})
	}
	return out
}

func TestLayerBoundsNormalizeAndCustomPresetValidation(t *testing.T) {
	if MinKeymapLayers != 1 || MaxKeymapPresetLayers != 8 {
		t.Fatalf("unexpected bounds: min=%d max=%d", MinKeymapLayers, MaxKeymapPresetLayers)
	}

	// 1..8 layers preserved verbatim by normalizeLayers.
	for n := 1; n <= 8; n++ {
		norm := normalizeLayers(makeTestLayers(n))
		if len(norm) != n {
			t.Fatalf("expected %d layers after normalize, got %d", n, len(norm))
		}
	}

	// >8 layers clamped to 8; empty falls back to DefaultLayers.
	clamped := normalizeLayers(makeTestLayers(10))
	if len(clamped) != 8 || clamped[7].ID != "mode-8" {
		t.Fatalf("expected 10 layers clamped to 8, got len=%d last=%+v", len(clamped), clamped[len(clamped)-1])
	}
	if def := normalizeLayers(nil); len(def) != len(DefaultLayers()) {
		t.Fatalf("expected nil layers to fall back to DefaultLayers")
	}

	// ValidateCustomKeymapPreset accepts 1 and 8 layers, rejects 0 and 9.
	for _, valid := range []int{1, 8} {
		p := KeymapPreset{Name: "合法预设", Layers: makeTestLayers(valid)}
		if err := ValidateCustomKeymapPreset(&p); err != nil {
			t.Fatalf("expected %d-layer preset valid, got err=%v", valid, err)
		}
	}
	for _, invalid := range []int{0, 9} {
		p := KeymapPreset{Name: "越界预设", Layers: makeTestLayers(invalid)}
		if err := ValidateCustomKeymapPreset(&p); err == nil {
			t.Fatalf("expected %d-layer preset rejected", invalid)
		}
	}
}

func TestApplyAndDetectAllLayerSwitchModes(t *testing.T) {
	// Empty layers default to knob_long / false.
	if mode, bidir := DetectLayerSwitchMode(nil); mode != LayerSwitchKnobLong || bidir {
		t.Fatalf("empty detect = (%q, %v), want (knob_long, false)", mode, bidir)
	}

	// Built-in defaults detection.
	if mode, bidir := DetectLayerSwitchMode(DefaultLayers()); mode != LayerSwitchKnobLong || bidir {
		t.Fatalf("classic detect = (%q, %v), want (knob_long, false)", mode, bidir)
	}
	k3Layers, _ := PresetLayers(PresetK3ModeSwitch)
	if mode, bidir := DetectLayerSwitchMode(k3Layers); mode != LayerSwitchK3Short || !bidir {
		t.Fatalf("k3_mode_switch detect = (%q, %v), want (k3_short, true)", mode, bidir)
	}

	// Apply all 7 concrete modes on 3 layers (including bidirectional variants).
	cases := []struct {
		mode      string
		bidir     bool
		wantBidir bool
	}{
		{LayerSwitchKnobLong, false, false},
		{LayerSwitchKnobDouble, false, false},
		{LayerSwitchKnobPress, false, false},
		{LayerSwitchKnobPress, true, true},
		{LayerSwitchK3Short, false, false},
		{LayerSwitchK3Short, true, true},
		{LayerSwitchK3Double, false, false},
		{LayerSwitchK3Long, false, false},
		{LayerSwitchManual, false, false},
	}
	base := makeTestLayers(3)
	for _, tc := range cases {
		updated, err := ApplyLayerSwitchMode(base, tc.mode, tc.bidir)
		if err != nil {
			t.Fatalf("ApplyLayerSwitchMode(%q, %v): %v", tc.mode, tc.bidir, err)
		}
		gotMode, gotBidir := DetectLayerSwitchMode(updated)
		if gotMode != tc.mode || gotBidir != tc.wantBidir {
			t.Fatalf("after Apply(%q, %v) detect = (%q, %v), want (%q, %v)",
				tc.mode, tc.bidir, gotMode, gotBidir, tc.mode, tc.wantBidir)
		}
	}

	// Bidirectional ignored when len(layers) < 3.
	dual, err := ApplyLayerSwitchMode(makeTestLayers(2), LayerSwitchK3Short, true)
	if err != nil {
		t.Fatalf("ApplyLayerSwitchMode dual k3_short: %v", err)
	}
	if mode, bidir := DetectLayerSwitchMode(dual); mode != LayerSwitchK3Short || bidir {
		t.Fatalf("dual k3_short bidir detect = (%q, %v), want (k3_short, false)", mode, bidir)
	}

	// Reject unknown and custom.
	for _, bad := range []string{"", "custom", "invalid_mode"} {
		if _, err := ApplyLayerSwitchMode(base, bad, false); err == nil {
			t.Fatalf("expected error for switch mode %q", bad)
		}
	}
}

func TestLayerSwitchModePreservesPTTAndCleansLabelsAndKnobCWCCW(t *testing.T) {
	layers := []LayerConfig{
		{
			ID:   "m1",
			Name: "模式一",
			Keys: []KeySlotConfig{
				{Label: "PTT语音", Mode: KeyModePushToTalk, Short: "next_layer", Double: "prev_layer", Long: "next_layer"},
				{Label: "切回审查", Mode: KeyModeTapHold, Short: "next_layer", Double: "prev_layer", Long: "next_layer"},
				{Label: "PTT-K3", Mode: KeyModePushToTalk, Short: "voice_toggle", Double: "prev_layer", Long: "next_layer"},
			},
			Knob: KnobConfig{
				CW:          "next_layer",
				CCW:         "prev_layer",
				Press:       "next_layer",
				DoublePress: "prev_layer",
				LongPress:   "next_layer",
			},
		},
	}

	// Manual mode clears non-PTT slots & knob CW/CCW without touching PTT slots.
	manual, err := ApplyLayerSwitchMode(layers, LayerSwitchManual, false)
	if err != nil {
		t.Fatalf("ApplyLayerSwitchMode(manual): %v", err)
	}
	l := manual[0]
	if l.Keys[0].Mode != KeyModePushToTalk || l.Keys[0].Short != "next_layer" {
		t.Fatalf("PTT K1 was unexpectedly modified: %+v", l.Keys[0])
	}
	if l.Keys[1].Short != "smart_cancel" || l.Keys[1].Label != "取消 / 停止" || l.Keys[1].Double != "none" || l.Keys[1].Long != "new_chat" {
		t.Fatalf("K2 not cleanly reset: %+v", l.Keys[1])
	}
	if l.Keys[2].Mode != KeyModePushToTalk || l.Keys[2].Short != "voice_toggle" {
		t.Fatalf("PTT K3 was unexpectedly modified in manual mode: %+v", l.Keys[2])
	}
	if l.Knob.CW != "scroll_down" || l.Knob.CCW != "scroll_up" || l.Knob.Press != "focus" ||
		l.Knob.DoublePress != "none" || l.Knob.LongPress != "toggle_follow_mode" {
		t.Fatalf("knob not cleanly reset: %+v", l.Knob)
	}
	// Because PTT slots still contain next_layer/prev_layer, Detect returns custom.
	if mode, _ := DetectLayerSwitchMode(manual); mode != LayerSwitchCustom {
		t.Fatalf("expected custom when PTT slots still hold switch actions, got %q", mode)
	}

	// Applying k3_short explicitly targets K3 even when K3 was push_to_talk.
	k3Short, err := ApplyLayerSwitchMode(layers, LayerSwitchK3Short, false)
	if err != nil {
		t.Fatalf("ApplyLayerSwitchMode(k3_short): %v", err)
	}
	if k3Short[0].Keys[0].Mode != KeyModePushToTalk || k3Short[0].Keys[0].Short != "next_layer" {
		t.Fatalf("PTT K1 should remain untouched when applying k3_short: %+v", k3Short[0].Keys[0])
	}
	if k3Short[0].Keys[2].Mode != KeyModeTapHold || k3Short[0].Keys[2].Short != "next_layer" ||
		k3Short[0].Keys[2].Label != "切换模式" || k3Short[0].Keys[2].Double != "none" || k3Short[0].Keys[2].Long != "new_chat" {
		t.Fatalf("K3 not properly overridden for k3_short: %+v", k3Short[0].Keys[2])
	}

	// Switching from k3_short back to knob_long restores K3 label to 取消 / 停止.
	cleanBase := makeTestLayers(3)
	step1, _ := ApplyLayerSwitchMode(cleanBase, LayerSwitchK3Short, true)
	step2, _ := ApplyLayerSwitchMode(step1, LayerSwitchKnobLong, false)
	if step2[0].Keys[2].Label != "取消 / 停止" || step2[0].Keys[2].Short != "smart_cancel" || step2[0].Keys[2].Double != "none" {
		t.Fatalf("expected K3 restored after k3_short -> knob_long, got %+v", step2[0].Keys[2])
	}
}

func TestDetectLayerSwitchModeCustomMismatch(t *testing.T) {
	layers := makeTestLayers(2)
	layers[0].Knob.LongPress = "next_layer"
	layers[1].Knob.LongPress = "toggle_follow_mode"
	layers[1].Keys[2].Short = "next_layer"
	if mode, bidir := DetectLayerSwitchMode(layers); mode != LayerSwitchCustom || bidir {
		t.Fatalf("expected (custom, false) for mismatched layers, got (%q, %v)", mode, bidir)
	}
}

func TestDefaultLayerTemplateByID(t *testing.T) {
	tmpl, ok := DefaultLayerTemplateByID("  REVIEW-APPROVAL  ")
	if !ok || tmpl.ID != "review-approval" || tmpl.Knob.DoublePress != "toggle_diff" {
		t.Fatalf("unexpected template lookup result: ok=%v tmpl=%+v", ok, tmpl)
	}
	// Mutating returned template must not pollute built-in preset.
	tmpl.Keys[0].Label = "MUTATED"
	again, ok := DefaultLayerTemplateByID("review-approval")
	if !ok || again.Keys[0].Label == "MUTATED" {
		t.Fatalf("template lookup did not return a deep clone: %+v", again)
	}
	if _, ok := DefaultLayerTemplateByID(""); ok {
		t.Fatalf("expected false for empty ID")
	}
	if _, ok := DefaultLayerTemplateByID("nonexistent-layer-id"); ok {
		t.Fatalf("expected false for unknown ID")
	}
}

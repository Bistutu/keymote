package engine

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"keymote/internal/au05"
	"keymote/internal/config"
	"keymote/internal/macos"
	"keymote/internal/targets"
)

func setupTestEngine(t *testing.T) (*ActionEngine, *targets.TargetManager, *macos.MockExecutor) {
	t.Helper()
	store, err := config.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cfg := config.DefaultConfig()
	mockExec := macos.NewMockExecutor()
	mockExec.Running["com.google.antigravity"] = true
	mockExec.Running["com.openai.codex"] = true

	mgr := targets.NewTargetManager(store, mockExec)
	mgr.Register(NewAntigravityAdapter(mockExec, &AntigravityOptions{
		BrainDir:        t.TempDir(),
		ActivationDelay: 0,
	}))
	mgr.Register(NewCodexAdapter(mockExec, &CodexOptions{
		SessionsDir:     t.TempDir(),
		BridgeURL:       "-", // disable live loopback probe in unit tests
		ActivationDelay: 0,
	}))
	mgr.RegisterBuiltinPresets()
	mgr.ApplyConfig(cfg)

	eng := NewActionEngine(cfg, store, mgr, mockExec)
	eng.pttActivateWait = 0
	return eng, mgr, mockExec
}

func TestResolveSmartActionAllStatuses(t *testing.T) {
	statuses := []struct {
		status      targets.AgentStatus
		wantConfirm targets.ActionID
		wantCancel  targets.ActionID
	}{
		{targets.StatusWaitingApproval, targets.ActionApprove, targets.ActionReject},
		{targets.StatusRunning, targets.ActionSend, targets.ActionStop},
		{targets.StatusIdle, targets.ActionSend, targets.ActionStop},
		{targets.StatusDone, targets.ActionSend, targets.ActionStop},
		{targets.StatusError, targets.ActionSend, targets.ActionStop},
		{targets.StatusOffline, targets.ActionSend, targets.ActionStop},
	}

	for _, tc := range statuses {
		if got := ResolveSmartAction(targets.ActionSmartConfirm, tc.status); got != tc.wantConfirm {
			t.Errorf("smart_confirm(%s) = %s, want %s", tc.status, got, tc.wantConfirm)
		}
		if got := ResolveSmartAction(targets.ActionSmartCancel, tc.status); got != tc.wantCancel {
			t.Errorf("smart_cancel(%s) = %s, want %s", tc.status, got, tc.wantCancel)
		}
	}
}

func TestActionEngineAllLayersAndContextSmartDispatch(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)

	// Start with Antigravity frontmost so shortcuts skip ActivateApp.
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	mgr.HandleFrontmostApp(mock.Frontmost)

	// Raw down/up edges on regular tap_hold keys (Key 2) should be ignored by ActionEngine.
	if got := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureDown}); got != nil {
		t.Fatalf("expected nil for raw GestureDown on tap_hold key2, got %+v", got)
	}

	// Switch Layer 0 Key 1 temporarily to tap_hold -> short press dispatches Antigravity native voice Ctrl+M.
	layers := eng.Layers()
	layers[0].Keys[0].Mode = config.KeyModeTapHold
	if err := eng.UpdateLayers(layers); err != nil {
		t.Fatalf("UpdateLayers: %v", err)
	}
	entry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress, Simulated: true})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionVoiceToggle {
		t.Fatalf("Layer 0 Key1 tap_hold short failed: %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"ctrl", "m"})

	// Layer 0 Key 2 short press while waiting_approval -> Approve (opt+return).
	mgr.UpdateStatus(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusWaitingApproval, Source: "hook"})
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionApprove {
		t.Fatalf("expected approve while waiting_approval, got %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"opt", "return"})

	// Layer 0 Key 3 short press while waiting_approval -> Reject (escape).
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey3, Gesture: au05.GestureShortPress})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionReject {
		t.Fatalf("expected reject while waiting_approval, got %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"escape"})

	// Layer 0 Key 3 short press while running -> Stop (escape).
	mgr.UpdateStatus(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusRunning, Source: "hook"})
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey3, Gesture: au05.GestureShortPress})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionStop {
		t.Fatalf("expected stop while running, got %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"escape"})

	// Layer 0 Key 3 short press while idle -> Stop (escape, NOT new_chat!).
	mgr.UpdateStatus(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusIdle, Source: "hook"})
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey3, Gesture: au05.GestureShortPress})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionStop {
		t.Fatalf("expected stop while idle on smart_cancel, got %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"escape"})

	// Layer 0 Key 3 long press -> NewChat (cmd+n).
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey3, Gesture: au05.GestureLongPress})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionNewChat {
		t.Fatalf("expected new_chat on K3 long press, got %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"cmd", "n"})

	// Layer 0 Knob CW -> ScrollDown (-3).
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionScrollDown {
		t.Fatalf("expected scroll_down, got %+v", entry)
	}

	// Layer 0 Knob LongPress -> Switch to Layer 1 (App Switcher) with rotary mode summary.
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureLongPress})
	if entry == nil || !entry.OK || eng.ActiveLayer() != 1 || !strings.Contains(entry.Message, "旋转旋钮切应用") {
		t.Fatalf("expected layer 1 app switcher with rotary summary, got layer=%d entry=%+v", eng.ActiveLayer(), entry)
	}

	// Layer 1 Key 2 LongPress -> Lock target = Codex.
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureLongPress})
	if entry == nil || !entry.OK || mgr.ActiveTargetID() != "codex" || mgr.RoutingMode() != config.RoutingLocked {
		t.Fatalf("expected locked codex, got active=%s mode=%s entry=%+v", mgr.ActiveTargetID(), mgr.RoutingMode(), entry)
	}

	// Layer 1 Knob LongPress -> Switch to Layer 2 (Workspace).
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureLongPress})
	if eng.ActiveLayer() != 2 {
		t.Fatalf("expected layer 2, got %d", eng.ActiveLayer())
	}

	// Layer 2 Key 1 -> Toggle Sidebar (cmd+shift+s) on locked Codex.
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.openai.codex", Name: "ChatGPT"}
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress})
	if entry == nil || !entry.OK || entry.TargetID != "codex" || entry.ActionID != targets.ActionToggleSidebar {
		t.Fatalf("Layer 2 Key1 failed: %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"cmd", "shift", "s"})

	// Layer 2 Knob LongPress wraps back to Layer 0.
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureLongPress})
	if eng.ActiveLayer() != 0 {
		t.Fatalf("expected wrap to layer 0, got %d", eng.ActiveLayer())
	}
}

func TestActionEnginePushToTalkHoldReleaseAndSuppression(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)

	ptt := eng.PTTConfig()
	ptt.ReleaseDelayMs = 0
	ptt.JumpToTargetApp = true
	if err := eng.UpdatePTTConfig(ptt); err != nil {
		t.Fatalf("UpdatePTTConfig: %v", err)
	}

	// Opt into JumpToTargetApp to verify activate -> FocusInputBox -> HoldKeyDown flow.
	eng.SyncAutoJumpOnKey(true)
	// Default Layer 0 Key 1 is push_to_talk with Right Option.
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.apple.finder", Name: "Finder"}
	_ = mgr.SetLockedTarget("antigravity")

	var pttStates []bool
	eng.SetPTTStateCallback(func(active bool) {
		pttStates = append(pttStates, active)
	})

	// 1. Key 1 Down -> activates Antigravity, calls FocusInputBox, calls HoldKeyDown(["right_opt"]).
	start := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if start == nil || !start.OK || start.ActionID != targets.ActionPushToTalk || start.Gesture != "ptt_start" {
		t.Fatalf("PTT start failed: %+v", start)
	}
	if !eng.PTTActive() {
		t.Fatalf("expected PTTActive() == true")
	}
	if !strings.Contains(start.Message, "right_opt") || !strings.Contains(start.Message, "ax_focused") {
		t.Fatalf("expected right_opt & focus tier in message, got %q", start.Message)
	}

	// 2. Long hold (>=450ms): GestureLongPress fired by au05.GestureRecognizer MUST be suppressed!
	if suppressed := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureLongPress}); suppressed != nil {
		t.Fatalf("expected long_press to be suppressed during PTT, got %+v", suppressed)
	}

	// 3. Key 1 Up -> releases Right Option via HoldKeyUp.
	stop := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if stop == nil || !stop.OK || stop.Gesture != "ptt_stop" {
		t.Fatalf("PTT stop failed: %+v", stop)
	}
	if eng.PTTActive() {
		t.Fatalf("expected PTTActive() == false after release")
	}

	// 4. Short hold (<450ms): Down -> Up -> trailing GestureShortPress MUST be suppressed!
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if suppressed := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress}); suppressed != nil {
		t.Fatalf("expected trailing short_press to be suppressed after short PTT hold, got %+v", suppressed)
	}

	// Verify call sequence: ActivateApp -> FocusInputBox -> HoldKeyDown -> HoldKeyUp.
	assertMethodOrder(t, mock.RecordedCalls(), "ActivateApp", "FocusInputBox", "HoldKeyDown", "HoldKeyUp")
	if len(pttStates) != 4 || !pttStates[0] || pttStates[1] || !pttStates[2] || pttStates[3] {
		t.Fatalf("expected PTT callbacks [true, false, true, false], got %v", pttStates)
	}
}

func TestActionEnginePTTAutoSendDoubaoSwitchAndSafetyRelease(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)

	// Switch to Cursor (has FocusInputShortcut ["cmd", "l"]), enable AutoSendOnRelease + Doubao Switch + custom trigger.
	if err := mgr.SetLockedTarget("cursor"); err != nil {
		t.Fatalf("SetLockedTarget cursor: %v", err)
	}
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.todesktop.230313mzl4w4u92", Name: "Cursor"}

	ptt := eng.PTTConfig()
	ptt.TriggerKeys = []string{"ctrl", "opt", "space"}
	ptt.AutoFocusInput = true
	ptt.AutoSendOnRelease = true
	ptt.AutoSendDelayMs = 1 // fast for test
	ptt.ReleaseDelayMs = 0
	ptt.InputSourceSettleMs = 0
	ptt.SwitchInputSource = true
	ptt.InputSourceID = config.DefaultDoubaoSourceID
	if err := eng.UpdatePTTConfig(ptt); err != nil {
		t.Fatalf("UpdatePTTConfig: %v", err)
	}

	// Start & release PTT -> should select Doubao IME, focus Cursor via shortcut hint, hold custom combo, release, then Send Return.
	start := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown, Simulated: true})
	if start == nil || !start.OK || !strings.Contains(start.Message, "聚焦:shortcut") || !strings.Contains(start.Message, config.DefaultDoubaoSourceID) {
		t.Fatalf("unexpected PTT start entry: %+v", start)
	}
	stop := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp, Simulated: true})
	if stop == nil || !stop.OK || !strings.Contains(stop.Message, "自动发送") {
		t.Fatalf("expected auto-send message on PTT stop, got %+v", stop)
	}
	// Wait briefly for the cancellable 1ms AutoSend timer to fire.
	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		found := false
		for _, c := range mock.RecordedCalls() {
			if c.Method == "SendShortcut" {
				found = true
				break
			}
		}
		if found {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	assertMethodOrder(t, mock.RecordedCalls(), "FocusInputBox", "SelectInputSource", "HoldKeyDown", "HoldKeyUp", "SendShortcut")
	assertLastShortcut(t, mock, []string{"return"})

	// Test safety ReleaseActivePTT (e.g. on layer change or device disconnect).
	mock.ResetCalls()
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if !eng.PTTActive() {
		t.Fatalf("expected PTT active before safety release")
	}
	// Switching layer must automatically release held key!
	if err := eng.SetActiveLayer(1); err != nil {
		t.Fatalf("SetActiveLayer: %v", err)
	}
	if eng.PTTActive() {
		t.Fatalf("expected SetActiveLayer to release active PTT")
	}
	assertMethodOrder(t, mock.RecordedCalls(), "HoldKeyDown", "HoldKeyUp")

	// Calling ReleaseActivePTT again is idempotent (no duplicate HoldKeyUp).
	before := len(mock.RecordedCalls())
	eng.ReleaseActivePTT(ctx)
	if len(mock.RecordedCalls()) != before {
		t.Fatalf("expected idempotent ReleaseActivePTT")
	}
}

func TestActionEnginePermissionDegradedAndRingBuffer(t *testing.T) {
	ctx := context.Background()
	eng, _, mock := setupTestEngine(t)

	// Opt into JumpToTargetApp and AutoJumpOnKey to verify activation-before-AX-failure path.
	pttAX := eng.PTTConfig()
	pttAX.JumpToTargetApp = true
	if err := eng.UpdatePTTConfig(pttAX); err != nil {
		t.Fatalf("UpdatePTTConfig: %v", err)
	}
	eng.SyncAutoJumpOnKey(true)
	// Revoke Accessibility permission while a non-AI app (Finder) is frontmost.
	mock.Permissions.Accessibility = false
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.apple.finder", Name: "Finder"}

	// PTT start STILL activates Antigravity first (needs no AX), then fails gracefully with AX hint without sticking.
	pttEntry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if pttEntry == nil || pttEntry.OK || !strings.Contains(pttEntry.Message, "辅助功能") || !strings.Contains(pttEntry.Message, "设置 › 权限") {
		t.Fatalf("expected Accessibility guidance for PTT, got %+v", pttEntry)
	}
	if eng.PTTActive() {
		t.Fatalf("PTT must not remain active when HoldKeyDown fails")
	}
	assertMethodOrder(t, mock.RecordedCalls(), "ActivateApp", "FocusInputBox", "HoldKeyDown")

	// Keystroke on Key 2 also activates Antigravity first, then fails gracefully with actionable Accessibility hint.
	mock.ResetCalls()
	entry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	if entry == nil || entry.OK {
		t.Fatalf("expected failure without Accessibility, got %+v", entry)
	}
	if !strings.Contains(entry.Message, "辅助功能") || !strings.Contains(entry.Message, "设置 › 权限") {
		t.Fatalf("expected Accessibility guidance message, got %q", entry.Message)
	}
	assertMethodOrder(t, mock.RecordedCalls(), "ActivateApp", "SendShortcut")

	// Focus still succeeds without Accessibility.
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureShortPress})
	if entry == nil || !entry.OK {
		t.Fatalf("expected focus to succeed without Accessibility, got %+v", entry)
	}

	// Verify ring buffer caps at 100 entries.
	for i := 0; i < 120; i++ {
		_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureShortPress})
	}
	acts := eng.Activities()
	if len(acts) != maxActivityEntries {
		t.Fatalf("activity ring buffer len = %d, want %d", len(acts), maxActivityEntries)
	}
}

func TestAntigravityTranscriptStatusParsing(t *testing.T) {
	now := time.Date(2026, 12, 25, 1, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		jsonl      string
		age        time.Duration
		wantStatus targets.AgentStatus
		wantOK     bool
	}{
		{
			name:       "waiting approval",
			jsonl:      `{"type":"tool_call","toolCall":{"name":"ask_custom_permission"},"waitingApproval":true}`,
			age:        2 * time.Second,
			wantStatus: targets.StatusWaitingApproval,
			wantOK:     true,
		},
		{
			name:       "running tool",
			jsonl:      `{"type":"PreToolUse","toolCall":{"name":"run_command"}}`,
			age:        5 * time.Second,
			wantStatus: targets.StatusRunning,
			wantOK:     true,
		},
		{
			name:       "done recent",
			jsonl:      `{"hookEventName":"Stop","terminationReason":"NO_TOOL_CALL"}`,
			age:        4 * time.Second,
			wantStatus: targets.StatusDone,
			wantOK:     true,
		},
		{
			name:       "error",
			jsonl:      `{"hookEventName":"Stop","terminationReason":"ERROR","error":"rate limited"}`,
			age:        3 * time.Second,
			wantStatus: targets.StatusError,
			wantOK:     true,
		},
		{
			name:   "stale ignored",
			jsonl:  `{"type":"PreToolUse"}`,
			age:    5 * time.Minute,
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			snap, ok := ParseAntigravityTranscript([]byte(tc.jsonl+"\n"), now.Add(-tc.age), now)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (snap=%+v)", ok, tc.wantOK, snap)
			}
			if ok && snap.Status != tc.wantStatus {
				t.Fatalf("status = %s, want %s", snap.Status, tc.wantStatus)
			}
		})
	}
}

func TestCodexRolloutJSONLAndBridgeParsing(t *testing.T) {
	now := time.Date(2026, 12, 25, 1, 0, 0, 0, time.UTC)

	// 1. Rollout JSONL watcher from temp dir.
	sessDir := t.TempDir()
	dayDir := filepath.Join(sessDir, "2026", "12", "25")
	if err := os.MkdirAll(dayDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	rolloutPath := filepath.Join(dayDir, "rollout-001.jsonl")
	content := "{\"type\":\"event_msg\",\"payload\":{\"type\":\"task_started\"}}\n" +
		"{\"type\":\"event_msg\",\"payload\":{\"type\":\"exec_approval_request\",\"command\":\"rm -rf build\"}}\n"
	if err := os.WriteFile(rolloutPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write rollout: %v", err)
	}

	mock := macos.NewMockExecutor()
	mock.Running["com.openai.codex"] = true
	adapter := NewCodexAdapter(mock, &CodexOptions{
		SessionsDir:     sessDir,
		BridgeURL:       "-",
		ActivationDelay: 0,
	})
	snap, err := adapter.GetStatus(context.Background())
	if err != nil {
		t.Fatalf("GetStatus: %v", err)
	}
	if snap.Status != targets.StatusWaitingApproval || snap.Source != "jsonl" {
		t.Fatalf("expected waiting_approval from jsonl, got %+v", snap)
	}

	// 2. OpenCodexMicro HTTP Bridge probe (in-memory RoundTripper works deterministically in sandbox).
	client := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/health":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
				}, nil
			case "/state":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"status":"idle","tasks":[{"title":"Fix HID","status":"pending_approval"}]}`)),
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			}
		}),
	}

	bridgeAdapter := NewCodexAdapter(mock, &CodexOptions{
		SessionsDir:     t.TempDir(),
		BridgeURL:       "http://127.0.0.1:17373",
		HTTPClient:      client,
		NowFn:           func() time.Time { return now },
		ActivationDelay: 0,
	})
	bsnap, err := bridgeAdapter.GetStatus(context.Background())
	if err != nil {
		t.Fatalf("bridge GetStatus: %v", err)
	}
	if bsnap.Status != targets.StatusWaitingApproval || bsnap.Source != "api" || bsnap.Detail != "Fix HID" {
		t.Fatalf("unexpected bridge snap: %+v", bsnap)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func assertLastShortcut(t *testing.T, mock *macos.MockExecutor, want []string) {
	t.Helper()
	calls := mock.RecordedCalls()
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].Method == "SendShortcut" {
			got, _ := calls[i].Args[0].([]string)
			if len(got) != len(want) {
				t.Fatalf("last SendShortcut = %v, want %v", got, want)
			}
			for j := range want {
				if got[j] != want[j] {
					t.Fatalf("last SendShortcut = %v, want %v", got, want)
				}
			}
			return
		}
	}
	t.Fatalf("no SendShortcut call recorded; wanted %v", want)
}

func assertMethodOrder(t *testing.T, calls []macos.RecordedCall, want ...string) {
	t.Helper()
	idx := 0
	for _, c := range calls {
		if idx < len(want) && c.Method == want[idx] {
			idx++
		}
	}
	if idx != len(want) {
		var got []string
		for _, c := range calls {
			got = append(got, c.Method)
		}
		t.Fatalf("expected method subsequence %v, got %v", want, got)
	}
}

func TestRound2AConfigPersisterSingleOwner(t *testing.T) {
	ctx := context.Background()
	eng, mgr, _ := setupTestEngine(t)

	// Authoritative config owned by caller (e.g. StudioService) with custom Theme & Device.
	ownerCfg := config.DefaultConfig()
	ownerCfg.Theme = config.ThemeLight
	ownerCfg.Device.StandbySec = 900
	mutateCount := 0
	eng.SetConfigPersister(func(mutate func(*config.AppConfig)) error {
		mutateCount++
		if mutate != nil {
			mutate(ownerCfg)
		}
		return nil
	})

	if err := eng.SetActiveLayer(1); err != nil {
		t.Fatalf("SetActiveLayer: %v", err)
	}
	_ = eng.ExecuteAction(ctx, "hardware", "knob_cw", "rotate_cw", targets.ActionCycleTarget, "", nil)
	if ownerCfg.Theme != config.ThemeLight || ownerCfg.Device.StandbySec != 900 {
		t.Fatalf("ActionEngine clobbered owner Theme/Device: %+v", ownerCfg)
	}
	if ownerCfg.ActiveLayer != 1 || ownerCfg.RoutingMode != config.RoutingLocked || ownerCfg.LockedTarget != mgr.LockedTargetID() {
		t.Fatalf("expected hardware mutations persisted to ownerCfg, got layer=%d mode=%s locked=%s",
			ownerCfg.ActiveLayer, ownerCfg.RoutingMode, ownerCfg.LockedTarget)
	}
	if mutateCount < 2 {
		t.Fatalf("expected persister called >=2 times, got %d", mutateCount)
	}

	// ClearActivities empties ring buffer atomically.
	eng.ClearActivities()
	if len(eng.Activities()) != 0 {
		t.Fatalf("expected 0 activities after ClearActivities, got %d", len(eng.Activities()))
	}
}

func TestRound2APTTLayerSwitchSuppressStaleAndCancelAutoSend(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	pttInit := eng.PTTConfig()
	pttInit.ReleaseDelayMs = 0
	if err := eng.UpdatePTTConfig(pttInit); err != nil {
		t.Fatalf("UpdatePTTConfig: %v", err)
	}
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	_ = mgr.SetLockedTarget("antigravity")

	// (a) Hold Key 1 (PTT) -> switch to Layer 1 -> release Key 1 + trailing short_press MUST NOT fire Layer 1 Key 1!
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if err := eng.SetActiveLayer(1); err != nil {
		t.Fatalf("SetActiveLayer: %v", err)
	}
	if eng.PTTActive() {
		t.Fatal("expected PTT released on SetActiveLayer")
	}
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if misfire := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress}); misfire != nil {
		t.Fatalf("expected trailing short_press after layer switch to be suppressed, got %+v", misfire)
	}

	// (b) Long PTT hold (>450ms -> LongPress suppressed -> Up), then switch Key 1 to tap_hold ->
	// next UI short_press MUST NOT be swallowed by stale suppressGesture!
	_ = eng.SetActiveLayer(0)
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureLongPress})
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	layers := eng.Layers()
	layers[0].Keys[0].Mode = config.KeyModeTapHold
	_ = eng.UpdateLayers(layers)
	if entry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress}); entry == nil || !entry.OK || entry.ActionID != targets.ActionVoiceToggle {
		t.Fatalf("expected Key 1 tap_hold short_press to work (no stale suppressGesture), got %+v", entry)
	}

	// (c) AutoSendOnRelease cancelled when user switches frontmost app before delay expires.
	_ = eng.ResetLayer(0)
	ptt := eng.PTTConfig()
	ptt.AutoSendOnRelease = true
	ptt.AutoSendDelayMs = 40
	_ = eng.UpdatePTTConfig(ptt)
	mock.ResetCalls()
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	// Switch frontmost app to Finder before 40ms elapses.
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.apple.finder", Name: "Finder"})
	time.Sleep(70 * time.Millisecond)
	for _, c := range mock.RecordedCalls() {
		if c.Method == "SendShortcut" {
			t.Fatalf("AutoSend should NOT fire Return after user switched to Finder; calls=%+v", mock.RecordedCalls())
		}
	}

	// (d) Mid-flight release during startPTT activation (with JumpToTargetApp=true) prevents HoldKeyDown from ever firing.
	pttMid := eng.PTTConfig()
	pttMid.JumpToTargetApp = true
	_ = eng.UpdatePTTConfig(pttMid)
	eng.SyncAutoJumpOnKey(true)
	eng.pttActivateWait = 80 * time.Millisecond
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.apple.finder", Name: "Finder"})
	mock.ResetCalls()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	}()
	time.Sleep(15 * time.Millisecond)
	eng.ReleaseActivePTT(ctx)
	<-done
	if eng.PTTActive() {
		t.Fatal("expected PTTActive() == false after mid-flight release")
	}
	for _, c := range mock.RecordedCalls() {
		if c.Method == "HoldKeyDown" {
			t.Fatalf("HoldKeyDown must NOT fire after mid-flight cancel; calls=%+v", mock.RecordedCalls())
		}
	}
}

func TestRound2AJSONLTornWriteTruncationNonLifecycleAndDeepCopy(t *testing.T) {
	now := time.Now()

	// 1. Torn write preservation + truncation-to-zero cache invalidation.
	brainDir := t.TempDir()
	logDir := filepath.Join(brainDir, "conv-torn", ".system_generated", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	logPath := filepath.Join(logDir, "transcript.jsonl")
	if err := os.WriteFile(logPath, []byte(`{"type":"PreToolUse","toolCall":{"name":"read_file"}}`+"\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	mock := macos.NewMockExecutor()
	mock.Running["com.google.antigravity"] = true
	agy := NewAntigravityAdapter(mock, &AntigravityOptions{BrainDir: brainDir, ActivationDelay: 0})

	// Deep copy check on ProfileSpec.
	ps := agy.ProfileSpec()
	ps.Actions["focus"] = config.ActionSpec{Type: "url", URL: "evil://"}
	if agy.ProfileSpec().Actions["focus"].Type != "activate" {
		t.Fatal("AntigravityAdapter.ProfileSpec() leaked internal Actions map")
	}

	snap1, _ := agy.GetStatus(context.Background())
	if snap1.Status != targets.StatusRunning {
		t.Fatalf("expected running, got %+v", snap1)
	}

	// Write first half of a torn line (no newline yet).
	f, _ := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o644)
	_, _ = f.WriteString(`{"type":"tool_call","toolCall":{"name":"ask_custom_permission"},`)
	_ = f.Close()

	// Poll during torn write must preserve previous cached running state (not lose offset).
	snapTorn, _ := agy.GetStatus(context.Background())
	if snapTorn.Status != targets.StatusRunning {
		t.Fatalf("expected running preserved during torn write, got %+v", snapTorn)
	}

	// Finish writing the torn line + newline -> must parse waiting_approval!
	f, _ = os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o644)
	_, _ = f.WriteString(`"waitingApproval":true}` + "\n")
	_ = f.Close()

	snapComplete, _ := agy.GetStatus(context.Background())
	if snapComplete.Status != targets.StatusWaitingApproval {
		t.Fatalf("expected waiting_approval after torn line completes, got %+v", snapComplete)
	}

	// Truncate file to 0 bytes -> cache clears back to process idle (NOT stale waiting_approval).
	if err := os.Truncate(logPath, 0); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	snapTrunc, _ := agy.GetStatus(context.Background())
	if snapTrunc.Status != targets.StatusIdle {
		t.Fatalf("expected idle after truncate to 0, got %+v", snapTrunc)
	}

	// Quitting Antigravity (!running) reports offline promptly (no ghost status).
	mock.Running["com.google.antigravity"] = false
	snapOff, _ := agy.GetStatus(context.Background())
	if snapOff.Status != targets.StatusOffline {
		t.Fatalf("expected offline when app not running, got %+v", snapOff)
	}

	// 2. Codex rollout trailing non-lifecycle metadata lines (token_count/turn_context) do not flicker status.
	codexTail := "{\"type\":\"event_msg\",\"payload\":{\"type\":\"exec_approval_request\",\"command\":\"ls\"}}\n" +
		"{\"type\":\"event_msg\",\"payload\":{\"type\":\"token_count\",\"total\":4200}}\n" +
		"{\"type\":\"turn_context\",\"payload\":{\"cwd\":\"/tmp\"}}\n"
	csnap, ok := ParseCodexRolloutJSONL([]byte(codexTail), now.Add(-2*time.Second), now)
	if !ok || csnap.Status != targets.StatusWaitingApproval {
		t.Fatalf("expected Codex waiting_approval skipping trailing metadata, got (%+v, %v)", csnap, ok)
	}

	// 3. Codex ProfileSpec deep copy check.
	codex := NewCodexAdapter(mock, &CodexOptions{SessionsDir: t.TempDir(), BridgeURL: "-", ActivationDelay: 0})
	cps := codex.ProfileSpec()
	cps.Actions["focus"] = config.ActionSpec{Type: "url", URL: "evil://"}
	if codex.ProfileSpec().Actions["focus"].Type != "activate" {
		t.Fatal("CodexAdapter.ProfileSpec() leaked internal Actions map")
	}
}

func TestRound2CPTTFailureDisconnectAutoSendCancelAndRequireProcess(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	pttInit := eng.PTTConfig()
	pttInit.ReleaseDelayMs = 0
	if err := eng.UpdatePTTConfig(pttInit); err != nil {
		t.Fatalf("UpdatePTTConfig: %v", err)
	}
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	_ = mgr.SetLockedTarget("antigravity")

	// 1. Failed startPTT (missing Accessibility) must clear heldPTTControls & suppressGesture so switching to tap_hold doesn't swallow next tap.
	mock.Permissions.Accessibility = false
	failEntry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if failEntry == nil || failEntry.OK {
		t.Fatalf("expected failed startPTT without AX, got %+v", failEntry)
	}
	mock.Permissions.Accessibility = true
	layers := eng.Layers()
	layers[0].Keys[0].Mode = config.KeyModeTapHold
	_ = eng.UpdateLayers(layers)
	if okTap := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress}); okTap == nil || !okTap.OK {
		t.Fatalf("expected tap after failed startPTT to succeed, got %+v", okTap)
	}

	// 2. ReleaseActivePTT (disconnect/sleep) clears heldPTTControls & suppressGesture so next tap is never swallowed.
	_ = eng.ResetLayer(0)
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	eng.ReleaseActivePTT(ctx)
	layers = eng.Layers()
	layers[0].Keys[0].Mode = config.KeyModeTapHold
	_ = eng.UpdateLayers(layers)
	if okTap := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress}); okTap == nil || !okTap.OK {
		t.Fatalf("expected tap after ReleaseActivePTT disconnect to succeed, got %+v", okTap)
	}

	// 3. Manual ActionSend cancels pending AutoSendOnRelease timer (no double Return!).
	_ = eng.ResetLayer(0)
	ptt := eng.PTTConfig()
	ptt.AutoSendOnRelease = true
	ptt.AutoSendDelayMs = 40
	_ = eng.UpdatePTTConfig(ptt)
	mock.ResetCalls()
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	// User manually hits Key 2 (smart_confirm -> send) immediately -> must cancel pending AutoSend timer!
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	time.Sleep(70 * time.Millisecond)
	sendCount := 0
	for _, c := range mock.RecordedCalls() {
		if c.Method == "SendShortcut" {
			sendCount++
		}
	}
	if sendCount != 1 {
		t.Fatalf("expected exactly 1 SendShortcut (manual send canceled AutoSend timer), got %d", sendCount)
	}

	// 4. PTT targeting claude-code (RequireProcess="claude") when claude is NOT running must NOT activate iTerm2!
	_ = mgr.SetLockedTarget("claude-code")
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.apple.finder", Name: "Finder"})
	mock.ResetCalls()
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" {
			t.Fatalf("startPTT must NOT activate terminal when RequireProcess (claude) is offline; calls=%+v", mock.RecordedCalls())
		}
	}

	// 5. SetActiveLayer propagates persister errors.
	wantErr := context.DeadlineExceeded
	eng.SetConfigPersister(func(func(*config.AppConfig)) error { return wantErr })
	if err := eng.SetActiveLayer(1); err != wantErr {
		t.Fatalf("SetActiveLayer error = %v, want %v", err, wantErr)
	}
}

func TestActionFocusShowToggleBackHideFallbackAndPTTSafety(t *testing.T) {
	ctx := context.Background()
	mock := macos.NewMockExecutor()
	mock.Running["com.google.antigravity"] = true
	mock.Running["com.google.Chrome"] = true
	mock.Running["com.apple.Safari"] = true
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"})

	mgr := targets.NewTargetManager(nil, mock)
	mgr.Register(NewAntigravityAdapter(mock, &AntigravityOptions{}))
	mgr.Register(NewCodexAdapter(mock, &CodexOptions{}))
	_ = mgr.SetLockedTarget("antigravity")

	eng := NewActionEngine(config.DefaultConfig(), nil, mgr, mock)

	// 1. Target NOT frontmost (Chrome is frontmost) -> shows Antigravity and saves Chrome for return.
	mock.ResetCalls()
	e1 := eng.ExecuteAction(ctx, "hardware", "Knob Press", "short_press", targets.ActionFocus, "antigravity", nil)
	if !e1.OK || e1.Message != "已显示「Antigravity」" {
		t.Fatalf("expected 已显示「Antigravity」, got %+v", e1)
	}
	calls := mock.RecordedCalls()
	foundActivateAG := false
	for _, c := range calls {
		if c.Method == "ActivateApp" && len(c.Args) > 0 && c.Args[0] == "com.google.antigravity" {
			foundActivateAG = true
		}
	}
	if !foundActivateAG {
		t.Fatalf("expected ActivateApp(com.google.antigravity), calls=%+v", calls)
	}

	// 2. Target IS already frontmost -> switches back to Chrome!
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	mock.ResetCalls()
	e2 := eng.ExecuteAction(ctx, "hardware", "Knob Press", "short_press", targets.ActionFocus, "antigravity", nil)
	if !e2.OK || e2.Message != "已切回「Google Chrome」" {
		t.Fatalf("expected 已切回「Google Chrome」, got %+v", e2)
	}
	foundActivateChrome := false
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" && len(c.Args) > 0 && c.Args[0] == "com.google.Chrome" {
			foundActivateChrome = true
		}
	}
	if !foundActivateChrome {
		t.Fatalf("expected ActivateApp(com.google.Chrome), calls=%+v", mock.RecordedCalls())
	}

	// 3. Previous return app (Chrome) quit -> falls back to TargetManager's passive lastNonTargetApp (Safari).
	delete(mock.Running, "com.google.Chrome")
	mgr.HandleFrontmostApp(macos.FrontmostApp{BundleID: "com.apple.Safari", Name: "Safari"})
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	mock.ResetCalls()
	e3 := eng.ExecuteAction(ctx, "hardware", "Knob Press", "short_press", targets.ActionFocus, "antigravity", nil)
	if !e3.OK || e3.Message != "已切回「Safari」" {
		t.Fatalf("expected fallback 已切回「Safari」, got %+v", e3)
	}

	// 4. No running previous/non-target app -> falls back to macOS HideApp!
	delete(mock.Running, "com.apple.Safari")
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	mock.ResetCalls()
	e4 := eng.ExecuteAction(ctx, "hardware", "Knob Press", "short_press", targets.ActionFocus, "antigravity", nil)
	if !e4.OK || e4.Message != "已隐藏「Antigravity」并切回上一应用" {
		t.Fatalf("expected HideApp fallback message, got %+v", e4)
	}
	foundHideAG := false
	for _, c := range mock.RecordedCalls() {
		if c.Method == "HideApp" && len(c.Args) > 0 && c.Args[0] == "com.google.antigravity" {
			foundHideAG = true
		}
	}
	if !foundHideAG {
		t.Fatalf("expected HideApp(com.google.antigravity), calls=%+v", mock.RecordedCalls())
	}

	// 5. CRITICAL PTT & TestTarget safety: holding Key 1 (PTT) or calling TestTarget when Antigravity is
	// ALREADY frontmost must NEVER hide or switch away!
	mock.Running["com.google.Chrome"] = true
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	mock.ResetCalls()
	pttStart := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if pttStart == nil || !pttStart.OK {
		t.Fatalf("expected PTT start OK, got %+v", pttStart)
	}
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	for _, c := range mock.RecordedCalls() {
		if c.Method == "HideApp" {
			t.Fatalf("PTT must NEVER call HideApp when target is already frontmost")
		}
		if c.Method == "ActivateApp" && len(c.Args) > 0 && c.Args[0] != "com.google.antigravity" {
			t.Fatalf("PTT must NEVER switch away to another app: %+v", c)
		}
	}

	mock.ResetCalls()
	if _, err := mgr.TestTarget(ctx, "antigravity"); err != nil {
		t.Fatalf("TestTarget(antigravity): %v", err)
	}
	for _, c := range mock.RecordedCalls() {
		if c.Method == "HideApp" {
			t.Fatalf("TestTarget must NEVER call HideApp when target is already frontmost")
		}
	}
}

func TestActionEngineBlocksDisabledTargets(t *testing.T) {
	ctx := context.Background()
	mock := macos.NewMockExecutor()
	mock.Running["com.google.antigravity"] = true
	mock.Running["com.openai.codex"] = true

	mgr := targets.NewTargetManager(nil, mock)
	mgr.Register(NewAntigravityAdapter(mock, &AntigravityOptions{}))
	mgr.Register(NewCodexAdapter(mock, &CodexOptions{}))

	cfg := config.DefaultConfig()
	cfg.SetTargetEnabled("codex", false)
	mgr.ApplyConfig(cfg)
	eng := NewActionEngine(cfg, nil, mgr, mock)

	// 1. Hardware/UI action targeting disabled codex returns friendly message with ZERO OS keystrokes.
	mock.ResetCalls()
	entry := eng.ExecuteAction(ctx, "hardware", "Key 2", "short_press", targets.ActionSend, "codex", nil)
	if entry.OK || entry.Message != "「Codex」未启用，请在应用设置中开启生效" {
		t.Fatalf("expected disabled target refusal, got %+v", entry)
	}
	if calls := mock.RecordedCalls(); len(calls) != 0 {
		t.Fatalf("expected 0 macOS calls for disabled target action, got %+v", calls)
	}

	// 2. UI-targeted PTT against disabled codex returns friendly message with ZERO HoldKeyDown/ActivateApp calls.
	mock.ResetCalls()
	pttEntry := eng.ExecuteAction(ctx, "ui", "Key 1", "ptt_start", targets.ActionPushToTalk, "codex", nil)
	if pttEntry.OK || pttEntry.Message != "「Codex」未启用，请在应用设置中开启生效" {
		t.Fatalf("expected disabled target PTT refusal, got %+v", pttEntry)
	}
	if calls := mock.RecordedCalls(); len(calls) != 0 {
		t.Fatalf("expected 0 macOS calls for disabled target PTT, got %+v", calls)
	}
	if eng.PTTActive() {
		t.Fatalf("PTTActive must remain false after disabled target refusal")
	}

	// 2b. Default no-jump hardware PTT with disabled codex frontmost also refuses with zero key/activate calls.
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.openai.codex", Name: "Codex"}
	mock.ResetCalls()
	frontRefusal := eng.ExecuteAction(ctx, "hardware", "Key 1", "ptt_start", targets.ActionPushToTalk, "", nil)
	if frontRefusal.OK || frontRefusal.Message != "「Codex」未启用，请在应用设置中开启生效" {
		t.Fatalf("expected frontmost disabled target PTT refusal, got %+v", frontRefusal)
	}
	for _, c := range mock.RecordedCalls() {
		if c.Method != "FrontmostApp" {
			t.Fatalf("expected only FrontmostApp call for disabled frontmost PTT, got %+v", mock.RecordedCalls())
		}
	}
	if eng.PTTActive() {
		t.Fatalf("PTTActive must remain false after frontmost disabled target refusal")
	}

	// 3. Re-enabling codex via SyncDisabledTargets + TargetManager immediately restores control.
	_ = mgr.SetTargetEnabled("codex", true)
	eng.SyncDisabledTargets(nil)
	okEntry := eng.ExecuteAction(ctx, "hardware", "Key 2", "short_press", targets.ActionSend, "codex", nil)
	if !okEntry.OK {
		t.Fatalf("expected re-enabled codex action to succeed, got %+v", okEntry)
	}
}

func TestKnobDoublePressRoutingAndSyncCallback(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	mgr.HandleFrontmostApp(mock.Frontmost)

	syncState := map[au05.ControlID]bool{}
	eng.SetDoublePressSyncCallback(func(ctrl au05.ControlID, enabled bool) {
		syncState[ctrl] = enabled
	})
	if !syncState[au05.ControlKnobPress] || syncState[au05.ControlKey1] || !syncState[au05.ControlKey2] || syncState[au05.ControlKey3] {
		t.Fatalf("expected knob and K2 (append_send) double-press enabled by default (classic preset), got %+v", syncState)
	}

	// Layer 0 Knob DoublePress -> next_session (opt+down on Antigravity).
	entry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureDoublePress})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionNextSession {
		t.Fatalf("Layer 0 double_press failed: %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"opt", "down"})

	// Enable Key 2 double-press and try setting Key 1 (PTT) double-press -> Key 2 syncs true & dispatches, Key 1 stays false (0ms PTT)!
	layers := eng.Layers()
	layers[0].Keys[0].Double = "new_chat" // Key 1 is PTT mode -> must stay disabled!
	layers[0].Keys[1].Double = "new_chat" // Key 2 is tap_hold -> enabled!
	if err := eng.UpdateLayers(layers); err != nil {
		t.Fatalf("UpdateLayers key double: %v", err)
	}
	if syncState[au05.ControlKey1] {
		t.Fatalf("PTT Key 1 must NEVER enable double-press (0ms latency guarantee)")
	}
	if !syncState[au05.ControlKey2] {
		t.Fatalf("expected Key 2 double-press enabled=true")
	}
	k2Entry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureDoublePress})
	if k2Entry == nil || !k2Entry.OK || k2Entry.ActionID != targets.ActionNewChat {
		t.Fatalf("Key 2 double_press failed: %+v", k2Entry)
	}
	assertLastShortcut(t, mock, []string{"cmd", "n"})

	// Layer 1 (app-switcher) Knob DoublePress -> toggle_follow_mode.
	if err := eng.SetActiveLayer(1); err != nil {
		t.Fatalf("SetActiveLayer(1): %v", err)
	}
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureDoublePress})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionToggleFollowMode {
		t.Fatalf("Layer 1 double_press failed: %+v", entry)
	}

	// Layer 2 (workspace) Knob DoublePress -> quick_switcher (cmd+k).
	if err := eng.SetActiveLayer(2); err != nil {
		t.Fatalf("SetActiveLayer(2): %v", err)
	}
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureDoublePress})
	if entry == nil || !entry.OK || entry.ActionID != targets.ActionQuickSwitcher {
		t.Fatalf("Layer 2 double_press failed: %+v", entry)
	}
	assertLastShortcut(t, mock, []string{"cmd", "k"})

	// Disabling DoublePress ("none") on active layer syncs enabled=false and no-ops GestureDoublePress.
	layers = eng.Layers()
	layers[2].Knob.DoublePress = "none"
	if err := eng.UpdateLayers(layers); err != nil {
		t.Fatalf("UpdateLayers: %v", err)
	}
	if syncState[au05.ControlKnobPress] {
		t.Fatalf("expected double-press sync enabled=false after setting \"none\", state=%+v", syncState)
	}
	if got := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureDoublePress}); got != nil {
		t.Fatalf("expected nil for disabled double_press, got %+v", got)
	}
}

func TestVerifiedCodexAndAntigravityShortcuts(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	mock.Running["claude"] = true
	mock.Running["opencode"] = true

	// Verify Antigravity prev/next conversation shortcuts (opt+up / opt+down).
	agAny, ok := mgr.Get("antigravity")
	if !ok {
		t.Fatalf("missing antigravity adapter")
	}
	ag := agAny.(*AntigravityAdapter)
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	if err := ag.ExecuteAction(ctx, targets.ActionPrevSession, nil); err != nil {
		t.Fatalf("antigravity prev_session: %v", err)
	}
	assertLastShortcut(t, mock, []string{"opt", "up"})
	if err := ag.ExecuteAction(ctx, targets.ActionNextSession, nil); err != nil {
		t.Fatalf("antigravity next_session: %v", err)
	}
	assertLastShortcut(t, mock, []string{"opt", "down"})

	// Verify Codex shortcuts against audited ChatGPT.app Electron keybinding registry.
	codexAny, ok := mgr.Get("codex")
	if !ok {
		t.Fatalf("missing codex adapter")
	}
	codex := codexAny.(*CodexAdapter)
	if got := codex.FocusInputShortcut(); got != nil {
		t.Fatalf("Codex FocusInputShortcut() = %v, want nil (Tier 2 AXUIElement on macOS Electron)", got)
	}
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.openai.codex", Name: "ChatGPT"}
	codexChecks := []struct {
		action targets.ActionID
		want   []string
	}{
		{targets.ActionPrevSession, []string{"cmd", "opt", "["}},
		{targets.ActionNextSession, []string{"cmd", "opt", "]"}},
		{targets.ActionVoiceToggle, []string{"cmd", "shift", "d"}},
		{targets.ActionToggleSidebar, []string{"cmd", "shift", "s"}},
		{targets.ActionToggleDiff, []string{"cmd", "opt", "b"}},
	}
	for _, tc := range codexChecks {
		if err := codex.ExecuteAction(ctx, tc.action, nil); err != nil {
			t.Fatalf("codex %s: %v", tc.action, err)
		}
		assertLastShortcut(t, mock, tc.want)
	}

	// Verify ALL 10 built-in apps respond to Knob DoublePress (next_session) with zero errors.
	allTargets := []string{"antigravity", "codex", "workbuddy", "claude-desktop", "t3-code", "claude-code", "cursor", "windsurf", "zed", "opencode"}
	for _, tid := range allTargets {
		entry := eng.ExecuteAction(ctx, "hardware", "Knob", "double_press", targets.ActionNextSession, tid, nil)
		if !entry.OK {
			t.Fatalf("target %q failed next_session: %+v", tid, entry)
		}
	}
}

func TestScrollStepsAndSkipActivateWhenOfflineOrFailed(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)

	// 1. Batched steps multiply SendScroll delta on Antigravity (3 * 5 = -15).
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	mock.ResetCalls()
	entry := eng.HandleInputEventWithParams(
		ctx,
		au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW},
		map[string]any{"steps": 5},
	)
	if entry == nil || !entry.OK {
		t.Fatalf("batched scroll failed: %+v", entry)
	}
	var gotDelta int
	for _, c := range mock.RecordedCalls() {
		if c.Method == "SendScroll" && len(c.Args) > 0 {
			if d, ok := c.Args[0].(int); ok {
				gotDelta = d
			}
		}
	}
	if gotDelta != -15 {
		t.Fatalf("expected batched scroll delta -15, got %d", gotDelta)
	}

	// 2. When target is NOT running and NOT frontmost, scroll skips ActivateApp stall and scrolls immediately.
	delete(mock.Running, "com.google.antigravity")
	mgr.PollOnce(ctx)
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.apple.Safari", Name: "Safari"}
	mock.ResetCalls()
	entry = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
	if entry == nil || !entry.OK {
		t.Fatalf("offline scroll failed: %+v", entry)
	}
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" {
			t.Fatalf("scroll tick must NOT call ActivateApp when target is offline; calls=%+v", mock.RecordedCalls())
		}
	}

	// 3. With AutoJumpOnKey=true, when target IS running but ActivateApp fails, subsequent scroll ticks within <1s skip ActivateApp.
	eng.SyncAutoJumpOnKey(true)
	mock.Running["com.google.antigravity"] = true
	mgr.PollOnce(ctx)
	now := time.Date(2026, 12, 26, 2, 0, 0, 0, time.UTC)
	eng.nowFn = func() time.Time { return now }
	mock.Errors["ActivateApp"] = os.ErrPermission
	mock.ResetCalls()

	first := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
	if first == nil || first.OK {
		t.Fatalf("expected first scroll with failing ActivateApp to report error, got %+v", first)
	}

	mock.ResetCalls()
	now = now.Add(300 * time.Millisecond)
	second := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
	if second == nil || !second.OK {
		t.Fatalf("expected second scroll during <1s activation cooldown to succeed via skipActivate, got %+v", second)
	}
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" {
			t.Fatalf("scroll during <1s cooldown must skip ActivateApp; calls=%+v", mock.RecordedCalls())
		}
	}
}

func TestFocusToggleExcludesKeymoteFromLastFocusReturn(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	_ = mgr.SetLockedTarget("antigravity")
	mock.Running["com.apple.Safari"] = true
	mock.Running["dev.keymote.app"] = true

	// Record Safari as real non-target app first, then focus Keymote.
	mgr.HandleFrontmostApp(macos.FrontmostApp{BundleID: "com.apple.Safari", Name: "Safari"})
	mock.Frontmost = macos.FrontmostApp{BundleID: "dev.keymote.app", Name: "Keymote"}

	// Press knob while Keymote is frontmost -> activates Antigravity, must NOT save Keymote.
	show := eng.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "", nil)
	if !show.OK {
		t.Fatalf("show antigravity failed: %+v", show)
	}

	// Press knob again while Antigravity is frontmost -> must return to Safari, NEVER Keymote!
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	mock.ResetCalls()
	back := eng.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "", nil)
	if !back.OK {
		t.Fatalf("toggle back failed: %+v", back)
	}
	if strings.Contains(back.Message, "Keymote") {
		t.Fatalf("focus toggle must NEVER return to Keymote, got %q", back.Message)
	}
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" && len(c.Args) > 0 && c.Args[0] == "dev.keymote.app" {
			t.Fatalf("focus toggle activated Keymote: %+v", mock.RecordedCalls())
		}
	}
}

func TestScrollStepNaturalScrollAndShortcutOverrides(t *testing.T) {
	ctx := context.Background()
	eng, _, mock := setupTestEngine(t)
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}

	// 1. Custom ScrollStep=6 + NaturalScroll=true flips scroll_down to +12 when coalesced 2 steps.
	eng.SyncDevicePrefs(config.DevicePrefs{
		TransportMode: "auto",
		LongPressMs:   450,
		DoublePressMs: 260,
		ScrollStep:    6,
		NaturalScroll: true,
	})
	mock.ResetCalls()
	entry := eng.HandleInputEventWithParams(
		ctx,
		au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW},
		map[string]any{"steps": 2},
	)
	if entry == nil || !entry.OK {
		t.Fatalf("natural scroll failed: %+v", entry)
	}
	var gotDelta int
	for _, c := range mock.RecordedCalls() {
		if c.Method == "SendScroll" && len(c.Args) > 0 {
			gotDelta, _ = c.Args[0].(int)
		}
	}
	if gotDelta != 12 {
		t.Fatalf("expected natural scroll delta +12 (6*2 flipped), got %d", gotDelta)
	}

	// 2. Per-app ShortcutOverride dispatches custom shortcut and logs keys in activity message.
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.openai.codex", Name: "ChatGPT"}
	eng.SyncShortcutOverrides(map[string]map[string][]string{
		"codex": {
			"toggle_mode": {"cmd", "opt", "p"},
		},
	})
	over := eng.ExecuteAction(ctx, "hardware", "Key 2", "long_press", targets.ActionToggleMode, "codex", nil)
	if !over.OK || !strings.Contains(over.Message, "cmd+opt+p") {
		t.Fatalf("expected overridden shortcut logged, got %+v", over)
	}
	assertLastShortcut(t, mock, []string{"cmd", "opt", "p"})

	// 3. Clearing override restores built-in shortcut (shift+tab).
	eng.SyncShortcutOverrides(nil)
	restored := eng.ExecuteAction(ctx, "hardware", "Key 2", "long_press", targets.ActionToggleMode, "codex", nil)
	if !restored.OK {
		t.Fatalf("expected restored toggle_mode to succeed, got %+v", restored)
	}
	assertLastShortcut(t, mock, []string{"shift", "tab"})
}

func TestGlobalForegroundModeZeroJumpAndUniversalFallback(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	pttInit := eng.PTTConfig()
	pttInit.ReleaseDelayMs = 0
	if err := eng.UpdatePTTConfig(pttInit); err != nil {
		t.Fatalf("UpdatePTTConfig: %v", err)
	}

	// Default RoutingAutoFollow + AutoJumpOnKey=false keeps Global Foreground Mode with zero window hijacking.

	// 1. Key 1 PTT while Chrome is frontmost -> ZERO ActivateApp, ZERO FocusInputBox, holds Right Option in Chrome!
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"}
	mock.ResetCalls()
	pttStart := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	pttStop := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if pttStart == nil || !pttStart.OK || pttStart.TargetID != "foreground" || pttStart.TargetName != "Google Chrome" {
		t.Fatalf("expected foreground PTT in Chrome, got %+v", pttStart)
	}
	if pttStop == nil || !pttStop.OK {
		t.Fatalf("expected clean PTT stop in Chrome, got %+v", pttStop)
	}
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" || c.Method == "FocusInputBox" {
			t.Fatalf("Global Foreground Mode PTT in Chrome must NOT call %s; calls=%+v", c.Method, mock.RecordedCalls())
		}
	}

	// 2. Knob Scroll while Safari is frontmost -> ZERO ActivateApp, scrolls Safari immediately!
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.apple.Safari", Name: "Safari"}
	mock.ResetCalls()
	sc := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
	if sc == nil || !sc.OK || sc.TargetID != "foreground" {
		t.Fatalf("expected foreground scroll in Safari, got %+v", sc)
	}
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" {
			t.Fatalf("Global Foreground Mode scroll must NEVER call ActivateApp; calls=%+v", mock.RecordedCalls())
		}
	}

	// 3. Keys 2 & 3 while Chrome is frontmost -> Universal Foreground Fallback (Return / Escape, ZERO jump)!
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"}
	mock.ResetCalls()
	k2 := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	if k2 == nil || !k2.OK || k2.TargetID != "foreground" {
		t.Fatalf("expected universal foreground send in Chrome, got %+v", k2)
	}
	assertLastShortcut(t, mock, []string{"return"})
	k3 := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey3, Gesture: au05.GestureShortPress})
	if k3 == nil || !k3.OK || k3.TargetID != "foreground" {
		t.Fatalf("expected universal foreground cancel in Chrome, got %+v", k3)
	}
	assertLastShortcut(t, mock, []string{"escape"})
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" {
			t.Fatalf("Universal foreground keys must NEVER hijack focus; calls=%+v", mock.RecordedCalls())
		}
	}

	// 4. Keys 1/2/3 while Codex (enabled AI app) is frontmost -> adapts to Codex with ZERO ActivateApp!
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.openai.codex", Name: "ChatGPT"}
	mock.ResetCalls()
	codexDbl := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureDoublePress})
	if codexDbl == nil || !codexDbl.OK || codexDbl.TargetID != "codex" {
		t.Fatalf("expected knob double_press to adapt to frontmost Codex, got %+v", codexDbl)
	}
	assertLastShortcut(t, mock, []string{"cmd", "opt", "]"})
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" {
			t.Fatalf("frontmost Codex action must NOT call ActivateApp; calls=%+v", mock.RecordedCalls())
		}
	}

	// 5. Explicit Target Lock (RoutingLocked) routes K2 to locked Antigravity, while K1 PTT defaults to
	//    no-jump (JumpToTargetApp=false) even with RoutingLocked, AutoJumpOnKey=true, or a stale target override.
	if err := mgr.SetLockedTarget("antigravity"); err != nil {
		t.Fatalf("SetLockedTarget: %v", err)
	}
	eng.SyncAutoJumpOnKey(true)
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"}
	mock.ResetCalls()
	lockedAct := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	if lockedAct == nil || !lockedAct.OK || lockedAct.TargetID != "antigravity" {
		t.Fatalf("Bug #2: expected RoutingLocked action to route to locked Antigravity, got %+v", lockedAct)
	}
	// Inject a stale ShortTarget directly into memory to verify runtime ignores it when JumpToTargetApp=false.
	eng.mu.Lock()
	eng.cfg.Layers[0].Keys[0].ShortTarget = "antigravity"
	eng.mu.Unlock()
	mock.ResetCalls()
	noJumpPTTStart := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	noJumpPTTStop := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if noJumpPTTStart == nil || !noJumpPTTStart.OK || noJumpPTTStart.TargetID != "foreground" || noJumpPTTStart.TargetName != "Google Chrome" {
		t.Fatalf("expected default JumpToTargetApp=false PTT to stay in Chrome, got %+v", noJumpPTTStart)
	}
	if noJumpPTTStop == nil || !noJumpPTTStop.OK {
		t.Fatalf("expected no-jump PTT stop to succeed, got %+v", noJumpPTTStop)
	}
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" || c.Method == "FocusInputBox" {
			t.Fatalf("JumpToTargetApp=false PTT in Chrome must NOT call %s; calls=%+v", c.Method, mock.RecordedCalls())
		}
	}
	// Direct legacy targetOverride on hardware event is also ignored when JumpToTargetApp=false.
	mock.ResetCalls()
	legacyHW := eng.startPTT(ctx, "hardware", au05.ControlKey1, "antigravity")
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if !legacyHW.OK || legacyHW.TargetID != "foreground" {
		t.Fatalf("expected hardware targetOverride ignored when JumpToTargetApp=false, got %+v", legacyHW)
	}
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" || c.Method == "FocusInputBox" {
			t.Fatalf("hardware targetOverride with JumpToTargetApp=false must NOT call %s; calls=%+v", c.Method, mock.RecordedCalls())
		}
	}
	// Opting into JumpToTargetApp=true routes and activates locked Antigravity.
	pttJump := eng.PTTConfig()
	pttJump.JumpToTargetApp = true
	if err := eng.UpdatePTTConfig(pttJump); err != nil {
		t.Fatalf("UpdatePTTConfig(JumpToTargetApp=true): %v", err)
	}
	mock.ResetCalls()
	lockedPTTStart := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	lockedPTTStop := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if lockedPTTStart == nil || !lockedPTTStart.OK || lockedPTTStart.TargetID != "antigravity" {
		t.Fatalf("expected JumpToTargetApp=true PTT to route to locked Antigravity, got %+v", lockedPTTStart)
	}
	if lockedPTTStop == nil || !lockedPTTStop.OK {
		t.Fatalf("expected locked PTT stop to succeed, got %+v", lockedPTTStop)
	}
	foundPTTActivate := false
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" && len(c.Args) > 0 && c.Args[0] == "com.google.antigravity" {
			foundPTTActivate = true
		}
	}
	if !foundPTTActivate {
		t.Fatalf("expected JumpToTargetApp=true PTT to call ActivateApp(antigravity), calls=%+v", mock.RecordedCalls())
	}
	pttJump.JumpToTargetApp = false
	_ = eng.UpdatePTTConfig(pttJump)
	eng.SyncAutoJumpOnKey(false)

	// 6. Knob Short Press (ActionFocus) explicitly jumps to locked Antigravity!
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.openai.codex", Name: "ChatGPT"}
	mock.ResetCalls()
	jump := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureShortPress})
	if jump == nil || !jump.OK || jump.TargetID != "antigravity" {
		t.Fatalf("expected Knob Short Press to jump to Antigravity, got %+v", jump)
	}
	foundJump := false
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" && len(c.Args) > 0 && c.Args[0] == "com.google.antigravity" {
			foundJump = true
		}
	}
	if !foundJump {
		t.Fatalf("expected Knob Short Press to call ActivateApp(antigravity), calls=%+v", mock.RecordedCalls())
	}
}

func TestPhase2BugFixesCountedCallbackDisabledFrontmostStudioPTTAndFocusOverride(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	pttInit := eng.PTTConfig()
	pttInit.ReleaseDelayMs = 0
	if err := eng.UpdatePTTConfig(pttInit); err != nil {
		t.Fatalf("UpdatePTTConfig: %v", err)
	}

	// Bug #1: SetActionCountedCallback fires ONCE per completed user action (ptt_stop held&ok, regular ok);
	// NEVER on ptt_start, hook activity, or failed actions!
	var totalCounted, voiceCounted, nonVoiceCounted int
	eng.SetActionCountedCallback(func(isVoice bool) {
		totalCounted++
		if isVoice {
			voiceCounted++
		} else {
			nonVoiceCounted++
		}
	})

	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"}
	start := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if start == nil || !start.OK {
		t.Fatalf("ptt start failed: %+v", start)
	}
	if totalCounted != 0 {
		t.Fatalf("Bug #1: ptt_start must NOT increment action count, got %d", totalCounted)
	}
	stop := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if stop == nil || !stop.OK {
		t.Fatalf("ptt stop failed: %+v", stop)
	}
	if totalCounted != 1 || voiceCounted != 1 || nonVoiceCounted != 0 {
		t.Fatalf("Bug #1: expected 1 voice action after ptt_stop, got total=%d voice=%d nonVoice=%d", totalCounted, voiceCounted, nonVoiceCounted)
	}

	// Regular user action increments non-voice count once.
	k2 := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	if k2 == nil || !k2.OK {
		t.Fatalf("Key 2 failed: %+v", k2)
	}
	if totalCounted != 2 || nonVoiceCounted != 1 {
		t.Fatalf("Bug #1: expected 1 non-voice action after Key 2, got total=%d nonVoice=%d", totalCounted, nonVoiceCounted)
	}

	// Hook activity must NOT increment count.
	eng.RecordHookActivity(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusRunning, Source: "hook"})
	if totalCounted != 2 {
		t.Fatalf("Bug #1: RecordHookActivity must NOT increment count, got %d", totalCounted)
	}

	// Bug #4: Disabled Cursor frontmost in Global Foreground Mode -> refusal with 0 OS calls & 0 count increment.
	if err := mgr.SetTargetEnabled("cursor", false); err != nil {
		t.Fatalf("SetTargetEnabled(cursor, false): %v", err)
	}
	eng.SyncDisabledTargets([]string{"cursor"})
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.todesktop.230313mzl4w4u92", Name: "Cursor"}
	mock.ResetCalls()

	disKey := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	if disKey == nil || disKey.OK || !strings.Contains(disKey.Message, "未启用") {
		t.Fatalf("Bug #4: expected disabled refusal for Key 2 in disabled Cursor, got %+v", disKey)
	}
	disScroll := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW})
	if disScroll == nil || disScroll.OK || !strings.Contains(disScroll.Message, "未启用") {
		t.Fatalf("Bug #4: expected disabled refusal for scroll in disabled Cursor, got %+v", disScroll)
	}
	disPTT := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if disPTT == nil || disPTT.OK || !strings.Contains(disPTT.Message, "未启用") || eng.PTTActive() {
		t.Fatalf("Bug #4: expected disabled refusal for PTT in disabled Cursor, got %+v active=%v", disPTT, eng.PTTActive())
	}
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress})
	for _, c := range mock.RecordedCalls() {
		if c.Method == "SendShortcut" || c.Method == "SendScroll" || c.Method == "HoldKeyDown" || c.Method == "ActivateApp" {
			t.Fatalf("Bug #4: disabled frontmost Cursor must trigger 0 OS calls, got %+v", mock.RecordedCalls())
		}
	}
	if totalCounted != 2 {
		t.Fatalf("Bug #1/#4: failed disabled refusals must NOT increment count, got %d", totalCounted)
	}

	// Bug #5: Keymote frontmost in Global Foreground Mode -> startPTT exits early with 0 HoldKeyDown calls.
	if err := mgr.SetTargetEnabled("cursor", true); err != nil {
		t.Fatalf("SetTargetEnabled(cursor, true): %v", err)
	}
	eng.SyncDisabledTargets(nil)
	mock.Frontmost = macos.FrontmostApp{BundleID: "dev.keymote.app", Name: "Keymote"}
	mock.ResetCalls()
	studioPTT := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if studioPTT == nil || !studioPTT.OK || eng.PTTActive() || !strings.Contains(studioPTT.Message, "Keymote") {
		t.Fatalf("Bug #5: expected friendly early exit for PTT in Keymote, got %+v active=%v", studioPTT, eng.PTTActive())
	}
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureShortPress})
	for _, c := range mock.RecordedCalls() {
		if c.Method == "HoldKeyDown" || c.Method == "FocusInputBox" {
			t.Fatalf("Bug #5: PTT in Keymote must NEVER call %s; calls=%+v", c.Method, mock.RecordedCalls())
		}
	}

	// Bug #10: startPTT uses ShortcutOverrides["focus_input"] before adapter default FocusInputShortcut().
	pttCfg := eng.PTTConfig()
	pttCfg.AutoFocusInput = true
	if err := eng.UpdatePTTConfig(pttCfg); err != nil {
		t.Fatalf("UpdatePTTConfig: %v", err)
	}
	eng.SyncShortcutOverrides(map[string]map[string][]string{
		"cursor": {"focus_input": {"cmd", "opt", "k"}},
	})
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.todesktop.230313mzl4w4u92", Name: "Cursor"}
	mock.ResetCalls()
	ovStart := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	ovStop := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if ovStart == nil || !ovStart.OK || ovStop == nil || !ovStop.OK {
		t.Fatalf("Bug #10: PTT with focus_input override failed: start=%+v stop=%+v", ovStart, ovStop)
	}
	foundOverrideHint := false
	for _, c := range mock.RecordedCalls() {
		if c.Method == "FocusInputBox" && len(c.Args) >= 2 {
			if hint, ok := c.Args[1].([]string); ok && strings.Join(hint, "+") == "cmd+opt+k" {
				foundOverrideHint = true
			}
		}
	}
	if !foundOverrideHint {
		t.Fatalf("Bug #10: expected FocusInputBox to receive overridden hint cmd+opt+k, calls=%+v", mock.RecordedCalls())
	}
}

func TestWorkBuddyFullEngineDispatchCycleAndPTT(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	pttInit := eng.PTTConfig()
	pttInit.ReleaseDelayMs = 0
	if err := eng.UpdatePTTConfig(pttInit); err != nil {
		t.Fatalf("UpdatePTTConfig: %v", err)
	}
	mock.Running["com.tencent.workbuddy.mac"] = true
	mock.Running["com.google.Chrome"] = true

	// 1. Verify full registration order (Slot #3): antigravity -> codex -> workbuddy -> claude-desktop.
	if err := mgr.SetLockedTarget("antigravity"); err != nil {
		t.Fatalf("SetLockedTarget(antigravity): %v", err)
	}
	for _, want := range []string{"codex", "workbuddy", "claude-desktop"} {
		got, err := mgr.CycleTarget(1)
		if err != nil || got != want {
			t.Fatalf("CycleTarget(+1) = %q (err=%v), want %q", got, err, want)
		}
	}

	// Lock WorkBuddy for full engine dispatch checks.
	if err := mgr.SetLockedTarget("workbuddy"); err != nil {
		t.Fatalf("SetLockedTarget(workbuddy): %v", err)
	}

	// 2. ActionFocus activates com.tencent.workbuddy.mac when Chrome is frontmost, and toggles back when already frontmost.
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"})
	mock.ResetCalls()
	focusShow := eng.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "workbuddy", nil)
	if !focusShow.OK || focusShow.Message != "已显示「WorkBuddy」" {
		t.Fatalf("ActionFocus show workbuddy failed: %+v", focusShow)
	}
	foundWBActivate := false
	for _, c := range mock.RecordedCalls() {
		if c.Method == "ActivateApp" && len(c.Args) > 0 && c.Args[0] == "com.tencent.workbuddy.mac" {
			foundWBActivate = true
		}
	}
	if !foundWBActivate {
		t.Fatalf("expected ActivateApp(com.tencent.workbuddy.mac), calls=%+v", mock.RecordedCalls())
	}

	// 3. Dispatch all verified WorkBuddy shortcuts while WorkBuddy is frontmost.
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.tencent.workbuddy.mac", Name: "WorkBuddy"})
	shortcutCases := []struct {
		action targets.ActionID
		want   []string
	}{
		{targets.ActionVoiceToggle, []string{"cmd", "d"}},
		{targets.ActionSend, []string{"return"}},
		{targets.ActionApprove, []string{"return"}},
		{targets.ActionReject, []string{"escape"}},
		{targets.ActionStop, []string{"escape"}},
		{targets.ActionNewChat, []string{"cmd", "n"}},
		{targets.ActionPrevSession, []string{"cmd", "["}},
		{targets.ActionNextSession, []string{"cmd", "]"}},
		{targets.ActionQuickSwitcher, []string{"cmd", "k"}},
		{targets.ActionToggleSidebar, []string{"cmd", "b"}},
		{targets.ActionToggleDiff, []string{"cmd", "shift", "b"}},
	}
	for _, tc := range shortcutCases {
		mock.ResetCalls()
		entry := eng.ExecuteAction(ctx, "hardware", "Key", "short_press", tc.action, "workbuddy", nil)
		if !entry.OK || entry.TargetID != "workbuddy" {
			t.Fatalf("workbuddy %s failed: %+v", tc.action, entry)
		}
		assertLastShortcut(t, mock, tc.want)
	}

	// 4. PushToTalk on WorkBuddy focuses input via AXUIElement (nil shortcut hint) and holds/releases right_opt.
	mock.ResetCalls()
	pttStart := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if pttStart == nil || !pttStart.OK || pttStart.TargetID != "workbuddy" || !eng.PTTActive() {
		t.Fatalf("workbuddy PTT start failed: %+v active=%v", pttStart, eng.PTTActive())
	}
	pttStop := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	if pttStop == nil || !pttStop.OK || eng.PTTActive() {
		t.Fatalf("workbuddy PTT stop failed: %+v active=%v", pttStop, eng.PTTActive())
	}
	assertMethodOrder(t, mock.RecordedCalls(), "FocusInputBox", "HoldKeyDown", "HoldKeyUp")
}

type staleFrontmostMockExecutor struct {
	*macos.MockExecutor
	liveFrontmost macos.FrontmostApp
}

func (s *staleFrontmostMockExecutor) FrontmostAppLive(_ context.Context) (macos.FrontmostApp, error) {
	return s.liveFrontmost, nil
}

func TestFocusToggleLiveFrontmostPreviousAppAndFullScreenEscape(t *testing.T) {
	ctx := context.Background()

	// (a) Press #1 from Chrome -> Press #2 returns to Chrome via FrontmostAppLive even when cached FrontmostApp is stale!
	baseMock := macos.NewMockExecutor()
	baseMock.Running["com.google.antigravity"] = true
	baseMock.Running["com.google.Chrome"] = true
	baseMock.SetFrontmost(macos.FrontmostApp{BundleID: "dev.keymote.app", Name: "Keymote"}) // stale cache stuck on Keymote!
	liveMock := &staleFrontmostMockExecutor{
		MockExecutor:  baseMock,
		liveFrontmost: macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"},
	}

	mgrA := targets.NewTargetManager(nil, liveMock)
	mgrA.Register(NewAntigravityAdapter(liveMock, &AntigravityOptions{}))
	mgrA.RegisterBuiltinPresets()
	_ = mgrA.SetLockedTarget("antigravity")
	engA := NewActionEngine(config.DefaultConfig(), nil, mgrA, liveMock)

	e1 := engA.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "antigravity", nil)
	if !e1.OK || e1.Message != "已显示「Antigravity」" {
		t.Fatalf("(a) Press #1 failed: %+v", e1)
	}
	// Cached FrontmostApp is STILL stuck on Keymote, while live frontmost is now Antigravity.
	liveMock.liveFrontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	baseMock.ResetCalls()
	e2 := engA.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "antigravity", nil)
	if !e2.OK || e2.Message != "已切回「Google Chrome」" {
		t.Fatalf("(a) Press #2 must toggle back to Chrome via FrontmostAppLive despite stale cache, got %+v", e2)
	}
	foundChrome := false
	for _, c := range baseMock.RecordedCalls() {
		if c.Method == "ActivateApp" && len(c.Args) > 0 && c.Args[0] == "com.google.Chrome" {
			foundChrome = true
		}
	}
	if !foundChrome {
		t.Fatalf("(a) expected ActivateApp(com.google.Chrome), calls=%+v", baseMock.RecordedCalls())
	}

	// (b) Press #1 from WorkBuddy -> Press #2 returns to WorkBuddy via TargetManager.LastPreviousApp!
	engB, mgrB, mockB := setupTestEngine(t)
	mockB.Running["com.tencent.workbuddy.mac"] = true
	mockB.Running["com.google.antigravity"] = true
	_ = mgrB.SetLockedTarget("antigravity")
	// User was in WorkBuddy, then switched to Antigravity (TargetManager tracks LastPreviousApp = WorkBuddy).
	mgrB.HandleFrontmostApp(macos.FrontmostApp{BundleID: "com.tencent.workbuddy.mac", Name: "WorkBuddy"})
	mgrB.HandleFrontmostApp(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	if got := mgrB.LastPreviousApp(); got.BundleID != "com.tencent.workbuddy.mac" {
		t.Fatalf("(b) expected LastPreviousApp=WorkBuddy, got %+v", got)
	}
	mockB.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	mockB.ResetCalls()
	eB := engB.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "antigravity", nil)
	if !eB.OK || eB.Message != "已切回「WorkBuddy」" {
		t.Fatalf("(b) expected toggle back to WorkBuddy via LastPreviousApp, got %+v", eB)
	}

	// (c) Press #1 from Keymote when target is Full-Screen (HideApp returns error) -> escapes cleanly back to Keymote, and Finder if Keymote isn't running!
	engC, mgrC, mockC := setupTestEngine(t)
	mockC.Running["com.google.antigravity"] = true
	mockC.Running["dev.keymote.app"] = true
	_ = mgrC.SetLockedTarget("antigravity")
	mockC.SetFrontmost(macos.FrontmostApp{BundleID: "dev.keymote.app", Name: "Keymote"})
	if show := engC.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "antigravity", nil); !show.OK {
		t.Fatalf("(c) Press #1 from Keymote failed: %+v", show)
	}
	mockC.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	mockC.Errors["HideApp"] = os.ErrPermission // simulates macOS Full-Screen where HideApp fails to leave foreground
	mockC.ResetCalls()
	escKeymote := engC.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "antigravity", nil)
	if !escKeymote.OK || escKeymote.Message != "已切回「Keymote」" {
		t.Fatalf("(c) expected Full-Screen escape back to Keymote origin, got %+v", escKeymote)
	}

	// If Keymote is no longer running (e.g. menu-bar only), Full-Screen escape falls back to Finder!
	delete(mockC.Running, "dev.keymote.app")
	mockC.ResetCalls()
	escFinder := engC.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "antigravity", nil)
	if !escFinder.OK || escFinder.Message != "已切回「Finder」" {
		t.Fatalf("(c) expected Full-Screen escape fallback to Finder, got %+v", escFinder)
	}

	// (d) Press #1 from Keymote when HideApp succeeds -> hides target cleanly without activating Keymote.
	engD, mgrD, mockD := setupTestEngine(t)
	mockD.Running["com.google.antigravity"] = true
	mockD.Running["dev.keymote.app"] = true
	_ = mgrD.SetLockedTarget("antigravity")
	mockD.SetFrontmost(macos.FrontmostApp{BundleID: "dev.keymote.app", Name: "Keymote"})
	if show := engD.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "antigravity", nil); !show.OK {
		t.Fatalf("(d) Press #1 from Keymote failed: %+v", show)
	}
	mockD.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	mockD.ResetCalls()
	hideOK := engD.ExecuteAction(ctx, "hardware", "Knob", "short_press", targets.ActionFocus, "antigravity", nil)
	if !hideOK.OK || hideOK.Message != "已隐藏「Antigravity」并切回上一应用" {
		t.Fatalf("(d) expected clean HideApp toggle back, got %+v", hideOK)
	}
	for _, c := range mockD.RecordedCalls() {
		if c.Method == "ActivateApp" && len(c.Args) > 0 && c.Args[0] == "dev.keymote.app" {
			t.Fatalf("(d) must not activate Keymote when HideApp succeeded: %+v", mockD.RecordedCalls())
		}
	}
}

func TestActionAppendSendBypassesWaitingApprovalAcrossAllPaths(t *testing.T) {
	ctx := context.Background()

	countReturns := func(mock *macos.MockExecutor) int {
		n := 0
		for _, c := range mock.RecordedCalls() {
			if c.Method == "SendShortcut" {
				if keys, ok := c.Args[0].([]string); ok && len(keys) == 1 && keys[0] == "return" {
					n++
				} else {
					t.Fatalf("unexpected non-return SendShortcut during append_send: %v", keys)
				}
			}
		}
		return n
	}

	// 1. Antigravity adapter (even when waiting_approval): emits 2 returns with ~120ms gap, bypassing opt+return.
	{
		eng, mgr, mock := setupTestEngine(t)
		mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
		mgr.UpdateStatus(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusWaitingApproval, Source: "hook"})
		mock.ResetCalls()
		start := time.Now()
		entry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureDoublePress})
		elapsed := time.Since(start)
		if entry == nil || !entry.OK || entry.ActionID != targets.ActionAppendSend || entry.ActionLabel != "追加发送（二次确认）" {
			t.Fatalf("antigravity append_send entry mismatch: %+v", entry)
		}
		if got := countReturns(mock); got != 2 {
			t.Fatalf("antigravity append_send sent %d returns, want 2", got)
		}
		if elapsed < 100*time.Millisecond {
			t.Fatalf("antigravity append_send elapsed %v, expected >=100ms delay between returns", elapsed)
		}
		// Key preview sublabel shows concise "双击追加".
		if prev := eng.ResolveKeyPreview(0, 1); prev.Label != "批准操作" {
			t.Fatalf("unexpected waiting_approval K2 preview label: %+v", prev)
		}
		mgr.UpdateStatus(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusRunning, Source: "hook"})
		if prev := eng.ResolveKeyPreview(0, 1); prev.Sublabel != "双击追加" {
			t.Fatalf("expected running K2 preview sublabel \"双击追加\", got %+v", prev)
		}
	}

	// 2. Codex adapter (even when waiting_approval): emits 2 returns with ~120ms gap.
	{
		eng, mgr, mock := setupTestEngine(t)
		mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.openai.codex", Name: "ChatGPT"})
		_ = mgr.SetLockedTarget("codex")
		mgr.UpdateStatus(targets.StatusSnapshot{TargetID: "codex", Status: targets.StatusWaitingApproval, Source: "hook"})
		mock.ResetCalls()
		start := time.Now()
		entry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureDoublePress})
		elapsed := time.Since(start)
		if entry == nil || !entry.OK || entry.ActionID != targets.ActionAppendSend {
			t.Fatalf("codex append_send entry mismatch: %+v", entry)
		}
		if got := countReturns(mock); got != 2 {
			t.Fatalf("codex append_send sent %d returns, want 2", got)
		}
		if elapsed < 100*time.Millisecond {
			t.Fatalf("codex append_send elapsed %v, expected >=100ms delay between returns", elapsed)
		}
	}

	// 3. ProfileAdapter fallback (e.g. Cursor, even when waiting_approval): emits 2 returns with ~120ms gap.
	{
		eng, mgr, mock := setupTestEngine(t)
		mock.Running["com.todesktop.230313mzl4w4u92"] = true
		mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.todesktop.230313mzl4w4u92", Name: "Cursor"})
		_ = mgr.SetLockedTarget("cursor")
		mgr.UpdateStatus(targets.StatusSnapshot{TargetID: "cursor", Status: targets.StatusWaitingApproval, Source: "hook"})
		mock.ResetCalls()
		start := time.Now()
		entry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureDoublePress})
		elapsed := time.Since(start)
		if entry == nil || !entry.OK || entry.ActionID != targets.ActionAppendSend {
			t.Fatalf("profile_adapter append_send entry mismatch: %+v", entry)
		}
		if got := countReturns(mock); got != 2 {
			t.Fatalf("profile_adapter append_send sent %d returns, want 2", got)
		}
		if elapsed < 100*time.Millisecond {
			t.Fatalf("profile_adapter append_send elapsed %v, expected >=100ms delay between returns", elapsed)
		}
	}

	// 4. Universal Foreground mode (non-AI app like Safari): emits 2 returns with ~120ms gap.
	{
		eng, _, mock := setupTestEngine(t)
		mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.apple.Safari", Name: "Safari"})
		mock.ResetCalls()
		start := time.Now()
		entry := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureDoublePress})
		elapsed := time.Since(start)
		if entry == nil || !entry.OK || entry.TargetID != "foreground" || entry.ActionID != targets.ActionAppendSend {
			t.Fatalf("universal foreground append_send entry mismatch: %+v", entry)
		}
		if got := countReturns(mock); got != 2 {
			t.Fatalf("universal foreground append_send sent %d returns, want 2", got)
		}
		if elapsed < 100*time.Millisecond {
			t.Fatalf("universal foreground append_send elapsed %v, expected >=100ms delay between returns", elapsed)
		}
	}
}

// focusAndIMEHookMockExecutor 允许测试注入慢聚焦、输入源变更检测与回调拦截。
type focusAndIMEHookMockExecutor struct {
	*macos.MockExecutor
	focusFn  func(ctx context.Context, bundleID string, hint []string) (macos.FocusInputResult, error)
	imeFn    func(ctx context.Context, sourceID string) (bool, error)
	holdDown func(keys []string)
	holdUp   func(keys []string)
}

// FocusInputBox 将聚焦调用转发至可注入测试钩子。
func (m *focusAndIMEHookMockExecutor) FocusInputBox(ctx context.Context, bundleID string, hint []string) (macos.FocusInputResult, error) {
	if m.focusFn != nil {
		return m.focusFn(ctx, bundleID, hint)
	}
	return m.MockExecutor.FocusInputBox(ctx, bundleID, hint)
}

// SelectInputSourceIfNeeded 实现 InputSourceChangeDetector 以验证智能输入法稳定等待。
func (m *focusAndIMEHookMockExecutor) SelectInputSourceIfNeeded(ctx context.Context, sourceID string) (bool, error) {
	if m.imeFn != nil {
		return m.imeFn(ctx, sourceID)
	}
	err := m.MockExecutor.SelectInputSource(ctx, sourceID)
	return err == nil, err
}

// HoldKeyDown 在记录调用后触发可选观察回调。
func (m *focusAndIMEHookMockExecutor) HoldKeyDown(ctx context.Context, keys []string) error {
	err := m.MockExecutor.HoldKeyDown(ctx, keys)
	if err == nil && m.holdDown != nil {
		m.holdDown(keys)
	}
	return err
}

// HoldKeyUp 在记录调用后触发可选观察回调。
func (m *focusAndIMEHookMockExecutor) HoldKeyUp(ctx context.Context, keys []string) error {
	err := m.MockExecutor.HoldKeyUp(ctx, keys)
	if err == nil && m.holdUp != nil {
		m.holdUp(keys)
	}
	return err
}

// setupHookedPTTEngine 构建带可注入聚焦/输入法执行器的测试引擎。
func setupHookedPTTEngine(t *testing.T) (*ActionEngine, *focusAndIMEHookMockExecutor) {
	t.Helper()
	// Step 1: 创建基础 mock、目标管理器与 Antigravity 适配器。
	base := macos.NewMockExecutor()
	base.Running["com.google.antigravity"] = true
	base.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	hookMock := &focusAndIMEHookMockExecutor{MockExecutor: base}

	cfg := config.DefaultConfig()
	mgr := targets.NewTargetManager(nil, hookMock)
	mgr.Register(NewAntigravityAdapter(hookMock, &AntigravityOptions{BrainDir: t.TempDir(), ActivationDelay: 0}))
	mgr.RegisterBuiltinPresets()
	mgr.ApplyConfig(cfg)

	// Step 2: 初始化引擎并禁用额外激活等待。
	eng := NewActionEngine(cfg, nil, mgr, hookMock)
	eng.pttActivateWait = 0
	return eng, hookMock
}

// countMethodCalls 统计 MockExecutor 中指定方法名的调用次数。
func countMethodCalls(calls []macos.RecordedCall, method string) int {
	n := 0
	for _, c := range calls {
		if c.Method == method {
			n++
		}
	}
	return n
}

// waitForMethodCalls 在限定时间内轮询等待指定方法达到期望调用次数。
func waitForMethodCalls(t *testing.T, mock *macos.MockExecutor, method string, want int, timeout time.Duration) {
	t.Helper()
	// Step 1: 以短步长轮询已记录调用直至满足条件或超时。
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if countMethodCalls(mock.RecordedCalls(), method) >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s count >= %d (got %d)", method, want, countMethodCalls(mock.RecordedCalls(), method))
}

// TestPTTDefaultReleaseTailAndSettleValues 验证默认配置包含尾延迟 320ms 与输入法稳定等待 35ms。
func TestPTTDefaultReleaseTailAndSettleValues(t *testing.T) {
	// Step 1: 检查默认 PTT 配置字段值。
	cfg := config.DefaultConfig()
	if cfg.PTT.ReleaseDelayMs != 320 {
		t.Fatalf("Default ReleaseDelayMs = %d, want 320", cfg.PTT.ReleaseDelayMs)
	}
	if cfg.PTT.InputSourceSettleMs != 35 {
		t.Fatalf("Default InputSourceSettleMs = %d, want 35", cfg.PTT.InputSourceSettleMs)
	}
}

// TestPTTReleaseTailHoldsAndFiresAutoSendAfterKeyUp 验证释放尾期间保持按住，并在实际 HoldKeyUp 后才发送回车。
func TestPTTReleaseTailHoldsAndFiresAutoSendAfterKeyUp(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	// Step 1: 配置短释放尾延迟与释放后自动发送，记录 PTT 状态回调序列。
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	_ = mgr.SetLockedTarget("antigravity")
	ptt := eng.PTTConfig()
	ptt.ReleaseDelayMs = 80
	ptt.AutoSendOnRelease = true
	ptt.AutoSendDelayMs = 15
	if err := eng.UpdatePTTConfig(ptt); err != nil {
		t.Fatalf("UpdatePTTConfig: %v", err)
	}
	var hookMu = make(chan bool, 4)
	eng.SetPTTStateCallback(func(active bool) { hookMu <- active })

	// Step 2: 按下后松开，校验尾窗内 PTTActive 仍为 true 且尚未触发 HoldKeyUp / SendShortcut。
	if start := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown}); start == nil || !start.OK {
		t.Fatalf("startPTT failed: %+v", start)
	}
	if stop := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp}); stop != nil {
		t.Fatalf("expected nil immediate stop during release tail, got %+v", stop)
	}
	time.Sleep(25 * time.Millisecond)
	if !eng.PTTActive() {
		t.Fatal("expected PTTActive() == true during release tail")
	}
	if n := countMethodCalls(mock.RecordedCalls(), "HoldKeyUp"); n != 0 {
		t.Fatalf("HoldKeyUp fired prematurely during tail: %d", n)
	}
	if n := countMethodCalls(mock.RecordedCalls(), "SendShortcut"); n != 0 {
		t.Fatalf("SendShortcut fired prematurely during tail: %d", n)
	}

	// Step 3: 等待尾延迟及自动发送完成，验证调用顺序与单对 true/false 回调。
	waitForMethodCalls(t, mock, "SendShortcut", 1, 350*time.Millisecond)
	if eng.PTTActive() {
		t.Fatal("expected PTTActive() == false after release tail completed")
	}
	assertMethodOrder(t, mock.RecordedCalls(), "HoldKeyDown", "HoldKeyUp", "SendShortcut")
	assertLastShortcut(t, mock, []string{"return"})
	close(hookMu)
	var states []bool
	for s := range hookMu {
		states = append(states, s)
	}
	if len(states) != 2 || !states[0] || states[1] {
		t.Fatalf("expected pttHook [true false], got %v", states)
	}
}

// TestPTTSeamlessRePressDuringReleaseTail 验证尾窗内续按可取消待释放定时器且不产生按键抖动。
func TestPTTSeamlessRePressDuringReleaseTail(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	// Step 1: 启用 90ms 释放尾延迟并启动首次按住说话。
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
	_ = mgr.SetLockedTarget("antigravity")
	ptt := eng.PTTConfig()
	ptt.ReleaseDelayMs = 90
	if err := eng.UpdatePTTConfig(ptt); err != nil {
		t.Fatalf("UpdatePTTConfig: %v", err)
	}
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})

	// Step 2: 在尾窗内再次按下同一按键，等待超过首段尾窗时长后验证无额外按下或提前释放。
	time.Sleep(30 * time.Millisecond)
	if re := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown}); re != nil {
		t.Fatalf("expected seamless re-press swallow, got %+v", re)
	}
	time.Sleep(110 * time.Millisecond)
	if !eng.PTTActive() {
		t.Fatal("expected PTT to stay active after re-press during tail")
	}
	if got := countMethodCalls(mock.RecordedCalls(), "HoldKeyDown"); got != 1 {
		t.Fatalf("expected exactly 1 HoldKeyDown, got %d", got)
	}
	if got := countMethodCalls(mock.RecordedCalls(), "HoldKeyUp"); got != 0 {
		t.Fatalf("expected 0 premature HoldKeyUp during continued hold, got %d", got)
	}

	// Step 3: 第二次松键并等待尾窗结束，验证仅执行一次最终 HoldKeyUp。
	_ = eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
	time.Sleep(25 * time.Millisecond)
	if got := countMethodCalls(mock.RecordedCalls(), "HoldKeyUp"); got != 0 {
		t.Fatalf("expected tail delay after second release, got %d HoldKeyUp", got)
	}
	waitForMethodCalls(t, mock, "HoldKeyUp", 1, 250*time.Millisecond)
	if eng.PTTActive() {
		t.Fatal("expected PTTActive() == false after second tail expired")
	}
	if got := countMethodCalls(mock.RecordedCalls(), "HoldKeyDown"); got != 1 {
		t.Fatalf("expected total HoldKeyDown == 1, got %d", got)
	}
}

// TestPTTSafetyPathsBypassReleaseTailImmediately 验证全部安全释放路径均绕过尾延迟且不自动发送。
func TestPTTSafetyPathsBypassReleaseTailImmediately(t *testing.T) {
	cases := []struct {
		name    string
		trigger func(t *testing.T, eng *ActionEngine)
		wantUp  int
	}{
		{name: "ReleaseActivePTT", trigger: func(_ *testing.T, eng *ActionEngine) { eng.ReleaseActivePTT(context.Background()) }, wantUp: 1},
		{name: "SetActiveLayer", trigger: func(t *testing.T, eng *ActionEngine) {
			if err := eng.SetActiveLayer(1); err != nil {
				t.Fatalf("SetActiveLayer: %v", err)
			}
		}, wantUp: 1},
		{name: "DisablePTTConfig", trigger: func(t *testing.T, eng *ActionEngine) {
			p := eng.PTTConfig()
			p.Enabled = false
			if err := eng.UpdatePTTConfig(p); err != nil {
				t.Fatalf("UpdatePTTConfig: %v", err)
			}
		}, wantUp: 1},
		{name: "WatchdogTimeout", trigger: func(_ *testing.T, eng *ActionEngine) {
			eng.mu.RLock()
			tok := eng.activePTT.token
			eng.mu.RUnlock()
			eng.releasePTTSession(context.Background(), tok, "watchdog_timeout", false)
		}, wantUp: 1},
		{name: "StartPTTOnOtherKey", trigger: func(_ *testing.T, eng *ActionEngine) {
			_ = eng.startPTT(context.Background(), "hardware", au05.ControlKey2, "")
		}, wantUp: 1},
	}

	// Step 1: 逐一在释放尾激活期间触发安全路径，断言 0ms 立即释放且不发送回车。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng, mgr, mock := setupTestEngine(t)
			mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})
			_ = mgr.SetLockedTarget("antigravity")
			ptt := eng.PTTConfig()
			ptt.ReleaseDelayMs = 500
			ptt.AutoSendOnRelease = true
			ptt.AutoSendDelayMs = 1
			_ = eng.UpdatePTTConfig(ptt)

			_ = eng.HandleInputEvent(context.Background(), au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
			_ = eng.HandleInputEvent(context.Background(), au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
			mock.ResetCalls()
			tc.trigger(t, eng)
			if got := countMethodCalls(mock.RecordedCalls(), "HoldKeyUp"); got != tc.wantUp {
				t.Fatalf("%s: expected immediate HoldKeyUp=%d, got %d", tc.name, tc.wantUp, got)
			}
			time.Sleep(25 * time.Millisecond)
			if got := countMethodCalls(mock.RecordedCalls(), "SendShortcut"); got != 0 {
				t.Fatalf("%s: safety release must not trigger AutoSend, got %d", tc.name, got)
			}
			eng.ReleaseActivePTT(context.Background())
		})
	}
}

// TestPTTCancelPendingAbortsSlowFocusAndProtectsHeldSession 验证待激活取消可打断慢聚焦且不影响已按住会话。
func TestPTTCancelPendingAbortsSlowFocusAndProtectsHeldSession(t *testing.T) {
	eng, hookMock := setupHookedPTTEngine(t)
	eng.pttFocusTimeout = 2 * time.Second
	enteredFocus := make(chan struct{}, 1)
	// Step 1: 阻塞 FocusInputBox 直至上下文被 CancelPendingPTT 取消。
	hookMock.focusFn = func(ctx context.Context, _ string, _ []string) (macos.FocusInputResult, error) {
		enteredFocus <- struct{}{}
		<-ctx.Done()
		return macos.FocusInputResult{}, ctx.Err()
	}

	done := make(chan *ActivityEntry, 1)
	go func() {
		done <- eng.HandleInputEvent(context.Background(), au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	}()
	<-enteredFocus
	if !eng.CancelPendingPTT(au05.ControlKey1) {
		t.Fatal("expected CancelPendingPTT to return true while FocusInputBox is pending")
	}
	entry := <-done
	if entry == nil || !strings.Contains(entry.Message, "取消") && !strings.Contains(entry.Message, "松开") {
		t.Fatalf("expected cancellation message, got %+v", entry)
	}
	if got := countMethodCalls(hookMock.RecordedCalls(), "HoldKeyDown"); got != 0 {
		t.Fatalf("expected 0 HoldKeyDown after CancelPendingPTT, got %d", got)
	}
	if got := countMethodCalls(hookMock.RecordedCalls(), "HoldKeyUp"); got != 0 {
		t.Fatalf("expected 0 HoldKeyUp after CancelPendingPTT, got %d", got)
	}

	// Step 2: 会话已进入按住状态后，CancelPendingPTT 必须返回 false 且不释放按键。
	hookMock.focusFn = nil
	_ = eng.HandleInputEvent(context.Background(), au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	if eng.CancelPendingPTT(au05.ControlKey1) {
		t.Fatal("expected CancelPendingPTT to return false for already-held session")
	}
	if !eng.PTTActive() {
		t.Fatal("expected held PTT session to stay active")
	}
	eng.ReleaseActivePTT(context.Background())
}

// TestPTTInputSourceSettleOnlyWhenChanged 验证输入法仅在实际切换时等待 InputSourceSettleMs。
func TestPTTInputSourceSettleOnlyWhenChanged(t *testing.T) {
	cases := []struct {
		name    string
		changed bool
		wantMin time.Duration
		wantMax time.Duration
	}{
		{name: "ChangedWaitsSettle", changed: true, wantMin: 55 * time.Millisecond, wantMax: 500 * time.Millisecond},
		{name: "UnchangedSkipsWait", changed: false, wantMin: 0, wantMax: 45 * time.Millisecond},
	}

	// Step 1: 分别模拟 changed=true 与 changed=false，测量 HoldKeyDown 启动耗时。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng, hookMock := setupHookedPTTEngine(t)
			hookMock.imeFn = func(_ context.Context, _ string) (bool, error) { return tc.changed, nil }
			ptt := eng.PTTConfig()
			ptt.AutoFocusInput = false
			ptt.SwitchInputSource = true
			ptt.InputSourceID = config.DefaultDoubaoSourceID
			ptt.InputSourceSettleMs = 70
			ptt.ReleaseDelayMs = 0
			if err := eng.UpdatePTTConfig(ptt); err != nil {
				t.Fatalf("UpdatePTTConfig: %v", err)
			}

			start := time.Now()
			entry := eng.HandleInputEvent(context.Background(), au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
			elapsed := time.Since(start)
			if entry == nil || !entry.OK {
				t.Fatalf("startPTT failed: %+v", entry)
			}
			if elapsed < tc.wantMin || elapsed > tc.wantMax {
				t.Fatalf("%s: elapsed=%v, want [%v, %v]", tc.name, elapsed, tc.wantMin, tc.wantMax)
			}
			_ = eng.HandleInputEvent(context.Background(), au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
		})
	}
}

// TestPTTFocusTimeoutDoesNotAbortHoldKeyDown 验证聚焦超时会干净跳过并继续触发 HoldKeyDown。
func TestPTTFocusTimeoutDoesNotAbortHoldKeyDown(t *testing.T) {
	eng, hookMock := setupHookedPTTEngine(t)
	eng.pttFocusTimeout = 40 * time.Millisecond
	ptt := eng.PTTConfig()
	ptt.AutoFocusInput = true
	ptt.ReleaseDelayMs = 0
	if err := eng.UpdatePTTConfig(ptt); err != nil {
		t.Fatalf("UpdatePTTConfig: %v", err)
	}
	// Step 1: 模拟慢速 FocusInputBox 超出聚焦超时时间。
	hookMock.focusFn = func(ctx context.Context, _ string, _ []string) (macos.FocusInputResult, error) {
		<-ctx.Done()
		return macos.FocusInputResult{}, ctx.Err()
	}

	// Step 2: 启动 PTT 后应在聚焦超时后继续成功执行 HoldKeyDown。
	start := time.Now()
	entry := eng.HandleInputEvent(context.Background(), au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown})
	elapsed := time.Since(start)
	if entry == nil || !entry.OK || !eng.PTTActive() {
		t.Fatalf("expected PTT to succeed despite focus timeout, got %+v active=%v", entry, eng.PTTActive())
	}
	if !strings.Contains(entry.Message, "聚焦:超时跳过") {
		t.Fatalf("expected timeout detail in message, got %q", entry.Message)
	}
	if elapsed > 400*time.Millisecond {
		t.Fatalf("focus timeout waited too long: %v", elapsed)
	}
	if got := countMethodCalls(hookMock.RecordedCalls(), "HoldKeyDown"); got != 1 {
		t.Fatalf("expected HoldKeyDown == 1 after focus timeout, got %d", got)
	}
	_ = eng.HandleInputEvent(context.Background(), au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp})
}

// TestWaitingApprovalPreviewShowsAppendSendAndConcurrentUpBeforeStart verifies K2 preview preserves
// the double-tap append hint during waiting_approval and a GestureUp arriving before startPTT cancels HoldKeyDown.
func TestWaitingApprovalPreviewShowsAppendSendAndConcurrentUpBeforeStart(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	mock.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"})

	// Step 1: waiting_approval 下 classic_three_layer K2 应保留 "等待审批 · 双击追加" 副标题。
	mgr.UpdateStatus(targets.StatusSnapshot{TargetID: "antigravity", Status: targets.StatusWaitingApproval, Source: "hook"})
	prev := eng.ResolveKeyPreview(0, 1)
	if prev.Label != "批准操作" || prev.Sublabel != "等待审批 · 双击追加" {
		t.Fatalf("expected waiting_approval K2 preview 批准操作 / 等待审批 · 双击追加, got %+v", prev)
	}

	// Step 2: 模拟 GestureDown 释放锁后、startPTT 尚未执行前就到达 GestureUp。
	mock.ResetCalls()
	_, _, kind, targetOverride, tok := eng.classifyInputEvent(au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown}, false)
	if kind != pttEdgeStart || tok == 0 {
		t.Fatalf("expected pttEdgeStart with nonzero token, got kind=%v tok=%d", kind, tok)
	}
	_, _, upKind, _, _ := eng.classifyInputEvent(au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp}, false)
	if upKind != pttEdgeSwallow {
		t.Fatalf("expected pttEdgeSwallow for pre-start GestureUp, got %v", upKind)
	}
	entry := eng.startPTT(ctx, "hardware", au05.ControlKey1, targetOverride, tok)
	if !entry.OK || eng.PTTActive() {
		t.Fatalf("expected pre-canceled startPTT to abort cleanly, got entry=%+v active=%v", entry, eng.PTTActive())
	}
	if got := countMethodCalls(mock.RecordedCalls(), "HoldKeyDown"); got != 0 {
		t.Fatalf("expected 0 HoldKeyDown calls when GestureUp arrived before startPTT, got %d", got)
	}
}

func TestUpdateLayersWithActiveAndResetExtraLayers(t *testing.T) {
	eng, _, _ := setupTestEngine(t)

	// Reject 0 and 9 layers.
	if err := eng.UpdateLayersWithActive(nil, 0); err == nil {
		t.Fatalf("expected error for 0 layers")
	}
	nine := make([]config.LayerConfig, 9)
	for i := range nine {
		nine[i] = config.LayerConfig{ID: "l", Name: "L"}
	}
	if err := eng.UpdateLayersWithActive(nine, 0); err == nil {
		t.Fatalf("expected error for 9 layers")
	}

	// Single layer clamps activeLayer high/low cleanly.
	single := []config.LayerConfig{
		{ID: "solo", Name: "单层", Keys: config.DefaultLayers()[0].Keys, Knob: config.DefaultLayers()[0].Knob},
	}
	if err := eng.UpdateLayersWithActive(single, 5); err != nil {
		t.Fatalf("UpdateLayersWithActive(1, 5): %v", err)
	}
	if len(eng.Layers()) != 1 || eng.ActiveLayer() != 0 {
		t.Fatalf("expected 1 layer with clamped active=0, got len=%d active=%d", len(eng.Layers()), eng.ActiveLayer())
	}

	// 8 layers with negative activeLayer clamps to 0; valid activeLayer 6 kept.
	eight := make([]config.LayerConfig, 8)
	base := config.DefaultLayers()[0]
	for i := range eight {
		eight[i] = base
		eight[i].ID = "mode-extra"
		eight[i].Name = "扩展模式"
		if i == 3 {
			eight[i].ID = "deep-read"
			eight[i].Name = "长文精读"
		}
		if i == 4 {
			eight[i].ID = "my-custom-5"
			eight[i].Name = "自定义五"
		}
	}
	if err := eng.UpdateLayersWithActive(eight, -2); err != nil {
		t.Fatalf("UpdateLayersWithActive(8, -2): %v", err)
	}
	if len(eng.Layers()) != 8 || eng.ActiveLayer() != 0 {
		t.Fatalf("expected 8 layers clamped active=0, got len=%d active=%d", len(eng.Layers()), eng.ActiveLayer())
	}
	if err := eng.UpdateLayersWithActive(eight, 6); err != nil {
		t.Fatalf("UpdateLayersWithActive(8, 6): %v", err)
	}
	if eng.ActiveLayer() != 6 {
		t.Fatalf("expected activeLayer=6, got %d", eng.ActiveLayer())
	}

	// Mutate 4th (known template ID "deep-read") and 5th (unknown ID "my-custom-5") layers.
	mutated := eng.Layers()
	mutated[3].Knob.CW = "command_palette"
	mutated[4].Knob.CW = "command_palette"
	if err := eng.UpdateLayersWithActive(mutated, 4); err != nil {
		t.Fatalf("UpdateLayersWithActive mutated: %v", err)
	}

	// ResetLayer(3) restores built-in "deep-read" template.
	if err := eng.ResetLayer(3); err != nil {
		t.Fatalf("ResetLayer(3): %v", err)
	}
	got3 := eng.Layers()[3]
	if got3.ID != "deep-read" || got3.Knob.DoublePress != "toggle_sidebar" || got3.Knob.CW != "scroll_down" {
		t.Fatalf("ResetLayer(3) did not restore deep-read template: %+v", got3)
	}

	// ResetLayer(4) falls back to defaults[0] while preserving layer ID & Name.
	if err := eng.ResetLayer(4); err != nil {
		t.Fatalf("ResetLayer(4): %v", err)
	}
	got4 := eng.Layers()[4]
	def0 := config.DefaultLayers()[0]
	if got4.ID != "my-custom-5" || got4.Name != "自定义五" || got4.Knob.CW != def0.Knob.CW || got4.Knob.DoublePress != def0.Knob.DoublePress {
		t.Fatalf("ResetLayer(4) did not fall back to defaults[0] preserving ID/Name: got=%+v wantKnob=%+v", got4, def0.Knob)
	}
}

func TestSessionSwitchRotarySensitivity(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	mgr.HandleFrontmostApp(mock.Frontmost)

	now := time.Date(2026, 12, 27, 13, 0, 0, 0, time.UTC)
	eng.nowFn = func() time.Time { return now }

	if err := eng.ApplyKeymapPreset(config.PresetK3ModeSwitch); err != nil {
		t.Fatalf("ApplyKeymapPreset: %v", err)
	}

	// 1. Scroll rotary events on Layer 0 are NEVER divided.
	mock.ResetCalls()
	if e := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW}); e == nil || e.ActionID != targets.ActionScrollDown {
		t.Fatalf("scroll_down must fire on 1st detent, got %+v", e)
	}

	// 2. Switch to Session mode (Layer 1). Default SessionSwitchDetents = 3.
	if err := eng.SetActiveLayer(1); err != nil {
		t.Fatalf("SetActiveLayer(1): %v", err)
	}
	if e := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW}); e != nil {
		t.Fatalf("expected 1st CW absorbed, got %+v", e)
	}
	now = now.Add(100 * time.Millisecond)
	if e := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW}); e != nil {
		t.Fatalf("expected 2nd CW absorbed, got %+v", e)
	}
	now = now.Add(100 * time.Millisecond)
	if e := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW}); e == nil || e.ActionID != targets.ActionNextSession {
		t.Fatalf("expected 3rd CW to fire next_session, got %+v", e)
	}

	// 3. Direction reversal resets accumulator.
	if e := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW}); e != nil {
		t.Fatalf("expected CW #1 absorbed, got %+v", e)
	}
	if e := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW}); e != nil {
		t.Fatalf("expected CW #2 absorbed, got %+v", e)
	}
	if e := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCCW, Gesture: au05.GestureRotateCCW}); e != nil {
		t.Fatalf("expected CCW #1 absorbed after direction flip, got %+v", e)
	}
	if e := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCCW, Gesture: au05.GestureRotateCCW}); e != nil {
		t.Fatalf("expected CCW #2 absorbed, got %+v", e)
	}
	if e := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCCW, Gesture: au05.GestureRotateCCW}); e == nil || e.ActionID != targets.ActionPrevSession {
		t.Fatalf("expected CCW #3 to fire prev_session, got %+v", e)
	}

	// 4. Idle timeout (>1200ms) resets accumulator.
	if e := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW}); e != nil {
		t.Fatalf("expected CW #1 absorbed, got %+v", e)
	}
	if e := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW}); e != nil {
		t.Fatalf("expected CW #2 absorbed, got %+v", e)
	}
	now = now.Add(1500 * time.Millisecond)
	if e := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW}); e != nil {
		t.Fatalf("expected idle reset to absorb CW #1 again, got %+v", e)
	}

	// 5. Layer switch resets accumulator.
	if e := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW}); e != nil {
		t.Fatalf("expected CW #2 absorbed before layer switch, got %+v", e)
	}
	_ = eng.SetActiveLayer(0)
	_ = eng.SetActiveLayer(1)
	if e := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW}); e != nil {
		t.Fatalf("expected layer switch reset to absorb CW #1, got %+v", e)
	}

	// 6. bypassRotaryDivider fires immediately even at threshold 3.
	if e := eng.HandleInputEventWithParams(
		ctx,
		au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW},
		map[string]any{"bypassRotaryDivider": true},
	); e == nil || e.ActionID != targets.ActionNextSession {
		t.Fatalf("expected bypassRotaryDivider to fire immediately, got %+v", e)
	}

	// 7. Non-rotary binding of next_session (e.g. button double press) fires 1:1.
	_ = eng.SetActiveLayer(0)
	if e := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobPress, Gesture: au05.GestureDoublePress}); e == nil || e.ActionID != targets.ActionNextSession {
		t.Fatalf("expected non-rotary double_press next_session to fire immediately, got %+v", e)
	}

	// 8. Live SyncDevicePrefs updates across 1, 2, 4, 6 and clamps >8 to 8.
	_ = eng.SetActiveLayer(1)
	for _, tc := range []struct {
		input int
		want  int
	}{
		{1, 1},
		{2, 2},
		{4, 4},
		{6, 6},
		{20, 8},
		{0, config.DefaultSessionSwitchDetents},
	} {
		prefs := config.DefaultConfig().Device
		prefs.SessionSwitchDetents = tc.input
		eng.SyncDevicePrefs(prefs)
		for i := 1; i < tc.want; i++ {
			if e := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW}); e != nil {
				t.Fatalf("input=%d want=%d tick %d should be absorbed, got %+v", tc.input, tc.want, i, e)
			}
		}
		if e := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW}); e == nil || e.ActionID != targets.ActionNextSession {
			t.Fatalf("input=%d want=%d tick %d should fire next_session, got %+v", tc.input, tc.want, tc.want, e)
		}
	}
}

func TestKeySlotDoubleTargetInheritanceAndStaleLabelHealing(t *testing.T) {
	ctx := context.Background()
	eng, mgr, mock := setupTestEngine(t)
	mock.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	_ = mgr.SetLockedTarget("antigravity")

	// 1. Curated labels on Layer 1 ("Antigravity", "Codex", "快捷切换") remain intact.
	if p := eng.ResolveKeyPreview(1, 0); p.Label != "Antigravity" {
		t.Fatalf("expected Layer 1 K1 label Antigravity, got %+v", p)
	}
	if p := eng.ResolveKeyPreview(1, 1); p.Label != "Codex" {
		t.Fatalf("expected Layer 1 K2 label Codex, got %+v", p)
	}
	if p := eng.ResolveKeyPreview(1, 2); p.Label != "快捷切换" {
		t.Fatalf("expected Layer 1 K3 label 快捷切换, got %+v", p)
	}

	// 2. Stale "Codex" label heals for send+follow, focus+follow, and focus+antigravity.
	layers := eng.Layers()
	layers[1].Keys[1].Short = string(targets.ActionSend)
	layers[1].Keys[1].Double = string(targets.ActionApprove)
	layers[1].Keys[1].ShortTarget = ""
	layers[1].Keys[1].LongTarget = ""
	layers[1].Keys[1].DoubleTarget = ""
	if err := eng.UpdateLayers(layers); err != nil {
		t.Fatalf("UpdateLayers: %v", err)
	}
	if p := eng.ResolveKeyPreview(1, 1); p.Label != "发送" {
		t.Fatalf("expected stale Codex label healed to 发送 for send+follow, got %+v", p)
	}
	if err := eng.SetActiveLayer(1); err != nil {
		t.Fatalf("SetActiveLayer(1): %v", err)
	}
	dblFollow := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureDoublePress})
	if dblFollow == nil || !dblFollow.OK || dblFollow.TargetID != "antigravity" {
		t.Fatalf("expected double_press with empty DoubleTarget/ShortTarget to follow antigravity, got %+v", dblFollow)
	}

	layers = eng.Layers()
	layers[1].Keys[1].Short = string(targets.ActionFocus)
	layers[1].Keys[1].ShortTarget = ""
	layers[1].Keys[1].LongTarget = ""
	layers[1].Keys[1].DoubleTarget = ""
	if err := eng.UpdateLayers(layers); err != nil {
		t.Fatalf("UpdateLayers focus+follow: %v", err)
	}
	if p := eng.ResolveKeyPreview(1, 1); p.Label != "显示/切回" {
		t.Fatalf("expected stale Codex label healed to 显示/切回 for focus+follow, got %+v", p)
	}

	// 3. focus+antigravity shows Antigravity and double_press inherits ShortTarget="antigravity".
	layers = eng.Layers()
	layers[1].Keys[1].Short = string(targets.ActionFocus)
	layers[1].Keys[1].ShortTarget = "antigravity"
	layers[1].Keys[1].LongTarget = "antigravity"
	layers[1].Keys[1].DoubleTarget = ""
	if err := eng.UpdateLayers(layers); err != nil {
		t.Fatalf("UpdateLayers focus+antigravity: %v", err)
	}
	if p := eng.ResolveKeyPreview(1, 1); p.Label != "Antigravity" {
		t.Fatalf("expected stale Codex label updated to Antigravity for focus+antigravity, got %+v", p)
	}
	_ = mgr.SetLockedTarget("codex")
	dblInherit := eng.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureDoublePress})
	if dblInherit == nil || !dblInherit.OK || dblInherit.TargetID != "antigravity" {
		t.Fatalf("expected double_press to inherit ShortTarget=antigravity even when locked to codex, got %+v", dblInherit)
	}

	// 4. Stale PTT label heals when action is switched away from push_to_talk.
	layers = eng.Layers()
	layers[1].Keys[1].Mode = config.KeyModeTapHold
	layers[1].Keys[1].Label = "按住说话 (豆包)"
	layers[1].Keys[1].Short = string(targets.ActionSend)
	if err := eng.UpdateLayers(layers); err != nil {
		t.Fatalf("UpdateLayers stale PTT label: %v", err)
	}
	if p := eng.ResolveKeyPreview(1, 1); p.Label != "发送" {
		t.Fatalf("expected stale 按住说话 label healed to 发送, got %+v", p)
	}
}

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"keymote/internal/au05"
	"keymote/internal/config"
	"keymote/internal/engine"
	"keymote/internal/macos"
	"keymote/internal/stats"
	"keymote/internal/targets"
)

func newTestStudioService(t *testing.T) (*StudioService, *macos.MockExecutor) {
	t.Helper()
	tmpDir := t.TempDir()
	mockExec := macos.NewMockExecutor()
	mockExec.Permissions = macos.PermissionStatus{
		Accessibility:   true,
		InputMonitoring: true,
	}
	mockExec.Frontmost = macos.FrontmostApp{
		BundleID: "com.google.antigravity",
		Name:     "Antigravity",
	}

	svc, err := NewStudioService(ServiceOptions{
		Version:          "0.1.0-test",
		ConfigDir:        tmpDir,
		HookHomeDir:      tmpDir,
		HookPort:         0, // ephemeral loopback port
		Executor:         mockExec,
		InitialTransport: au05.ModeVirtual,
		DisablePolling:   true,
		EmitMyGoEvents:   false,
		AntigravityOpts:  &engine.AntigravityOptions{BrainDir: tmpDir, ActivationDelay: 0},
		CodexOpts:        &engine.CodexOptions{SessionsDir: tmpDir, BridgeURL: "-", ActivationDelay: 0},
	})
	if err != nil {
		t.Fatalf("NewStudioService: %v", err)
	}
	if err := StartService(svc, context.Background()); err != nil {
		t.Fatalf("StartService: %v", err)
	}
	t.Cleanup(func() {
		_ = CloseService(svc)
	})
	return svc, mockExec
}

func TestStudioService_VirtualInputAndSmartConfirmFlow(t *testing.T) {
	svc, mockExec := newTestStudioService(t)

	// 1. Verify initial targets include Antigravity, Codex, WorkBuddy (Slot #3), Claude Desktop, T3 Code, Claude Code, Cursor, etc.
	snap := svc.GetSnapshot()
	if len(snap.Targets) < 10 {
		t.Fatalf("expected >= 10 built-in targets, got %d", len(snap.Targets))
	}
	if snap.Targets[2].ID != "workbuddy" || snap.Targets[2].Name != "WorkBuddy" || !snap.Targets[2].Capabilities.BuiltinDictation {
		t.Fatalf("expected Slot #3 to be WorkBuddy with BuiltinDictation=true, got %+v", snap.Targets[2])
	}
	if len(snap.Targets[2].BundleIDs) != 1 || snap.Targets[2].BundleIDs[0] != "com.tencent.workbuddy.mac" {
		t.Fatalf("unexpected WorkBuddy BundleIDs in snapshot: %+v", snap.Targets[2].BundleIDs)
	}
	if snap.ActiveTargetID != "antigravity" {
		t.Fatalf("expected default active target antigravity, got %q", snap.ActiveTargetID)
	}
	if !snap.Device.Connected {
		t.Fatalf("expected virtual AU05 to be connected")
	}

	// 2. Press Key 2 (smart_confirm) while idle/offline -> should dispatch Send (Return)
	st, err := svc.SimulateInput(int(au05.ControlKey2), "short_press")
	if err != nil {
		t.Fatalf("SimulateInput key2: %v", err)
	}
	if len(st.Activities) == 0 || st.Activities[0].ActionID != targets.ActionSend {
		t.Fatalf("expected smart_confirm while idle -> send, got %+v", st.Activities)
	}
	sentShortcut := false
	for _, c := range mockExec.RecordedCalls() {
		if c.Method == "SendShortcut" {
			sentShortcut = true
			break
		}
	}
	if !sentShortcut {
		t.Fatalf("expected MockExecutor to record SendShortcut call, got %+v", mockExec.RecordedCalls())
	}

	// 3. POST real HTTP hook payload -> waiting_approval on Antigravity (via in-process handler for sandbox safety)
	payload := `{"hookEventName":"PermissionRequest","toolName":"run_command","detail":"等待批准命令"}`
	req := httptest.NewRequest(http.MethodPost, "/v1/hook/antigravity", bytes.NewBufferString(payload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	HookHandler(svc).Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from hook server, got %d", rec.Code)
	}

	// 4. Press Key 2 (smart_confirm) again -> must now dispatch Approve (Opt+Return)!
	st, err = svc.SimulateInput(int(au05.ControlKey2), "short_press")
	if err != nil {
		t.Fatalf("SimulateInput key2 after hook: %v", err)
	}
	if len(st.Activities) == 0 || st.Activities[0].ActionID != targets.ActionApprove {
		t.Fatalf("expected smart_confirm while waiting_approval -> approve, got %+v", st.Activities[0])
	}
}

func TestStudioService_CustomProfileCRUDAndPersistence(t *testing.T) {
	svc, _ := newTestStudioService(t)

	st, err := svc.SaveCustomProfile(CustomProfileInput{
		Name:         "Qoder Studio",
		AccentColor:  "#06b6d4",
		BundleIDs:    []string{"com.qoder.desktop"},
		ProcessNames: []string{"Qoder"},
		Actions: map[string]config.ActionSpec{
			"voice_toggle": {Type: "shortcut", Keys: []string{"cmd", "shift", "d"}},
		},
	})
	if err != nil {
		t.Fatalf("SaveCustomProfile: %v", err)
	}

	found := false
	for _, tgt := range st.Targets {
		if tgt.ID == "qoder-studio" && tgt.Kind == "custom" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("custom profile qoder-studio not found in snapshot targets")
	}

	// Delete custom profile
	st, err = svc.DeleteCustomProfile("qoder-studio")
	if err != nil {
		t.Fatalf("DeleteCustomProfile: %v", err)
	}
	for _, tgt := range st.Targets {
		if tgt.ID == "qoder-studio" {
			t.Fatalf("expected qoder-studio to be deleted")
		}
	}
}

func TestHTTPBridge_EndToEnd(t *testing.T) {
	svc, _ := newTestStudioService(t)
	handler := NewHTTPBridgeHandler(svc)

	// GET /api/state
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var state StudioState
	if err := json.NewDecoder(rec.Body).Decode(&state); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	if state.AppName != "Keymote" || len(state.Layers) != 3 {
		t.Fatalf("unexpected bridge state: name=%q layers=%d", state.AppName, len(state.Layers))
	}

	// POST /api/trigger (knob long press -> next_layer -> Layer 1)
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/trigger", bytes.NewBufferString(`{"control":3,"gesture":"long_press"}`))
	req2.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 from trigger, got %d", rec2.Code)
	}
	var nextState StudioState
	if err := json.NewDecoder(rec2.Body).Decode(&nextState); err != nil {
		t.Fatalf("decode trigger state: %v", err)
	}
	if nextState.ActiveLayer != 1 {
		t.Fatalf("expected knob long_press to switch to layer 1, got %d", nextState.ActiveLayer)
	}

	// POST /api/hooks/install (install into isolated t.TempDir())
	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/hooks/install", bytes.NewBufferString(`{"targetId":"antigravity"}`))
	req3.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200 from hook install, got %d", rec3.Code)
	}
	var hookState StudioState
	if err := json.NewDecoder(rec3.Body).Decode(&hookState); err != nil {
		t.Fatalf("decode hook state: %v", err)
	}
	installed := false
	for _, h := range hookState.Hooks {
		if h.TargetID == "antigravity" && h.Installed {
			installed = true
		}
	}
	if !installed {
		t.Fatalf("expected antigravity hook to be marked installed")
	}

	// Verify VirtualTransport input subscriber pipeline works end-to-end as well
	svc.au05Mgr.SimulateRotate(true)
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(svc.GetSnapshot().Activities) > len(nextState.Activities) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestStudioService_VirtualSettingsPersistAcrossReconnect(t *testing.T) {
	svc, _ := newTestStudioService(t)

	want := HardwareSettings{
		StandbySec:        600,
		SleepSec:          1800,
		MicNoiseReduction: 2,
		LEDMode:           "always_on",
		LEDBrightness:     80,
	}
	st, err := svc.UpdateDeviceSettings(want)
	if err != nil {
		t.Fatalf("UpdateDeviceSettings: %v", err)
	}
	if st.Device.Settings.StandbySec != 600 || st.Device.Settings.LEDMode != "always_on" || st.Device.Settings.LEDBrightness != 80 {
		t.Fatalf("unexpected settings after save: %+v", st.Device.Settings)
	}

	if _, err := svc.SafeDisconnectDevice(); err != nil {
		t.Fatalf("SafeDisconnectDevice: %v", err)
	}
	st, err = svc.ReconnectDevice()
	if err != nil {
		t.Fatalf("ReconnectDevice: %v", err)
	}
	if !st.Device.Connected {
		t.Fatalf("expected virtual device connected after ReconnectDevice")
	}
	if st.Device.Settings.StandbySec != 600 || st.Device.Settings.SleepSec != 1800 ||
		st.Device.Settings.LEDMode != "always_on" || st.Device.Settings.LEDBrightness != 80 ||
		st.Device.Settings.MicNoiseReduction != 2 {
		t.Fatalf("virtual settings reverted after reconnect: got %+v, want %+v", st.Device.Settings, want)
	}
}

func TestStudioService_PushToTalkHoldReleaseAndHTTPBridge(t *testing.T) {
	svc, mockExec := newTestStudioService(t)
	handler := NewHTTPBridgeHandler(svc)

	// 1. Default Layer 0 Key 1 should be push_to_talk and default PTT should use right_opt
	snap := svc.GetSnapshot()
	if snap.PTT.TriggerKeys[0] != "right_opt" || !snap.PTT.AutoFocusInput || snap.PTTActive {
		t.Fatalf("unexpected default PTT snapshot: ptt=%+v active=%v", snap.PTT, snap.PTTActive)
	}
	if snap.Layers[0].Keys[0].Mode != config.KeyModePushToTalk {
		t.Fatalf("expected Layer 0 Key 1 mode=push_to_talk, got %q", snap.Layers[0].Keys[0].Mode)
	}

	// 2. Update PTT config via HTTP bridge POST /api/ptt
	recCfg := httptest.NewRecorder()
	reqCfg := httptest.NewRequest(
		http.MethodPost,
		"http://127.0.0.1/api/ptt",
		bytes.NewBufferString(`{"enabled":true,"triggerKeys":["right_opt"],"autoFocusInput":true,"autoSendOnRelease":true,"autoSendDelayMs":10,"releaseDelayMs":0,"switchInputSource":true,"inputSourceId":"com.bytedance.inputmethod.doubaoime","maxHoldSec":45}`),
	)
	reqCfg.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recCfg, reqCfg)
	if recCfg.Code != http.StatusOK {
		t.Fatalf("POST /api/ptt failed: %d %s", recCfg.Code, recCfg.Body.String())
	}
	var updated StudioState
	if err := json.NewDecoder(recCfg.Body).Decode(&updated); err != nil {
		t.Fatalf("decode /api/ptt: %v", err)
	}
	if !updated.PTT.AutoSendOnRelease || !updated.PTT.SwitchInputSource || updated.PTT.MaxHoldSec != 45 {
		t.Fatalf("unexpected updated PTT config: %+v", updated.PTT)
	}

	mockExec.ResetCalls()

	// 3. Hold Key 1 down via POST /api/key-hold -> pttActive=true, HoldKeyDown(["right_opt"])
	recDown := httptest.NewRecorder()
	reqDown := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/key-hold", bytes.NewBufferString(`{"control":0,"down":true}`))
	reqDown.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recDown, reqDown)
	if recDown.Code != http.StatusOK {
		t.Fatalf("POST /api/key-hold down failed: %d", recDown.Code)
	}
	var downState StudioState
	if err := json.NewDecoder(recDown.Body).Decode(&downState); err != nil {
		t.Fatalf("decode down state: %v", err)
	}
	if !downState.PTTActive {
		t.Fatalf("expected pttActive=true after Key 1 down")
	}

	// 4. Release Key 1 via POST /api/key-hold -> pttActive=false, HoldKeyUp(["right_opt"]) + auto-send return
	recUp := httptest.NewRecorder()
	reqUp := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/key-hold", bytes.NewBufferString(`{"control":0,"down":false}`))
	reqUp.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recUp, reqUp)
	if recUp.Code != http.StatusOK {
		t.Fatalf("POST /api/key-hold up failed: %d", recUp.Code)
	}
	var upState StudioState
	if err := json.NewDecoder(recUp.Body).Decode(&upState); err != nil {
		t.Fatalf("decode up state: %v", err)
	}
	if upState.PTTActive {
		t.Fatalf("expected pttActive=false after Key 1 up")
	}

	// AutoSendOnRelease now runs on a cancellable async timer (autoSendDelayMs=10); wait briefly for it to fire.
	var sawFocus, sawIME, sawDown, sawUp, sawSend bool
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		sawFocus, sawIME, sawDown, sawUp, sawSend = false, false, false, false, false
		for _, c := range mockExec.RecordedCalls() {
			switch c.Method {
			case "FocusInputBox":
				sawFocus = true
			case "SelectInputSource":
				sawIME = true
			case "HoldKeyDown":
				sawDown = true
			case "HoldKeyUp":
				sawUp = true
			case "SendShortcut":
				sawSend = true
			}
		}
		if sawFocus && sawIME && sawDown && sawUp && sawSend {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !sawFocus || !sawIME || !sawDown || !sawUp || !sawSend {
		t.Fatalf("expected full PTT call sequence (focus=%v ime=%v down=%v up=%v send=%v), calls=%+v",
			sawFocus, sawIME, sawDown, sawUp, sawSend, mockExec.RecordedCalls())
	}
}

func TestStudioService_ThemePersistenceAndDisconnectedBattery(t *testing.T) {
	svc, _ := newTestStudioService(t)
	handler := NewHTTPBridgeHandler(svc)

	// Default theme should be "system"
	if got := svc.GetSnapshot().Theme; got != config.ThemeSystem {
		t.Fatalf("expected default theme %q, got %q", config.ThemeSystem, got)
	}

	// Switch to light via HTTP bridge
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/theme", bytes.NewBufferString(`{"theme":"light"}`))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/theme failed: %d", rec.Code)
	}
	var st StudioState
	if err := json.NewDecoder(rec.Body).Decode(&st); err != nil {
		t.Fatalf("decode theme state: %v", err)
	}
	if st.Theme != config.ThemeLight {
		t.Fatalf("expected theme=light, got %q", st.Theme)
	}

	// Disconnect device -> BatteryLevel must be -1 (never misleading 0%)
	disc, err := svc.SafeDisconnectDevice()
	if err != nil {
		t.Fatalf("SafeDisconnectDevice: %v", err)
	}
	if disc.Device.Connected {
		t.Fatalf("expected Connected=false after SafeDisconnectDevice")
	}
	if disc.Device.BatteryLevel != -1 {
		t.Fatalf("expected disconnected BatteryLevel=-1, got %d", disc.Device.BatteryLevel)
	}
}

func TestHTTPBridge_SecurityHardeningAndLoopbackGuard(t *testing.T) {
	svc, _ := newTestStudioService(t)
	handler := NewHTTPBridgeHandler(svc)

	// 0. Reject non-loopback Host header (DNS rebinding protection).
	recHost := httptest.NewRecorder()
	reqHost := httptest.NewRequest(http.MethodGet, "http://evil.example.com/api/state", nil)
	handler.ServeHTTP(recHost, reqHost)
	if recHost.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback Host header, got %d", recHost.Code)
	}

	// 1. Reject non-localhost Origin with 403 Forbidden (prevents cross-origin browser CSRF).
	recEvil := httptest.NewRecorder()
	reqEvil := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/theme", bytes.NewBufferString(`{"theme":"dark"}`))
	reqEvil.Header.Set("Origin", "https://evil.example.com")
	reqEvil.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recEvil, reqEvil)
	if recEvil.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin Origin header, got %d", recEvil.Code)
	}

	// 2. Reject Sec-Fetch-Site: cross-site without Origin with 403 Forbidden.
	recCross := httptest.NewRecorder()
	reqCross := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/theme", bytes.NewBufferString(`{"theme":"dark"}`))
	reqCross.Header.Set("Sec-Fetch-Site", "cross-site")
	reqCross.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recCross, reqCross)
	if recCross.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for Sec-Fetch-Site: cross-site, got %d", recCross.Code)
	}

	// 3. Allow localhost Origin and echo exact origin (never wildcard "*").
	recLocal := httptest.NewRecorder()
	reqLocal := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/theme", bytes.NewBufferString(`{"theme":"light"}`))
	reqLocal.Header.Set("Origin", "http://127.0.0.1:5173")
	reqLocal.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recLocal, reqLocal)
	if recLocal.Code != http.StatusOK {
		t.Fatalf("expected 200 for localhost Origin, got %d", recLocal.Code)
	}
	if got := recLocal.Header().Get("Access-Control-Allow-Origin"); got != "http://127.0.0.1:5173" {
		t.Fatalf("expected exact localhost ACAO header, got %q", got)
	}

	// 4. Reject GET on mutating route with 405 Method Not Allowed.
	recMethod := httptest.NewRecorder()
	handler.ServeHTTP(recMethod, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/theme", nil))
	if recMethod.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET /api/theme, got %d", recMethod.Code)
	}

	// 5. Reject missing OR non-JSON Content-Type on mutating route with 415 Unsupported Media Type.
	recNoCT := httptest.NewRecorder()
	reqNoCT := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/theme", bytes.NewBufferString(`{"theme":"dark"}`))
	handler.ServeHTTP(recNoCT, reqNoCT)
	if recNoCT.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for missing Content-Type POST, got %d", recNoCT.Code)
	}
	recCT := httptest.NewRecorder()
	reqCT := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/theme", bytes.NewBufferString(`theme=dark`))
	reqCT.Header.Set("Content-Type", "text/plain")
	handler.ServeHTTP(recCT, reqCT)
	if recCT.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for text/plain POST, got %d", recCT.Code)
	}

	// 6. Reject cli/applescript profile creation over unauthenticated HTTP bridge with 403 Forbidden.
	recUnsafe := httptest.NewRecorder()
	reqUnsafe := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/profiles", bytes.NewBufferString(`{"name":"Unsafe","actions":{"custom":{"type":"cli","command":"echo hi"}}}`))
	reqUnsafe.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recUnsafe, reqUnsafe)
	if recUnsafe.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cli profile action without bridge token, got %d", recUnsafe.Code)
	}

	// 7. Reject unknown targetID in SimulateStatus with 400 Bad Request.
	recUnknown := httptest.NewRecorder()
	reqUnknown := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/simulate-status", bytes.NewBufferString(`{"targetId":"nonexistent-bot","status":"running"}`))
	reqUnknown.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recUnknown, reqUnknown)
	if recUnknown.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown targetId in SimulateStatus, got %d", recUnknown.Code)
	}

	// 8. ServeHTTPBridge must refuse non-loopback bind addresses.
	if err := ServeHTTPBridge(context.Background(), "0.0.0.0:17866", svc); err == nil {
		t.Fatalf("expected ServeHTTPBridge to refuse 0.0.0.0 bind address")
	}

	// 9. SaveCustomProfile delegates ID derivation to config.ValidateProfile (Chinese name + bundleId -> bundle slug, reserved name -> custom- prefix).
	stCN, err := svc.SaveCustomProfile(CustomProfileInput{
		Name:      "豆包",
		BundleIDs: []string{"com.bytedance.doubao"},
	})
	if err != nil {
		t.Fatalf("SaveCustomProfile Chinese app: %v", err)
	}
	foundCN := false
	for _, tgt := range stCN.Targets {
		if tgt.ID == "com-bytedance-doubao" && tgt.Kind == "custom" {
			foundCN = true
		}
	}
	if !foundCN {
		t.Fatalf("expected Chinese profile with bundleId to derive id=com-bytedance-doubao")
	}
	stReserved, err := svc.SaveCustomProfile(CustomProfileInput{
		Name: "Zed",
	})
	if err != nil {
		t.Fatalf("SaveCustomProfile reserved name Zed: %v", err)
	}
	foundReserved := false
	for _, tgt := range stReserved.Targets {
		if tgt.ID == "custom-zed" && tgt.Kind == "custom" {
			foundReserved = true
		}
	}
	if !foundReserved {
		t.Fatalf("expected reserved custom name Zed to auto-prefix custom-zed")
	}
}

func TestMesoPreferencesAndUsageStats(t *testing.T) {
	cfgDir := t.TempDir()
	mockExec := macos.NewMockExecutor()
	svc, err := NewStudioService(ServiceOptions{
		ConfigDir:        cfgDir,
		HookHomeDir:      t.TempDir(),
		HookPort:         0,
		Executor:         mockExec,
		InitialTransport: au05.ModeVirtual,
		DisablePolling:   true,
	})
	if err != nil {
		t.Fatalf("NewStudioService: %v", err)
	}
	defer func() { _ = CloseService(svc) }()

	// Defaults
	snap := svc.GetSnapshot()
	if snap.WindowStyle != config.WindowStyleSolid {
		t.Fatalf("expected default WindowStyle=%q, got %q", config.WindowStyleSolid, snap.WindowStyle)
	}
	if snap.HideDockOnClose {
		t.Fatalf("expected default HideDockOnClose=false")
	}
	if len(snap.UsageStats.HourlyActivity) != 24 {
		t.Fatalf("expected 24 hourly activity buckets, got %d", len(snap.UsageStats.HourlyActivity))
	}

	// Callbacks + RPC persistence
	var syncedStyle string
	var syncedHide bool
	SetWindowStyleSyncCallback(svc, func(s string) { syncedStyle = s })
	SetHideDockSyncCallback(svc, func(h bool) { syncedHide = h })

	st1, err := svc.SetWindowStyle("glass")
	if err != nil {
		t.Fatalf("SetWindowStyle(glass): %v", err)
	}
	if st1.WindowStyle != config.WindowStyleGlass || syncedStyle != config.WindowStyleGlass {
		t.Fatalf("expected glass window style synced, got state=%q cb=%q", st1.WindowStyle, syncedStyle)
	}

	st2, err := svc.SetHideDockOnClose(true)
	if err != nil {
		t.Fatalf("SetHideDockOnClose(true): %v", err)
	}
	if !st2.HideDockOnClose || !syncedHide {
		t.Fatalf("expected hideDockOnClose=true synced, got state=%v cb=%v", st2.HideDockOnClose, syncedHide)
	}

	// HTTP bridge routes
	handler := NewHTTPBridgeHandler(svc)
	recStyle := httptest.NewRecorder()
	reqStyle := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/window-style", bytes.NewBufferString(`{"style":"translucent"}`))
	reqStyle.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recStyle, reqStyle)
	if recStyle.Code != http.StatusOK {
		t.Fatalf("POST /api/window-style returned %d: %s", recStyle.Code, recStyle.Body.String())
	}
	if got := svc.GetSnapshot().WindowStyle; got != config.WindowStyleTranslucent {
		t.Fatalf("expected translucent after HTTP bridge call, got %q", got)
	}

	recDock := httptest.NewRecorder()
	reqDock := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/hide-dock-on-close", bytes.NewBufferString(`{"hideDockOnClose":false}`))
	reqDock.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recDock, reqDock)
	if recDock.Code != http.StatusOK {
		t.Fatalf("POST /api/hide-dock-on-close returned %d: %s", recDock.Code, recDock.Body.String())
	}
	if svc.GetSnapshot().HideDockOnClose {
		t.Fatalf("expected hideDockOnClose=false after HTTP bridge call")
	}

	// UsageStats counts simulated taps & voice PTT while excluding passive hook events
	ptt := svc.GetSnapshot().PTT
	ptt.ReleaseDelayMs = 0
	if _, err := svc.UpdatePTTConfig(ptt); err != nil {
		t.Fatalf("UpdatePTTConfig(ReleaseDelayMs=0): %v", err)
	}
	_, _ = svc.SimulateStatus("antigravity", "running", "hook passive event")
	_, _ = svc.SimulateInput(int(au05.ControlKey2), "short_press")
	_, _ = svc.TriggerAction("antigravity", string(targets.ActionPushToTalk))
	after := svc.GetSnapshot()
	if after.UsageStats.TodayTaps < 2 {
		t.Fatalf("expected TodayTaps >= 2, got %+v", after.UsageStats)
	}
	if after.UsageStats.TodayVoice < 1 {
		t.Fatalf("expected TodayVoice >= 1, got %+v", after.UsageStats)
	}
	sumHourly := 0
	for _, n := range after.UsageStats.HourlyActivity {
		sumHourly += n
	}
	if sumHourly != after.UsageStats.TodayTaps {
		t.Fatalf("expected HourlyActivity sum %d == TodayTaps %d", sumHourly, after.UsageStats.TodayTaps)
	}
}

func TestStudioServiceSetTargetEnabledAndHTTPBridge(t *testing.T) {
	cfgDir := t.TempDir()
	mock := macos.NewMockExecutor()
	mock.Running["com.google.antigravity"] = true
	mock.Running["com.openai.codex"] = true

	svc, err := NewStudioService(ServiceOptions{
		ConfigDir:        cfgDir,
		HookHomeDir:      t.TempDir(),
		HookPort:         0,
		Executor:         mock,
		InitialTransport: au05.ModeVirtual,
		DisablePolling:   true,
	})
	if err != nil {
		t.Fatalf("NewStudioService: %v", err)
	}
	defer func() { _ = CloseService(svc) }()

	// Poll once so TargetManager sees Antigravity & Codex running.
	svc.targetMgr.PollOnce(context.Background())

	// Lock Antigravity, then disable it -> must persist and fall back cleanly to running enabled Codex.
	if _, err := svc.SetLockedTarget("antigravity"); err != nil {
		t.Fatalf("SetLockedTarget(antigravity): %v", err)
	}
	st, err := svc.SetTargetEnabled("antigravity", false)
	if err != nil {
		t.Fatalf("SetTargetEnabled(antigravity, false): %v", err)
	}
	if st.ActiveTargetID != "codex" {
		t.Fatalf("expected active target fallback to codex, got %q", st.ActiveTargetID)
	}
	for _, tv := range st.Targets {
		if tv.ID == "antigravity" && tv.Enabled {
			t.Fatalf("expected antigravity Enabled=false in StudioState")
		}
		if tv.ID == "codex" && !tv.Enabled {
			t.Fatalf("expected codex Enabled=true in StudioState")
		}
	}

	// Verify persistence on disk.
	store, err := config.NewStore(cfgDir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	loadedCfg, err := store.Load()
	if err != nil {
		t.Fatalf("store.Load: %v", err)
	}
	if loadedCfg.IsTargetEnabled("antigravity") {
		t.Fatalf("expected antigravity persisted in DisabledTargets, got %v", loadedCfg.DisabledTargets)
	}

	// Re-enable via HTTP bridge POST /api/target/enabled.
	handler := NewHTTPBridgeHandler(svc)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/target/enabled", bytes.NewBufferString(`{"targetId":"antigravity","enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/target/enabled returned %d: %s", rec.Code, rec.Body.String())
	}
	var updated StudioState
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	foundAGEnabled := false
	for _, tv := range updated.Targets {
		if tv.ID == "antigravity" && tv.Enabled {
			foundAGEnabled = true
		}
	}
	if !foundAGEnabled {
		t.Fatalf("expected antigravity Enabled=true after POST /api/target/enabled")
	}
}

func TestStudioService_KnobDoublePressAndRotaryCoalescing(t *testing.T) {
	svc, mockExec := newTestStudioService(t)

	// 1. Snapshot exposes default classic Knob.DoublePress across all 3 layers.
	snap := svc.GetSnapshot()
	if snap.Layers[0].Knob.DoublePress != "next_session" ||
		snap.Layers[1].Knob.DoublePress != "toggle_follow_mode" ||
		snap.Layers[2].Knob.DoublePress != "quick_switcher" {
		t.Fatalf("unexpected default Knob.DoublePress values: %+v %+v %+v",
			snap.Layers[0].Knob, snap.Layers[1].Knob, snap.Layers[2].Knob)
	}

	// 2. SimulateInput accepts "double_press" and dispatches next_session.
	st, err := svc.SimulateInput(int(au05.ControlKnobPress), "double_press")
	if err != nil {
		t.Fatalf("SimulateInput double_press: %v", err)
	}
	if len(st.Activities) == 0 || st.Activities[0].ActionID != targets.ActionNextSession {
		t.Fatalf("expected next_session from double_press, got %+v", st.Activities)
	}

	// 3. Updating layer knob DoublePress to "none" disables it and persists cleanly.
	layer0 := st.Layers[0]
	layer0.Knob.DoublePress = "none"
	updated, err := svc.UpdateLayerKeymap(layer0)
	if err != nil {
		t.Fatalf("UpdateLayerKeymap disable doublePress: %v", err)
	}
	if updated.Layers[0].Knob.DoublePress != "none" {
		t.Fatalf("expected DoublePress=\"none\", got %q", updated.Layers[0].Knob.DoublePress)
	}

	// 4. Coalescing rotary ticks in inputWorker batches same-direction ticks without dropping trailing key press.
	mockExec.ResetCalls()
	for i := 0; i < 4; i++ {
		svc.inputCh <- au05.InputEvent{
			Control:   au05.ControlKnobCW,
			Gesture:   au05.GestureRotateCW,
			Simulated: true,
			Timestamp: time.Now().UTC(),
		}
	}
	svc.inputCh <- au05.InputEvent{
		Control:   au05.ControlKey2,
		Gesture:   au05.GestureShortPress,
		Simulated: true,
		Timestamp: time.Now().UTC(),
	}

	deadline := time.Now().Add(2 * time.Second)
	var sawSend bool
	var totalScroll int
	for time.Now().Before(deadline) {
		totalScroll = 0
		sawSend = false
		for _, c := range mockExec.RecordedCalls() {
			if c.Method == "SendScroll" && len(c.Args) > 0 {
				if d, ok := c.Args[0].(int); ok {
					totalScroll += d
				}
			}
			if c.Method == "SendShortcut" {
				sawSend = true
			}
		}
		if sawSend && totalScroll == -12 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !sawSend || totalScroll != -12 {
		t.Fatalf("expected coalesced total scroll -12 and trailing SendShortcut preserved; sawSend=%v totalScroll=%d calls=%+v",
			sawSend, totalScroll, mockExec.RecordedCalls())
	}
}

func TestStudioService_PersonalizationKeyDoubleGestureFeelAndShortcutOverrides(t *testing.T) {
	svc, mockExec := newTestStudioService(t)
	handler := NewHTTPBridgeHandler(svc)

	// 1. Key 2 double-press defaults to "append_send" in classic preset and can be customized via UpdateLayerKeymap + SimulateInput("double_press").
	snap := svc.GetSnapshot()
	if snap.Layers[0].Keys[1].Double != "append_send" {
		t.Fatalf("expected default Key 2 Double=\"append_send\", got %q", snap.Layers[0].Keys[1].Double)
	}
	layer0 := snap.Layers[0]
	layer0.Keys[1].Double = "new_chat"
	snap, err := svc.UpdateLayerKeymap(layer0)
	if err != nil {
		t.Fatalf("UpdateLayerKeymap key2 double: %v", err)
	}
	if snap.Layers[0].Keys[1].Double != "new_chat" {
		t.Fatalf("expected Key 2 Double=\"new_chat\", got %q", snap.Layers[0].Keys[1].Double)
	}
	st, err := svc.SimulateInput(int(au05.ControlKey2), "double_press")
	if err != nil {
		t.Fatalf("SimulateInput key2 double_press: %v", err)
	}
	if len(st.Activities) == 0 || st.Activities[0].ActionID != targets.ActionNewChat {
		t.Fatalf("expected new_chat from Key 2 double_press, got %+v", st.Activities)
	}

	// 2. Live gesture/scroll settings update via UpdateDeviceSettings updates AU05 timing & scroll feel immediately.
	hs := st.Device.Settings
	hs.LongPressMs = 650
	hs.DoublePressMs = 340
	hs.ScrollStep = 5
	hs.SessionSwitchDetents = 4
	hs.NaturalScroll = true
	st, err = svc.UpdateDeviceSettings(hs)
	if err != nil {
		t.Fatalf("UpdateDeviceSettings: %v", err)
	}
	if st.Device.Settings.LongPressMs != 650 || st.Device.Settings.DoublePressMs != 340 ||
		st.Device.Settings.ScrollStep != 5 || st.Device.Settings.SessionSwitchDetents != 4 ||
		!st.Device.Settings.NaturalScroll {
		t.Fatalf("unexpected Device.Settings after update: %+v", st.Device.Settings)
	}
	if got := svc.au05Mgr.LongPressThreshold(); got != 650*time.Millisecond {
		t.Fatalf("expected live AU05 LongPressThreshold=650ms, got %v", got)
	}
	if got := svc.au05Mgr.DoublePressWindow(); got != 340*time.Millisecond {
		t.Fatalf("expected live AU05 DoublePressWindow=340ms, got %v", got)
	}

	// 3. Per-app shortcut override via HTTP bridge POST /api/target/shortcut & reset via /api/target/shortcut/reset.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/target/shortcut",
		bytes.NewBufferString(`{"targetId":"antigravity","actionId":"toggle_mode","keys":["cmd","opt","m"]}`))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/target/shortcut failed (%d): %s", rec.Code, rec.Body.String())
	}
	var updated StudioState
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("unmarshal shortcut update: %v", err)
	}
	var foundOverride bool
	for _, tv := range updated.Targets {
		if tv.ID == "antigravity" {
			act := tv.Actions["toggle_mode"]
			if len(act.Keys) == 3 && act.Keys[0] == "cmd" && act.Keys[1] == "opt" && act.Keys[2] == "m" &&
				len(tv.OverriddenActions) == 1 && tv.OverriddenActions[0] == "toggle_mode" {
				foundOverride = true
			}
		}
	}
	if !foundOverride {
		t.Fatalf("expected antigravity toggle_mode override reflected in TargetView")
	}

	// Execute overridden action -> sends cmd+opt+m.
	mockExec.ResetCalls()
	if _, err := svc.TriggerAction("antigravity", "toggle_mode"); err != nil {
		t.Fatalf("TriggerAction toggle_mode: %v", err)
	}
	var sawOverrideKeys bool
	for _, c := range mockExec.RecordedCalls() {
		if c.Method == "SendShortcut" && len(c.Args) > 0 {
			if ks, ok := c.Args[0].([]string); ok && len(ks) == 3 && ks[0] == "cmd" && ks[1] == "opt" && ks[2] == "m" {
				sawOverrideKeys = true
			}
		}
	}
	if !sawOverrideKeys {
		t.Fatalf("expected SendShortcut([cmd opt m]), calls=%+v", mockExec.RecordedCalls())
	}

	// Reset all overrides on antigravity via HTTP bridge.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/target/shortcut/reset",
		bytes.NewBufferString(`{"targetId":"antigravity"}`))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/target/shortcut/reset failed (%d): %s", rec.Code, rec.Body.String())
	}
	var resetState StudioState
	if err := json.Unmarshal(rec.Body.Bytes(), &resetState); err != nil {
		t.Fatalf("unmarshal reset state: %v", err)
	}
	for _, tv := range resetState.Targets {
		if tv.ID == "antigravity" && len(tv.OverriddenActions) != 0 {
			t.Fatalf("expected 0 OverriddenActions after reset, got %v", tv.OverriddenActions)
		}
	}
}

func TestStudioService_AutoJumpOnKeyAndHiddenWindowZeroBroadcast(t *testing.T) {
	svc, _ := newTestStudioService(t)
	handler := NewHTTPBridgeHandler(svc)

	// 1. Default AutoJumpOnKey is false (Global Foreground Mode), and virtual device exposes BatteryVoltageMV.
	snap := svc.GetSnapshot()
	if snap.AutoJumpOnKey {
		t.Fatalf("expected default AutoJumpOnKey=false")
	}
	deadline := time.Now().Add(2 * time.Second)
	for snap.Device.BatteryVoltageMV <= 0 && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
		snap = svc.GetSnapshot()
	}
	if snap.Device.BatteryVoltageMV <= 0 {
		t.Fatalf("expected BatteryVoltageMV > 0 on virtual AU05, got %d", snap.Device.BatteryVoltageMV)
	}

	// 2. Toggle AutoJumpOnKey via HTTP bridge POST /api/auto-jump-on-key.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/auto-jump-on-key",
		bytes.NewBufferString(`{"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/auto-jump-on-key returned %d: %s", rec.Code, rec.Body.String())
	}
	var updated StudioState
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !updated.AutoJumpOnKey {
		t.Fatalf("expected AutoJumpOnKey=true after POST /api/auto-jump-on-key")
	}

	// 3. When window is hidden with zero SSE/state subscribers, broadcastState skips full snapshot & invokes TraySummary only.
	var trayUpdates int
	SetTraySummaryCallback(svc, func(sum TraySummary) {
		trayUpdates++
	})
	SetWindowVisible(svc, false)
	svc.stateRev.Add(1)
	if svc.broadcastState() {
		t.Fatalf("expected hidden window broadcastState to skip full StudioState emit")
	}
	if trayUpdates != 1 {
		t.Fatalf("expected 1 lightweight TraySummary update while hidden, got %d", trayUpdates)
	}
	// Repeat with no further state change -> 0 TraySummary updates too.
	if svc.broadcastState() {
		t.Fatalf("expected unchanged hidden window broadcastState to return false")
	}
	if trayUpdates != 1 {
		t.Fatalf("expected 0 extra TraySummary updates when unchanged, got %d", trayUpdates)
	}
}

func TestStudioService_UsageStatsUnboundedPersistenceAndReset(t *testing.T) {
	cfgDir := t.TempDir()
	hookDir := t.TempDir()
	mockExec := macos.NewMockExecutor()
	mockExec.Permissions = macos.PermissionStatus{Accessibility: true, InputMonitoring: true}
	mockExec.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}

	newSvc := func() *StudioService {
		t.Helper()
		svc, err := NewStudioService(ServiceOptions{
			Version:          "0.5.0-test",
			ConfigDir:        cfgDir,
			HookHomeDir:      hookDir,
			HookPort:         0,
			Executor:         mockExec,
			InitialTransport: au05.ModeVirtual,
			DisablePolling:   true,
			AntigravityOpts:  &engine.AntigravityOptions{BrainDir: hookDir, ActivationDelay: 0},
			CodexOpts:        &engine.CodexOptions{SessionsDir: hookDir, BridgeURL: "-", ActivationDelay: 0},
		})
		if err != nil {
			t.Fatalf("NewStudioService: %v", err)
		}
		if err := StartService(svc, context.Background()); err != nil {
			t.Fatalf("StartService: %v", err)
		}
		return svc
	}

	svc := newSvc()

	// 1. Passive hook events must NOT affect UsageStats.
	_, _ = svc.SimulateStatus("antigravity", "running", "passive hook")
	if got := svc.GetSnapshot().UsageStats; got.TodayTaps != 0 || got.TotalActions != 0 {
		t.Fatalf("expected passive hook not to increment stats, got %+v", got)
	}

	// 2. Fire 110 actions (> 100 activity ring cap), including 5 voice actions (ReleaseDelayMs=0 for immediate finalize).
	ptt := svc.GetSnapshot().PTT
	ptt.ReleaseDelayMs = 0
	if _, err := svc.UpdatePTTConfig(ptt); err != nil {
		t.Fatalf("UpdatePTTConfig(ReleaseDelayMs=0): %v", err)
	}
	for i := 0; i < 105; i++ {
		if _, err := svc.TriggerAction("antigravity", string(targets.ActionSend)); err != nil {
			t.Fatalf("TriggerAction send #%d: %v", i, err)
		}
	}
	for i := 0; i < 5; i++ {
		if _, err := svc.TriggerAction("antigravity", string(targets.ActionPushToTalk)); err != nil {
			t.Fatalf("TriggerAction voice #%d: %v", i, err)
		}
	}

	snap := svc.GetSnapshot()
	if snap.UsageStats.TodayTaps != 110 || snap.UsageStats.TodayVoice != 5 || snap.UsageStats.TotalActions != 110 {
		t.Fatalf("expected unbounded stats (110/5/110), got %+v", snap.UsageStats)
	}
	sumHourly := 0
	for _, n := range snap.UsageStats.HourlyActivity {
		sumHourly += n
	}
	if sumHourly != 110 {
		t.Fatalf("expected HourlyActivity sum=110, got %d", sumHourly)
	}

	// 3. ClearActivities() must clear activity feed WITHOUT resetting UsageStats.
	cleared := svc.ClearActivities()
	if len(cleared.Activities) != 0 {
		t.Fatalf("expected 0 activities after ClearActivities, got %d", len(cleared.Activities))
	}
	if cleared.UsageStats.TodayTaps != 110 || cleared.UsageStats.TodayVoice != 5 || cleared.UsageStats.TotalActions != 110 {
		t.Fatalf("ClearActivities must not reset UsageStats, got %+v", cleared.UsageStats)
	}

	// 4. Restart service -> UsageStats must survive via usage_stats.json flush on CloseService.
	if err := CloseService(svc); err != nil {
		t.Fatalf("CloseService: %v", err)
	}
	svc2 := newSvc()
	defer func() { _ = CloseService(svc2) }()
	reloaded := svc2.GetSnapshot()
	if reloaded.UsageStats.TodayTaps != 110 || reloaded.UsageStats.TodayVoice != 5 || reloaded.UsageStats.TotalActions != 110 {
		t.Fatalf("expected persisted UsageStats (110/5/110) after restart, got %+v", reloaded.UsageStats)
	}

	// 5. POST /api/stats/reset clears UsageStats to zero and persists.
	handler := NewHTTPBridgeHandler(svc2)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/stats/reset", nil)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/stats/reset returned %d: %s", rec.Code, rec.Body.String())
	}
	var resetState StudioState
	if err := json.Unmarshal(rec.Body.Bytes(), &resetState); err != nil {
		t.Fatalf("unmarshal reset stats state: %v", err)
	}
	if resetState.UsageStats.TodayTaps != 0 || resetState.UsageStats.TodayVoice != 0 || resetState.UsageStats.TotalActions != 0 {
		t.Fatalf("expected zero UsageStats after /api/stats/reset, got %+v", resetState.UsageStats)
	}
}

type syncPermExecutor struct {
	*macos.MockExecutor
	permCh chan macos.PermissionStatus
	perms  macos.PermissionStatus
	lock   chan struct{}
}

func newSyncPermExecutor(initial macos.PermissionStatus) *syncPermExecutor {
	e := &syncPermExecutor{
		MockExecutor: macos.NewMockExecutor(),
		perms:        initial,
		lock:         make(chan struct{}, 1),
	}
	e.lock <- struct{}{}
	return e
}

func (e *syncPermExecutor) CheckPermissions() macos.PermissionStatus {
	<-e.lock
	p := e.perms
	e.lock <- struct{}{}
	return p
}

func (e *syncPermExecutor) SetPermissions(p macos.PermissionStatus) {
	<-e.lock
	e.perms = p
	e.lock <- struct{}{}
}

func TestStudioService_RefreshPermissionsSyncsState(t *testing.T) {
	tmpDir := t.TempDir()
	exec := newSyncPermExecutor(macos.PermissionStatus{Accessibility: true, InputMonitoring: true})
	svc, err := NewStudioService(ServiceOptions{
		Version:          "0.5.0-test",
		ConfigDir:        tmpDir,
		HookHomeDir:      tmpDir,
		HookPort:         0,
		Executor:         exec,
		InitialTransport: au05.ModeVirtual,
		DisablePolling:   true,
	})
	if err != nil {
		t.Fatalf("NewStudioService: %v", err)
	}
	if err := StartService(svc, context.Background()); err != nil {
		t.Fatalf("StartService: %v", err)
	}
	defer func() { _ = CloseService(svc) }()

	// Initial flip from true (startup) -> false should be detected.
	exec.SetPermissions(macos.PermissionStatus{Accessibility: false, InputMonitoring: false})
	if !RefreshPermissions(svc) {
		t.Fatalf("expected RefreshPermissions to report change on true->false")
	}
	if RefreshPermissions(svc) {
		t.Fatalf("expected RefreshPermissions to report no change when unchanged")
	}
	wantIMWhenFalse := svc.au05Mgr.State().InputMonitoringGranted
	if p := svc.GetSnapshot().Permissions; p.Accessibility || p.InputMonitoring != wantIMWhenFalse {
		t.Fatalf("expected permissions {Accessibility:false InputMonitoring:%v}, got %+v", wantIMWhenFalse, p)
	}

	// Grant permissions externally -> RefreshPermissions must detect & bump stateRev.
	revBefore := svc.stateRev.Load()
	exec.SetPermissions(macos.PermissionStatus{Accessibility: true, InputMonitoring: true})
	if !RefreshPermissions(svc) {
		t.Fatalf("expected RefreshPermissions to report change on false->true")
	}
	if svc.stateRev.Load() <= revBefore {
		t.Fatalf("expected stateRev to bump after permission grant")
	}
	if p := svc.GetSnapshot().Permissions; !p.Accessibility || !p.InputMonitoring {
		t.Fatalf("expected both permissions true after refresh, got %+v", p)
	}
}

func TestStudioService_ImportConfigSyncsRuntimeCallbacks(t *testing.T) {
	svc, _ := newTestStudioService(t)

	var syncedTheme, syncedStyle string
	var syncedHide bool
	SetThemeSyncCallback(svc, func(v string) { syncedTheme = v })
	SetWindowStyleSyncCallback(svc, func(v string) { syncedStyle = v })
	SetHideDockSyncCallback(svc, func(v bool) { syncedHide = v })

	raw, err := svc.ExportConfig()
	if err != nil {
		t.Fatalf("ExportConfig: %v", err)
	}
	var bundle map[string]any
	if err := json.Unmarshal([]byte(raw), &bundle); err != nil {
		t.Fatalf("unmarshal export bundle: %v", err)
	}
	cfgMap, ok := bundle["config"].(map[string]any)
	if !ok {
		t.Fatalf("expected config map in export bundle, got %T", bundle["config"])
	}
	cfgMap["theme"] = config.ThemeDark
	cfgMap["windowStyle"] = config.WindowStyleGlass
	cfgMap["hideDockOnClose"] = true
	mutated, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal mutated bundle: %v", err)
	}

	st, err := svc.ImportConfig(string(mutated))
	if err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}
	if st.Theme != config.ThemeDark || syncedTheme != config.ThemeDark {
		t.Fatalf("expected theme=dark synced, got state=%q cb=%q", st.Theme, syncedTheme)
	}
	if st.WindowStyle != config.WindowStyleGlass || syncedStyle != config.WindowStyleGlass {
		t.Fatalf("expected windowStyle=glass synced, got state=%q cb=%q", st.WindowStyle, syncedStyle)
	}
	if !st.HideDockOnClose || !syncedHide {
		t.Fatalf("expected hideDockOnClose=true synced, got state=%v cb=%v", st.HideDockOnClose, syncedHide)
	}
}

func TestStudioService_DeleteCustomProfileCleansOverridesAndDisabled(t *testing.T) {
	svc, _ := newTestStudioService(t)

	if _, err := svc.SaveCustomProfile(CustomProfileInput{
		Name:      "Cleanup Bot",
		BundleIDs: []string{"com.example.cleanupbot"},
		Actions: map[string]config.ActionSpec{
			"send": {Type: "shortcut", Keys: []string{"return"}},
		},
	}); err != nil {
		t.Fatalf("SaveCustomProfile: %v", err)
	}
	if _, err := svc.SetTargetActionShortcut("cleanup-bot", "send", []string{"cmd", "return"}); err != nil {
		t.Fatalf("SetTargetActionShortcut: %v", err)
	}
	if _, err := svc.SetTargetEnabled("cleanup-bot", false); err != nil {
		t.Fatalf("SetTargetEnabled: %v", err)
	}

	if _, err := svc.DeleteCustomProfile("cleanup-bot"); err != nil {
		t.Fatalf("DeleteCustomProfile: %v", err)
	}

	loaded, err := svc.store.Load()
	if err != nil {
		t.Fatalf("store.Load: %v", err)
	}
	if _, exists := loaded.ShortcutOverrides["cleanup-bot"]; exists {
		t.Fatalf("expected ShortcutOverrides[cleanup-bot] to be cleaned up")
	}
	if !loaded.IsTargetEnabled("cleanup-bot") {
		t.Fatalf("expected cleanup-bot removed from DisabledTargets, got %v", loaded.DisabledTargets)
	}
}

func TestStudioService_UpdateDeviceSettingsDiffOnlyHardwareWrites(t *testing.T) {
	svc, _ := newTestStudioService(t)
	ctx := context.Background()

	// Diverge virtual device registers directly without touching cfg so we can detect unintended writes.
	if err := svc.au05Mgr.SetBrightness(ctx, 17); err != nil {
		t.Fatalf("SetBrightness(17): %v", err)
	}
	if err := svc.au05Mgr.SetStandbySeconds(ctx, 420); err != nil {
		t.Fatalf("SetStandbySeconds(420): %v", err)
	}

	// 1. Update ONLY gesture-feel fields (keep all 5 hardware register fields identical to cfg).
	svc.mu.RLock()
	base := svc.cfg.Device
	svc.mu.RUnlock()
	feelOnly := HardwareSettings{
		StandbySec:           base.StandbySec,
		SleepSec:             base.SleepSec,
		MicNoiseReduction:    int(base.MicNRLevel),
		LEDMode:              ledModeCodeToString(base.LEDMode),
		LEDBrightness:        int(base.LEDBrightness),
		LongPressMs:          700,
		DoublePressMs:        360,
		ScrollStep:           7,
		SessionSwitchDetents: 4,
		NaturalScroll:        true,
	}
	st, err := svc.UpdateDeviceSettings(feelOnly)
	if err != nil {
		t.Fatalf("UpdateDeviceSettings feel-only: %v", err)
	}
	if st.Device.Settings.ScrollStep != 7 || st.Device.Settings.SessionSwitchDetents != 4 || !st.Device.Settings.NaturalScroll {
		t.Fatalf("expected gesture-feel fields saved, got %+v", st.Device.Settings)
	}
	// Verify UI SimulateInput bypasses session rotary divider even when SessionSwitchDetents=4.
	if _, err := svc.ApplyKeymapPreset(config.PresetK3ModeSwitch); err != nil {
		t.Fatalf("ApplyKeymapPreset(k3_mode_switch): %v", err)
	}
	if _, err := svc.SetLayer(1); err != nil {
		t.Fatalf("SetLayer(1): %v", err)
	}
	svc.ClearActivities()
	simSt, err := svc.SimulateInput(int(au05.ControlKnobCW), "rotate_cw")
	if err != nil || len(simSt.Activities) == 0 || simSt.Activities[0].ActionID != targets.ActionNextSession {
		t.Fatalf("expected SimulateInput rotate_cw to bypass divider and fire next_session immediately, err=%v acts=%+v", err, simSt.Activities)
	}
	if got := svc.au05Mgr.State().Brightness; got != 17 {
		t.Fatalf("feel-only update must NOT write Brightness EEPROM; expected 17, got %d", got)
	}
	if got := svc.au05Mgr.State().StandbySeconds; got != 420 {
		t.Fatalf("feel-only update must NOT write StandbySeconds EEPROM; expected 420, got %d", got)
	}

	// 2. Now change ONLY LEDBrightness to 55 -> writes Brightness (55) while leaving StandbySeconds (420) untouched.
	feelOnly.LEDBrightness = 55
	if _, err := svc.UpdateDeviceSettings(feelOnly); err != nil {
		t.Fatalf("UpdateDeviceSettings brightness-only: %v", err)
	}
	if got := svc.au05Mgr.State().Brightness; got != 55 {
		t.Fatalf("expected changed Brightness=55 written to device, got %d", got)
	}
	if got := svc.au05Mgr.State().StandbySeconds; got != 420 {
		t.Fatalf("unchanged StandbySeconds must remain 420, got %d", got)
	}
}

func TestStudioService_FourControlDoublePressAndLayerSwitchHUD(t *testing.T) {
	svc, mockExec := newTestStudioService(t)

	// Capture HUD notifications emitted on hardware next_layer/prev_layer and UI SetLayer.
	var hudMu sync.Mutex
	var hudBodies []string
	SetHUDFeedbackCallback(svc, func(_, body string) {
		hudMu.Lock()
		hudBodies = append(hudBodies, body)
		hudMu.Unlock()
	})
	popHUD := func() []string {
		hudMu.Lock()
		defer hudMu.Unlock()
		out := append([]string(nil), hudBodies...)
		hudBodies = nil
		return out
	}

	// Configure Layer 1 (app-switcher) so ALL 4 controls (Key1/Key2/Key3 in tap_hold + Knob) have DoublePress actions!
	snap := svc.GetSnapshot()
	layer1 := snap.Layers[1]
	layer1.Keys[0].Mode = config.KeyModeTapHold
	layer1.Keys[0].Double = "new_chat"
	layer1.Keys[1].Mode = config.KeyModeTapHold
	layer1.Keys[1].Double = "toggle_diff"
	layer1.Keys[2].Mode = config.KeyModeTapHold
	layer1.Keys[2].Double = "command_palette"
	layer1.Knob.DoublePress = "toggle_follow_mode"
	if _, err := svc.UpdateLayerKeymap(layer1); err != nil {
		t.Fatalf("UpdateLayerKeymap(layer1): %v", err)
	}

	// 1. Hardware next_layer (Knob LongPress on Layer 0) -> switches to Layer 1, re-syncs all 4 DoublePress slots, emits HUD!
	st, err := svc.SimulateInput(int(au05.ControlKnobPress), "long_press")
	if err != nil {
		t.Fatalf("SimulateInput knob long_press: %v", err)
	}
	if st.ActiveLayer != 1 {
		t.Fatalf("expected ActiveLayer=1 after hardware next_layer, got %d", st.ActiveLayer)
	}
	huds := popHUD()
	if len(huds) != 1 || huds[0] != "已切换：切换（旋转旋钮切应用 · 2/3）" {
		t.Fatalf("expected hardware next_layer HUD \"已切换：切换（旋转旋钮切应用 · 2/3）\", got %v", huds)
	}

	// 2. Drive real physical double-taps (Down/Up x2 through VirtualTransport + GestureRecognizer) on ALL 4 controls!
	doubleTap := func(ctrl au05.ControlID, wantAction targets.ActionID) {
		t.Helper()
		svc.ClearActivities()
		svc.au05Mgr.SimulateDown(ctrl)
		time.Sleep(25 * time.Millisecond)
		svc.au05Mgr.SimulateUp(ctrl)
		time.Sleep(35 * time.Millisecond)
		svc.au05Mgr.SimulateDown(ctrl)
		time.Sleep(25 * time.Millisecond)
		svc.au05Mgr.SimulateUp(ctrl)

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			acts := svc.GetSnapshot().Activities
			if len(acts) > 0 && acts[0].ActionID == wantAction && acts[0].Gesture == "double_press" && acts[0].OK {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("control %s did not dispatch real GestureDoublePress -> %s; activities=%+v", ctrl, wantAction, svc.GetSnapshot().Activities)
	}

	doubleTap(au05.ControlKey1, targets.ActionNewChat)
	doubleTap(au05.ControlKey2, targets.ActionToggleDiff)
	doubleTap(au05.ControlKey3, targets.ActionCommandPalette)
	doubleTap(au05.ControlKnobPress, targets.ActionToggleFollowMode)

	// 3. UI SetLayer(2) emits HUD with rotary mode summary, and SetLayer(0) restores Layer 0.
	if _, err := svc.SetLayer(2); err != nil {
		t.Fatalf("SetLayer(2): %v", err)
	}
	huds = popHUD()
	if len(huds) != 1 || huds[0] != "已切换：工作区（旋转旋钮滚屏 · 3/3）" {
		t.Fatalf("expected UI SetLayer(2) HUD \"已切换：工作区（旋转旋钮滚屏 · 3/3）\", got %v", huds)
	}

	if _, err := svc.SetLayer(0); err != nil {
		t.Fatalf("SetLayer(0): %v", err)
	}
	huds = popHUD()
	if len(huds) != 1 || huds[0] != "已切换：助手（旋转旋钮滚屏 · 1/3）" {
		t.Fatalf("expected UI SetLayer(0) HUD \"已切换：助手（旋转旋钮滚屏 · 1/3）\", got %v", huds)
	}
	// Layer 0 Key 3 keeps DoublePress disabled ("none") -> single tap fires immediately (<200ms).
	svc.ClearActivities()
	svc.au05Mgr.SimulateDown(au05.ControlKey3)
	time.Sleep(25 * time.Millisecond)
	svc.au05Mgr.SimulateUp(au05.ControlKey3)
	deadline := time.Now().Add(200 * time.Millisecond)
	gotFastSingle := false
	for time.Now().Before(deadline) {
		acts := svc.GetSnapshot().Activities
		if len(acts) > 0 && acts[0].Gesture == "short_press" && acts[0].OK {
			gotFastSingle = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !gotFastSingle {
		t.Fatalf("expected Layer 0 Key 3 single tap to fire immediately (<200ms, DoublePress disabled after layer switch), activities=%+v", svc.GetSnapshot().Activities)
	}

	// Layer 0 Key 2 defaults to short=smart_confirm / double=append_send -> single tap sends smart_confirm, double tap emits 2 return keystrokes.
	svc.ClearActivities()
	mockExec.ResetCalls()
	svc.au05Mgr.SimulateDown(au05.ControlKey2)
	time.Sleep(25 * time.Millisecond)
	svc.au05Mgr.SimulateUp(au05.ControlKey2)
	deadline = time.Now().Add(1500 * time.Millisecond)
	gotSingleConfirm := false
	for time.Now().Before(deadline) {
		acts := svc.GetSnapshot().Activities
		if len(acts) > 0 && acts[0].Gesture == "short_press" && acts[0].ActionID == targets.ActionSend && acts[0].OK {
			gotSingleConfirm = true
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !gotSingleConfirm {
		t.Fatalf("expected Layer 0 Key 2 single tap to fire smart_confirm -> send, activities=%+v", svc.GetSnapshot().Activities)
	}

	svc.ClearActivities()
	mockExec.ResetCalls()
	doubleTap(au05.ControlKey2, targets.ActionAppendSend)
	returnCount := 0
	for _, c := range mockExec.RecordedCalls() {
		if c.Method == "SendShortcut" {
			if keys, ok := c.Args[0].([]string); ok && len(keys) == 1 && keys[0] == "return" {
				returnCount++
			}
		}
	}
	if returnCount != 2 {
		t.Fatalf("expected Layer 0 Key 2 double-tap append_send to emit 2 return keystrokes, got %d (calls=%+v)", returnCount, mockExec.RecordedCalls())
	}
}

func TestStudioService_HardwareFailureHUDRateLimited(t *testing.T) {
	svc, mockExec := newTestStudioService(t)
	ctx := context.Background()

	now := time.Date(2026, 12, 26, 16, 30, 0, 0, time.UTC)
	svc.mu.Lock()
	svc.hwFailNowFn = func() time.Time { return now }
	svc.mu.Unlock()

	type hudNotice struct {
		title string
		body  string
	}
	var hudMu sync.Mutex
	var notices []hudNotice
	SetHUDFeedbackCallback(svc, func(title, body string) {
		hudMu.Lock()
		notices = append(notices, hudNotice{title: title, body: body})
		hudMu.Unlock()
	})
	popNotices := func() []hudNotice {
		hudMu.Lock()
		defer hudMu.Unlock()
		out := append([]hudNotice(nil), notices...)
		notices = nil
		return out
	}

	// 1. Missing Accessibility on real hardware press -> immediate HUD alert + updated copy ("设置 › 权限").
	mockExec.SetPermissions(macos.PermissionStatus{Accessibility: false, InputMonitoring: true})
	mockExec.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"})
	entry := svc.actionEngine.HandleInputEvent(ctx, au05.InputEvent{
		Control: au05.ControlKey2,
		Gesture: au05.GestureShortPress,
	})
	if entry == nil || entry.OK {
		t.Fatalf("expected hardware Key 2 to fail without Accessibility, got %+v", entry)
	}
	if !strings.Contains(entry.Message, "设置 › 权限") || strings.Contains(entry.Message, "状态与权限") {
		t.Fatalf("expected updated Accessibility guidance referencing 设置 › 权限, got %q", entry.Message)
	}
	got := popNotices()
	if len(got) != 1 || got[0].title != "需要辅助功能权限" || !strings.Contains(got[0].body, "设置 › 权限") {
		t.Fatalf("expected immediate Accessibility HUD notice, got %+v", got)
	}

	// 2. Repeated hardware failures within 30s cooldown MUST be rate-limited (0 extra HUDs).
	now = now.Add(5 * time.Second)
	_ = svc.actionEngine.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	_ = svc.actionEngine.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	if got := popNotices(); len(got) != 0 {
		t.Fatalf("expected 0 HUD notices during 30s cooldown, got %+v", got)
	}

	// 3. After 30s cooldown elapses, non-AX hardware failures notify ONLY after 2 consecutive failures within 10s.
	mockExec.SetPermissions(macos.PermissionStatus{Accessibility: true, InputMonitoring: true})
	if _, err := svc.SetTargetEnabled("cursor", false); err != nil {
		t.Fatalf("SetTargetEnabled(cursor, false): %v", err)
	}
	mockExec.SetFrontmost(macos.FrontmostApp{BundleID: "com.todesktop.230313mzl4w4u92", Name: "Cursor"})
	now = now.Add(31 * time.Second)

	// 1st non-AX failure -> silent (no nag on single accidental press).
	_ = svc.actionEngine.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	if got := popNotices(); len(got) != 0 {
		t.Fatalf("expected 0 HUD notices after single non-AX failure, got %+v", got)
	}

	// 2nd consecutive non-AX failure within 10s -> triggers "按键未生效" HUD!
	now = now.Add(3 * time.Second)
	_ = svc.actionEngine.HandleInputEvent(ctx, au05.InputEvent{Control: au05.ControlKey2, Gesture: au05.GestureShortPress})
	got = popNotices()
	if len(got) != 1 || got[0].title != "按键未生效" || !strings.Contains(got[0].body, "Cursor") {
		t.Fatalf("expected \"按键未生效\" HUD after 2 consecutive hardware failures, got %+v", got)
	}

	// 4. Simulator / UI failures must NEVER trigger hardware failure HUD even after cooldown.
	now = now.Add(35 * time.Second)
	_, _ = svc.SimulateInput(int(au05.ControlKey2), "short_press")
	_, _ = svc.SimulateInput(int(au05.ControlKey2), "short_press")
	if got := popNotices(); len(got) != 0 {
		t.Fatalf("expected 0 HUD notices for simulator failures, got %+v", got)
	}
}

// blockingFocusExecutor 在 FocusInputBox 期间阻塞直到上下文取消，用于验证带外 GestureUp 取消。
type blockingFocusExecutor struct {
	*macos.MockExecutor
	entered chan struct{}
	exited  chan struct{}
	once    sync.Once
}

// FocusInputBox 通知已进入聚焦阶段并等待上下文被带外取消。
func (e *blockingFocusExecutor) FocusInputBox(ctx context.Context, _ string, _ []string) (macos.FocusInputResult, error) {
	// Step 1: 发送进入信号并阻塞直至 pttCtx 或聚焦超时取消。
	e.once.Do(func() { close(e.entered) })
	<-ctx.Done()
	close(e.exited)
	return macos.FocusInputResult{Focused: false, Method: "fallback", Detail: ctx.Err().Error()}, ctx.Err()
}

// TestStudioService_OutOfBandGestureUpCancelsPendingPTT 验证 runInputWorker 阻塞时带外 GestureUp 仍能立即中止 startPTT。
func TestStudioService_OutOfBandGestureUpCancelsPendingPTT(t *testing.T) {
	// Step 1: 注入阻塞型 FocusInputBox 执行器并启动服务。
	tmpDir := t.TempDir()
	mockExec := macos.NewMockExecutor()
	mockExec.Permissions = macos.PermissionStatus{Accessibility: true, InputMonitoring: true}
	mockExec.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	exec := &blockingFocusExecutor{
		MockExecutor: mockExec,
		entered:      make(chan struct{}),
		exited:       make(chan struct{}),
	}
	svc, err := NewStudioService(ServiceOptions{
		Version:          "0.5.3-test",
		ConfigDir:        tmpDir,
		HookHomeDir:      tmpDir,
		HookPort:         0,
		Executor:         exec,
		InitialTransport: au05.ModeVirtual,
		DisablePolling:   true,
		AntigravityOpts:  &engine.AntigravityOptions{BrainDir: tmpDir, ActivationDelay: 0},
		CodexOpts:        &engine.CodexOptions{SessionsDir: tmpDir, BridgeURL: "-", ActivationDelay: 0},
	})
	if err != nil {
		t.Fatalf("NewStudioService: %v", err)
	}
	if err := StartService(svc, context.Background()); err != nil {
		t.Fatalf("StartService: %v", err)
	}
	defer func() { _ = CloseService(svc) }()

	// Step 2: 投递 Key 1 GestureDown 使 runInputWorker 阻塞在 FocusInputBox 内。
	svc.enqueueHIDInput(au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureDown, Timestamp: time.Now().UTC()})
	select {
	case <-exec.entered:
	case <-time.After(1 * time.Second):
		t.Fatalf("timed out waiting for FocusInputBox to enter")
	}

	// Step 3: 通过 enqueueHIDInput 触发带外 CancelPendingPTT，验证 FocusInputBox 立即退出且零按下/抬起调用。
	cancelStart := time.Now()
	svc.enqueueHIDInput(au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp, Timestamp: time.Now().UTC()})
	select {
	case <-exec.exited:
	case <-time.After(150 * time.Millisecond):
		t.Fatalf("expected out-of-band GestureUp to cancel FocusInputBox promptly, elapsed=%v", time.Since(cancelStart))
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(svc.GetSnapshot().Activities) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, c := range mockExec.RecordedCalls() {
		if c.Method == "HoldKeyDown" || c.Method == "HoldKeyUp" {
			t.Fatalf("canceled pending PTT must not emit %s, calls=%+v", c.Method, mockExec.RecordedCalls())
		}
	}
	if svc.GetSnapshot().PTTActive {
		t.Fatalf("expected PTTActive=false after out-of-band cancel")
	}
}

// TestStudioService_SaturatedInputQueueNeverDropsGestureUp 验证 inputCh 完全饱和时 GestureUp 绝不丢失。
func TestStudioService_SaturatedInputQueueNeverDropsGestureUp(t *testing.T) {
	// Step 1: 构造未启动工作协程的 StudioService 并填满 inputCh。
	tmpDir := t.TempDir()
	mockExec := macos.NewMockExecutor()
	svc, err := NewStudioService(ServiceOptions{
		ConfigDir:        tmpDir,
		HookHomeDir:      tmpDir,
		HookPort:         0,
		Executor:         mockExec,
		InitialTransport: au05.ModeVirtual,
		DisablePolling:   true,
	})
	if err != nil {
		t.Fatalf("NewStudioService: %v", err)
	}
	defer func() { _ = CloseService(svc) }()

	for i := 0; i < cap(svc.inputCh); i++ {
		svc.inputCh <- au05.InputEvent{Control: au05.ControlKnobCW, Gesture: au05.GestureRotateCW, Timestamp: time.Now().UTC()}
	}

	// Step 2: 在队满情况下入队 GestureUp，然后排空并断言松开事件完整保留。
	svc.enqueueHIDInput(au05.InputEvent{Control: au05.ControlKey1, Gesture: au05.GestureUp, Timestamp: time.Now().UTC()})
	var foundUp bool
	for {
		select {
		case ev := <-svc.inputCh:
			if ev.Control == au05.ControlKey1 && ev.Gesture == au05.GestureUp {
				foundUp = true
			}
		default:
			if !foundUp {
				t.Fatalf("expected GestureUp to survive saturated inputCh")
			}
			return
		}
	}
}

// newOfflineGraceTestService 构造带快速遥测虚拟 AU05 的测试服务，用于验证 !DeviceOnline 宽限释放。
func newOfflineGraceTestService(t *testing.T, grace time.Duration) (*StudioService, *au05.VirtualTransport) {
	// Step 1: 初始化存储、MockExecutor 与注入快速遥测间隔的 AU05 Manager。
	t.Helper()
	tmpDir := t.TempDir()
	mockExec := macos.NewMockExecutor()
	mockExec.Permissions = macos.PermissionStatus{Accessibility: true, InputMonitoring: true}
	mockExec.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}

	store, cfg, err := initConfigStore(ServiceOptions{ConfigDir: tmpDir})
	if err != nil {
		t.Fatalf("initConfigStore: %v", err)
	}
	cfg.PTT.ReleaseDelayMs = 0
	cfg.PTT.InputSourceSettleMs = 0
	opts := ServiceOptions{
		Version:          "0.5.3-test",
		ConfigDir:        tmpDir,
		HookHomeDir:      tmpDir,
		HookPort:         0,
		Executor:         mockExec,
		InitialTransport: au05.ModeVirtual,
		DisablePolling:   true,
		AntigravityOpts:  &engine.AntigravityOptions{BrainDir: tmpDir, ActivationDelay: 0},
		CodexOpts:        &engine.CodexOptions{SessionsDir: tmpDir, BridgeURL: "-", ActivationDelay: 0},
	}
	vt := au05.NewVirtualTransport()
	mgr := au05.NewManager(au05.ManagerOptions{
		InitialMode:              au05.ModeVirtual,
		TelemetryInterval:        25 * time.Millisecond,
		StandbyTelemetryInterval: 25 * time.Millisecond,
		VirtualFactory:           func() *au05.VirtualTransport { return vt },
	})
	targetMgr, err := initTargetManager(store, mockExec, cfg, opts)
	if err != nil {
		t.Fatalf("initTargetManager: %v", err)
	}
	actionEngine := engine.NewActionEngine(cfg, store, targetMgr, mockExec)
	usageStore := stats.NewStore(filepath.Join(store.BaseDir(), "usage_stats.json"))
	svc := buildStudioServiceInstance(opts, store, usageStore, cfg, mockExec, targetMgr, actionEngine, mgr)
	svc.offlineReleaseGrace = grace
	if err := initHookInfrastructure(svc, cfg, opts); err != nil {
		t.Fatalf("initHookInfrastructure: %v", err)
	}
	svc.bindConfigPersister()
	svc.registerSubscriptions()
	if err := StartService(svc, context.Background()); err != nil {
		t.Fatalf("StartService: %v", err)
	}
	t.Cleanup(func() { _ = CloseService(svc) })
	return svc, vt
}

// TestStudioService_OfflineFlapGraceAndImmediateDisconnect 验证瞬时离线不断麦、持续离线到期释放以及物理断连立即释放。
func TestStudioService_OfflineFlapGraceAndImmediateDisconnect(t *testing.T) {
	// Step 1: 启动带 180ms 离线宽限期的服务并按住 Key 1 进入 PTT。
	svc, vt := newOfflineGraceTestService(t, 180*time.Millisecond)
	if _, err := svc.SimulateKeyHold(int(au05.ControlKey1), true); err != nil {
		t.Fatalf("SimulateKeyHold down: %v", err)
	}

	// Step 2: 模拟短暂 !DeviceOnline 抖动并在宽限期内恢复，确认 PTT 保持激活。
	vt.SetDeviceOnline(false)
	waitForCondition(t, 400*time.Millisecond, func() bool { return !svc.au05Mgr.State().DeviceOnline }, "DeviceOnline=false flap")
	if !svc.GetSnapshot().PTTActive {
		t.Fatalf("brief !DeviceOnline flap must NOT drop active PTT")
	}
	vt.SetDeviceOnline(true)
	waitForCondition(t, 400*time.Millisecond, func() bool { return svc.au05Mgr.State().DeviceOnline }, "DeviceOnline=true recovery")
	time.Sleep(240 * time.Millisecond)
	if !svc.GetSnapshot().PTTActive {
		t.Fatalf("recovered !DeviceOnline flap must cancel timer and keep PTT active")
	}

	// Step 3: 模拟持续 !DeviceOnline 超过宽限期，确认 PTT 被自动释放。
	vt.SetDeviceOnline(false)
	waitForCondition(t, 400*time.Millisecond, func() bool { return !svc.au05Mgr.State().DeviceOnline }, "sustained DeviceOnline=false")
	waitForCondition(t, 500*time.Millisecond, func() bool { return !svc.GetSnapshot().PTTActive }, "PTT released after grace")

	// Step 4: 恢复在线重新按住 PTT，物理断连（!Connected）必须 0ms 立即释放。
	vt.SetDeviceOnline(true)
	waitForCondition(t, 400*time.Millisecond, func() bool { return svc.au05Mgr.State().DeviceOnline }, "DeviceOnline=true before disconnect")
	if _, err := svc.SimulateKeyHold(int(au05.ControlKey1), true); err != nil {
		t.Fatalf("SimulateKeyHold re-hold: %v", err)
	}
	t0 := time.Now()
	if _, err := svc.SafeDisconnectDevice(); err != nil {
		t.Fatalf("SafeDisconnectDevice: %v", err)
	}
	if svc.GetSnapshot().PTTActive {
		t.Fatalf("physical disconnect must release PTT immediately")
	}
	if elapsed := time.Since(t0); elapsed >= 150*time.Millisecond {
		t.Fatalf("expected immediate disconnect release (<150ms), got %v", elapsed)
	}
}

// waitForCondition 轮询等待条件满足，超时则直接终止当前测试。
func waitForCondition(t *testing.T, timeout time.Duration, fn func() bool, desc string) {
	// Step 1: 按 10ms 步长轮询目标条件直到超时。
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out after %v waiting for %s", timeout, desc)
}

// TestStudioService_RunSelfCheckAudioInput 验证自检对无麦克风、AU05 默认/未默认、预热态、蓝牙与普通 USB 麦克风的提示结果。
func TestStudioService_RunSelfCheckAudioInput(t *testing.T) {
	// Step 1: 创建测试服务并构造查找 audio_input 条目的辅助函数。
	svc, mockExec := newTestStudioService(t)
	findAudio := func(rep SelfCheckReport) SelfCheckItem {
		for _, item := range rep.Items {
			if item.ID == "audio_input" {
				return item
			}
		}
		t.Fatalf("expected audio_input item in self check report, got %+v", rep.Items)
		return SelfCheckItem{}
	}

	// Step 2: 校验无麦克风、AU05 默认（未预热/已预热）与 AU05 非默认（UU远程默认）四种情况。
	mockExec.AudioInputs = &macos.AudioInputSummary{HasInput: false}
	noMic := findAudio(svc.RunSelfCheck())
	if noMic.Status != "warn" || !strings.Contains(noMic.Detail, "AU05 2.4GHz 接收器") {
		t.Fatalf("expected warn with AU05 2.4GHz receiver tip when HasInput=false, got %+v", noMic)
	}

	au05Default := macos.AudioInputDevice{Name: "AU05", Transport: "usb", IsDefault: true}
	mockExec.AudioInputs = &macos.AudioInputSummary{HasInput: true, DefaultDevice: &au05Default, Devices: []macos.AudioInputDevice{au05Default}}
	au05Idle := findAudio(svc.RunSelfCheck())
	if au05Idle.Status != "pass" || au05Idle.Detail != "已就绪：AU05 2.4GHz 接收器麦克风（USB 通道）" {
		t.Fatalf("unexpected AU05 idle self-check item: %+v", au05Idle)
	}
	if _, err := mockExec.StartAU05AudioWarmup(); err != nil {
		t.Fatalf("StartAU05AudioWarmup: %v", err)
	}
	au05Warm := findAudio(svc.RunSelfCheck())
	if au05Warm.Status != "pass" || au05Warm.Detail != "已就绪：AU05 2.4GHz 接收器麦克风（USB 通道已预热）" {
		t.Fatalf("unexpected AU05 warm self-check item: %+v", au05Warm)
	}
	mockExec.StopAU05AudioWarmup()

	uuDev := macos.AudioInputDevice{Name: "UU远程虚拟音频设备", Transport: "virtual", IsDefault: true}
	au05NonDefault := macos.AudioInputDevice{Name: "AU05", Transport: "usb", IsDefault: false}
	mockExec.AudioInputs = &macos.AudioInputSummary{
		HasInput:      true,
		DefaultDevice: &uuDev,
		Devices:       []macos.AudioInputDevice{uuDev, au05NonDefault},
	}
	notDefault := findAudio(svc.RunSelfCheck())
	if notDefault.Status != "warn" || !strings.Contains(notDefault.Detail, "UU远程虚拟音频设备") || !strings.Contains(notDefault.Detail, "默认输入") {
		t.Fatalf("expected warn when AU05 present but not default, got %+v", notDefault)
	}

	// Step 3: 校验无 AU05 时的蓝牙耳机与通用 USB 麦克风输出。
	btDev := macos.AudioInputDevice{Name: "AirPods Pro", Transport: "bluetooth", IsDefault: true}
	mockExec.AudioInputs = &macos.AudioInputSummary{HasInput: true, DefaultDevice: &btDev, Devices: []macos.AudioInputDevice{btDev}}
	btItem := findAudio(svc.RunSelfCheck())
	if btItem.Status != "pass" || !strings.Contains(btItem.Detail, "AirPods Pro") || !strings.Contains(btItem.Detail, "450ms") {
		t.Fatalf("expected pass with Bluetooth tip, got %+v", btItem)
	}

	usbDev := macos.AudioInputDevice{Name: "Generic USB Mic", Transport: "usb", IsDefault: true}
	mockExec.AudioInputs = &macos.AudioInputSummary{HasInput: true, DefaultDevice: &usbDev, Devices: []macos.AudioInputDevice{usbDev}}
	usbItem := findAudio(svc.RunSelfCheck())
	if usbItem.Status != "pass" || !strings.Contains(usbItem.Detail, "Generic USB Mic") {
		t.Fatalf("expected pass for USB mic, got %+v", usbItem)
	}
}

// TestStudioService_AudioWarmupLifecycle 验证 AU05 USB 预热在硬件在线、待机、断连、休眠、切换模式、关闭及错误抑制下的完整生命周期。
func TestStudioService_AudioWarmupLifecycle(t *testing.T) {
	// Step 1: 确认默认虚拟模式下不会启动音频预热，硬件在线后才启动且幂等。
	svc, mockExec := newTestStudioService(t)
	hwOnline := au05.DeviceState{Mode: au05.ModeAuto, ActiveTransport: "iokit", Connected: true, DeviceOnline: true}
	if mockExec.IsAU05AudioWarmupActive() {
		t.Fatalf("virtual mode must not start AU05 audio warmup")
	}
	svc.syncAudioWarmup(hwOnline)
	svc.syncAudioWarmup(hwOnline)
	if starts, stops := mockExec.WarmupCounts(); !mockExec.IsAU05AudioWarmupActive() || starts != 1 || stops != 0 {
		t.Fatalf("expected single active warmup start, active=%v starts=%d stops=%d", mockExec.IsAU05AudioWarmupActive(), starts, stops)
	}

	// Step 2: 验证待机、休眠、安全断开与退出路径都会停止预热。
	svc.syncAudioWarmup(au05.DeviceState{Mode: au05.ModeAuto, ActiveTransport: "iokit", Connected: true, DeviceOnline: false})
	if mockExec.IsAU05AudioWarmupActive() {
		t.Fatalf("expected warmup stopped when DeviceOnline=false")
	}
	svc.syncAudioWarmup(hwOnline)
	HandleSystemSleep(svc)
	if mockExec.IsAU05AudioWarmupActive() {
		t.Fatalf("expected warmup stopped on HandleSystemSleep")
	}
	svc.syncAudioWarmup(hwOnline)
	if _, err := svc.SetTransportMode("virtual"); err != nil {
		t.Fatalf("SetTransportMode(virtual): %v", err)
	}
	if mockExec.IsAU05AudioWarmupActive() {
		t.Fatalf("expected warmup stopped on SetTransportMode(virtual)")
	}
	svc.syncAudioWarmup(hwOnline)
	if _, err := svc.SafeDisconnectDevice(); err != nil {
		t.Fatalf("SafeDisconnectDevice: %v", err)
	}
	if mockExec.IsAU05AudioWarmupActive() {
		t.Fatalf("expected warmup stopped on SafeDisconnectDevice")
	}

	// Step 3: 验证关闭开关抑制预热，以及失败后抑制重试直至断连重连或更新 PTT 配置。
	ptt := svc.GetSnapshot().PTT
	ptt.MicWarmupEnabled = false
	if _, err := svc.UpdatePTTConfig(ptt); err != nil {
		t.Fatalf("UpdatePTTConfig(MicWarmupEnabled=false): %v", err)
	}
	svc.syncAudioWarmup(hwOnline)
	if mockExec.IsAU05AudioWarmupActive() {
		t.Fatalf("expected warmup disabled when MicWarmupEnabled=false")
	}
	ptt.MicWarmupEnabled = true
	mockExec.SetWarmupErr(errors.New("coreaudio busy"))
	mockExec.ResetCalls()
	if _, err := svc.UpdatePTTConfig(ptt); err != nil {
		t.Fatalf("UpdatePTTConfig(MicWarmupEnabled=true): %v", err)
	}
	svc.syncAudioWarmup(hwOnline)
	svc.syncAudioWarmup(hwOnline)
	startCalls := 0
	for _, c := range mockExec.RecordedCalls() {
		if c.Method == "StartAU05AudioWarmup" {
			startCalls++
		}
	}
	if startCalls != 1 {
		t.Fatalf("expected failed warmup to suppress retries (1 call), got %d", startCalls)
	}
	mockExec.SetWarmupErr(nil)
	svc.syncAudioWarmup(au05.DeviceState{Mode: au05.ModeAuto, Connected: false})
	svc.syncAudioWarmup(hwOnline)
	if !mockExec.IsAU05AudioWarmupActive() {
		t.Fatalf("expected disconnect to clear failure flag and restart warmup when back online")
	}
	mockExec.SetWarmupErr(errors.New("temporary failure"))
	mockExec.StopAU05AudioWarmup()
	svc.syncAudioWarmup(hwOnline)
	mockExec.SetWarmupErr(nil)
	if _, err := svc.UpdatePTTConfig(ptt); err != nil {
		t.Fatalf("UpdatePTTConfig reset retry flag: %v", err)
	}
	svc.syncAudioWarmup(hwOnline)
	if !mockExec.IsAU05AudioWarmupActive() {
		t.Fatalf("expected UpdatePTTConfig to clear failure flag and allow warmup restart")
	}
	if err := CloseService(svc); err != nil {
		t.Fatalf("CloseService: %v", err)
	}
	if mockExec.IsAU05AudioWarmupActive() {
		t.Fatalf("expected warmup stopped on CloseService")
	}
}

// hijackedAU05AudioSummary 构造 UU远程虚拟音频设备抢占 AU05 默认输入的测试快照。
func hijackedAU05AudioSummary() *macos.AudioInputSummary {
	uu := macos.AudioInputDevice{Name: "UU远程虚拟音频设备", Transport: "virtual", IsDefault: true}
	au := macos.AudioInputDevice{Name: "AU05", Transport: "usb", IsDefault: false}
	return &macos.AudioInputSummary{
		HasInput:      true,
		DefaultDevice: &uu,
		Devices:       []macos.AudioInputDevice{uu, au},
	}
}

// TestStudioService_SelectAU05AudioInputRPCAndHTTP 验证一键切回 AU05 麦克风的 RPC 与 HTTP 路由。
func TestStudioService_SelectAU05AudioInputRPCAndHTTP(t *testing.T) {
	// Step 1: 模拟 UU远程虚拟音频设备抢占默认输入并验证 RPC 切回与缓存刷新。
	svc, mockExec := newTestStudioService(t)
	mockExec.AudioInputs = hijackedAU05AudioSummary()
	svc.invalidateAudioInputCache()
	before := svc.GetSnapshot()
	if before.AudioInput == nil || !before.AudioInput.AU05Detected || before.AudioInput.AU05IsDefault || before.AudioInput.DefaultName != "UU远程虚拟音频设备" {
		t.Fatalf("unexpected hijacked AudioInput snapshot: %+v", before.AudioInput)
	}

	afterRPC, err := svc.SelectAU05AudioInput()
	if err != nil {
		t.Fatalf("SelectAU05AudioInput: %v", err)
	}
	if afterRPC.AudioInput == nil || !afterRPC.AudioInput.AU05IsDefault || afterRPC.AudioInput.DefaultName != "AU05" || afterRPC.AudioInput.DefaultTransport != "usb" {
		t.Fatalf("expected AU05 default after RPC, got %+v", afterRPC.AudioInput)
	}

	// Step 2: 再次模拟抢占并验证 HTTP POST /api/audio/select-au05 与方法校验。
	mockExec.AudioInputs = hijackedAU05AudioSummary()
	svc.invalidateAudioInputCache()
	handler := NewHTTPBridgeHandler(svc)
	recGet := httptest.NewRecorder()
	handler.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/audio/select-au05", nil))
	if recGet.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET /api/audio/select-au05, got %d", recGet.Code)
	}

	recPost := httptest.NewRecorder()
	handler.ServeHTTP(recPost, httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/audio/select-au05", nil))
	if recPost.Code != http.StatusOK {
		t.Fatalf("POST /api/audio/select-au05 failed: %d %s", recPost.Code, recPost.Body.String())
	}
	var afterHTTP StudioState
	if err := json.NewDecoder(recPost.Body).Decode(&afterHTTP); err != nil {
		t.Fatalf("decode select-au05 response: %v", err)
	}
	if afterHTTP.AudioInput == nil || !afterHTTP.AudioInput.AU05IsDefault || afterHTTP.AudioInput.DefaultName != "AU05" {
		t.Fatalf("expected AU05 default after HTTP bridge, got %+v", afterHTTP.AudioInput)
	}
}

// TestStudioService_AutoSelectAU05MicGuard 验证防抢占开关默认关闭、虚拟模式跳过、硬件在线自动切回 AU05。
func TestStudioService_AutoSelectAU05MicGuard(t *testing.T) {
	// Step 1: 默认关闭 AutoSelectAU05Mic 时，硬件在线也不主动改写默认输入。
	svc, mockExec := newTestStudioService(t)
	mockExec.AudioInputs = hijackedAU05AudioSummary()
	svc.invalidateAudioInputCache()
	hwOnline := au05.DeviceState{Mode: au05.ModeAuto, ActiveTransport: "iokit", Connected: true, DeviceOnline: true}
	svc.syncAudioWarmup(hwOnline)
	if st := svc.getAudioInputStatus(true); st == nil || st.AU05IsDefault {
		t.Fatalf("default AutoSelectAU05Mic=false must not hijack mic, got %+v", st)
	}

	// Step 2: 开启开关后虚拟模式仍跳过，硬件在线时自动将默认输入切回 AU05。
	ptt := svc.GetSnapshot().PTT
	ptt.AutoSelectAU05Mic = true
	if _, err := svc.UpdatePTTConfig(ptt); err != nil {
		t.Fatalf("UpdatePTTConfig(AutoSelectAU05Mic=true): %v", err)
	}
	svc.syncAudioWarmup(au05.DeviceState{Mode: au05.ModeVirtual, ActiveTransport: "virtual", Connected: true, DeviceOnline: true})
	if st := svc.getAudioInputStatus(true); st == nil || st.AU05IsDefault {
		t.Fatalf("virtual mode must not auto-select AU05 mic, got %+v", st)
	}
	svc.syncAudioWarmup(hwOnline)
	if st := svc.getAudioInputStatus(false); st == nil || !st.AU05IsDefault || st.DefaultName != "AU05" {
		t.Fatalf("expected hardware online with AutoSelectAU05Mic=true to restore AU05, got %+v", st)
	}
}

// TestStudioService_AudioHijackHUDThrottled 验证真实硬件 ptt_start 在麦克风被抢占时按 60 秒节流弹出 HUD 提醒。
func TestStudioService_AudioHijackHUDThrottled(t *testing.T) {
	// Step 1: 注入虚拟时钟与抢占态音频汇总，捕获 HUD 通知。
	svc, mockExec := newTestStudioService(t)
	mockExec.AudioInputs = hijackedAU05AudioSummary()
	svc.invalidateAudioInputCache()
	now := time.Date(2026, 12, 27, 11, 45, 0, 0, time.UTC)
	svc.mu.Lock()
	svc.hwFailNowFn = func() time.Time { return now }
	svc.mu.Unlock()

	var hudMu sync.Mutex
	var titles, bodies []string
	SetHUDFeedbackCallback(svc, func(title, body string) {
		hudMu.Lock()
		titles = append(titles, title)
		bodies = append(bodies, body)
		hudMu.Unlock()
	})
	hwEntry := engine.ActivityEntry{Source: "hardware", Gesture: "ptt_start", OK: true}

	// Step 2: 首次触发提醒，20 秒内抑制重复，非硬件来源忽略，超过 60 秒后再次提醒。
	svc.notifyAudioHijackHUDIfNeeded(hwEntry)
	now = now.Add(20 * time.Second)
	svc.notifyAudioHijackHUDIfNeeded(hwEntry)
	now = now.Add(50 * time.Second)
	svc.notifyAudioHijackHUDIfNeeded(engine.ActivityEntry{Source: "ui", Gesture: "ptt_start", OK: true})
	hudMu.Lock()
	if len(titles) != 1 || titles[0] != "麦克风提醒" || !strings.Contains(bodies[0], "UU远程虚拟音频设备") {
		hudMu.Unlock()
		t.Fatalf("expected single hijack HUD notice, got titles=%v bodies=%v", titles, bodies)
	}
	hudMu.Unlock()

	svc.notifyAudioHijackHUDIfNeeded(hwEntry)
	hudMu.Lock()
	if len(titles) != 2 {
		hudMu.Unlock()
		t.Fatalf("expected second hijack HUD after 60s cooldown, got %d (%v)", len(titles), titles)
	}
	hudMu.Unlock()
}

// TestStudioService_StartAfterCloseAndCancelledCtxNoResurrect 验证退出竞态不会复活已关闭或已取消的 StudioService。
func TestStudioService_StartAfterCloseAndCancelledCtxNoResurrect(t *testing.T) {
	// Step 1: 预取消上下文调用 StartService 应直接返回错误且不启动服务。
	dir1 := t.TempDir()
	svc1, err := NewStudioService(ServiceOptions{
		ConfigDir:        dir1,
		HookHomeDir:      dir1,
		HookPort:         0,
		Executor:         macos.NewMockExecutor(),
		InitialTransport: au05.ModeVirtual,
		DisablePolling:   true,
	})
	if err != nil {
		t.Fatalf("NewStudioService: %v", err)
	}
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := StartService(svc1, cancelCtx); err == nil {
		t.Fatalf("expected StartService with cancelled context to fail")
	}
	if svc1.GetSnapshot().HookServerRunning {
		t.Fatalf("expected HookServerRunning=false after cancelled start")
	}

	// Step 2: CloseService 后再次 StartService 不应重新打开 Hook 服务或硬件连接。
	svc2, _ := newTestStudioService(t)
	if err := CloseService(svc2); err != nil {
		t.Fatalf("CloseService: %v", err)
	}
	if err := StartService(svc2, context.Background()); err != nil {
		t.Fatalf("StartService after CloseService returned unexpected err: %v", err)
	}
	svc2.mu.RLock()
	closed, started, hookRunning := svc2.closed, svc2.started, svc2.hookRunning
	svc2.mu.RUnlock()
	if !closed || started || hookRunning || svc2.au05Mgr.State().Connected {
		t.Fatalf("expected closed service to stay closed, got closed=%v started=%v hook=%v conn=%v",
			closed, started, hookRunning, svc2.au05Mgr.State().Connected)
	}
}

// TestStudioService_AutoSelectAU05MicSkipsKeyEdges 验证 AutoSelectAU05Mic 不会在每次按键按下/抬起时同步触发 CoreAudio HAL 枚举。
func TestStudioService_AutoSelectAU05MicSkipsKeyEdges(t *testing.T) {
	// Step 1: 开启 AutoSelectAU05Mic 并让服务消费初始连接/在线边沿。
	svc, mockExec := newTestStudioService(t)
	mockExec.AudioInputs = hijackedAU05AudioSummary()
	ptt := svc.GetSnapshot().PTT
	ptt.AutoSelectAU05Mic = true
	if _, err := svc.UpdatePTTConfig(ptt); err != nil {
		t.Fatalf("UpdatePTTConfig: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	mockExec.ResetCalls()

	// Step 2: 连续触发 5 组按键按下/抬起，断言 InspectAudioInputs 不在按键热路径被调用。
	for i := 0; i < 5; i++ {
		svc.au05Mgr.SimulateDown(au05.ControlKey2)
		time.Sleep(10 * time.Millisecond)
		svc.au05Mgr.SimulateUp(au05.ControlKey2)
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(40 * time.Millisecond)
	for _, c := range mockExec.RecordedCalls() {
		if c.Method == "InspectAudioInputs" {
			t.Fatalf("unexpected synchronous InspectAudioInputs during key press/release edges")
		}
	}
}

// TestStudioService_ImportConfigReleasesPTTAndSyncsWarmup 验证 ImportConfig 切换传输模式前释放 PTT 并重新收敛预热状态。
func TestStudioService_ImportConfigReleasesPTTAndSyncsWarmup(t *testing.T) {
	// Step 1: 导出当前虚拟模式配置并修改为关闭 MicWarmupEnabled 且切换为 hardware 模式。
	svc, mockExec := newTestStudioService(t)
	raw, err := svc.ExportConfig()
	if err != nil {
		t.Fatalf("ExportConfig: %v", err)
	}
	var bundle map[string]any
	if err := json.Unmarshal([]byte(raw), &bundle); err != nil {
		t.Fatalf("unmarshal bundle: %v", err)
	}
	cfgMap := bundle["config"].(map[string]any)
	devMap := cfgMap["device"].(map[string]any)
	devMap["transportMode"] = "hardware"
	pttMap := cfgMap["ptt"].(map[string]any)
	pttMap["micWarmupEnabled"] = false
	modified, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal modified bundle: %v", err)
	}

	// Step 2: 激活 PTT（按住 Key1）并开启模拟预热状态，随后导入配置包。
	if _, err := svc.SimulateKeyHold(int(au05.ControlKey1), true); err != nil {
		t.Fatalf("SimulateKeyHold down: %v", err)
	}
	if !svc.GetSnapshot().PTTActive {
		t.Fatalf("expected PTTActive=true before ImportConfig")
	}
	_, _ = mockExec.StartAU05AudioWarmup()
	mockExec.ResetCalls()

	st, err := svc.ImportConfig(string(modified))
	if err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}
	if st.PTTActive {
		t.Fatalf("expected active PTT released during ImportConfig transport switch")
	}
	if mockExec.IsAU05AudioWarmupActive() {
		t.Fatalf("expected audio warmup stopped after importing micWarmupEnabled=false")
	}
	var sawKeyUp bool
	for _, c := range mockExec.RecordedCalls() {
		if c.Method == "HoldKeyUp" {
			sawKeyUp = true
			break
		}
	}
	if !sawKeyUp {
		t.Fatalf("expected HoldKeyUp call before transport switch in ImportConfig")
	}
}

// failOnceBrightnessTransport 拦截首次亮度写入以模拟 USB HID 超时，后续恢复正常。
type failOnceBrightnessTransport struct {
	*au05.VirtualTransport
	mu         sync.Mutex
	failNext   bool
	writeCalls int
}

// SendReport 在 failNext 为真时对 OpBrightness 写帧注入单次错误。
func (f *failOnceBrightnessTransport) SendReport(report [au05.ReportSize]byte) error {
	var pt [au05.PlaintextSize]byte
	if err := au05.DecodeReportInto(&pt, report[:]); err == nil {
		fr := au05.ParseFrame(pt)
		if fr.Cmd == au05.CmdDevice && fr.Group == au05.OpBrightness.Group && fr.Op == au05.OpBrightness.Op && fr.Access == au05.AccessWrite {
			f.mu.Lock()
			f.writeCalls++
			shouldFail := f.failNext
			f.failNext = false
			f.mu.Unlock()
			if shouldFail {
				return errors.New("simulated HID write timeout")
			}
		}
	}
	return f.VirtualTransport.SendReport(report)
}

// TestStudioService_UpdateDeviceSettingsRevertsFailedRegisterForRetry 验证连接态硬件写入失败时回滚对应字段，重试可再次下发 HID 写入。
func TestStudioService_UpdateDeviceSettingsRevertsFailedRegisterForRetry(t *testing.T) {
	// Step 1: 注入单次失败的虚拟传输层并启动 StudioService。
	dir := t.TempDir()
	ft := &failOnceBrightnessTransport{VirtualTransport: au05.NewVirtualTransport(), failNext: true}
	svc, err := NewStudioService(ServiceOptions{
		ConfigDir:        dir,
		HookHomeDir:      dir,
		HookPort:         0,
		Executor:         macos.NewMockExecutor(),
		InitialTransport: au05.ModeVirtual,
		DisablePolling:   true,
	})
	if err != nil {
		t.Fatalf("NewStudioService: %v", err)
	}
	svc.au05Mgr = au05.NewManager(au05.ManagerOptions{
		InitialMode:       au05.ModeVirtual,
		HeartbeatInterval: 200 * time.Millisecond,
		TelemetryInterval: 5 * time.Second,
		RequestTimeout:    300 * time.Millisecond,
		VirtualFactory:    func() *au05.VirtualTransport { return ft.VirtualTransport },
		HardwareFactory:   func() au05.DeviceTransport { return ft },
	})
	svc.registerSubscriptions()
	if err := svc.au05Mgr.SetMode(au05.ModeAuto); err != nil {
		t.Fatalf("SetMode(auto): %v", err)
	}
	if err := StartService(svc, context.Background()); err != nil {
		t.Fatalf("StartService: %v", err)
	}
	defer func() { _ = CloseService(svc) }()

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) && !svc.au05Mgr.State().Connected {
		time.Sleep(10 * time.Millisecond)
	}

	// Step 2: 首次写入亮度 55 失败，断言配置已回滚为旧值 80。
	cur := svc.GetSnapshot().Device.Settings
	cur.LEDBrightness = 55
	if _, err := svc.UpdateDeviceSettings(cur); err == nil {
		t.Fatalf("expected first UpdateDeviceSettings brightness write to fail")
	}
	svc.mu.RLock()
	cfgAfterFail := svc.cfg.Device.LEDBrightness
	svc.mu.RUnlock()
	if cfgAfterFail != 80 {
		t.Fatalf("expected failed brightness reverted to 80, got %d", cfgAfterFail)
	}

	// Step 3: 重试相同载荷，断言再次发送 HID 写入且成功更新硬件亮度为 55。
	st, err := svc.UpdateDeviceSettings(cur)
	if err != nil {
		t.Fatalf("expected retry UpdateDeviceSettings to succeed, got %v", err)
	}
	ft.mu.Lock()
	writes := ft.writeCalls
	ft.mu.Unlock()
	if writes != 2 || st.Device.Settings.LEDBrightness != 55 {
		t.Fatalf("expected 2 brightness write attempts and value 55, got writes=%d brightness=%d", writes, st.Device.Settings.LEDBrightness)
	}
}

// TestStudioService_SnapshotPreservesHardwareZeroStandbySleep 验证硬件读回 0（禁用）待机/休眠时长时快照不被配置旧值覆盖。
func TestStudioService_SnapshotPreservesHardwareZeroStandbySleep(t *testing.T) {
	svc, _ := newTestStudioService(t)
	ctx := context.Background()
	if err := svc.au05Mgr.SetStandbySeconds(ctx, 0); err != nil {
		t.Fatalf("SetStandbySeconds(0): %v", err)
	}
	if err := svc.au05Mgr.SetSleepSeconds(ctx, 0); err != nil {
		t.Fatalf("SetSleepSeconds(0): %v", err)
	}
	st := svc.GetSnapshot()
	if st.Device.Settings.StandbySec != 0 || st.Device.Settings.SleepSec != 0 {
		t.Fatalf("expected snapshot to preserve hardware 0 standby/sleep, got standby=%d sleep=%d",
			st.Device.Settings.StandbySec, st.Device.Settings.SleepSec)
	}
}

// TestStudioService_Layer1K2TargetOverrideAndPreviewRegression 复现切换层 K2 由 Codex 改为跟随当前目标/Antigravity 后预览与双击均不再残留 Codex。
func TestStudioService_Layer1K2TargetOverrideAndPreviewRegression(t *testing.T) {
	svc, mockExec := newTestStudioService(t)
	mockExec.Frontmost = macos.FrontmostApp{BundleID: "com.google.antigravity", Name: "Antigravity"}
	svc.targetMgr.HandleFrontmostApp(mockExec.Frontmost)

	st, err := svc.SetLayer(1)
	if err != nil {
		t.Fatalf("SetLayer(1): %v", err)
	}

	// 1. Edit K2 to set Double="approve" while TargetOverride="codex".
	l1 := st.Layers[1]
	l1.Keys[1].Double = "approve"
	l1.Keys[1].TargetOverride = "codex"
	st, err = svc.UpdateLayerKeymap(l1)
	if err != nil {
		t.Fatalf("UpdateLayerKeymap step 1: %v", err)
	}
	if got := st.Layers[1].Keys[1].DoubleTarget; got != "" {
		t.Fatalf("expected DoubleTarget cleared (inherits ShortTarget), got %q", got)
	}

	// 2. Simulate legacy corrupted state with stale DoubleTarget="codex", then change to send + follow active ("").
	l1 = st.Layers[1]
	l1.Keys[1].Short = "send"
	l1.Keys[1].Double = "approve"
	l1.Keys[1].TargetOverride = ""
	l1.Keys[1].DoubleTarget = "codex"
	st, err = svc.UpdateLayerKeymap(l1)
	if err != nil {
		t.Fatalf("UpdateLayerKeymap step 2: %v", err)
	}
	if st.Layers[1].Keys[1].DoubleTarget != "" {
		t.Fatalf("expected stale DoubleTarget cleared on save, got %q", st.Layers[1].Keys[1].DoubleTarget)
	}
	if st.KeyPreviews[1].Label != "发送" {
		t.Fatalf("expected stale Codex preview healed to 发送, got %+v", st.KeyPreviews[1])
	}

	svc.ClearActivities()
	stShort, err := svc.SimulateInput(int(au05.ControlKey2), "short_press")
	if err != nil || len(stShort.Activities) == 0 || stShort.Activities[0].TargetID != "antigravity" {
		t.Fatalf("expected K2 short_press to target active antigravity, err=%v acts=%+v", err, stShort.Activities)
	}
	svc.ClearActivities()
	stDbl, err := svc.SimulateInput(int(au05.ControlKey2), "double_press")
	if err != nil || len(stDbl.Activities) == 0 || stDbl.Activities[0].TargetID != "antigravity" {
		t.Fatalf("expected K2 double_press to target active antigravity (never codex), err=%v acts=%+v", err, stDbl.Activities)
	}

	// 3. Change TargetOverride to "antigravity" (even with stale DoubleTarget="codex" in payload) -> both target antigravity.
	l1 = st.Layers[1]
	l1.Keys[1].TargetOverride = "antigravity"
	l1.Keys[1].DoubleTarget = "codex"
	st, err = svc.UpdateLayerKeymap(l1)
	if err != nil {
		t.Fatalf("UpdateLayerKeymap step 3: %v", err)
	}
	svc.ClearActivities()
	stShort2, err := svc.SimulateInput(int(au05.ControlKey2), "short_press")
	if err != nil || len(stShort2.Activities) == 0 || stShort2.Activities[0].TargetID != "antigravity" {
		t.Fatalf("expected K2 short_press to target antigravity, err=%v acts=%+v", err, stShort2.Activities)
	}
	svc.ClearActivities()
	stDbl2, err := svc.SimulateInput(int(au05.ControlKey2), "double_press")
	if err != nil || len(stDbl2.Activities) == 0 || stDbl2.Activities[0].TargetID != "antigravity" {
		t.Fatalf("expected K2 double_press to target antigravity, err=%v acts=%+v", err, stDbl2.Activities)
	}
}

// TestStudioService_HUDPositionPreviewAndRichPayloads 验证 HUD 位置配置、预览接口、目标锁定与切层富 HUD 载荷派发。
func TestStudioService_HUDPositionPreviewAndRichPayloads(t *testing.T) {
	svc, _ := newTestStudioService(t)
	handler := NewHTTPBridgeHandler(svc)

	// 1. 默认 HUD 位置为 notch，SetHUDPosition 支持合法值持久化与非法值回退。
	if got := svc.GetSnapshot().HUDPosition; got != config.HUDPositionNotch {
		t.Fatalf("expected default HUDPosition=%q, got %q", config.HUDPositionNotch, got)
	}
	st, err := svc.SetHUDPosition(config.HUDPositionBottom)
	if err != nil || st.HUDPosition != config.HUDPositionBottom {
		t.Fatalf("SetHUDPosition(bottom): err=%v got=%q", err, st.HUDPosition)
	}
	st, err = svc.SetHUDPosition("unknown-pos")
	if err != nil || st.HUDPosition != config.HUDPositionNotch {
		t.Fatalf("SetHUDPosition(unknown): err=%v got=%q", err, st.HUDPosition)
	}

	// 2. HTTP Bridge POST /api/hud-position 同时兼容 position 与 hudPosition 字段。
	recTop := httptest.NewRecorder()
	reqTop := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/hud-position", bytes.NewBufferString(`{"position":"top"}`))
	reqTop.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recTop, reqTop)
	if recTop.Code != http.StatusOK {
		t.Fatalf("POST /api/hud-position (position=top) status=%d body=%s", recTop.Code, recTop.Body.String())
	}
	if got := svc.GetSnapshot().HUDPosition; got != config.HUDPositionTop {
		t.Fatalf("expected HUDPosition=top, got %q", got)
	}

	recBottom := httptest.NewRecorder()
	reqBottom := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/hud-position", bytes.NewBufferString(`{"hudPosition":"bottom"}`))
	reqBottom.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recBottom, reqBottom)
	if recBottom.Code != http.StatusOK {
		t.Fatalf("POST /api/hud-position (hudPosition=bottom) status=%d body=%s", recBottom.Code, recBottom.Body.String())
	}
	if got := svc.GetSnapshot().HUDPosition; got != config.HUDPositionBottom {
		t.Fatalf("expected HUDPosition=bottom, got %q", got)
	}

	// 3. 注册富 HUD 与旧版 HUD 回调，验证 UI 切层单次触发且字段完整。
	if _, err := svc.SetReducedMotion(true); err != nil {
		t.Fatalf("SetReducedMotion(true): %v", err)
	}
	var mu sync.Mutex
	var richEvents []macos.HUDPayload
	var legacyEvents []string
	SetRichHUDFeedbackCallback(svc, func(p macos.HUDPayload) {
		mu.Lock()
		richEvents = append(richEvents, p)
		mu.Unlock()
	})
	SetHUDFeedbackCallback(svc, func(title, body string) {
		mu.Lock()
		legacyEvents = append(legacyEvents, title+": "+body)
		mu.Unlock()
	})
	popEvents := func() ([]macos.HUDPayload, []string) {
		mu.Lock()
		defer mu.Unlock()
		r := append([]macos.HUDPayload(nil), richEvents...)
		l := append([]string(nil), legacyEvents...)
		richEvents = nil
		legacyEvents = nil
		return r, l
	}

	if _, err := svc.SetLayer(1); err != nil {
		t.Fatalf("SetLayer(1): %v", err)
	}
	rich, legacy := popEvents()
	if len(rich) != 1 || len(legacy) != 1 {
		t.Fatalf("expected exactly 1 rich and 1 legacy HUD on SetLayer(1), got rich=%d legacy=%d", len(rich), len(legacy))
	}
	gotLayer := rich[0]
	if gotLayer.Title == "" || gotLayer.Subtitle == "" || gotLayer.Badge != "2/3" ||
		gotLayer.StepIndex != 1 || gotLayer.StepCount != 3 ||
		gotLayer.Position != macos.HUDPositionBottom || !gotLayer.ReducedMotion || gotLayer.AccentHex != "#FF8C1A" {
		t.Fatalf("unexpected rich layer HUD payload: %+v", gotLayer)
	}

	// 4. 验证 SetLockedTarget 与 CycleTarget 产出结构化锁定目标富 HUD。
	if _, err := svc.SetLockedTarget("codex"); err != nil {
		t.Fatalf("SetLockedTarget(codex): %v", err)
	}
	rich, legacy = popEvents()
	if len(rich) != 1 || len(legacy) != 1 {
		t.Fatalf("expected 1 rich and 1 legacy HUD on SetLockedTarget, got rich=%d legacy=%d", len(rich), len(legacy))
	}
	if rich[0].Title != "Codex" || rich[0].Subtitle != "已锁定控制目标" || rich[0].Badge != "已锁定" ||
		rich[0].Position != macos.HUDPositionBottom || !rich[0].ReducedMotion {
		t.Fatalf("unexpected SetLockedTarget rich HUD payload: %+v", rich[0])
	}

	if _, err := svc.CycleTarget(1); err != nil {
		t.Fatalf("CycleTarget(1): %v", err)
	}
	rich, legacy = popEvents()
	if len(rich) != 1 || len(legacy) != 1 {
		t.Fatalf("expected 1 rich and 1 legacy HUD on CycleTarget, got rich=%d legacy=%d", len(rich), len(legacy))
	}
	if rich[0].Title == "" || rich[0].Subtitle != "已锁定控制目标" || rich[0].Badge != "已锁定" {
		t.Fatalf("unexpected CycleTarget rich HUD payload: %+v", rich[0])
	}

	// 5. 关闭 ShowHUD 后切层不触发，但 PreviewHUD 与 POST /api/hud/preview 仍强制触发预览。
	if _, err := svc.SetShowHUD(false); err != nil {
		t.Fatalf("SetShowHUD(false): %v", err)
	}
	if _, err := svc.SetLayer(2); err != nil {
		t.Fatalf("SetLayer(2): %v", err)
	}
	rich, legacy = popEvents()
	if len(rich) != 0 || len(legacy) != 0 {
		t.Fatalf("expected no HUD when ShowHUD=false, got rich=%d legacy=%d", len(rich), len(legacy))
	}

	if _, err := svc.PreviewHUD(); err != nil {
		t.Fatalf("PreviewHUD: %v", err)
	}
	rich, legacy = popEvents()
	if len(rich) != 1 || len(legacy) != 0 {
		t.Fatalf("expected 1 rich preview HUD and 0 legacy HUD, got rich=%d legacy=%d", len(rich), len(legacy))
	}
	if rich[0].Badge != "3/3" || rich[0].StepIndex != 2 || rich[0].StepCount != 3 ||
		rich[0].Position != macos.HUDPositionBottom || !rich[0].ReducedMotion {
		t.Fatalf("unexpected PreviewHUD payload: %+v", rich[0])
	}

	recPrev := httptest.NewRecorder()
	reqPrev := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/hud/preview", bytes.NewBufferString(`{}`))
	reqPrev.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recPrev, reqPrev)
	if recPrev.Code != http.StatusOK {
		t.Fatalf("POST /api/hud/preview status=%d body=%s", recPrev.Code, recPrev.Body.String())
	}
	rich, _ = popEvents()
	if len(rich) != 1 || rich[0].StepIndex != 2 || rich[0].Position != macos.HUDPositionBottom {
		t.Fatalf("unexpected HTTP /api/hud/preview payload: %+v", rich)
	}
}

func TestStudioService_PTTJumpToTargetAppPersistenceAndNoJump(t *testing.T) {
	svc, mockExec := newTestStudioService(t)
	handler := NewHTTPBridgeHandler(svc)

	// 1. Default JumpToTargetApp is false.
	snap := svc.GetSnapshot()
	if snap.PTT.JumpToTargetApp {
		t.Fatal("expected default PTT.JumpToTargetApp == false")
	}

	// 2. UpdatePTTConfig persists true -> false.
	ptt := snap.PTT
	ptt.ReleaseDelayMs = 0
	ptt.JumpToTargetApp = true
	st, err := svc.UpdatePTTConfig(ptt)
	if err != nil || !st.PTT.JumpToTargetApp {
		t.Fatalf("UpdatePTTConfig(true): err=%v got=%v", err, st.PTT.JumpToTargetApp)
	}
	ptt.JumpToTargetApp = false
	st, err = svc.UpdatePTTConfig(ptt)
	if err != nil || st.PTT.JumpToTargetApp {
		t.Fatalf("UpdatePTTConfig(false): err=%v got=%v", err, st.PTT.JumpToTargetApp)
	}

	// 3. HTTP POST /api/ptt persists jumpToTargetApp: false -> true -> false.
	for _, want := range []bool{true, false} {
		payload := `{"enabled":true,"triggerKeys":["right_opt"],"jumpToTargetApp":false,"autoFocusInput":true,"releaseDelayMs":0,"maxHoldSec":60}`
		if want {
			payload = `{"enabled":true,"triggerKeys":["right_opt"],"jumpToTargetApp":true,"autoFocusInput":true,"releaseDelayMs":0,"maxHoldSec":60}`
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/ptt", bytes.NewBufferString(payload))
		req.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/ptt (jumpToTargetApp=%v) status=%d body=%s", want, rec.Code, rec.Body.String())
		}
		var updated StudioState
		if err := json.NewDecoder(rec.Body).Decode(&updated); err != nil {
			t.Fatalf("decode /api/ptt: %v", err)
		}
		if updated.PTT.JumpToTargetApp != want {
			t.Fatalf("expected jumpToTargetApp=%v after POST /api/ptt, got %v", want, updated.PTT.JumpToTargetApp)
		}
	}

	// 4. UpdateLayerKeymap clears stale target overrides on push_to_talk slots.
	l0 := svc.GetSnapshot().Layers[0]
	l0.Keys[0].Mode = config.KeyModePushToTalk
	l0.Keys[0].TargetOverride = "antigravity"
	l0.Keys[0].DoubleTarget = "codex"
	st, err = svc.UpdateLayerKeymap(l0)
	if err != nil {
		t.Fatalf("UpdateLayerKeymap(PTT slot): %v", err)
	}
	if k0 := st.Layers[0].Keys[0]; k0.TargetOverride != "" || k0.DoubleTarget != "" {
		t.Fatalf("expected stale targets cleared on push_to_talk key slot, got %+v", k0)
	}

	// 5. SimulateKeyHold on K1 under RoutingLocked with Chrome frontmost does NOT call ActivateApp when jumpToTargetApp=false.
	if _, err := svc.SetLockedTarget("antigravity"); err != nil {
		t.Fatalf("SetLockedTarget(antigravity): %v", err)
	}
	mockExec.SetFrontmost(macos.FrontmostApp{BundleID: "com.google.Chrome", Name: "Google Chrome"})
	mockExec.ResetCalls()
	downSt, err := svc.SimulateKeyHold(int(au05.ControlKey1), true)
	if err != nil || !downSt.PTTActive {
		t.Fatalf("SimulateKeyHold down failed: err=%v active=%v", err, downSt.PTTActive)
	}
	upSt, err := svc.SimulateKeyHold(int(au05.ControlKey1), false)
	if err != nil || upSt.PTTActive {
		t.Fatalf("SimulateKeyHold up failed: err=%v active=%v", err, upSt.PTTActive)
	}
	for _, c := range mockExec.RecordedCalls() {
		if c.Method == "ActivateApp" || c.Method == "FocusInputBox" {
			t.Fatalf("SimulateKeyHold with jumpToTargetApp=false must NOT call %s; calls=%+v", c.Method, mockExec.RecordedCalls())
		}
	}
}

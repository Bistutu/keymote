import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { MockBridge } from "../src/lib/mockBridge.ts";
import { BUILTIN_KEYMAP_PRESETS, createDefaultLayers, createInitialMockState, createPresetLayers } from "../src/lib/mockData.ts";
import { MODE_TEMPLATES, createLayerFromTemplate, duplicateLayer } from "../src/lib/layerTemplates.ts";
import {
  LAYER_SWITCH_OPTIONS,
  applyLayerSwitchModeClient,
  buildSmartScenarios,
  captureShortcutFromKeyEvent,
  describeKnobRotaryMode,
  describeLayerSwitchHint,
  detectLayerSwitchMode,
  formatCleanStatusDetail,
  formatCompactDeviceBadge,
  formatDeviceStatusPill,
  formatHumanActivity,
  formatLayerShortName,
  formatShortcutGlyphs,
  formatSidebarBattery,
  formatTriggerKeys,
  formatVirtualPreview,
  getPresetShortName,
  getPresetTagline,
  getTimeGreeting,
  resolveKeyPreviewClient,
  resolveLayerPreviews,
  resolveUsageStats,
  shouldApplyRevision,
  shouldShowReadinessStrip,
} from "../src/lib/studioHelpers.ts";
import { getStatusMeta, type ActivityEntry, type DeviceInfo, type LayerConfig, type PTTConfig } from "../src/types/studio.ts";

const defaultPTT: PTTConfig = {
  enabled: true,
  triggerKeys: ["right_opt"],
  jumpToTargetApp: false,
  autoFocusInput: true,
  autoSendOnRelease: false,
  autoSendDelayMs: 260,
  releaseDelayMs: 320,
  inputSourceSettleMs: 35,
  micWarmupEnabled: true,
  autoSelectAU05Mic: false,
  switchInputSource: false,
  inputSourceId: "com.bytedance.inputmethod.doubaoime",
  maxHoldSec: 60,
};

const baseDevice: DeviceInfo = {
  transportMode: "auto",
  connected: true,
  bodyOnline: true,
  vid: "0xFFF1",
  pid: "0x00DD",
  product: "Ulanzi AU05",
  firmwareVersion: "1.0.2",
  hardwareVersion: "1.0",
  serialNumber: "AU05-001",
  batteryLevel: 85,
  charging: false,
  settings: {
    standbySec: 300,
    sleepSec: 3600,
    micNoiseReduction: 1,
    ledMode: "working",
    ledBrightness: 80,
  },
  pressedControls: [],
};

describe("studioHelpers", () => {
  it("formats trigger keys cleanly with default fallback", () => {
    assert.equal(formatTriggerKeys(["right_opt"]), "右 Option");
    assert.equal(formatTriggerKeys(["left_cmd", "fn"]), "左 Cmd + Fn / Globe");
    assert.equal(formatTriggerKeys([]), "右 Option");
  });

  it("formats device status pill and sidebar battery without negative battery bugs", () => {
    assert.equal(formatDeviceStatusPill(baseDevice), "实机在线 · 85%");
    assert.equal(formatSidebarBattery(baseDevice), "85%");

    const sleeping: DeviceInfo = { ...baseDevice, bodyOnline: false, batteryLevel: -1 };
    assert.equal(formatDeviceStatusPill(sleeping), "休眠中 · 按任意键唤醒");
    assert.equal(formatSidebarBattery(sleeping), "休眠中");

    const virtualDev: DeviceInfo = { ...baseDevice, transportMode: "virtual", batteryLevel: 92 };
    assert.equal(formatDeviceStatusPill(virtualDev), "模拟模式 · 92%");
    assert.equal(formatSidebarBattery(virtualDev), "模拟 92%");

    const disconnected: DeviceInfo = { ...baseDevice, connected: false, connectionHint: "未检测到 AU05" };
    assert.equal(formatDeviceStatusPill(disconnected), "未检测到 AU05");
    assert.equal(formatSidebarBattery(disconnected), "未连接");
    assert.equal(formatCompactDeviceBadge(baseDevice), "在线 85%");
    assert.equal(formatCompactDeviceBadge(sleeping), "休眠中");
    assert.equal(formatCompactDeviceBadge(virtualDev), "模拟 92%");
    assert.equal(formatCompactDeviceBadge(disconnected), "未连接");
  });

  it("resolves context-smart key previews across idle, running, waiting_approval, and PTT active", () => {
    const pttSlot = { label: "按住说话", mode: "push_to_talk" as const, short: "voice_toggle" as const, long: "dictation" as const };
    const idlePtt = resolveKeyPreviewClient(pttSlot, "idle", defaultPTT, false);
    assert.equal(idlePtt.label, "按住说话");
    assert.equal(idlePtt.tone, "accent");
    assert.match(idlePtt.sublabel ?? "", /右 Option/);
    assert.match(idlePtt.sublabel ?? "", /当前输入框/);

    const jumpPtt = resolveKeyPreviewClient(pttSlot, "idle", { ...defaultPTT, jumpToTargetApp: true }, false);
    assert.match(jumpPtt.sublabel ?? "", /跳转目标/);

    const activePtt = resolveKeyPreviewClient(pttSlot, "idle", defaultPTT, true);
    assert.equal(activePtt.label, "正在录音...");
    assert.equal(activePtt.tone, "success");

    const confirmSlot = {
      label: "确认/发送",
      mode: "tap_hold" as const,
      short: "smart_confirm" as const,
      double: "smart_cancel" as const,
      long: "new_chat" as const,
    };
    const idleConfirm = resolveKeyPreviewClient(confirmSlot, "idle", defaultPTT, false);
    assert.equal(idleConfirm.label, "发送消息");
    assert.equal(idleConfirm.sublabel, "双击取消");
    const approvePreview = resolveKeyPreviewClient(confirmSlot, "waiting_approval", defaultPTT, false);
    assert.equal(approvePreview.label, "批准操作");
    assert.equal(approvePreview.sublabel, "双击拒绝");
    assert.equal(approvePreview.actionId, "approve");
    assert.equal(approvePreview.tone, "warning");

    const appendSlot = {
      label: "确认 / 发送",
      mode: "tap_hold" as const,
      short: "smart_confirm" as const,
      double: "append_send" as const,
      long: "focus" as const,
    };
    const idleAppend = resolveKeyPreviewClient(appendSlot, "idle", defaultPTT, false);
    assert.equal(idleAppend.label, "发送消息");
    assert.equal(idleAppend.sublabel, "双击追加");
    assert.equal(idleAppend.actionId, "send");
    const approveAppend = resolveKeyPreviewClient(appendSlot, "waiting_approval", defaultPTT, false);
    assert.equal(approveAppend.label, "批准操作");
    assert.equal(approveAppend.sublabel, "双击追加");
    assert.equal(approveAppend.actionId, "approve");
    assert.equal(approveAppend.tone, "warning");

    const cancelSlot = { label: "停止/取消", mode: "tap_hold" as const, short: "smart_cancel" as const, long: "new_chat" as const };
    assert.equal(resolveKeyPreviewClient(cancelSlot, "idle", defaultPTT, false).actionId, "stop");
    assert.equal(resolveKeyPreviewClient(cancelSlot, "running", defaultPTT, false).actionId, "stop");
    const rejectPreview = resolveKeyPreviewClient(cancelSlot, "waiting_approval", defaultPTT, false);
    assert.equal(rejectPreview.actionId, "reject");
    assert.equal(rejectPreview.tone, "danger");

    const modeSlot = {
      label: "切换模式",
      mode: "tap_hold" as const,
      short: "next_layer" as const,
      double: "prev_layer" as const,
      long: "new_chat" as const,
    };
    const modePreview = resolveKeyPreviewClient(modeSlot, "idle", defaultPTT, false);
    assert.equal(modePreview.label, "切换模式");
    assert.equal(modePreview.sublabel, "双击 上一模式");
  });

  it("resolves all 3 layer key previews in order", () => {
    const layer: LayerConfig = {
      index: 0,
      name: "Layer 1: 活跃 Agent",
      subtitle: "默认层",
      keys: [
        { label: "按住说话", mode: "push_to_talk", short: "voice_toggle", long: "dictation" },
        { label: "确认", mode: "tap_hold", short: "smart_confirm", long: "focus" },
        { label: "取消", mode: "tap_hold", short: "smart_cancel", long: "new_chat" },
      ],
      knob: { cw: "scroll_down", ccw: "scroll_up", press: "focus", longPress: "next_layer" },
    };
    const previews = resolveLayerPreviews(layer, "waiting_approval", defaultPTT, false);
    assert.equal(previews.length, 3);
    assert.deepEqual(
      previews.map((p) => p.actionId),
      ["push_to_talk", "approve", "reject"]
    );
  });

  it("computes guided readiness strip visibility accurately", () => {
    assert.equal(
      shouldShowReadinessStrip({
        onboardingDismissed: false,
        permissions: { accessibility: false },
        device: { connected: true, transportMode: "auto" },
      }),
      true
    );
    assert.equal(
      shouldShowReadinessStrip({
        onboardingDismissed: false,
        permissions: { accessibility: true },
        device: { connected: false, transportMode: "auto" },
      }),
      true
    );
    assert.equal(
      shouldShowReadinessStrip({
        onboardingDismissed: false,
        permissions: { accessibility: true },
        device: { connected: false, transportMode: "virtual" },
      }),
      false
    );
    assert.equal(
      shouldShowReadinessStrip({
        onboardingDismissed: true,
        permissions: { accessibility: false },
        device: { connected: false, transportMode: "auto" },
      }),
      false
    );
  });

  it("formats raw technical activity entries into clean human-readable copy", () => {
    const pttStop: ActivityEntry = {
      id: "a1",
      timestamp: "2026-12-25T04:54:11.000Z",
      source: "simulator",
      control: "key1",
      gesture: "ptt_stop",
      layerIndex: 0,
      targetId: "antigravity",
      targetName: "Antigravity",
      actionId: "push_to_talk",
      actionLabel: "按住说话 (豆包 PTT)",
      ok: true,
      message: "按住说话结束 (right_opt · 384ms)",
    };
    const resStop = formatHumanActivity(pttStop);
    assert.equal(resStop.target, "Antigravity");
    assert.equal(resStop.controlTag, "K1");
    assert.equal(resStop.summary, "按住说话 (0.4s)");
    assert.match(resStop.rawDetail, /key1 · ptt_stop/);

    const pttStart: ActivityEntry = {
      ...pttStop,
      id: "a2",
      gesture: "ptt_start",
      message: "按住说话开始 (right_opt · 聚焦:ax_focused)",
    };
    const resStart = formatHumanActivity(pttStart);
    assert.equal(resStart.summary, "开始按住说话 · 已定位输入框");

    const approve: ActivityEntry = {
      id: "a3",
      timestamp: "2026-12-25T04:55:00.000Z",
      source: "simulator",
      control: "Key 2",
      gesture: "短按",
      layerIndex: 0,
      targetId: "antigravity",
      targetName: "Antigravity",
      actionId: "approve",
      actionLabel: "批准工具/权限",
      ok: true,
      message: "已批准",
    };
    const resApprove = formatHumanActivity(approve);
    assert.equal(resApprove.controlTag, "K2");
    assert.match(resApprove.summary, /批准/);
  });

  it("guards revision monotonicity and falls back safely on unknown agent status", () => {
    assert.equal(shouldApplyRevision(undefined, 1), true);
    assert.equal(shouldApplyRevision(5, undefined), true);
    assert.equal(shouldApplyRevision(5, 5), true);
    assert.equal(shouldApplyRevision(5, 6), true);
    assert.equal(shouldApplyRevision(5, 4), false);

    assert.equal(getStatusMeta("running").label, "运行中");
    assert.equal(getStatusMeta("unknown_future_status").label, "空闲待命");
    assert.equal(getStatusMeta(undefined).label, "空闲待命");
  });

  it("formats virtual hardware preview feedback cleanly without raw codes", () => {
    const ptt = formatVirtualPreview({
      kind: "ptt_hold",
      label: "按住说话",
      targetName: "Antigravity",
      triggerKeys: ["right_opt"],
      jumpToTargetApp: false,
    });
    assert.equal(ptt, "预览 · 当前输入框（右 Option）");
    assert.ok(ptt.length <= 24, `expected concise ptt preview, got (${ptt.length}): ${ptt}`);

    const pttJump = formatVirtualPreview({
      kind: "ptt_hold",
      label: "按住说话",
      targetName: "Antigravity",
      triggerKeys: ["right_opt"],
      jumpToTargetApp: true,
    });
    assert.equal(pttJump, "预览 · 跳至Antigravity（右 Option）");

    const pttJumpNoTarget = formatVirtualPreview({
      kind: "ptt_hold",
      label: "按住说话",
      triggerKeys: ["right_opt"],
      jumpToTargetApp: true,
    });
    assert.equal(pttJumpNoTarget, "预览 · 按住豆包语音（右 Option）");

    const keyShort = formatVirtualPreview({
      kind: "key_short",
      label: "发送消息",
      targetName: "Antigravity",
    });
    assert.equal(keyShort, "预览 · 短按 → 发送消息");
    assert.ok(keyShort.length <= 18, `expected concise key_short preview, got (${keyShort.length}): ${keyShort}`);

    const knobCw = formatVirtualPreview({
      kind: "knob_cw",
      label: "下滚",
    });
    assert.equal(knobCw, "预览 · 顺转 → 下滚");
    assert.ok(knobCw.length <= 18, `expected concise knob_cw preview, got (${knobCw.length}): ${knobCw}`);

    const knobDouble = formatVirtualPreview({
      kind: "knob_double",
      label: "下一会话",
      targetName: "Codex",
    });
    assert.equal(knobDouble, "预览 · 按两次旋钮 → 下一会话");
    assert.ok(knobDouble.length <= 20, `expected concise knob_double preview, got (${knobDouble.length}): ${knobDouble}`);

    const keyDouble = formatVirtualPreview({
      kind: "key_double",
      label: "追加发送",
      targetName: "Antigravity",
    });
    assert.equal(keyDouble, "预览 · 按两次 → 追加发送");
    assert.ok(keyDouble.length <= 20, `expected concise key_double preview, got (${keyDouble.length}): ${keyDouble}`);

    assert.equal(
      formatVirtualPreview({
        kind: "knob_double",
        label: "",
      }),
      "预览 · 旋钮双击已关闭"
    );
    assert.equal(
      formatVirtualPreview({
        kind: "key_double",
        label: "",
      }),
      "预览 · 按两次未启用"
    );
  });

  it("describes dynamic physical layer-switch hints from active layer bindings", () => {
    const baseLayer: LayerConfig = {
      index: 0,
      name: "助手层",
      subtitle: "",
      keys: [
        { mode: "push_to_talk", short: "push_to_talk", double: "next_layer", long: "next_layer", label: "语音" },
        { mode: "tap_hold", short: "smart_confirm", double: "none", long: "accept_all", label: "确认" },
        { mode: "tap_hold", short: "smart_cancel", double: "none", long: "new_chat", label: "取消" },
      ],
      knob: { cw: "scroll_down", ccw: "scroll_up", press: "focus_target", doublePress: "next_chat", longPress: "next_layer" },
    };

    assert.deepEqual(describeLayerSwitchHint(baseLayer), {
      label: "长按旋钮切模式",
      slot: "knob",
    });

    const knobDoubleLayer: LayerConfig = {
      ...baseLayer,
      knob: { ...baseLayer.knob, longPress: "toggle_follow_mode", doublePress: "next_layer" },
    };
    assert.deepEqual(describeLayerSwitchHint(knobDoubleLayer), {
      label: "按两次旋钮切模式",
      slot: "knob",
    });

    const key2DoubleLayer: LayerConfig = {
      ...baseLayer,
      knob: { ...baseLayer.knob, longPress: "toggle_follow_mode", doublePress: "none" },
      keys: [
        baseLayer.keys[0],
        { ...baseLayer.keys[1], double: "next_layer" },
        baseLayer.keys[2],
      ],
    };
    assert.deepEqual(describeLayerSwitchHint(key2DoubleLayer), {
      label: "按两次 K2 切模式",
      slot: "key1",
    });

    const k3ModeLayer: LayerConfig = {
      index: 0,
      id: "scroll-mode",
      name: "对话滚动",
      subtitle: "",
      keys: [
        { mode: "push_to_talk", short: "voice_toggle", double: "none", long: "dictation", label: "语音" },
        { mode: "tap_hold", short: "smart_confirm", double: "smart_cancel", long: "new_chat", label: "发送" },
        { mode: "tap_hold", short: "next_layer", double: "prev_layer", long: "new_chat", label: "切换模式" },
      ],
      knob: { cw: "scroll_down", ccw: "scroll_up", press: "focus", doublePress: "next_session", longPress: "next_layer" },
    };
    assert.deepEqual(describeLayerSwitchHint(k3ModeLayer), {
      label: "按 K3 切模式",
      slot: "key2",
    });

    assert.equal(formatLayerShortName(k3ModeLayer, 0), "对话滚动");
    assert.equal(formatLayerShortName({ ...k3ModeLayer, id: "active-agent", name: "活跃 Agent" }, 0), "助手");
    assert.equal(describeKnobRotaryMode(k3ModeLayer), "滚屏");
    assert.equal(
      describeKnobRotaryMode({ ...k3ModeLayer, knob: { ...k3ModeLayer.knob, cw: "next_session", ccw: "prev_session" } }),
      "上下会话"
    );
    assert.equal(
      describeKnobRotaryMode({ ...k3ModeLayer, knob: { ...k3ModeLayer.knob, cw: "cycle_target", ccw: "prev_target" } }),
      "切应用"
    );

    const k3Scenarios = buildSmartScenarios(k3ModeLayer);
    assert.deepEqual(
      k3Scenarios.map((s) => s.mapping),
      ["K2 单击批准 · 双击拒绝", "K2 单击发送 · 双击停止", "K2 单击发送 · 双击取消"]
    );
    const classicScenarios = buildSmartScenarios(baseLayer);
    assert.deepEqual(
      classicScenarios.map((s) => s.mapping),
      ["K2 批准 · K3 拒绝", "K2 发送 · K3 停止", "K2 发送 · K3 取消"]
    );
    const defaultAppendScenarios = buildSmartScenarios(createDefaultLayers()[0]);
    assert.deepEqual(
      defaultAppendScenarios.map((s) => s.mapping),
      ["K2 批准 / 双击追加 · K3 拒绝", "K2 发送 / 双击追加 · K3 停止", "K2 发送 / 双击追加 · K3 取消"]
    );
    const readingScenarios = buildSmartScenarios(createPresetLayers("deep_reading_focus")[0]);
    assert.deepEqual(
      readingScenarios.map((s) => s.mapping),
      ["K2 单击批准 · 双击追加", "K2 单击发送 · 双击追加", "K2 单击发送 · 双击追加"]
    );

    const unboundLayer: LayerConfig = {
      ...baseLayer,
      knob: { ...baseLayer.knob, longPress: "toggle_follow_mode", doublePress: "none" },
    };
    assert.deepEqual(describeLayerSwitchHint(unboundLayer), {
      label: "菜单栏切模式",
      slot: null,
    });
  });

  it("computes time-aware greeting, 24-hour usage histogram, and macOS shortcut glyphs", () => {
    assert.deepEqual(getTimeGreeting(new Date(2026, 11, 26, 8, 30)), {
      period: "morning",
      label: "早上好",
    });
    assert.deepEqual(getTimeGreeting(new Date(2026, 11, 26, 14, 15)), {
      period: "afternoon",
      label: "下午好",
    });
    assert.deepEqual(getTimeGreeting(new Date(2026, 11, 26, 22, 0)), {
      period: "evening",
      label: "晚上好",
    });

    const stats = resolveUsageStats({
      todayDate: "2026-12-26",
      todayTaps: 248,
      todayVoice: 64,
      totalActions: 1520,
      hourlyActivity: [0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 12, 0, 0, 0, 19],
    });
    assert.equal(stats.todayTaps, 248);
    assert.equal(stats.todayVoice, 64);
    assert.equal(stats.totalActions, 1520);
    assert.equal(stats.hourlyActivity.length, 24);
    assert.equal(stats.hourlyActivity[10], 12);
    assert.equal(stats.hourlyActivity[14], 19);
    assert.equal(stats.hourlyActivity[23], 0);

    const emptyStats = resolveUsageStats(undefined);
    assert.equal(emptyStats.todayTaps, 0);
    assert.equal(emptyStats.hourlyActivity.length, 24);

    assert.equal(formatShortcutGlyphs(["cmd", "shift", "o"]), "⌘ ⇧ O");
    assert.equal(formatShortcutGlyphs(["opt", "return"]), "⌥ ↩");
    assert.equal(formatShortcutGlyphs(["forwarddelete"]), "⌦");
    assert.equal(formatShortcutGlyphs([]), "—");
  });

  it("strips internal probe tags like (generic) from user-facing status subtitles", () => {
    assert.equal(
      formatCleanStatusDetail({ running: true, status: "running", statusDetail: "运行中 (generic)" }),
      "运行中 · 点击查看键位与 Hook 同步"
    );
    assert.equal(
      formatCleanStatusDetail({ running: false, status: "offline", statusDetail: "未检测到运行实例 (process)" }),
      "未运行 · 点击查看键位与 Hook 同步"
    );
    assert.equal(
      formatCleanStatusDetail({ running: true, status: "done", statusDetail: "上次任务已完成 (HTTP Hook)" }),
      "上次任务已完成"
    );
    assert.equal(
      formatCleanStatusDetail({ running: true, status: "waiting_approval", statusDetail: "等待批准命令: npm run build" }),
      "等待批准命令: npm run build"
    );
  });

  it("captures canonical macOS shortcuts cleanly from KeyboardEvents", () => {
    assert.deepEqual(
      captureShortcutFromKeyEvent({ key: "Meta", code: "MetaLeft", metaKey: true }),
      { kind: "ignore" }
    );
    assert.deepEqual(
      captureShortcutFromKeyEvent({ key: "Escape", code: "Escape" }),
      { kind: "cancel" }
    );
    assert.deepEqual(
      captureShortcutFromKeyEvent({ key: "Escape", code: "Escape", shiftKey: true }),
      { kind: "recorded", keys: ["shift", "escape"] }
    );
    assert.deepEqual(
      captureShortcutFromKeyEvent({ key: "‘", code: "BracketRight", metaKey: true, altKey: true }),
      { kind: "recorded", keys: ["cmd", "opt", "]"] }
    );
    assert.deepEqual(
      captureShortcutFromKeyEvent({ key: "ArrowDown", code: "ArrowDown", altKey: true }),
      { kind: "recorded", keys: ["opt", "down"] }
    );
    assert.deepEqual(
      captureShortcutFromKeyEvent({ key: "Enter", code: "Enter" }),
      { kind: "recorded", keys: ["return"] }
    );
    assert.deepEqual(
      captureShortcutFromKeyEvent({ key: "Delete", code: "Delete" }),
      { kind: "recorded", keys: ["forwarddelete"] }
    );
    assert.deepEqual(
      captureShortcutFromKeyEvent({ key: "a", code: "KeyA" }),
      { kind: "ignore" }
    );
  });

  it("preserves classic_three_layer default with append_send and exposes all 8 curated built-in presets", () => {
    const initial = createInitialMockState();
    assert.equal(initial.keymapPreset, "classic_three_layer");
    assert.equal(BUILTIN_KEYMAP_PRESETS.length, 8);
    assert.deepEqual(
      BUILTIN_KEYMAP_PRESETS.map((p) => p.id),
      [
        "classic_three_layer",
        "k3_mode_switch",
        "k3_dual_mode",
        "vibe_coding_review",
        "voice_dictation_first",
        "multi_agent_commander",
        "deep_reading_focus",
        "terminal_workflow",
      ]
    );
    assert.equal(BUILTIN_KEYMAP_PRESETS[0]?.id, "classic_three_layer");
    assert.equal(BUILTIN_KEYMAP_PRESETS[0]?.isDefault, true);
    const defaultLayers = createDefaultLayers();
    assert.equal(defaultLayers.length, 3);
    assert.equal(defaultLayers[0]?.keys[1]?.double, "append_send");
    assert.equal(describeLayerSwitchHint(defaultLayers[0]).label, "长按旋钮切模式");
    assert.equal(describeLayerSwitchHint(createPresetLayers("k3_mode_switch")[0]).label, "按 K3 切模式");
    assert.equal(createPresetLayers("k3_dual_mode").length, 2);
    assert.equal(createPresetLayers("vibe_coding_review").length, 2);
    assert.equal(createPresetLayers("voice_dictation_first").length, 2);
    assert.equal(createPresetLayers("multi_agent_commander").length, 2);

    const readingLayers = createPresetLayers("deep_reading_focus");
    assert.equal(readingLayers.length, 2);
    assert.equal(readingLayers[0]?.id, "deep-read");
    assert.equal(readingLayers[1]?.id, "read-jump");
    assert.equal(readingLayers[0]?.keys[1]?.double, "append_send");
    assert.equal(readingLayers[1]?.keys[1]?.double, "append_send");

    const terminalLayers = createPresetLayers("terminal_workflow");
    assert.equal(terminalLayers.length, 2);
    assert.equal(terminalLayers[0]?.id, "term-debug");
    assert.equal(terminalLayers[1]?.id, "term-sessions");
    assert.equal(terminalLayers[0]?.keys[1]?.double, "append_send");
    assert.equal(terminalLayers[0]?.knob.press, "toggle_terminal");
    assert.equal(terminalLayers[1]?.keys[1]?.double, "append_send");

    for (const preset of BUILTIN_KEYMAP_PRESETS) {
      assert.ok(getPresetShortName(preset).length > 0 && getPresetShortName(preset).length <= 8);
      assert.ok(getPresetTagline(preset).length > 0);
    }
  });

  it("defaults PTT jumpToTargetApp to false and preserves toggle & export/import via MockBridge", async () => {
    const initial = createInitialMockState();
    assert.equal(initial.ptt.jumpToTargetApp, false);

    const bridge = new MockBridge();
    const first = await bridge.getState();
    assert.equal(first.ptt.jumpToTargetApp, false);

    const enabled = await bridge.updatePTTConfig({ ...first.ptt, jumpToTargetApp: true });
    assert.equal(enabled.ptt.jumpToTargetApp, true);
    assert.equal((await bridge.getState()).ptt.jumpToTargetApp, true);

    const { jumpToTargetApp: _j, ...omittedJump } = enabled.ptt;
    const preserved = await bridge.updatePTTConfig(omittedJump as PTTConfig);
    assert.equal(preserved.ptt.jumpToTargetApp, true);

    const exported = await bridge.exportConfig();
    const parsed = JSON.parse(exported) as { config: { ptt: { jumpToTargetApp?: boolean } } };
    assert.equal(parsed.config.ptt.jumpToTargetApp, true);

    const importedBridge = new MockBridge();
    assert.equal((await importedBridge.getState()).ptt.jumpToTargetApp, false);
    const imported = await importedBridge.importConfig(exported);
    assert.equal(imported.ptt.jumpToTargetApp, true);

    const disabled = await bridge.updatePTTConfig({ ...preserved.ptt, jumpToTargetApp: false });
    assert.equal(disabled.ptt.jumpToTargetApp, false);
    assert.equal((await bridge.getState()).ptt.jumpToTargetApp, false);

    const legacyJson = JSON.stringify({
      config: { ptt: { ...omittedJump } },
    });
    const legacyImported = await importedBridge.importConfig(legacyJson);
    assert.equal(legacyImported.ptt.jumpToTargetApp, false);
  });

  it("exposes PTT timing defaults and preserves explicit zero via MockBridge.updatePTTConfig", async () => {
    const initial = createInitialMockState();
    assert.equal(initial.ptt.releaseDelayMs, 320);
    assert.equal(initial.ptt.inputSourceSettleMs, 35);
    assert.equal(initial.ptt.autoSendDelayMs, 260);
    assert.equal(initial.ptt.micWarmupEnabled, true);
    assert.equal(initial.ptt.autoSelectAU05Mic, false);

    const bridge = new MockBridge();
    const first = await bridge.getState();
    assert.equal(first.ptt.releaseDelayMs, 320);
    assert.equal(first.ptt.inputSourceSettleMs, 35);
    assert.equal(first.ptt.micWarmupEnabled, true);
    assert.equal(first.ptt.autoSelectAU05Mic, false);

    const updated = await bridge.updatePTTConfig({
      ...first.ptt,
      releaseDelayMs: 650,
      autoSendDelayMs: 450,
      inputSourceSettleMs: 80,
      micWarmupEnabled: false,
      autoSelectAU05Mic: true,
    });
    assert.equal(updated.ptt.releaseDelayMs, 650);
    assert.equal(updated.ptt.autoSendDelayMs, 450);
    assert.equal(updated.ptt.inputSourceSettleMs, 80);
    assert.equal(updated.ptt.micWarmupEnabled, false);
    assert.equal(updated.ptt.autoSelectAU05Mic, true);

    const zeroed = await bridge.updatePTTConfig({
      ...updated.ptt,
      releaseDelayMs: 0,
      inputSourceSettleMs: 0,
    });
    assert.equal(zeroed.ptt.releaseDelayMs, 0);
    assert.equal(zeroed.ptt.inputSourceSettleMs, 0);
    assert.equal(zeroed.ptt.micWarmupEnabled, false);
    assert.equal(zeroed.ptt.autoSelectAU05Mic, true);

    const reloaded = await bridge.getState();
    assert.equal(reloaded.ptt.releaseDelayMs, 0);
    assert.equal(reloaded.ptt.inputSourceSettleMs, 0);
    assert.equal(reloaded.ptt.micWarmupEnabled, false);
    assert.equal(reloaded.ptt.autoSelectAU05Mic, true);

    const { releaseDelayMs: _r, inputSourceSettleMs: _s, micWarmupEnabled: _m, autoSelectAU05Mic: _a, ...legacyPtt } = reloaded.ptt;
    const preserved = await bridge.updatePTTConfig({ ...legacyPtt, autoSendDelayMs: 700 } as PTTConfig);
    assert.equal(preserved.ptt.releaseDelayMs, 0);
    assert.equal(preserved.ptt.inputSourceSettleMs, 0);
    assert.equal(preserved.ptt.micWarmupEnabled, false);
    assert.equal(preserved.ptt.autoSelectAU05Mic, true);
    assert.equal(preserved.ptt.autoSendDelayMs, 700);
  });

  it("initializes healthy AU05 audioInput and restores hijacked default via MockBridge.selectAU05AudioInput", async () => {
    const bridge = new MockBridge();
    const initial = await bridge.getState();
    assert.deepEqual(initial.audioInput, {
      hasInput: true,
      defaultName: "AU05",
      defaultTransport: "usb",
      au05Detected: true,
      au05IsDefault: true,
      au05DeviceName: "AU05",
      warmupActive: false,
    });

    const hijacked = bridge.setMockAudioInput({
      hasInput: true,
      defaultName: "UU远程虚拟音频设备",
      defaultTransport: "virtual",
      au05Detected: true,
      au05IsDefault: false,
      au05DeviceName: "AU05",
      warmupActive: true,
    });
    assert.equal(hijacked.audioInput?.au05IsDefault, false);
    assert.equal(hijacked.audioInput?.defaultName, "UU远程虚拟音频设备");

    const restored = await bridge.selectAU05AudioInput();
    assert.deepEqual(restored.audioInput, {
      hasInput: true,
      defaultName: "AU05",
      defaultTransport: "usb",
      au05Detected: true,
      au05IsDefault: true,
      au05DeviceName: "AU05",
      warmupActive: true,
    });
  });

  it("maps legacy layer IDs only when unedited so custom user renames display immediately", () => {
    const base: LayerConfig = createDefaultLayers()[0];
    assert.equal(formatLayerShortName(base, 0), "助手");
    assert.equal(formatLayerShortName({ ...base, name: "" }, 0), "助手");
    assert.equal(formatLayerShortName({ ...base, name: "助手" }, 0), "助手");
    assert.equal(formatLayerShortName({ ...base, name: "我的调试" }, 0), "我的调试");
    assert.equal(formatLayerShortName({ ...createDefaultLayers()[1], name: "双屏切换" }, 1), "双屏切换");
    assert.equal(formatLayerShortName({ ...createDefaultLayers()[2], name: "终端面板" }, 2), "终端面板");
    assert.equal(formatLayerShortName(base, 0), "助手");
    assert.equal(describeLayerSwitchHint(base, 1).label, "单模式 · 添加更多模式");

    // 剥离后端快照或历史重排叠加的多个 Layer N 前缀
    assert.equal(
      formatLayerShortName({ ...base, id: "custom-copy", name: "Layer 5: Layer 1: 活跃 Agent 副本" }, 4),
      "活跃 Agent 副本"
    );
    const prefixedSource: LayerConfig = { ...base, name: "Layer 1: 活跃 Agent" };
    const dupClean = duplicateLayer(prefixedSource, [prefixedSource]);
    assert.equal(dupClean.name, "活跃 Agent 副本");
  });

  it("detects layer switch modes accurately across all 8 built-in presets, manual, and custom", () => {
    assert.deepEqual(detectLayerSwitchMode(createPresetLayers("classic_three_layer")), {
      mode: "knob_long",
      bidirectional: false,
    });
    assert.deepEqual(detectLayerSwitchMode(createPresetLayers("k3_mode_switch")), {
      mode: "k3_short",
      bidirectional: true,
    });
    assert.deepEqual(detectLayerSwitchMode(createPresetLayers("k3_dual_mode")), {
      mode: "k3_short",
      bidirectional: true,
    });
    assert.deepEqual(detectLayerSwitchMode(createPresetLayers("multi_agent_commander")), {
      mode: "k3_short",
      bidirectional: false,
    });
    assert.deepEqual(detectLayerSwitchMode(createPresetLayers("vibe_coding_review")), {
      mode: "knob_long",
      bidirectional: false,
    });
    assert.deepEqual(detectLayerSwitchMode(createPresetLayers("voice_dictation_first")), {
      mode: "knob_long",
      bidirectional: false,
    });
    assert.deepEqual(detectLayerSwitchMode(createPresetLayers("deep_reading_focus")), {
      mode: "knob_long",
      bidirectional: false,
    });
    assert.deepEqual(detectLayerSwitchMode(createPresetLayers("terminal_workflow")), {
      mode: "knob_long",
      bidirectional: false,
    });

    const manualLayers = applyLayerSwitchModeClient(createDefaultLayers(), "manual", false);
    assert.deepEqual(detectLayerSwitchMode(manualLayers), { mode: "manual", bidirectional: false });
    assert.equal(describeLayerSwitchHint(manualLayers[0], 3).label, "菜单栏切模式");

    const customK1 = applyLayerSwitchModeClient(createDefaultLayers(), "manual", false);
    customK1[0].keys[0] = { label: "自定义", mode: "tap_hold", short: "next_layer", double: "none", long: "focus" };
    assert.equal(detectLayerSwitchMode(customK1).mode, "custom");
  });

  it("applies all 7 switch modes cleanly with bidirectional support and PTT preservation", () => {
    assert.equal(LAYER_SWITCH_OPTIONS.length, 7);
    const seed = createPresetLayers("k3_mode_switch");

    for (const opt of LAYER_SWITCH_OPTIONS) {
      const bidir = opt.value === "k3_short" || opt.value === "knob_press";
      const applied = applyLayerSwitchModeClient(seed, opt.value, bidir);
      assert.equal(applied.length, 3);
      assert.deepEqual(detectLayerSwitchMode(applied), { mode: opt.value, bidirectional: bidir });
      // K1 PTT 槽位在全部 7 种切换方式下均保持不被覆盖
      assert.equal(applied[0].keys[0].mode, "push_to_talk");
      assert.equal(describeLayerSwitchHint(applied[0], applied.length).label, opt.shortHint);
    }

    // 2 档时启用 bidirectional 不应写入 prev_layer
    const twoLayers = seed.slice(0, 2);
    const twoApplied = applyLayerSwitchModeClient(twoLayers, "k3_short", true);
    assert.equal(twoApplied[0].keys[2].double, "none");
    assert.equal(twoApplied[1].keys[2].double, "none");

    // 从 k3_short 切到 knob_long 时重置 K3 文案为“取消 / 停止”并清除切层动作
    const cleared = applyLayerSwitchModeClient(seed, "knob_long", false);
    assert.equal(cleared[0].keys[2].short, "smart_cancel");
    assert.equal(cleared[0].keys[2].label, "取消 / 停止");
    assert.equal(cleared[0].keys[2].double, "none");
    assert.equal(cleared[0].knob.longPress, "next_layer");

    // K3 若原本是 PTT，切到 k3_short 时应切换为 tap_hold 以保证切换生效
    const pttOnK3 = createDefaultLayers();
    pttOnK3[0].keys[2] = { label: "语音", mode: "push_to_talk", short: "voice_toggle", double: "none", long: "dictation" };
    const k3Switched = applyLayerSwitchModeClient(pttOnK3, "k3_short", false);
    assert.equal(k3Switched[0].keys[2].mode, "tap_hold");
    assert.equal(k3Switched[0].keys[2].short, "next_layer");
    assert.equal(k3Switched[0].keys[2].label, "切换模式");
  });

  it("creates unique layers from all 5 templates and duplicates existing layers cleanly", () => {
    assert.deepEqual(
      MODE_TEMPLATES.map((t) => t.id),
      ["scroll", "session", "app", "workspace", "review"]
    );
    const existing = createPresetLayers("k3_mode_switch");
    const added = createLayerFromTemplate("scroll", existing, "k3_short", true);
    assert.notEqual(added.id, existing[0].id);
    assert.equal(added.name, "对话滚动 2");
    assert.equal(added.keys[2].short, "next_layer");
    assert.equal(added.keys[2].double, "prev_layer");

    const review = createLayerFromTemplate("review", [...existing, added], "knob_double", false);
    assert.equal(review.knob.doublePress, "next_layer");

    const dup1 = duplicateLayer(existing[0], existing);
    assert.equal(dup1.name, "对话滚动 副本");
    assert.notEqual(dup1.id, existing[0].id);
    const dup2 = duplicateLayer(dup1, [...existing, dup1]);
    assert.notEqual(dup2.id, dup1.id);
    assert.notEqual(dup2.name, dup1.name);
  });

  it("validates 1..8 flexible layers and syncs switch modes via MockBridge", async () => {
    const bridge = new MockBridge();
    const initial = await bridge.getState();

    // 0 档与 9 档均应被拒绝
    await assert.rejects(() => bridge.updateLayers([], 0));
    const nine = Array.from({ length: 9 }, (_, i) => ({
      ...JSON.parse(JSON.stringify(initial.layers[0])),
      id: `m-${i}`,
      name: `模式 ${i + 1}`,
      index: i,
    })) as LayerConfig[];
    await assert.rejects(() => bridge.updateLayers(nine, 0));

    // 1 档与 2 档与 5 档与 8 档均正常保存并钳位 activeLayer
    const one = await bridge.updateLayers([initial.layers[0]], 4);
    assert.equal(one.layers.length, 1);
    assert.equal(one.activeLayer, 0);
    assert.equal(one.keymapPreset, "custom");

    const two = await bridge.updateLayers(initial.layers.slice(0, 2), 1);
    assert.equal(two.layers.length, 2);
    assert.equal(two.activeLayer, 1);

    const fiveLayers = [
      ...initial.layers,
      createLayerFromTemplate("review", initial.layers, "k3_short", true),
      createLayerFromTemplate("session", initial.layers, "k3_short", true),
    ];
    const five = await bridge.updateLayers(fiveLayers, 3);
    assert.equal(five.layers.length, 5);
    assert.equal(five.activeLayer, 3);

    const eightLayers = Array.from({ length: 8 }, (_, i) => ({
      ...JSON.parse(JSON.stringify(initial.layers[0])),
      id: `m8-${i}`,
      name: `档位 ${i + 1}`,
      index: i,
    })) as LayerConfig[];
    const eight = await bridge.updateLayers(eightLayers, 7);
    assert.equal(eight.layers.length, 8);
    assert.equal(eight.activeLayer, 7);

    const switched = await bridge.setLayerSwitchMode("k3_short", true);
    assert.deepEqual(detectLayerSwitchMode(switched.layers), {
      mode: "k3_short",
      bidirectional: true,
    });
    assert.equal(switched.keymapPreset, "custom");
  });

  it("defaults sessionSwitchDetents to 3 and clamps updates in MockBridge", async () => {
    const bridge = new MockBridge();
    const initial = await bridge.getState();
    assert.equal(initial.device.settings.sessionSwitchDetents, 3);

    const updated = await bridge.updateHardwareSettings({
      ...initial.device.settings,
      sessionSwitchDetents: 4,
    });
    assert.equal(updated.device.settings.sessionSwitchDetents, 4);

    const clampedHigh = await bridge.updateHardwareSettings({
      ...updated.device.settings,
      sessionSwitchDetents: 20,
    });
    assert.equal(clampedHigh.device.settings.sessionSwitchDetents, 8);
  });

  it("clears stale doubleTarget in MockBridge.updateLayer when targetOverride changes", async () => {
    const bridge = new MockBridge();
    await bridge.setActiveLayer(1);
    const initial = await bridge.getState();
    assert.equal(initial.activeTargetId, "antigravity");

    // 1. 模拟遗留 doubleTarget="codex"，改为跟随当前激活目标（targetOverride=""）
    const followLayer = JSON.parse(JSON.stringify(initial.layers[1])) as LayerConfig;
    followLayer.keys[1].short = "send";
    followLayer.keys[1].double = "approve";
    followLayer.keys[1].targetOverride = undefined;
    followLayer.keys[1].doubleTarget = "codex";
    const afterFollow = await bridge.updateLayer(followLayer);
    assert.equal(afterFollow.layers[1].keys[1].doubleTarget, undefined);

    const dblFollow = await bridge.triggerControl(1, "double_press");
    assert.equal(dblFollow.activities[0].targetId, "antigravity");

    // 2. 模拟遗留 doubleTarget="codex"，改为固定目标 "antigravity"
    const pinnedLayer = JSON.parse(JSON.stringify(afterFollow.layers[1])) as LayerConfig;
    pinnedLayer.keys[1].targetOverride = "antigravity";
    pinnedLayer.keys[1].doubleTarget = "codex";
    await bridge.setLockedTarget("codex");
    const afterPinned = await bridge.updateLayer(pinnedLayer);
    assert.equal(afterPinned.layers[1].keys[1].doubleTarget, undefined);

    const dblPinned = await bridge.triggerControl(1, "double_press");
    assert.equal(dblPinned.activities[0].targetId, "antigravity");
  });

  it("manages hudPosition defaults, updates, export/import, and previewHud via MockBridge", async () => {
    const initialMock = createInitialMockState();
    assert.equal(initialMock.hudPosition, "notch");

    const bridge = new MockBridge();
    const initial = await bridge.getState();
    assert.equal(initial.hudPosition, "notch");

    for (const pos of ["top", "bottom", "notch"] as const) {
      const updated = await bridge.setHudPosition(pos);
      assert.equal(updated.hudPosition, pos);
      assert.equal((await bridge.getState()).hudPosition, pos);
    }

    await assert.rejects(() => bridge.setHudPosition("invalid" as never));

    await bridge.setHudPosition("bottom");
    const exported = await bridge.exportConfig();
    const parsed = JSON.parse(exported) as { config: { hudPosition?: string } };
    assert.equal(parsed.config.hudPosition, "bottom");

    const freshBridge = new MockBridge();
    assert.equal((await freshBridge.getState()).hudPosition, "notch");
    const imported = await freshBridge.importConfig(exported);
    assert.equal(imported.hudPosition, "bottom");
    assert.equal((await freshBridge.getState()).hudPosition, "bottom");

    const beforeRev = imported.revision ?? 0;
    const previewed = await freshBridge.previewHud();
    assert.equal(previewed.hudPosition, "bottom");
    assert.ok((previewed.revision ?? 0) > beforeRev);
  });
});

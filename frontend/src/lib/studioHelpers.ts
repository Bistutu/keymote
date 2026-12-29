import {
  ACTION_BY_ID,
  type ActionID,
  type ActivityEntry,
  type AgentStatus,
  type ConcreteLayerSwitchMode,
  type DeviceInfo,
  type KeyPreview,
  type KeySlotConfig,
  type LayerConfig,
  type LayerSwitchMode,
  type PTTConfig,
  type UsageStats,
} from "../types/studio.ts";

export const DEFAULT_SESSION_SWITCH_DETENTS = 3;

export const SESSION_SWITCH_DETENTS_OPTIONS: { value: number; label: string }[] = [
  { value: 1, label: "高 · 每 1 格切换" },
  { value: 2, label: "较高 · 每 2 格切换" },
  { value: 3, label: "标准 · 每 3 格切换（推荐）" },
  { value: 4, label: "低 · 每 4 格切换" },
  { value: 6, label: "极低 · 每 6 格切换" },
];

const TRIGGER_LABELS: Record<string, string> = {
  right_opt: "右 Option",
  left_opt: "左 Option",
  right_cmd: "右 Cmd",
  left_cmd: "左 Cmd",
  right_ctrl: "右 Ctrl",
  left_ctrl: "左 Ctrl",
  right_shift: "右 Shift",
  left_shift: "左 Shift",
  fn: "Fn / Globe",
};

// 将语音触发键数组格式化为可读中文键名
export function formatTriggerKeys(keys?: string[]): string {
  const list = keys && keys.length > 0 ? keys : ["right_opt"];
  return list.map((k) => TRIGGER_LABELS[k] ?? k.toUpperCase()).join(" + ");
}

// 格式化设备详细连接状态与电量文案
export function formatDeviceStatusPill(device: DeviceInfo): string {
  // Step 1: 已连接时按模拟模式、休眠态与实机在线分别拼接文案
  if (device.connected) {
    if (device.transportMode === "virtual") {
      return device.batteryLevel >= 0 ? `模拟模式 · ${device.batteryLevel}%` : "模拟模式";
    }
    if (!device.bodyOnline) {
      return "休眠中 · 按任意键唤醒";
    }
    return device.batteryLevel >= 0 ? `实机在线 · ${device.batteryLevel}%` : "实机在线";
  }
  // Step 2: 未连接时优先返回后端提示语
  return device.connectionHint || "未连接";
}

// 格式化侧边栏紧凑电量/模式徽章文案
export function formatSidebarBattery(device: DeviceInfo): string {
  if (!device.connected) return "未连接";
  if (device.transportMode === "virtual") {
    return device.batteryLevel >= 0 ? `模拟 ${device.batteryLevel}%` : "模拟模式";
  }
  if (!device.bodyOnline) return "休眠中";
  return device.batteryLevel >= 0 ? `${device.batteryLevel}%` : "在线";
}

// 格式化顶栏/首页有界设备状态短标签，避免长文案被截断
export function formatCompactDeviceBadge(device: DeviceInfo): string {
  if (!device.connected) return "未连接";
  if (device.transportMode === "virtual") {
    return device.batteryLevel >= 0 ? `模拟 ${device.batteryLevel}%` : "模拟模式";
  }
  if (!device.bodyOnline) return "休眠中";
  return device.batteryLevel >= 0 ? `在线 ${device.batteryLevel}%` : "AU05 在线";
}

// 解析智能确认与智能取消按键在不同 Agent 状态下的动态预览文案
function resolveSmartKeyPreview(slot: KeySlotConfig, status: AgentStatus): KeyPreview | null {
  // Step 1: 处理智能确认（审批态 -> 批准，其余态 -> 发送，优先透出双击取消或双击追加）
  const longHint = `长按 ${ACTION_BY_ID[slot.long]?.shortLabel ?? slot.long}`;
  if (slot.short === "smart_confirm") {
    const hasDoubleCancel = slot.double === "smart_cancel";
    const hasDoubleAppend = slot.double === "append_send";
    if (status === "waiting_approval") {
      return {
        label: "批准操作",
        sublabel: hasDoubleCancel ? "双击拒绝" : hasDoubleAppend ? "双击追加" : longHint,
        actionId: "approve",
        tone: "warning",
      };
    }
    return {
      label: "发送消息",
      sublabel: hasDoubleCancel ? "双击取消" : hasDoubleAppend ? "双击追加" : longHint,
      actionId: "send",
      tone: "accent",
    };
  }

  // Step 2: 处理智能取消（审批态 -> 拒绝，运行态 -> 停止，空闲态 -> 取消/停止）
  if (slot.short === "smart_cancel") {
    if (status === "waiting_approval") {
      return { label: "拒绝操作", sublabel: longHint, actionId: "reject", tone: "danger" };
    }
    if (status === "running") {
      return { label: "停止生成", sublabel: longHint, actionId: "stop", tone: "warning" };
    }
    return { label: "取消 / 停止", sublabel: longHint, actionId: "stop", tone: "neutral" };
  }

  return null;
}

// 解析单颗按键在当前上下文与 Agent 状态下的前端预览信息
export function resolveKeyPreviewClient(
  slot: KeySlotConfig,
  status: AgentStatus,
  ptt: PTTConfig,
  pttActive: boolean
): KeyPreview {
  // Step 1: 处理豆包按住说话模式（录音态与待机态）
  if (slot.mode === "push_to_talk") {
    if (pttActive) {
      return {
        label: "正在录音...",
        sublabel: "松开即上屏",
        actionId: "push_to_talk",
        tone: "success",
      };
    }
    const targetHint = ptt.jumpToTargetApp ? " · 跳转目标" : " · 当前输入框";
    const focusHint = ptt.autoFocusInput ? " · 自动聚焦" : "";
    return {
      label: slot.label || "按住说话",
      sublabel: `${formatTriggerKeys(ptt.triggerKeys)}${targetHint}${focusHint}`,
      actionId: "push_to_talk",
      tone: "accent",
    };
  }

  // Step 2: 优先交由智能确认/取消解析器处理上下文动态语义
  const smart = resolveSmartKeyPreview(slot, status);
  if (smart) return smart;

  // Step 3: 切模式按键优先展示清晰模式切换语义，其余普通动作回显目录短标签
  if (slot.short === "next_layer" || slot.short === "prev_layer") {
    const dblLabel =
      slot.double && slot.double !== "none"
        ? `双击 ${ACTION_BY_ID[slot.double]?.shortLabel ?? slot.double}`
        : `长按 ${ACTION_BY_ID[slot.long]?.shortLabel ?? slot.long}`;
    return {
      label: slot.short === "next_layer" ? "切换模式" : "上一模式",
      sublabel: dblLabel,
      actionId: slot.short,
      tone: "neutral",
    };
  }

  if (slot.short === "focus" && slot.targetOverride) {
    return {
      label: slot.label || slot.targetOverride,
      sublabel: `长按 ${ACTION_BY_ID[slot.long]?.shortLabel ?? slot.long}`,
      actionId: slot.short,
      tone: "accent",
    };
  }

  return {
    label: ACTION_BY_ID[slot.short]?.shortLabel ?? slot.short,
    sublabel: `长按 ${ACTION_BY_ID[slot.long]?.shortLabel ?? slot.long}`,
    actionId: slot.short,
    tone: "neutral",
  };
}

// 批量解析当前功能层 3 颗物理按键的预览数据
export function resolveLayerPreviews(
  layer: LayerConfig,
  status: AgentStatus,
  ptt: PTTConfig,
  pttActive: boolean
): KeyPreview[] {
  return layer.keys.map((slot) => resolveKeyPreviewClient(slot, status, ptt, pttActive));
}

// 判断是否需要显示首次使用就绪引导条
export function shouldShowReadinessStrip(state: {
  onboardingDismissed: boolean;
  permissions: { accessibility: boolean };
  device: { connected: boolean; transportMode: string };
}): boolean {
  if (state.onboardingDismissed) return false;
  const needsPerm = !state.permissions.accessibility;
  const needsDevice = !state.device.connected && state.device.transportMode !== "virtual";
  return needsPerm || needsDevice;
}

// 校验状态版本号单调性，防止过期的在途 RPC 覆盖更新的 SSE 快照
export function shouldApplyRevision(
  currentRevision?: number,
  nextRevision?: number
): boolean {
  if (typeof currentRevision !== "number" || typeof nextRevision !== "number") {
    return true;
  }
  return nextRevision >= currentRevision;
}

export interface HumanActivity {
  time: string;
  target: string;
  summary: string;
  controlTag: string;
  rawDetail: string;
}

const CONTROL_HUMAN: Record<string, string> = {
  key1: "K1",
  key2: "K2",
  key3: "K3",
  "Key 1": "K1",
  "Key 2": "K2",
  "Key 3": "K3",
  knob: "旋钮",
  knob_press: "旋钮",
  knob_cw: "旋钮",
  knob_ccw: "旋钮",
  "Knob Press": "旋钮",
  "Knob CW": "旋钮",
  "Knob CCW": "旋钮",
  Hook: "同步",
  hook: "同步",
};

// 将 ISO 时间戳格式化为本地 24 小时制“时:分”文本
function formatActivityTime(iso: string): string {
  // Step 1: 尝试按中文 24 小时制解析时间戳，失败时原样回退
  try {
    return new Date(iso).toLocaleTimeString("zh-CN", {
      hour: "2-digit",
      minute: "2-digit",
      hour12: false,
    });
  } catch {
    return iso;
  }
}

// 将后端活动记录转换为清晰的人类可读摘要，同时保留悬停诊断详情
export function formatHumanActivity(entry: ActivityEntry): HumanActivity {
  // Step 1: 提取时间、控件短标和完整技术详情（用于 tooltip）
  const time = formatActivityTime(entry.timestamp);
  const controlTag = CONTROL_HUMAN[entry.control] ?? "";
  const rawDetail = [
    entry.control && entry.gesture ? `${entry.control} · ${entry.gesture}` : entry.control || entry.gesture,
    entry.actionLabel,
    entry.message,
  ]
    .filter(Boolean)
    .join(" — ");

  const gesture = (entry.gesture || "").toLowerCase();
  const msg = entry.message || "";

  // Step 2: 专门格式化豆包按住说话的结束与开始事件
  if (gesture === "ptt_stop" || entry.actionLabel.includes("按住说话结束")) {
    const msMatch = msg.match(/(\d+)\s*ms/i);
    const dur = msMatch ? ` (${(Number(msMatch[1]) / 1000).toFixed(1)}s)` : "";
    const autoSent = msg.includes("自动回车") || msg.includes("自动发送") ? " · 已发送" : "";
    return {
      time,
      target: entry.targetName,
      summary: `按住说话${dur}${autoSent}`,
      controlTag: controlTag || "K1",
      rawDetail,
    };
  }

  if (gesture === "ptt_start" || entry.actionLabel.includes("按住说话开始")) {
    const focused = msg.includes("ax_focused") || msg.includes("聚焦") ? " · 已定位输入框" : "";
    return {
      time,
      target: entry.targetName,
      summary: `开始按住说话${focused}`,
      controlTag: controlTag || "K1",
      rawDetail,
    };
  }

  // Step 3: 清理括号内的技术后缀并在失败时附带人类可读原因
  const cleanLabel = (entry.actionLabel || ACTION_BY_ID[entry.actionId]?.label || entry.actionId)
    .replace(/\s*\([^)]*(?:PTT|macOS|豆包)[^)]*\)/gi, "")
    .trim();

  if (!entry.ok && msg) {
    return {
      time,
      target: entry.targetName,
      summary: `${cleanLabel} · ${msg}`,
      controlTag,
      rawDetail,
    };
  }

  return {
    time,
    target: entry.targetName,
    summary: cleanLabel,
    controlTag,
    rawDetail,
  };
}

// 生成 AU05 虚拟示意图点击/按住/旋转时的纯界面预览提示文案
export function formatVirtualPreview(opts: {
  kind:
    | "ptt_hold"
    | "ptt_release"
    | "key_short"
    | "key_double"
    | "key_long"
    | "knob_press"
    | "knob_double"
    | "knob_long"
    | "knob_cw"
    | "knob_ccw";
  label: string;
  targetName?: string;
  triggerKeys?: string[];
  jumpToTargetApp?: boolean;
}): string {
  // Step 1: 按手势类型生成精简预览文案，确保左 plinth 底部不截断
  switch (opts.kind) {
    case "ptt_hold": {
      const keys = formatTriggerKeys(opts.triggerKeys);
      if (opts.jumpToTargetApp) {
        return opts.targetName
          ? `预览 · 跳至${opts.targetName}（${keys}）`
          : `预览 · 按住豆包语音（${keys}）`;
      }
      return `预览 · 当前输入框（${keys}）`;
    }
    case "ptt_release":
      return "预览 · 松开结束语音";
    case "key_short":
      return `预览 · 短按 → ${opts.label}`;
    case "key_double":
      return opts.label ? `预览 · 按两次 → ${opts.label}` : "预览 · 按两次未启用";
    case "key_long":
      return `预览 · 长按 → ${opts.label}`;
    case "knob_press":
      return `预览 · 按下旋钮 → ${opts.label}`;
    case "knob_double":
      return opts.label ? `预览 · 按两次旋钮 → ${opts.label}` : "预览 · 旋钮双击已关闭";
    case "knob_long":
      return `预览 · 长按旋钮 → ${opts.label}`;
    case "knob_cw":
      return `预览 · 顺转 → ${opts.label}`;
    case "knob_ccw":
      return `预览 · 逆转 → ${opts.label}`;
  }
}

export interface LayerSwitchHint {
  label: string;
  slot: "knob" | "key0" | "key1" | "key2" | null;
}

export interface LayerSwitchOption {
  value: ConcreteLayerSwitchMode;
  label: string;
  shortHint: string;
}

export const LAYER_SWITCH_OPTIONS: LayerSwitchOption[] = [
  { value: "knob_long", label: "长按旋钮", shortHint: "长按旋钮切模式" },
  { value: "k3_short", label: "按一次 K3", shortHint: "按 K3 切模式" },
  { value: "k3_long", label: "长按 K3", shortHint: "长按 K3 切模式" },
  { value: "knob_double", label: "按两次旋钮", shortHint: "按两次旋钮切模式" },
  { value: "k3_double", label: "按两次 K3", shortHint: "按两次 K3 切模式" },
  { value: "knob_press", label: "按一次旋钮", shortHint: "按一次旋钮切模式" },
  { value: "manual", label: "仅手动切换", shortHint: "菜单栏切模式" },
];

// 判断动作标识是否为模式切换类动作（下一模式或上一模式）
function isLayerSwitchAction(action?: ActionID | "" | "none"): boolean {
  return action === "next_layer" || action === "prev_layer";
}

// 判断单个图层是否满足 K3 非 PTT 且短按绑定 next_layer
function isK3ShortSwitchLayer(layer: LayerConfig): boolean {
  const k3 = layer.keys[2];
  return Boolean(k3 && k3.mode !== "push_to_talk" && k3.short === "next_layer");
}

// 判断单个图层是否满足 K3 非 PTT 且双击绑定 prev_layer
function isK3DoublePrevLayer(layer: LayerConfig): boolean {
  const k3 = layer.keys[2];
  return Boolean(k3 && k3.mode !== "push_to_talk" && k3.double === "prev_layer");
}

// 判断单个图层是否满足 K3 非 PTT 且双击绑定 next_layer
function isK3DoubleSwitchLayer(layer: LayerConfig): boolean {
  const k3 = layer.keys[2];
  return Boolean(k3 && k3.mode !== "push_to_talk" && k3.double === "next_layer");
}

// 判断单个图层是否满足 K3 非 PTT 且长按绑定 next_layer
function isK3LongSwitchLayer(layer: LayerConfig): boolean {
  const k3 = layer.keys[2];
  return Boolean(k3 && k3.mode !== "push_to_talk" && k3.long === "next_layer");
}

// 检测任意图层的按键或旋钮槽位是否包含切模式动作
function anyLayerHasSwitchBinding(layers: LayerConfig[]): boolean {
  // Step 1: 遍历每层的旋钮与按键全部手势槽位
  for (const layer of layers) {
    const knob = layer.knob;
    if (
      isLayerSwitchAction(knob.cw) ||
      isLayerSwitchAction(knob.ccw) ||
      isLayerSwitchAction(knob.press) ||
      isLayerSwitchAction(knob.doublePress) ||
      isLayerSwitchAction(knob.longPress)
    ) {
      return true;
    }
    for (const key of layer.keys) {
      if (
        isLayerSwitchAction(key.short) ||
        isLayerSwitchAction(key.double) ||
        isLayerSwitchAction(key.long)
      ) {
        return true;
      }
    }
  }
  return false;
}

// 检测整组功能层是否统一使用同一种硬件切换方式及双向返回配置（与 Go DetectLayerSwitchMode 严格一致）
export function detectLayerSwitchMode(layers: LayerConfig[]): {
  mode: LayerSwitchMode;
  bidirectional: boolean;
} {
  // Step 1: 空列表回退到经典默认的长按旋钮切换
  if (!layers || layers.length === 0) {
    return { mode: "knob_long", bidirectional: false };
  }

  // Step 2: 按与 Go 端完全一致的优先级识别统一模式
  if (layers.every(isK3ShortSwitchLayer)) {
    return { mode: "k3_short", bidirectional: layers.every(isK3DoublePrevLayer) };
  }
  if (layers.every((l) => l.knob.longPress === "next_layer")) {
    return { mode: "knob_long", bidirectional: false };
  }
  if (layers.every((l) => l.knob.doublePress === "next_layer")) {
    return { mode: "knob_double", bidirectional: false };
  }
  if (layers.every((l) => l.knob.press === "next_layer")) {
    return {
      mode: "knob_press",
      bidirectional: layers.every((l) => l.knob.doublePress === "prev_layer"),
    };
  }
  if (layers.every(isK3DoubleSwitchLayer)) {
    return { mode: "k3_double", bidirectional: false };
  }
  if (layers.every(isK3LongSwitchLayer)) {
    return { mode: "k3_long", bidirectional: false };
  }

  // Step 3: 不含任何切层绑定判定为手动切换，其余视为自定义混编
  if (!anyLayerHasSwitchBinding(layers)) {
    return { mode: "manual", bidirectional: false };
  }
  return { mode: "custom", bidirectional: false };
}

// 清除单层上原有的切模式/上一模式绑定，并恢复干净的回退动作与按键文案
function clearLayerSwitchBindings(layer: LayerConfig, targetK3: boolean): void {
  // Step 1: 清理旋钮各手势上的切层动作并恢复自然回退动作
  const knob = layer.knob;
  if (isLayerSwitchAction(knob.longPress)) knob.longPress = "toggle_follow_mode";
  if (isLayerSwitchAction(knob.doublePress)) knob.doublePress = "none";
  if (isLayerSwitchAction(knob.press)) knob.press = "focus";
  if (isLayerSwitchAction(knob.cw)) knob.cw = "scroll_down";
  if (isLayerSwitchAction(knob.ccw)) knob.ccw = "scroll_up";

  // Step 2: 清理按键槽位上的切层动作，仅 k3_* 允许改动 K3 PTT 槽位
  for (let i = 0; i < layer.keys.length; i++) {
    const key = layer.keys[i];
    if (!key || (key.mode === "push_to_talk" && !(targetK3 && i === 2))) continue;
    if (isLayerSwitchAction(key.short)) {
      key.short = "smart_cancel";
      const label = (key.label || "").trim();
      if (label === "切换模式" || label.startsWith("切回")) {
        key.label = "取消 / 停止";
      }
    }
    if (isLayerSwitchAction(key.double)) {
      key.double = "none";
    }
    if (isLayerSwitchAction(key.long)) {
      key.long = "new_chat";
    }
  }
}

// 将统一的硬件切换方式与可选双向返回同步应用到所有功能层
export function applyLayerSwitchModeClient(
  layers: LayerConfig[],
  mode: ConcreteLayerSwitchMode,
  bidirectional: boolean
): LayerConfig[] {
  // Step 1: 深拷贝图层列表并规整顺序索引 0..N-1
  const out = JSON.parse(JSON.stringify(layers)) as LayerConfig[];
  const targetK3 = mode === "k3_short" || mode === "k3_double" || mode === "k3_long";
  const useBidir = bidirectional && out.length >= 3;

  // Step 2: 逐层清理旧切层绑定，再写入新的统一硬件触发方式
  for (let i = 0; i < out.length; i++) {
    const layer = out[i];
    layer.index = i;
    clearLayerSwitchBindings(layer, targetK3);

    if (mode === "knob_long") {
      layer.knob.longPress = "next_layer";
    } else if (mode === "knob_double") {
      layer.knob.doublePress = "next_layer";
    } else if (mode === "knob_press") {
      layer.knob.press = "next_layer";
      if (useBidir) layer.knob.doublePress = "prev_layer";
    } else if (mode === "k3_short") {
      layer.keys[2].mode = "tap_hold";
      layer.keys[2].short = "next_layer";
      layer.keys[2].label = "切换模式";
      if (useBidir) layer.keys[2].double = "prev_layer";
    } else if (mode === "k3_double") {
      layer.keys[2].mode = "tap_hold";
      layer.keys[2].double = "next_layer";
    } else if (mode === "k3_long") {
      layer.keys[2].mode = "tap_hold";
      layer.keys[2].long = "next_layer";
    }
  }
  return out;
}

// 扫描当前层的切层绑定，生成直观的物理触发方式提示（优先匹配单按物理键，其次旋钮与长按/双击）
export function describeLayerSwitchHint(
  layer?: LayerConfig | null,
  totalLayers?: number
): LayerSwitchHint {
  // Step 1: 单模式时显示添加提示，层配置缺失时回退菜单栏提示
  if (totalLayers !== undefined && totalLayers <= 1) {
    return { label: "单模式 · 添加更多模式", slot: null };
  }
  if (!layer) {
    return { label: "菜单栏切模式", slot: null };
  }

  // Step 2: 依次按 next_layer、prev_layer 检查 K1~K3 单按与旋钮/长按/双击切层绑定
  const targets: readonly ("next_layer" | "prev_layer")[] = ["next_layer", "prev_layer"];
  for (const targetAction of targets) {
    for (let idx = 0; idx < layer.keys.length; idx++) {
      const key = layer.keys[idx];
      if (!key || key.mode === "push_to_talk") continue;
      if (key.short === targetAction) {
        return { label: `按 K${idx + 1} 切模式`, slot: `key${idx}` as "key0" | "key1" | "key2" };
      }
    }

    const knob = layer.knob;
    if (knob.press === targetAction) return { label: "按一次旋钮切模式", slot: "knob" };
    if (knob.longPress === targetAction) return { label: "长按旋钮切模式", slot: "knob" };
    if (knob.doublePress === targetAction) return { label: "按两次旋钮切模式", slot: "knob" };
    if (knob.cw === targetAction || knob.ccw === targetAction) {
      return { label: "旋转旋钮切模式", slot: "knob" };
    }

    for (let idx = 0; idx < layer.keys.length; idx++) {
      const key = layer.keys[idx];
      if (!key || key.mode === "push_to_talk") continue;
      const slot = `key${idx}` as "key0" | "key1" | "key2";
      const keyName = `K${idx + 1}`;
      if (key.double === targetAction) return { label: `按两次 ${keyName} 切模式`, slot };
      if (key.long === targetAction) return { label: `长按 ${keyName} 切模式`, slot };
    }
  }

  return { label: "菜单栏切模式", slot: null };
}

const LEGACY_LAYER_DEFAULT_NAMES: Record<string, { short: string; defaults: string[] }> = {
  "active-agent": { short: "助手", defaults: ["活跃 Agent", "助手"] },
  "app-switcher": { short: "切换", defaults: ["应用与会话切换", "切换"] },
  workspace: { short: "工作区", defaults: ["工作区效率", "工作区"] },
};

// 剥离历史或后端快照叠加的一个或多个 "Layer N:" 前缀
export function stripLayerPrefix(raw?: string): string {
  return (raw || "").replace(/^(?:Layer\s*\d+\s*[:：]\s*)+/i, "").trim();
}

// 提取简洁可读的功能层短名称，仅在未自定义改名时映射历史经典三层默认文案
export function formatLayerShortName(layer?: LayerConfig | null, index = 0): string {
  // Step 1: 缺失层回退序号，剥离全部叠加的历史 Layer N 前缀
  if (!layer) return `模式 ${index + 1}`;
  const cleaned = stripLayerPrefix(layer.name);

  // Step 2: 仅当名称为空或仍等于历史默认名称时应用简写映射，确保自定义重命名即时生效
  if (layer.id && layer.id in LEGACY_LAYER_DEFAULT_NAMES) {
    const entry = LEGACY_LAYER_DEFAULT_NAMES[layer.id];
    if (!cleaned || entry.defaults.includes(cleaned)) {
      return entry.short;
    }
    return cleaned;
  }
  if (cleaned === "活跃 Agent") return "助手";
  if (cleaned === "应用与会话切换") return "切换";
  if (cleaned === "工作区效率") return "工作区";
  return cleaned || `模式 ${index + 1}`;
}

// 总结当前功能层旋钮左右旋转的核心用途短语（如“滚屏”“上下会话”“切应用”）
export function describeKnobRotaryMode(layer?: LayerConfig | null): string {
  // Step 1: 按旋钮正反转动作对匹配最直观的中文模式词
  if (!layer) return "滚屏";
  const { cw, ccw } = layer.knob;
  if (
    (cw === "scroll_down" && ccw === "scroll_up") ||
    (cw === "scroll_up" && ccw === "scroll_down")
  ) {
    return "滚屏";
  }
  if (
    (cw === "next_session" && ccw === "prev_session") ||
    (cw === "prev_session" && ccw === "next_session")
  ) {
    return "上下会话";
  }
  if (
    (cw === "cycle_target" && ccw === "prev_target") ||
    (cw === "prev_target" && ccw === "cycle_target")
  ) {
    return "切应用";
  }
  return ACTION_BY_ID[cw]?.shortLabel ?? cw;
}

export interface SmartScenarioRow {
  label: string;
  dotClass: string;
  mapping: string;
}

export interface PresetVisualMeta {
  shortName: string;
  tagline: string;
}

const PRESET_VISUAL_META: Record<string, PresetVisualMeta> = {
  classic_three_layer: { shortName: "经典默认", tagline: "三层标准布局" },
  k3_mode_switch: { shortName: "K3 切模式", tagline: "滚屏 · 会话 · 应用" },
  k3_dual_mode: { shortName: "K3 双模", tagline: "滚屏 ⇄ 上下会话" },
  vibe_coding_review: { shortName: "代码审查", tagline: "批准 · 拒绝 · Diff" },
  voice_dictation_first: { shortName: "语音优先", tagline: "豆包语音 · 轻快对话" },
  multi_agent_commander: { shortName: "多 AI 指挥", tagline: "旋钮直切 AI 应用" },
  deep_reading_focus: { shortName: "沉浸阅读", tagline: "长文精读 · 会话跳转" },
  terminal_workflow: { shortName: "终端高效", tagline: "调试终端 · 会话调度" },
};

// 返回场景方案的精简中文展示名（内置 4-5 字，自定义保留原名）
export function getPresetShortName(preset: { id: string; name: string }): string {
  return PRESET_VISUAL_META[preset.id]?.shortName ?? preset.name;
}

// 返回场景方案的单行精简副标题（避免长句堆砌与原始枚举透出）
export function getPresetTagline(preset: {
  id: string;
  description?: string;
  layerCount: number;
}): string {
  if (preset.id in PRESET_VISUAL_META) {
    return PRESET_VISUAL_META[preset.id].tagline;
  }
  const desc = (preset.description || "").trim();
  if (desc) return desc;
  return `${preset.layerCount} 档自定义`;
}

// 定位当前层中指定智能动作所绑定的按键与手势类型
function findSmartBinding(
  layer: LayerConfig | null | undefined,
  actionId: "smart_confirm" | "smart_cancel" | "append_send"
): { keyIdx: number; gesture: "short" | "double" | "long" } | null {
  // Step 1: 逐枚扫描非 PTT 按键的短按、双击与长按槽位
  if (!layer) return null;
  for (let i = 0; i < layer.keys.length; i++) {
    const slot = layer.keys[i];
    if (!slot || slot.mode === "push_to_talk") continue;
    if (slot.short === actionId) return { keyIdx: i, gesture: "short" };
    if (slot.double === actionId) return { keyIdx: i, gesture: "double" };
    if (slot.long === actionId) return { keyIdx: i, gesture: "long" };
  }
  return null;
}

// 按当前活动层的真实 K2/K3 映射动态生成「智能场景」三行语义说明
export function buildSmartScenarios(layer?: LayerConfig | null): SmartScenarioRow[] {
  // Step 1: 解析智能确认、智能取消及追加发送分别落在哪颗物理键与哪种手势
  const confirmBind = findSmartBinding(layer, "smart_confirm");
  const cancelBind = findSmartBinding(layer, "smart_cancel");
  const appendBind = findSmartBinding(layer, "append_send");
  const sameKey =
    confirmBind !== null && cancelBind !== null && confirmBind.keyIdx === cancelBind.keyIdx;
  const sameKeyAppend =
    confirmBind !== null && appendBind !== null && confirmBind.keyIdx === appendBind.keyIdx;

  // Step 2: 格式化单行“确认 · 取消 / 追加”自然中文对照文案
  const gesturePrefix = (g: "short" | "double" | "long") =>
    g === "double" ? "双击" : g === "long" ? "长按" : "单击";

  const formatPair = (confirmVerb: string, cancelVerb: string): string => {
    if (sameKey && confirmBind && cancelBind) {
      const k = `K${confirmBind.keyIdx + 1}`;
      return `${k} ${gesturePrefix(confirmBind.gesture)}${confirmVerb} · ${gesturePrefix(cancelBind.gesture)}${cancelVerb}`;
    }
    if (!cancelBind && sameKeyAppend && confirmBind && appendBind) {
      const k = `K${confirmBind.keyIdx + 1}`;
      return `${k} ${gesturePrefix(confirmBind.gesture)}${confirmVerb} · ${gesturePrefix(appendBind.gesture)}追加`;
    }
    const parts: string[] = [];
    if (confirmBind) {
      const prefix = confirmBind.gesture === "short" ? "" : `${gesturePrefix(confirmBind.gesture)}`;
      const appendSuffix =
        sameKeyAppend && appendBind ? ` / ${gesturePrefix(appendBind.gesture)}追加` : "";
      parts.push(`K${confirmBind.keyIdx + 1} ${prefix}${confirmVerb}${appendSuffix}`);
    }
    if (cancelBind) {
      const prefix = cancelBind.gesture === "short" ? "" : `${gesturePrefix(cancelBind.gesture)}`;
      parts.push(`K${cancelBind.keyIdx + 1} ${prefix}${cancelVerb}`);
    }
    return parts.length > 0 ? parts.join(" · ") : `K2 单击${confirmVerb} · 双击${cancelVerb}`;
  };

  return [
    { label: "等待确认", dotClass: "status-dot-waiting", mapping: formatPair("批准", "拒绝") },
    { label: "运行中", dotClass: "status-dot-doing", mapping: formatPair("发送", "停止") },
    { label: "空闲", dotClass: "status-dot-todo", mapping: formatPair("发送", "取消") },
  ];
}

export interface TimeGreeting {
  period: "morning" | "afternoon" | "evening";
  label: string;
}

// 根据当前本地时间返回首页问候语与时段标识
export function getTimeGreeting(date: Date = new Date()): TimeGreeting {
  // Step 1: 按早/午/晚三个时段映射克制的中文问候语
  const hour = date.getHours();
  if (hour >= 5 && hour < 12) {
    return { period: "morning", label: "早上好" };
  }
  if (hour >= 12 && hour < 18) {
    return { period: "afternoon", label: "下午好" };
  }
  return { period: "evening", label: "晚上好" };
}

// 规范化后端持久化的真实使用统计快照，严禁退化为扫描有界活动日志
export function resolveUsageStats(stats?: UsageStats | null): UsageStats {
  // Step 1: 构造定长 24 小时柱状数组，缺省或异常长度安全补零
  const hourly = new Array<number>(24).fill(0);
  if (stats && Array.isArray(stats.hourlyActivity)) {
    for (let i = 0; i < 24 && i < stats.hourlyActivity.length; i++) {
      const n = Number(stats.hourlyActivity[i]);
      hourly[i] = Number.isFinite(n) && n > 0 ? Math.floor(n) : 0;
    }
  }

  // Step 2: 读取后端无上限单调统计计数并保证非负
  const todayTaps = stats && Number.isFinite(stats.todayTaps) ? Math.max(0, Math.floor(stats.todayTaps)) : 0;
  const todayVoice = stats && Number.isFinite(stats.todayVoice) ? Math.max(0, Math.floor(stats.todayVoice)) : 0;
  const totalActions =
    stats && Number.isFinite(stats.totalActions) ? Math.max(0, Math.floor(stats.totalActions)) : 0;

  return {
    todayDate: stats?.todayDate,
    todayTaps,
    todayVoice,
    totalActions,
    hourlyActivity: hourly,
  };
}

const KEY_CAP_MAP: Record<string, string> = {
  cmd: "⌘",
  command: "⌘",
  ctrl: "⌃",
  control: "⌃",
  opt: "⌥",
  option: "⌥",
  alt: "⌥",
  shift: "⇧",
  return: "↩",
  enter: "↩",
  escape: "⎋",
  esc: "⎋",
  backspace: "⌫",
  delete: "⌫",
  forwarddelete: "⌦",
  tab: "⇥",
  space: "Space",
  up: "↑",
  down: "↓",
  left: "←",
  right: "→",
  fn: "Fn",
};

// 将规范快捷键数组渲染为原生 macOS 符号序列（如 ⌥ ↓、⌘ ⌥ ]）
export function formatShortcutGlyphs(keys?: string[]): string {
  if (!keys || keys.length === 0) return "—";
  return keys
    .map((k) => KEY_CAP_MAP[k.toLowerCase()] ?? k.toUpperCase())
    .join(" ");
}

// 清理目标状态副标题中的内部探测来源标签，保留自然可读的中文状态
export function formatCleanStatusDetail(
  target: { running: boolean; status?: string; statusDetail?: string } | null | undefined,
  options?: { runningFallback?: string; offlineFallback?: string }
): string {
  // Step 1: 准备运行态与未运行态的默认回退文案
  const runningFallback = options?.runningFallback ?? "运行中 · 点击查看键位与 Hook 同步";
  const offlineFallback = options?.offlineFallback ?? "未运行 · 点击查看键位与 Hook 同步";
  if (!target) return offlineFallback;

  // Step 2: 剥离括号中的内部探测标记（如 process / HTTP Hook / sqlite / api）
  const cleaned = (target.statusDetail ?? "")
    .replace(/\s*[(\[（]\s*(?:generic|process|http\s*hook|hook|sqlite|api|poll)\s*[)\]）]/gi, "")
    .replace(/\s{2,}/g, " ")
    .trim();

  // Step 3: 若清理后为空或仅重复通用状态词，则回退为引导性中文副标题
  if (
    !cleaned ||
    cleaned === "运行中" ||
    cleaned === "未运行" ||
    cleaned === "空闲" ||
    cleaned === "空闲待命" ||
    cleaned === "未检测到运行实例"
  ) {
    return target.running && target.status !== "offline" ? runningFallback : offlineFallback;
  }

  return cleaned;
}

export interface ShortcutKeyLike {
  key: string;
  code?: string;
  metaKey?: boolean;
  ctrlKey?: boolean;
  altKey?: boolean;
  shiftKey?: boolean;
}

export type ShortcutCaptureResult =
  | { kind: "ignore" }
  | { kind: "cancel" }
  | { kind: "recorded"; keys: string[] };

const MODIFIER_ONLY_KEYS = new Set([
  "meta",
  "control",
  "alt",
  "shift",
  "capslock",
  "fn",
  "fnlock",
  "dead",
  "process",
  "unidentified",
]);

const CODE_TO_CANONICAL: Record<string, string> = {
  ArrowUp: "up",
  ArrowDown: "down",
  ArrowLeft: "left",
  ArrowRight: "right",
  Tab: "tab",
  Enter: "return",
  NumpadEnter: "return",
  Escape: "escape",
  Backspace: "backspace",
  Delete: "forwarddelete",
  Space: "space",
  BracketLeft: "[",
  BracketRight: "]",
  Backslash: "\\",
  Period: ".",
  Comma: ",",
  Quote: "'",
  Slash: "/",
  Minus: "-",
  Equal: "=",
  Semicolon: ";",
  Backquote: "`",
  Home: "home",
  End: "end",
  PageUp: "pageup",
  PageDown: "pagedown",
};

const KEY_TO_CANONICAL: Record<string, string> = {
  arrowup: "up",
  arrowdown: "down",
  arrowleft: "left",
  arrowright: "right",
  enter: "return",
  esc: "escape",
  escape: "escape",
  " ": "space",
  spacebar: "space",
  tab: "tab",
  backspace: "backspace",
  delete: "forwarddelete",
};

const ALLOWED_SINGLE_KEYS = new Set([
  "return",
  "tab",
  "backspace",
  "forwarddelete",
  "space",
  "up",
  "down",
  "left",
  "right",
  "home",
  "end",
  "pageup",
  "pagedown",
  "f1",
  "f2",
  "f3",
  "f4",
  "f5",
  "f6",
  "f7",
  "f8",
  "f9",
  "f10",
  "f11",
  "f12",
]);

// 将浏览器键盘事件解析为规范的 macOS 快捷键数组，优先使用物理按键 code 避免 Option 组合输出符号
export function captureShortcutFromKeyEvent(ev: ShortcutKeyLike): ShortcutCaptureResult {
  // Step 1: 忽略纯修饰键，单独按 Esc 则取消录制
  const rawKey = (ev.key || "").trim();
  const lowerKey = rawKey.toLowerCase();

  if (MODIFIER_ONLY_KEYS.has(lowerKey)) {
    return { kind: "ignore" };
  }

  const hasMods = Boolean(ev.metaKey || ev.ctrlKey || ev.altKey || ev.shiftKey);
  if ((lowerKey === "escape" || lowerKey === "esc" || ev.code === "Escape") && !hasMods) {
    return { kind: "cancel" };
  }

  // Step 2: 优先从物理按键 ev.code 解析主键，兼顾无 code 的合成键盘事件
  let mainKey = "";
  const code = ev.code || "";
  if (code.startsWith("Key") && code.length === 4) {
    mainKey = code.slice(3).toLowerCase();
  } else if (code.startsWith("Digit") && code.length === 6) {
    mainKey = code.slice(5);
  } else if (/^F([1-9]|1[0-2])$/.test(code)) {
    mainKey = code.toLowerCase();
  } else if (code in CODE_TO_CANONICAL) {
    mainKey = CODE_TO_CANONICAL[code];
  } else if (lowerKey in KEY_TO_CANONICAL) {
    mainKey = KEY_TO_CANONICAL[lowerKey];
  } else if (/^[a-z0-9\[\]\\.,'\/\-=;`]$/.test(lowerKey)) {
    mainKey = lowerKey;
  } else if (/^f([1-9]|1[0-2])$/.test(lowerKey)) {
    mainKey = lowerKey;
  }

  if (!mainKey) {
    return { kind: "ignore" };
  }

  // Step 3: 按标准 macOS 顺序拼接修饰键，并阻止无修饰键的普通字符误录
  const mods: string[] = [];
  if (ev.metaKey) mods.push("cmd");
  if (ev.ctrlKey) mods.push("ctrl");
  if (ev.altKey) mods.push("opt");
  if (ev.shiftKey) mods.push("shift");

  if (mods.length === 0 && !ALLOWED_SINGLE_KEYS.has(mainKey)) {
    return { kind: "ignore" };
  }

  return { kind: "recorded", keys: [...mods, mainKey] };
}

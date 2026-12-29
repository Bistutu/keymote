<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import { BUILTIN_KEYMAP_PRESETS } from "../lib/mockData";
import {
  DEFAULT_SESSION_SWITCH_DETENTS,
  LAYER_SWITCH_OPTIONS,
  SESSION_SWITCH_DETENTS_OPTIONS,
  describeKnobRotaryMode,
  describeLayerSwitchHint,
  detectLayerSwitchMode,
  formatLayerShortName,
  formatVirtualPreview,
  getPresetShortName,
  resolveLayerPreviews,
} from "../lib/studioHelpers";
import {
  ACTION_BY_ID,
  ACTION_CATALOG,
  type ActionID,
  type ConcreteLayerSwitchMode,
  type ControlIndex,
  type GestureKind,
  type HardwareSettings,
  type KeyMode,
  type KeyPreview,
  type KeymapPresetInfo,
  type LayerConfig,
  type PTTConfig,
  type StudioState,
  type TargetSummary,
} from "../types/studio";
import Au05Hardware, { type SelectedSlot } from "./Au05Hardware.vue";
import ModeManagerModal from "./ModeManagerModal.vue";
import ScenePickerModal from "./ScenePickerModal.vue";
import MacSelect, { type MacSelectOption } from "./ui/MacSelect.vue";
import MacSwitch from "./ui/MacSwitch.vue";

const props = defineProps<{
  state: StudioState;
  activeTarget: TargetSummary | null;
}>();

const emit = defineEmits<{
  selectLayer: [layerIndex: number];
  applyPreset: [presetId: string];
  openSavePreset: [editing: KeymapPresetInfo | null];
  openImportPreset: [];
  exportPreset: [presetId: string, title: string];
  deletePreset: [presetId: string];
  resetLayer: [layerIndex: number];
  updateLayer: [layer: LayerConfig];
  updateLayers: [layers: LayerConfig[], activeLayer: number];
  setLayerSwitchMode: [mode: ConcreteLayerSwitchMode, bidirectional: boolean];
  updatePtt: [ptt: PTTConfig];
  updateHardwareSettings: [settings: HardwareSettings];
  triggerControl: [control: ControlIndex, gesture: GestureKind];
  simulateKeyHold: [control: ControlIndex, down: boolean];
}>();

const selectedSlot = ref<SelectedSlot>("knob");
const knobAngle = ref(0);
const knobFlash = ref<"cw" | "ccw" | null>(null);
const virtualPressedKey = ref<number | null>(null);
const virtualKnobPressed = ref(false);
const rippleSeq = ref<Record<number, number>>({ 0: 0, 1: 0, 2: 0 });
const previewHint = ref<string | null>(null);
const savedWhisper = ref(false);
const heldPttControl = ref<ControlIndex | null>(null);

const scenePickerOpen = ref(false);
const modeManagerOpen = ref(false);
const moreMenuOpen = ref(false);
const moreBtnRef = ref<HTMLButtonElement | null>(null);
const moreMenuRef = ref<HTMLDivElement | null>(null);
const moreMenuStyle = ref<Record<string, string>>({});

const switchPopoverOpen = ref(false);
const switchHintBtnRef = ref<HTMLButtonElement | null>(null);
const switchPopoverRef = ref<HTMLDivElement | null>(null);
const switchPopoverStyle = ref<Record<string, string>>({});
const modeScrollTrackRef = ref<HTMLDivElement | null>(null);

let previewTimer: ReturnType<typeof setTimeout> | null = null;
let flashTimer: ReturnType<typeof setTimeout> | null = null;
let pressTimer: ReturnType<typeof setTimeout> | null = null;
let savedTimer: ReturnType<typeof setTimeout> | null = null;

// 显示底部虚拟预览胶囊并在 2.4 秒后自动收起
function flashPreview(text: string) {
  previewHint.value = text;
  if (previewTimer) clearTimeout(previewTimer);
  previewTimer = setTimeout(() => {
    previewHint.value = null;
  }, 2400);
}

// 展示右上角“已保存”轻提示并在 1.8 秒后隐藏
function flashSaved() {
  savedWhisper.value = true;
  if (savedTimer) clearTimeout(savedTimer);
  savedTimer = setTimeout(() => {
    savedWhisper.value = false;
  }, 1800);
}

// 计算顶栏右侧「···」更多操作菜单贴合按钮下方的固定坐标
function updateMoreMenuPosition() {
  // Step 1: 读取触发按钮位置并限定菜单右对齐与视口边距
  const btn = moreBtnRef.value;
  if (!btn) return;
  const rect = btn.getBoundingClientRect();
  const width = 164;
  const left = Math.max(8, Math.min(Math.round(rect.right - width), window.innerWidth - width - 8));

  // Step 2: 写入固定定位样式使菜单贴合按钮正下方展开
  moreMenuStyle.value = {
    position: "fixed",
    left: `${left}px`,
    top: `${Math.round(rect.bottom + 6)}px`,
    width: `${width}px`,
    transformOrigin: "top right",
  };
}

// 关闭顶栏更多操作浮层并按需归还焦点
function closeMoreMenu(restoreFocus = false) {
  if (!moreMenuOpen.value) return;
  moreMenuOpen.value = false;
  if (restoreFocus) {
    moreBtnRef.value?.focus();
  }
}

// 切换顶栏「···」更多操作菜单展开态
async function toggleMoreMenu() {
  // Step 1: 已展开时直接收起，否则先定位并打开菜单
  if (moreMenuOpen.value) {
    closeMoreMenu(false);
    return;
  }
  updateMoreMenuPosition();
  moreMenuOpen.value = true;

  // Step 2: 等待下一帧挂载完成再二次校准坐标
  await nextTick();
  updateMoreMenuPosition();
}

// 从更多菜单打开模式与切换管理弹窗
function onMoreManageModes() {
  closeMoreMenu(false);
  modeManagerOpen.value = true;
}

// 从更多菜单触发保存当前方案
function onMoreSavePreset() {
  closeMoreMenu(false);
  emit("openSavePreset", null);
}

// 从更多菜单触发导入方案 JSON
function onMoreImportPreset() {
  closeMoreMenu(false);
  emit("openImportPreset");
}

// 从更多菜单导出当前实时键位方案
function onMoreExportCurrent() {
  closeMoreMenu(false);
  emit("exportPreset", "current", activePresetShortName.value);
}

// 从更多菜单恢复当前层默认键位
function onMoreResetLayer() {
  closeMoreMenu(false);
  emit("resetLayer", props.state.activeLayer);
}

// 计算左底部切换方式快捷浮层锚定在提示按钮上方的固定坐标
function updateSwitchPopoverPosition() {
  // Step 1: 读取提示按钮矩形并限定浮层宽度与视口左右边距
  const btn = switchHintBtnRef.value;
  if (!btn) return;
  const rect = btn.getBoundingClientRect();
  const width = 188;
  const centerLeft = Math.round(rect.left + rect.width / 2 - width / 2);
  const left = Math.max(8, Math.min(centerLeft, window.innerWidth - width - 8));
  const bottom = Math.max(8, Math.round(window.innerHeight - rect.top + 6));

  // Step 2: 写入固定定位样式使浮层向上展开
  switchPopoverStyle.value = {
    position: "fixed",
    left: `${left}px`,
    bottom: `${bottom}px`,
    width: `${width}px`,
    transformOrigin: "bottom center",
  };
}

// 关闭左底部切换方式快捷浮层并按需归还焦点
function closeSwitchPopover(restoreFocus = false) {
  if (!switchPopoverOpen.value) return;
  switchPopoverOpen.value = false;
  if (restoreFocus) {
    switchHintBtnRef.value?.focus();
  }
}

// 点击左底部切换提示时展开快捷选择浮层（单模式时直接打开管理弹窗）
async function onClickLayerSwitchHint() {
  // Step 1: 单模式直接进入管理弹窗方便用户添加模式
  if (props.state.layers.length <= 1) {
    closeMoreMenu(false);
    modeManagerOpen.value = true;
    return;
  }
  closeMoreMenu(false);
  if (switchPopoverOpen.value) {
    closeSwitchPopover(false);
    return;
  }

  // Step 2: 定位并打开快捷切换方式浮层
  updateSwitchPopoverPosition();
  switchPopoverOpen.value = true;
  await nextTick();
  updateSwitchPopoverPosition();
}

// 在左底部浮层中一键切换全部模式的硬件切换方式
function onQuickPickSwitchMode(mode: ConcreteLayerSwitchMode) {
  const preserveBidir =
    detectedSwitchState.value.bidirectional && (mode === "k3_short" || mode === "knob_press");
  closeSwitchPopover(false);
  emit("setLayerSwitchMode", mode, preserveBidir);
  flashSaved();
}

// 从左底部快捷浮层进入完整模式与顺序管理弹窗
function onOpenManagerFromPopover() {
  closeSwitchPopover(false);
  modeManagerOpen.value = true;
}

// 接收模式管理弹窗保存结果并转发到上层桥接调用
function onSaveModes(layers: LayerConfig[], activeLayer: number) {
  modeManagerOpen.value = false;
  emit("updateLayers", layers, activeLayer);
  flashSaved();
}

// 捕获 Escape 键收起顶栏更多菜单或左底部切换方式浮层
function onDocumentKeydown(ev: KeyboardEvent) {
  // Step 1: 优先关闭左底部切换方式浮层，再检查顶栏更多菜单
  if (ev.key !== "Escape") return;
  if (switchPopoverOpen.value) {
    ev.preventDefault();
    ev.stopPropagation();
    closeSwitchPopover(true);
    return;
  }
  if (!moreMenuOpen.value) return;
  ev.preventDefault();
  ev.stopPropagation();
  closeMoreMenu(true);
}

// 点击浮层及触发按钮外部时收起浮层
function onDocumentPointerDown(ev: PointerEvent) {
  // Step 1: 读取点击目标并分别判断更多菜单与切换方式浮层外部点击
  const target = ev.target as Node | null;
  if (!target) return;
  if (moreMenuOpen.value && !moreBtnRef.value?.contains(target) && !moreMenuRef.value?.contains(target)) {
    closeMoreMenu(false);
  }
  if (
    switchPopoverOpen.value &&
    !switchHintBtnRef.value?.contains(target) &&
    !switchPopoverRef.value?.contains(target)
  ) {
    closeSwitchPopover(false);
  }
}

// 窗口尺寸变化时关闭更多操作与切换方式浮层
function onWindowResize() {
  closeMoreMenu(false);
  closeSwitchPopover(false);
}

onMounted(() => {
  document.addEventListener("keydown", onDocumentKeydown, true);
  document.addEventListener("pointerdown", onDocumentPointerDown, true);
  window.addEventListener("resize", onWindowResize);
});

onUnmounted(() => {
  document.removeEventListener("keydown", onDocumentKeydown, true);
  document.removeEventListener("pointerdown", onDocumentPointerDown, true);
  window.removeEventListener("resize", onWindowResize);
  if (previewTimer) clearTimeout(previewTimer);
  if (flashTimer) clearTimeout(flashTimer);
  if (pressTimer) clearTimeout(pressTimer);
  if (savedTimer) clearTimeout(savedTimer);
  if (heldPttControl.value !== null) {
    const held = heldPttControl.value;
    heldPttControl.value = null;
    emit("simulateKeyHold", held, false);
  }
});

const currentLayer = computed<LayerConfig>(
  () => props.state.layers[props.state.activeLayer] ?? props.state.layers[0]
);

const allPresets = computed<KeymapPresetInfo[]>(() =>
  props.state.keymapPresets && props.state.keymapPresets.length > 0
    ? props.state.keymapPresets
    : BUILTIN_KEYMAP_PRESETS
);

const activePresetId = computed(() => props.state.keymapPreset || "classic_three_layer");

const isCustomUnsaved = computed(() => activePresetId.value === "custom");

const activePresetShortName = computed(() => {
  if (isCustomUnsaved.value) return "自定义方案";
  const matched = allPresets.value.find((p) => p.id === activePresetId.value);
  return matched ? getPresetShortName(matched) : "场景方案";
});

const currentRotaryMode = computed(() => describeKnobRotaryMode(currentLayer.value));

const previews = computed<KeyPreview[]>(() => {
  if (props.state.keyPreviews && props.state.keyPreviews.length === 3) {
    return props.state.keyPreviews;
  }
  return resolveLayerPreviews(
    currentLayer.value,
    props.activeTarget?.status ?? "idle",
    props.state.ptt,
    props.state.pttActive
  );
});

const slotTabs: { id: SelectedSlot; label: string }[] = [
  { id: "knob", label: "旋钮" },
  { id: "key0", label: "K1" },
  { id: "key1", label: "K2" },
  { id: "key2", label: "K3" },
];

const layerSwitchHint = computed(() =>
  describeLayerSwitchHint(currentLayer.value, props.state.layers.length)
);

const detectedSwitchState = computed(() => detectLayerSwitchMode(props.state.layers));

const modeSegWidthClass = computed(() => {
  const count = props.state.layers.length;
  if (count <= 2) return "w-[138px] min-[840px]:w-[168px]";
  if (count === 3) return "w-[178px] min-[840px]:w-[218px]";
  return "w-[216px] min-[840px]:w-[264px]";
});

// 当模式数量在 5..8 档滚动模式时，自动将当前活动模式标签滚入可视区域
watch(
  () => [props.state.activeLayer, props.state.layers.length],
  async ([activeIdx, count]) => {
    if (count < 5) return;
    await nextTick();
    const container = modeScrollTrackRef.value;
    const activeBtn = container?.querySelector<HTMLElement>(`[data-testid="layer-tab-${activeIdx}"]`);
    activeBtn?.scrollIntoView({ inline: "nearest", block: "nearest" });
  }
);

const selectedSlotIndex = computed(() =>
  Math.max(0, slotTabs.findIndex((t) => t.id === selectedSlot.value))
);

const selectedKeyIndex = computed<0 | 1 | 2 | null>(() => {
  if (selectedSlot.value === "key0") return 0;
  if (selectedSlot.value === "key1") return 1;
  if (selectedSlot.value === "key2") return 2;
  return null;
});

const selectedKeySlot = computed(() =>
  selectedKeyIndex.value !== null ? currentLayer.value.keys[selectedKeyIndex.value] : null
);

const isSelectedPTT = computed(() => selectedKeySlot.value?.mode === "push_to_talk");

const actionSelectOptions = computed<MacSelectOption[]>(() =>
  ACTION_CATALOG.map((item) => ({
    value: item.id,
    label: item.label,
    group: item.category,
  }))
);

const normalizedSelectedKeyDouble = computed<string>(() => {
  const raw = selectedKeySlot.value?.double;
  return raw && raw !== "none" ? raw : "none";
});

const hasSelectedKeyDouble = computed(() => normalizedSelectedKeyDouble.value !== "none");

const knobDoublePressOptions = computed<MacSelectOption[]>(() => [
  { value: "none", label: "不启用" },
  ...actionSelectOptions.value,
]);

const knobHasSessionSwitch = computed(() => {
  const { cw, ccw } = currentLayer.value.knob;
  return cw === "next_session" || cw === "prev_session" || ccw === "next_session" || ccw === "prev_session";
});

const sessionSwitchDetents = computed(() => {
  const raw = props.state.device.settings.sessionSwitchDetents;
  return raw && raw > 0 ? raw : DEFAULT_SESSION_SWITCH_DETENTS;
});

// 仅更新会话切换旋钮灵敏度并保留已持久化的其他硬件参数
function updateSessionSwitchDetents(detents: number) {
  emit("updateHardwareSettings", {
    ...props.state.device.settings,
    sessionSwitchDetents: detents,
  });
  flashSaved();
}

// 返回指定按键的“按两次”动作短标签，未启用或 PTT 模式时返回空字符串
function keyDoubleShortLabel(idx: 0 | 1 | 2): string {
  const slot = currentLayer.value.keys[idx];
  if (!slot || slot.mode === "push_to_talk") return "";
  if (!slot.double || slot.double === "none") return "";
  return ACTION_BY_ID[slot.double]?.shortLabel ?? slot.double;
}

// 格式化左侧键帽标注卡上简洁的双击手势提示（如“双击追加”“双击取消”“双击拒绝”“双击上一模式”）
function keyDoubleChipLabel(idx: 0 | 1 | 2): string {
  // Step 1: 过滤 PTT 模式或未启用双击的按键槽位
  const slot = currentLayer.value.keys[idx];
  if (!slot || slot.mode === "push_to_talk") return "";
  if (!slot.double || slot.double === "none") return "";

  // Step 2: 按动作类型输出最简洁的自然中文短语
  if (slot.double === "append_send") return "双击追加";
  if (slot.double === "smart_cancel") {
    return props.activeTarget?.status === "waiting_approval" ? "双击拒绝" : "双击取消";
  }
  if (slot.double === "prev_layer") {
    return "双击上一模式";
  }
  return `双击 ${keyDoubleShortLabel(idx)}`;
}

const normalizedKnobDoublePress = computed<string>(() => {
  const raw = currentLayer.value.knob.doublePress;
  return raw && raw !== "none" ? raw : "none";
});

const hasKnobDoublePress = computed(() => normalizedKnobDoublePress.value !== "none");

const knobDoublePressShortLabel = computed(() => {
  const val = normalizedKnobDoublePress.value;
  if (val === "none") return "";
  return ACTION_BY_ID[val as ActionID]?.shortLabel ?? val;
});

const targetOverrideOptions = computed<MacSelectOption[]>(() => [
  { value: "", label: "跟随当前激活目标" },
  ...props.state.targets.map((t) => ({
    value: t.id,
    label: `固定发送到 ${t.name}`,
  })),
]);

const pttTriggerOptions: MacSelectOption[] = [
  { value: "right_opt", label: "右 Option（豆包默认）" },
  { value: "fn", label: "Fn / Globe" },
  { value: "right_cmd", label: "右 Command" },
  { value: "left_opt", label: "左 Option" },
  { value: "custom", label: "自定义按键..." },
];

const pttTriggerPreset = ref("right_opt");
const pttCustomKey = ref("");
let lastSyncedPttKeys = "";

// 仅在服务端 triggerKeys 实际变化时同步本地预设与自定义输入框，避免无关广播清空编辑态
function syncPTTFields(ptt: PTTConfig, force = false) {
  // Step 1: 计算规范触发键字符串并跳过无变化的重复快照
  const joined = (ptt.triggerKeys ?? ["right_opt"]).join("+");
  if (!force && joined === lastSyncedPttKeys) return;
  lastSyncedPttKeys = joined;

  // Step 2: 匹配内置预设或回填自定义组合键
  const known = ["right_opt", "fn", "right_cmd", "left_opt"];
  if (known.includes(joined)) {
    pttTriggerPreset.value = joined;
    pttCustomKey.value = "";
  } else {
    pttTriggerPreset.value = "custom";
    pttCustomKey.value = joined;
  }
}

watch(
  () => props.state.ptt.triggerKeys,
  () => syncPTTFields(props.state.ptt),
  { immediate: true, deep: true }
);

// 深拷贝当前功能层配置以便不可变更新
function cloneLayer(): LayerConfig {
  return JSON.parse(JSON.stringify(currentLayer.value)) as LayerConfig;
}

// 根据键槽模式、动作与目标覆盖推导当前按键的简洁展示标签
function deriveKeySlotLabel(slot: {
  mode?: KeyMode;
  short: ActionID;
  targetOverride?: string;
}): string {
  if (slot.mode === "push_to_talk") return "按住说话 (豆包)";
  if (slot.short === "focus" && slot.targetOverride) {
    return props.state.targets.find((t) => t.id === slot.targetOverride)?.name || slot.targetOverride;
  }
  return ACTION_BY_ID[slot.short]?.shortLabel ?? slot.short;
}

// 切换当前选中物理按键的“按键动作”或“按住说话”模式
function setKeyMode(mode: KeyMode) {
  // Step 1: 拷贝当前层并更新指定键位模式，切为按住说话时清理目标覆盖避免跳窗
  const idx = selectedKeyIndex.value;
  if (idx === null) return;
  const next = cloneLayer();
  next.keys[idx].mode = mode;
  if (mode === "push_to_talk") {
    next.keys[idx].targetOverride = undefined;
  }
  next.keys[idx].label = deriveKeySlotLabel(next.keys[idx]);
  next.keys[idx].doubleTarget = undefined;

  // Step 2: 即时提交到后端并闪现“已保存”提示
  emit("updateLayer", next);
  flashSaved();
}

// 更新当前选中物理按键的短按、双击、长按或覆盖目标字段
function updateKeyField(field: "short" | "double" | "long" | "targetOverride", value: string) {
  // Step 1: 拷贝当前层并按字段类型规范化赋值，统一清理遗留 doubleTarget 以免双击仍指向旧目标
  const idx = selectedKeyIndex.value;
  if (idx === null) return;
  const next = cloneLayer();
  next.keys[idx].doubleTarget = undefined;
  if (field === "targetOverride") {
    next.keys[idx].targetOverride = value || undefined;
    next.keys[idx].label = deriveKeySlotLabel(next.keys[idx]);
  } else if (field === "double") {
    next.keys[idx].double = value === "none" ? "none" : (value as ActionID);
  } else {
    next.keys[idx][field] = value as ActionID;
    if (field === "short") {
      next.keys[idx].label = deriveKeySlotLabel(next.keys[idx]);
    }
  }

  // Step 2: 提交层配置变更并反馈保存状态
  emit("updateLayer", next);
  flashSaved();
}

// 更新当前功能层旋钮的旋转、短按、双击或长按动作绑定
function updateKnobField(field: "cw" | "ccw" | "press" | "doublePress" | "longPress", value: string) {
  // Step 1: 拷贝当前层并写入指定旋钮动作
  const next = cloneLayer();
  if (field === "doublePress") {
    next.knob.doublePress = value === "none" ? "none" : (value as ActionID);
  } else {
    next.knob[field] = value as ActionID;
  }

  // Step 2: 立即提交层配置更新并闪现已保存状态
  emit("updateLayer", next);
  flashSaved();
}

// 提交豆包按住说话配置的增量修改并提示已保存
function emitPTTPatch(patch: Partial<PTTConfig>) {
  emit("updatePtt", { ...props.state.ptt, ...patch });
  flashSaved();
}

// 响应语音热键下拉框切换，内置预设直接生效
function onPTTPresetChange(val: string | number) {
  const preset = String(val);
  pttTriggerPreset.value = preset;
  if (preset !== "custom") {
    emitPTTPatch({ enabled: true, triggerKeys: [preset] });
  }
}

// 拆分并保存用户自定义的语音组合键
function saveCustomPTTKeys() {
  const keys = pttCustomKey.value
    .split("+")
    .map((k) => k.trim().toLowerCase())
    .filter(Boolean);
  emitPTTPatch({ enabled: true, triggerKeys: keys.length > 0 ? keys : ["right_opt"] });
}

/* ---- 100% Pure Virtual Hardware Preview Handlers (ZERO OS side effects!) ---- */

// 递增指定键位的涟漪动画序列号以触发单次按压波纹
function triggerRipple(idx: 0 | 1 | 2) {
  rippleSeq.value = {
    ...rippleSeq.value,
    [idx]: (rippleSeq.value[idx] ?? 0) + 1,
  };
}

// 处理虚拟示意图按键按下事件（仅界面预览，不发送真实按键）
function onPreviewKeyDown(idx: 0 | 1 | 2) {
  // Step 1: 选中该槽位并触发虚拟按下与涟漪动效
  selectedSlot.value = `key${idx}` as SelectedSlot;
  virtualPressedKey.value = idx;
  triggerRipple(idx);

  // Step 2: 若为按住说话模式则展示豆包语音预览文案
  const slot = currentLayer.value.keys[idx];
  if (slot.mode === "push_to_talk") {
    flashPreview(
      formatVirtualPreview({
        kind: "ptt_hold",
        label: previews.value[idx]?.label || "按住说话",
        targetName: props.activeTarget?.name,
        triggerKeys: props.state.ptt.triggerKeys,
        jumpToTargetApp: Boolean(props.state.ptt.jumpToTargetApp),
      })
    );
  }
}

// 处理虚拟示意图按键松开事件并还原按压态
function onPreviewKeyUp(idx: 0 | 1 | 2) {
  // Step 1: 释放当前虚拟按键高亮
  if (virtualPressedKey.value === idx) {
    virtualPressedKey.value = null;
  }

  // Step 2: 若处于 PTT 按住预览则切换为松开结束语音提示
  const slot = currentLayer.value.keys[idx];
  if (slot.mode === "push_to_talk" && previewHint.value?.includes("按住")) {
    flashPreview(
      formatVirtualPreview({
        kind: "ptt_release",
        label: "按住说话",
        targetName: props.activeTarget?.name,
      })
    );
  }
}

// 处理虚拟示意图按键短按点击预览（零系统副作用）
function onPreviewKeyClick(idx: 0 | 1 | 2) {
  // Step 1: 选中键位并跳过已由按住处理的 PTT 键
  selectedSlot.value = `key${idx}` as SelectedSlot;
  const slot = currentLayer.value.keys[idx];
  if (slot.mode === "push_to_talk") return;

  // Step 2: 展示该键短按语义的纯界面预览提示
  flashPreview(
    formatVirtualPreview({
      kind: "key_short",
      label: previews.value[idx]?.label || ACTION_BY_ID[slot.short]?.shortLabel || slot.short,
      targetName: props.activeTarget?.name,
    })
  );
}

// 处理标注卡片上“按两次”提示的纯界面预览
function previewKeyDouble(idx: 0 | 1 | 2) {
  // Step 1: 选中键位、触发涟漪并展示按两次动作预览文案
  selectedSlot.value = `key${idx}` as SelectedSlot;
  triggerRipple(idx);
  flashPreview(
    formatVirtualPreview({
      kind: "key_double",
      label: keyDoubleShortLabel(idx),
      targetName: props.activeTarget?.name,
    })
  );
}

// 处理旋钮短按纯界面预览
function onPreviewKnobPress() {
  // Step 1: 选中旋钮并播放短促按压回弹动画
  selectedSlot.value = "knob";
  virtualKnobPressed.value = true;
  if (pressTimer) clearTimeout(pressTimer);
  pressTimer = setTimeout(() => {
    virtualKnobPressed.value = false;
  }, 170);

  // Step 2: 展示旋钮短按动作的纯界面预览文案
  const label = ACTION_BY_ID[currentLayer.value.knob.press]?.shortLabel || currentLayer.value.knob.press;
  flashPreview(formatVirtualPreview({ kind: "knob_press", label, targetName: props.activeTarget?.name }));
}

// 处理旋钮双击纯界面预览
function previewKnobDouble() {
  // Step 1: 选中旋钮并触发短暂按压反馈
  selectedSlot.value = "knob";
  virtualKnobPressed.value = true;
  if (pressTimer) clearTimeout(pressTimer);
  pressTimer = setTimeout(() => {
    virtualKnobPressed.value = false;
  }, 180);

  // Step 2: 显示当前配置的双击动作或关闭说明
  flashPreview(
    formatVirtualPreview({
      kind: "knob_double",
      label: knobDoublePressShortLabel.value,
      targetName: props.activeTarget?.name,
    })
  );
}

// 处理旋钮顺/逆时针旋转纯界面预览（仅旋转角度与提示，不滚动外部窗口）
function onPreviewKnobRotate(dir: "cw" | "ccw") {
  // Step 1: 更新旋钮角度与方向高亮弧线
  selectedSlot.value = "knob";
  knobAngle.value += dir === "cw" ? 32 : -32;
  knobFlash.value = dir;
  if (flashTimer) clearTimeout(flashTimer);
  flashTimer = setTimeout(() => {
    knobFlash.value = null;
  }, 240);

  // Step 2: 展示对应旋转方向的纯界面预览提示
  const actionId = dir === "cw" ? currentLayer.value.knob.cw : currentLayer.value.knob.ccw;
  const label = ACTION_BY_ID[actionId]?.shortLabel || actionId;
  flashPreview(
    formatVirtualPreview({
      kind: dir === "cw" ? "knob_cw" : "knob_ccw",
      label,
      targetName: props.activeTarget?.name,
    })
  );
}

/* ---- Explicit Opt-In Real-Machine Test Triggers ---- */

// 显式按住“实机测试”按钮时记录精确控件索引并向后端发送 PTT 按下事件
function onRealTestPTTDown() {
  if (selectedKeyIndex.value === null) return;
  const ctrl = selectedKeyIndex.value as ControlIndex;
  heldPttControl.value = ctrl;
  emit("simulateKeyHold", ctrl, true);
}

// 松开“实机测试”按钮时释放此前按住的精确控件索引，防止切换槽位后状态卡死
function onRealTestPTTUp() {
  if (heldPttControl.value === null) return;
  const ctrl = heldPttControl.value;
  heldPttControl.value = null;
  emit("simulateKeyHold", ctrl, false);
}
</script>

<template>
  <div class="flex h-full flex-col justify-center overflow-hidden" data-testid="device-studio-view">
    <div
      class="meso-studio-container flex min-h-0 flex-1 flex-col overflow-hidden"
      style="max-height: clamp(460px, 96cqh, 610px);"
    >
      <!-- Top Control Bar (Single Calm Row: Scene Trigger | Adaptive Mode Switcher + Manage + Overflow) -->
      <div class="flex shrink-0 items-center justify-between gap-2 px-5 pt-2 pb-2.5">
        <div class="flex min-w-0 flex-1 items-center gap-2">
          <!-- Scene Picker Trigger Pill -->
          <button
            type="button"
            data-testid="studio-scene-trigger"
            aria-haspopup="dialog"
            :aria-expanded="scenePickerOpen"
            class="studio-scene-trigger ui-pressable inline-flex h-[30px] max-w-[152px] shrink-0 items-center gap-1.5 rounded-[8px] px-2.5 text-[13px] font-medium cursor-pointer"
            @click="closeMoreMenu(false); closeSwitchPopover(false); scenePickerOpen = true"
          >
            <svg width="13" height="13" viewBox="0 0 16 16" fill="none" class="shrink-0 text-[var(--p-text-2)]" aria-hidden="true">
              <rect x="2.2" y="2.2" width="4.6" height="4.6" rx="1.1" stroke="currentColor" stroke-width="1.3" />
              <rect x="9.2" y="2.2" width="4.6" height="4.6" rx="1.1" stroke="currentColor" stroke-width="1.3" />
              <rect x="2.2" y="9.2" width="4.6" height="4.6" rx="1.1" stroke="currentColor" stroke-width="1.3" />
              <rect x="9.2" y="9.2" width="4.6" height="4.6" rx="1.1" stroke="currentColor" stroke-width="1.3" />
            </svg>
            <span class="truncate text-[var(--p-text)]">{{ activePresetShortName }}</span>
            <span
              v-if="isCustomUnsaved"
              class="h-1.5 w-1.5 shrink-0 rounded-full"
              style="background: var(--p-accent);"
              aria-label="未保存修改"
            />
            <svg width="11" height="11" viewBox="0 0 14 14" fill="none" class="shrink-0 text-[var(--p-text-3)]" aria-hidden="true">
              <path
                d="M3.8 5.4L7 8.6l3.2-3.2"
                stroke="currentColor"
                stroke-width="1.5"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </button>

          <span class="h-3.5 w-px shrink-0 bg-[var(--p-line)]" aria-hidden="true" />

          <!-- Adaptive Mode Switcher: 1 Mode Pill / 2..4 Segmented Glide / 5..8 Scrollable Track -->
          <div
            v-if="state.layers.length <= 1"
            role="tablist"
            aria-label="按键功能层"
            data-testid="layer-switcher"
            class="flex h-[30px] shrink-0 items-center rounded-[8px] px-2.5 text-[13px] font-medium"
            style="background: var(--p-field); color: var(--p-text); box-shadow: inset 0 0 0 0.5px var(--p-line-subtle);"
          >
            <button
              type="button"
              role="tab"
              aria-selected="true"
              data-testid="layer-tab-0"
              class="truncate whitespace-nowrap text-[13px] font-medium text-[var(--p-text)]"
            >
              {{ formatLayerShortName(state.layers[0], 0) }}
            </button>
          </div>

          <div
            v-else-if="state.layers.length <= 4"
            class="seg-track h-[30px] shrink-0"
            :class="modeSegWidthClass"
            :style="{
              '--seg-count': state.layers.length,
              '--seg-index': Math.min(state.activeLayer, Math.max(0, state.layers.length - 1)),
            }"
            role="tablist"
            aria-label="按键功能层"
            data-testid="layer-switcher"
          >
            <span class="seg-thumb" aria-hidden="true" />
            <button
              v-for="(layer, idx) in state.layers"
              :key="layer.id ?? layer.index"
              type="button"
              role="tab"
              :aria-selected="state.activeLayer === idx"
              :data-testid="`layer-tab-${idx}`"
              class="seg-btn min-w-0 px-1"
              :class="state.activeLayer === idx ? 'is-active' : ''"
              @click="emit('selectLayer', idx)"
            >
              <span class="truncate">{{ formatLayerShortName(layer, idx) }}</span>
            </button>
          </div>

          <div
            v-else
            ref="modeScrollTrackRef"
            class="mode-scroll-track h-[30px] min-w-0 flex-1 max-w-[320px]"
            role="tablist"
            aria-label="按键功能层"
            data-testid="layer-switcher"
          >
            <button
              v-for="(layer, idx) in state.layers"
              :key="layer.id ?? layer.index"
              type="button"
              role="tab"
              :aria-selected="state.activeLayer === idx"
              :data-testid="`layer-tab-${idx}`"
              class="mode-scroll-tab"
              :class="state.activeLayer === idx ? 'is-active' : ''"
              @click="emit('selectLayer', idx)"
            >
              {{ formatLayerShortName(layer, idx) }}
            </button>
          </div>

          <button
            type="button"
            data-testid="studio-manage-modes-btn"
            title="管理模式数量与切换方式"
            aria-label="管理模式数量与切换方式"
            class="studio-manage-btn ui-pressable inline-flex h-[30px] w-[30px] shrink-0 items-center justify-center rounded-[8px] text-[var(--p-text-2)] cursor-pointer"
            @click="closeMoreMenu(false); closeSwitchPopover(false); modeManagerOpen = true"
          >
            <svg width="13" height="13" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <path d="M8 3.2v9.6M3.2 8h9.6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
            </svg>
          </button>
        </div>

        <div class="flex shrink-0 items-center gap-1.5">
          <span
            v-if="state.pttActive"
            data-testid="ptt-active-badge"
            class="status-pill status-pill-done tabular-nums"
          >
            <span class="h-1.5 w-1.5 rounded-full status-dot-done" />
            正在录音
          </span>

          <button
            ref="moreBtnRef"
            type="button"
            data-testid="studio-more-btn"
            aria-label="更多键位操作"
            aria-haspopup="menu"
            :aria-expanded="moreMenuOpen"
            class="meso-icon-btn"
            @click.stop="toggleMoreMenu"
          >
            <svg width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <circle cx="3.5" cy="8" r="1.25" fill="currentColor" />
              <circle cx="8" cy="8" r="1.25" fill="currentColor" />
              <circle cx="12.5" cy="8" r="1.25" fill="currentColor" />
            </svg>
          </button>
        </div>
      </div>

      <!-- Main 2-Column Studio Body -->
      <div
        class="flex min-h-0 flex-1 gap-4 overflow-hidden px-5 pb-4"
        style="--au05-scale: clamp(0.90px, 0.175cqh, 1.18px);"
      >
        <!-- Left Hardware Plinth (100% Pure Virtual Preview, Scales Proportionally) -->
        <div
          class="flex shrink-0 flex-col items-center justify-between rounded-[14px] px-3 py-3.5"
          style="width: clamp(228px, 38cqw, 312px); background: var(--p-card);"
        >
          <div class="flex w-full items-center justify-between gap-2 text-[12px] text-[var(--p-text-2)]">
            <span class="shrink-0 font-medium text-[var(--p-text)]">AU05 预览</span>
            <span class="truncate tabular-nums">{{ activeTarget?.name ?? "未选目标" }}</span>
          </div>

          <div class="my-1 flex items-center" style="gap: clamp(10px, 1.8cqw, 16px);">
            <Au05Hardware
              mode="studio"
              :layer="currentLayer"
              :previews="previews"
              :active-status="activeTarget?.status ?? 'idle'"
              :ptt-active="state.pttActive"
              :selected-slot="selectedSlot"
              :pressed-controls="state.device.pressedControls"
              :knob-angle="knobAngle"
              :knob-flash="knobFlash"
              :virtual-pressed-key="virtualPressedKey"
              :virtual-knob-pressed="virtualKnobPressed"
              :ripple-seq="rippleSeq"
              @select-slot="selectedSlot = $event"
              @preview-key-down="onPreviewKeyDown"
              @preview-key-up="onPreviewKeyUp"
              @preview-key-click="onPreviewKeyClick"
              @preview-knob-press="onPreviewKnobPress"
              @preview-knob-rotate="onPreviewKnobRotate"
            />

            <!-- Simplified 4-Row Slot Callout Strip proportionally aligned to Knob + K1/K2/K3 -->
            <div
              class="flex flex-col justify-between"
              style="
                height: calc(280 * var(--au05-scale));
                width: clamp(104px, 17cqw, 134px);
                padding-top: calc(48 * var(--au05-scale));
                padding-bottom: calc(10 * var(--au05-scale));
              "
            >
              <!-- Knob Callout -->
              <div
                class="ui-pressable flex flex-col gap-0.5 rounded-[8px] px-2 py-1.5 text-left cursor-pointer"
                :style="{
                  background: selectedSlot === 'knob' ? 'var(--p-elevated)' : 'transparent',
                  boxShadow: selectedSlot === 'knob' ? 'var(--p-ring-strong)' : 'none',
                }"
                @click="onPreviewKnobPress"
              >
                <div class="flex items-center justify-between">
                  <span class="font-mono text-[11px] font-semibold text-[var(--p-text-3)]">旋钮</span>
                  <div class="flex items-center gap-0.5">
                    <button
                      type="button"
                      data-testid="deck-knob-ccw"
                      aria-label="预览逆时针旋转"
                      class="ui-pressable flex h-4 w-4 items-center justify-center rounded-[4px] text-[11px] text-[var(--p-text-2)] hover:bg-[var(--p-field)]"
                      @click.stop="onPreviewKnobRotate('ccw')"
                    >
                      ↺
                    </button>
                    <button
                      type="button"
                      data-testid="deck-knob-cw"
                      aria-label="预览顺时针旋转"
                      class="ui-pressable flex h-4 w-4 items-center justify-center rounded-[4px] text-[11px] text-[var(--p-text-2)] hover:bg-[var(--p-field)]"
                      @click.stop="onPreviewKnobRotate('cw')"
                    >
                      ↻
                    </button>
                  </div>
                </div>
                <span
                  data-testid="deck-knob-mode-label"
                  class="truncate whitespace-nowrap text-[12.5px] font-medium text-[var(--p-text)]"
                >
                  旋转 · {{ currentRotaryMode }}
                </span>
                <button
                  v-if="hasKnobDoublePress"
                  type="button"
                  data-testid="deck-knob-double"
                  class="ui-pressable truncate text-left text-[11px] text-[var(--p-text-2)] hover:text-[var(--p-text)]"
                  @click.stop="previewKnobDouble"
                >
                  双击 {{ knobDoublePressShortLabel }}
                </button>
              </div>

              <!-- K1..K3 Callout Chips -->
              <div class="flex flex-col gap-1.5">
                <div
                  v-for="idx in ([0, 1, 2] as const)"
                  :key="idx"
                  class="ui-pressable flex flex-col justify-center rounded-[8px] px-2 py-1 text-left cursor-pointer"
                  :style="{
                    minHeight: 'calc(46 * var(--au05-scale))',
                    background: selectedSlot === `key${idx}` ? 'var(--p-elevated)' : 'transparent',
                    boxShadow: selectedSlot === `key${idx}` ? 'var(--p-ring-strong)' : 'none',
                  }"
                  @click="onPreviewKeyClick(idx)"
                >
                  <div class="flex items-center justify-between gap-1">
                    <span class="font-mono text-[11px] font-semibold text-[var(--p-text-3)]">
                      K{{ idx + 1 }}
                    </span>
                    <span
                      v-if="currentLayer.keys[idx].mode === 'push_to_talk'"
                      :data-testid="`deck-key-${idx + 1}-ptt-badge`"
                      class="rounded-[4px] px-1 py-0.5 text-[10.5px] font-medium"
                      style="background: var(--p-accent-soft); color: var(--p-accent);"
                    >
                      PTT
                    </span>
                  </div>
                  <span
                    :data-testid="`deck-key-${idx + 1}-label`"
                    class="truncate text-[12.5px] font-medium text-[var(--p-text)]"
                  >
                    {{ previews[idx]?.label }}
                  </span>
                  <button
                    v-if="keyDoubleChipLabel(idx)"
                    type="button"
                    :data-testid="`deck-key-${idx + 1}-double`"
                    class="ui-pressable truncate text-left text-[11px] text-[var(--p-text-2)] hover:text-[var(--p-text)]"
                    @click.stop="previewKeyDouble(idx)"
                  >
                    {{ keyDoubleChipLabel(idx) }}
                  </button>
                </div>
              </div>
            </div>
          </div>

          <!-- Single Calm 28px Footer Slot (Preview Pill Crossfade or Clickable Mode-Switch Hint) -->
          <div class="flex h-7 w-full items-center justify-center">
            <Transition name="preview-pill" mode="out-in">
              <div
                v-if="previewHint"
                key="active"
                data-testid="deck-virtual-preview"
                class="inline-flex max-w-full items-center gap-1.5 rounded-full px-2.5 py-1 text-[12px] font-medium whitespace-nowrap"
                style="background: var(--p-canvas); color: var(--p-text); box-shadow: var(--p-bento-shadow);"
              >
                <span class="h-1.5 w-1.5 shrink-0 rounded-full" style="background: var(--p-accent);" />
                <span class="truncate">{{ previewHint }}</span>
              </div>
              <button
                v-else
                ref="switchHintBtnRef"
                key="idle"
                type="button"
                data-testid="layer-switch-hint"
                aria-haspopup="menu"
                :aria-expanded="switchPopoverOpen"
                class="ui-pressable inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-[11.5px] text-[var(--p-text-3)] hover:bg-[var(--p-hover)] hover:text-[var(--p-text-2)] cursor-pointer"
                @click="onClickLayerSwitchHint"
              >
                <span>{{ layerSwitchHint.label }}</span>
                <svg
                  v-if="state.layers.length > 1"
                  width="10"
                  height="10"
                  viewBox="0 0 14 14"
                  fill="none"
                  class="shrink-0 opacity-75"
                  aria-hidden="true"
                >
                  <path
                    d="M3.8 5.4L7 8.6l3.2-3.2"
                    stroke="currentColor"
                    stroke-width="1.5"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                  />
                </svg>
              </button>
            </Transition>
          </div>
        </div>

        <!-- Right Meso Grouped Keymap Inspector -->
        <div
          class="flex min-w-0 flex-1 flex-col gap-3 overflow-y-auto overscroll-contain pr-0.5"
          data-testid="keymap-editor"
        >
          <!-- Single Header Row: Slot Segmented Bar + Quiet Saved Whisper -->
          <div class="flex items-center justify-between gap-2">
            <div
              class="seg-track h-[30px] w-full max-w-[252px]"
              style="--seg-count: 4;"
              :style="{ '--seg-index': selectedSlotIndex }"
              role="tablist"
              aria-label="选择要配置的物理按键"
            >
              <span class="seg-thumb" aria-hidden="true" />
              <button
                v-for="tab in slotTabs"
                :key="tab.id"
                type="button"
                role="tab"
                :aria-selected="selectedSlot === tab.id"
                :data-testid="`inspector-slot-${tab.id}`"
                class="seg-btn"
                :class="selectedSlot === tab.id ? 'is-active' : ''"
                @click="selectedSlot = tab.id"
              >
                {{ tab.label }}
              </button>
            </div>

            <Transition name="icon-morph">
              <span
                v-if="savedWhisper"
                data-testid="inspector-saved-whisper"
                class="inline-flex shrink-0 items-center gap-1 text-[12.5px] font-medium"
                style="color: var(--p-green);"
              >
                <svg width="12" height="12" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                  <path d="M2.4 6.2L4.9 8.7L9.6 3.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
                </svg>
                已保存
              </span>
            </Transition>
          </div>

          <!-- Grouped Settings Card 1: Slot Bindings + Single-Row Test Bar -->
          <Transition name="inspector-glide" mode="out-in">
            <div v-if="selectedKeySlot && selectedKeyIndex !== null" :key="`key-${selectedKeyIndex}`" class="space-y-3">
              <div class="meso-group">
                <div class="meso-row-compact flex-wrap">
                  <div class="meso-row-title">触发方式</div>
                  <div
                    class="seg-track h-[30px] w-[172px] shrink-0"
                    style="--seg-count: 2;"
                    :style="{ '--seg-index': isSelectedPTT ? 1 : 0 }"
                  >
                    <span class="seg-thumb" aria-hidden="true" />
                    <button
                      type="button"
                      data-testid="keymap-mode-tap-hold"
                      class="seg-btn"
                      :class="!isSelectedPTT ? 'is-active' : ''"
                      @click="setKeyMode('tap_hold')"
                    >
                      按键动作
                    </button>
                    <button
                      type="button"
                      data-testid="keymap-mode-ptt"
                      class="seg-btn"
                      :class="isSelectedPTT ? 'is-active' : ''"
                      @click="setKeyMode('push_to_talk')"
                    >
                      按住说话
                    </button>
                  </div>
                </div>

                <!-- PTT Mode Rows -->
                <template v-if="isSelectedPTT">
                  <div class="meso-row-compact" data-testid="ptt-config-card">
                    <div class="meso-row-title">豆包语音热键</div>
                    <MacSelect
                      test-id="ptt-trigger-select"
                      aria-label="豆包语音热键"
                      :model-value="pttTriggerPreset"
                      :options="pttTriggerOptions"
                      @update:model-value="onPTTPresetChange"
                    />
                  </div>

                  <div v-if="pttTriggerPreset === 'custom'" class="meso-row-compact">
                    <div class="meso-row-title">自定义组合键</div>
                    <div class="flex items-center gap-1.5">
                      <input
                        v-model="pttCustomKey"
                        data-testid="ptt-custom-keys-input"
                        placeholder="例如: right_opt"
                        class="ui-input w-[144px] font-mono text-[12.5px]"
                        @keydown.enter.prevent="saveCustomPTTKeys"
                      />
                      <button
                        type="button"
                        data-testid="ptt-save-btn"
                        class="ui-btn-secondary"
                        @click="saveCustomPTTKeys"
                      >
                        保存
                      </button>
                    </div>
                  </div>

                  <div class="meso-row-compact">
                    <div class="meso-row-title">说话前跳转目标应用</div>
                    <MacSwitch
                      test-id="ptt-jump-target-toggle"
                      aria-label="说话前跳转目标应用"
                      :model-value="Boolean(state.ptt.jumpToTargetApp)"
                      @update:model-value="emitPTTPatch({ jumpToTargetApp: $event })"
                    />
                  </div>

                  <div class="meso-row-compact">
                    <div class="meso-row-title">说话前自动聚焦输入框</div>
                    <MacSwitch
                      test-id="ptt-auto-focus-toggle"
                      aria-label="说话前自动聚焦输入框"
                      :model-value="state.ptt.autoFocusInput"
                      @update:model-value="emitPTTPatch({ autoFocusInput: $event })"
                    />
                  </div>

                  <div class="meso-row-compact">
                    <div class="meso-row-title">松开自动回车发送</div>
                    <MacSwitch
                      test-id="ptt-auto-send-toggle"
                      aria-label="松开自动回车发送"
                      :model-value="state.ptt.autoSendOnRelease"
                      @update:model-value="emitPTTPatch({ autoSendOnRelease: $event })"
                    />
                  </div>

                  <div class="meso-row-compact">
                    <div class="meso-row-title">自动切到豆包输入法</div>
                    <MacSwitch
                      test-id="ptt-switch-ime-toggle"
                      aria-label="自动切到豆包输入法"
                      :model-value="state.ptt.switchInputSource"
                      @update:model-value="emitPTTPatch({ switchInputSource: $event })"
                    />
                  </div>
                </template>

                <!-- Tap / Hold Mode Rows -->
                <template v-else>
                  <div class="meso-row-compact">
                    <div class="meso-row-title">按一次</div>
                    <MacSelect
                      test-id="keymap-short-select"
                      aria-label="按一次动作"
                      :model-value="selectedKeySlot.short"
                      :options="actionSelectOptions"
                      @update:model-value="updateKeyField('short', String($event))"
                    />
                  </div>

                  <div class="meso-row-compact">
                    <div class="meso-row-title">按两次</div>
                    <MacSelect
                      test-id="key-double-select"
                      aria-label="按两次动作"
                      :model-value="normalizedSelectedKeyDouble"
                      :options="knobDoublePressOptions"
                      @update:model-value="updateKeyField('double', String($event))"
                    />
                  </div>

                  <div class="meso-row-compact">
                    <div class="meso-row-title">长按</div>
                    <MacSelect
                      test-id="keymap-long-select"
                      aria-label="长按动作"
                      :model-value="selectedKeySlot.long"
                      :options="actionSelectOptions"
                      @update:model-value="updateKeyField('long', String($event))"
                    />
                  </div>

                  <div class="meso-row-compact">
                    <div class="meso-row-title">目标应用</div>
                    <MacSelect
                      test-id="keymap-target-override-select"
                      aria-label="目标应用"
                      :model-value="selectedKeySlot.targetOverride ?? ''"
                      :options="targetOverrideOptions"
                      @update:model-value="updateKeyField('targetOverride', String($event))"
                    />
                  </div>
                </template>
              </div>

              <!-- Sleek Single-Row Real-Machine Test Bar -->
              <div class="meso-group">
                <div class="meso-row-compact min-h-[42px]">
                  <span
                    class="shrink-0 whitespace-nowrap text-[13px] font-medium text-[var(--p-text-2)]"
                    :title="`目标 · ${activeTarget?.name ?? '当前目标'}`"
                  >
                    实机测试
                  </span>

                  <div v-if="isSelectedPTT" class="flex shrink-0 flex-nowrap items-center">
                    <button
                      type="button"
                      data-testid="inspector-test-ptt-hold"
                      class="ui-btn-compact whitespace-nowrap"
                      :style="
                        state.pttActive
                          ? { background: 'var(--p-green-soft)', color: 'var(--p-green)' }
                          : undefined
                      "
                      @pointerdown.prevent="onRealTestPTTDown"
                      @pointerup.prevent="onRealTestPTTUp"
                      @pointerleave="onRealTestPTTUp"
                      @pointercancel="onRealTestPTTUp"
                    >
                      {{ state.pttActive ? "松开结束" : "按住测试" }}
                    </button>
                  </div>

                  <div v-else class="flex shrink-0 flex-nowrap items-center gap-1 whitespace-nowrap">
                    <button
                      type="button"
                      data-testid="inspector-test-short"
                      class="ui-btn-compact !px-2 !text-[12px]"
                      @click="emit('triggerControl', selectedKeyIndex as ControlIndex, 'short_press')"
                    >
                      短按
                    </button>
                    <button
                      type="button"
                      data-testid="inspector-test-double"
                      :disabled="!hasSelectedKeyDouble"
                      class="ui-btn-compact !px-2 !text-[12px] disabled:opacity-45 disabled:cursor-default"
                      @click="emit('triggerControl', selectedKeyIndex as ControlIndex, 'double_press')"
                    >
                      双击
                    </button>
                    <button
                      type="button"
                      data-testid="inspector-test-long"
                      class="ui-btn-compact !px-2 !text-[12px]"
                      @click="emit('triggerControl', selectedKeyIndex as ControlIndex, 'long_press')"
                    >
                      长按
                    </button>
                  </div>
                </div>
              </div>
            </div>

            <!-- Knob Bindings -->
            <div v-else key="knob-panel" class="space-y-3">
              <div class="meso-group">
                <div class="meso-row-compact">
                  <div class="meso-row-title">顺时针旋转</div>
                  <MacSelect
                    test-id="knob-cw-select"
                    aria-label="顺时针旋转动作"
                    :model-value="currentLayer.knob.cw"
                    :options="actionSelectOptions"
                    @update:model-value="updateKnobField('cw', String($event))"
                  />
                </div>

                <div class="meso-row-compact">
                  <div class="meso-row-title">逆时针旋转</div>
                  <MacSelect
                    test-id="knob-ccw-select"
                    aria-label="逆时针旋转动作"
                    :model-value="currentLayer.knob.ccw"
                    :options="actionSelectOptions"
                    @update:model-value="updateKnobField('ccw', String($event))"
                  />
                </div>

                <div v-if="knobHasSessionSwitch" class="meso-row-compact">
                  <div class="meso-row-title">会话切换灵敏度</div>
                  <MacSelect
                    test-id="knob-session-sensitivity-select"
                    aria-label="会话切换灵敏度"
                    :model-value="sessionSwitchDetents"
                    :options="SESSION_SWITCH_DETENTS_OPTIONS"
                    @update:model-value="updateSessionSwitchDetents(Number($event))"
                  />
                </div>

                <div class="meso-row-compact">
                  <div class="meso-row-title">按一次</div>
                  <MacSelect
                    test-id="knob-press-select"
                    aria-label="旋钮按一次动作"
                    :model-value="currentLayer.knob.press"
                    :options="actionSelectOptions"
                    @update:model-value="updateKnobField('press', String($event))"
                  />
                </div>

                <div class="meso-row-compact">
                  <div class="meso-row-title">按两次</div>
                  <MacSelect
                    test-id="knob-double-press-select"
                    aria-label="旋钮按两次动作"
                    :model-value="normalizedKnobDoublePress"
                    :options="knobDoublePressOptions"
                    @update:model-value="updateKnobField('doublePress', String($event))"
                  />
                </div>

                <div class="meso-row-compact">
                  <div class="meso-row-title">长按</div>
                  <MacSelect
                    test-id="knob-long-select"
                    aria-label="旋钮长按动作"
                    :model-value="currentLayer.knob.longPress"
                    :options="actionSelectOptions"
                    @update:model-value="updateKnobField('longPress', String($event))"
                  />
                </div>
              </div>

              <!-- Sleek Single-Row Real-Machine Test Bar -->
              <div class="meso-group">
                <div class="meso-row-compact min-h-[42px]">
                  <span
                    class="shrink-0 whitespace-nowrap text-[13px] font-medium text-[var(--p-text-2)]"
                    :title="`目标 · ${activeTarget?.name ?? '当前目标'}`"
                  >
                    实机测试
                  </span>
                  <div class="flex shrink-0 flex-nowrap items-center gap-1 whitespace-nowrap">
                    <button
                      type="button"
                      data-testid="inspector-test-knob-ccw"
                      class="ui-btn-compact !px-2 !text-[12px]"
                      @click="emit('triggerControl', 5, 'rotate_ccw')"
                    >
                      ↺ 逆转
                    </button>
                    <button
                      type="button"
                      data-testid="inspector-test-knob-press"
                      class="ui-btn-compact !px-2 !text-[12px]"
                      @click="emit('triggerControl', 3, 'short_press')"
                    >
                      短按
                    </button>
                    <button
                      type="button"
                      data-testid="inspector-test-knob-double"
                      :disabled="!hasKnobDoublePress"
                      class="ui-btn-compact !px-2 !text-[12px] disabled:opacity-45 disabled:cursor-default"
                      @click="emit('triggerControl', 3, 'double_press')"
                    >
                      双击
                    </button>
                    <button
                      type="button"
                      data-testid="inspector-test-knob-cw"
                      class="ui-btn-compact !px-2 !text-[12px]"
                      @click="emit('triggerControl', 4, 'rotate_cw')"
                    >
                      顺转 ↻
                    </button>
                  </div>
                </div>
              </div>
            </div>
          </Transition>
        </div>
      </div>
    </div>

    <!-- Mode Manager Modal -->
    <ModeManagerModal
      :open="modeManagerOpen"
      :layers="state.layers"
      :active-layer="state.activeLayer"
      @close="modeManagerOpen = false"
      @save="onSaveModes"
    />

    <!-- Centered Scene Picker Modal -->
    <ScenePickerModal
      :open="scenePickerOpen"
      :presets="allPresets"
      :active-preset-id="activePresetId"
      :current-layer="currentLayer"
      @close="scenePickerOpen = false"
      @apply-preset="emit('applyPreset', $event)"
      @open-save-preset="emit('openSavePreset', $event)"
      @open-import-preset="emit('openImportPreset')"
      @export-preset="(id, title) => emit('exportPreset', id, title)"
      @delete-preset="emit('deletePreset', $event)"
    />

    <!-- Left Plinth 1-Click Switch Mode Popover -->
    <Teleport to="body">
      <Transition name="popover-fade">
        <div
          v-if="switchPopoverOpen"
          ref="switchPopoverRef"
          role="menu"
          aria-label="选择硬件切换方式"
          data-side="top"
          data-testid="switch-mode-popover"
          class="meso-popover-menu"
          :style="switchPopoverStyle"
        >
          <button
            v-for="opt in LAYER_SWITCH_OPTIONS"
            :key="opt.value"
            type="button"
            role="menuitemradio"
            :aria-checked="detectedSwitchState.mode === opt.value"
            :data-testid="`switch-mode-option-${opt.value}`"
            class="meso-popover-item"
            :style="detectedSwitchState.mode === opt.value ? { color: 'var(--p-accent)' } : undefined"
            @click="onQuickPickSwitchMode(opt.value)"
          >
            <span>{{ opt.label }}</span>
            <svg
              v-if="detectedSwitchState.mode === opt.value"
              width="12"
              height="12"
              viewBox="0 0 12 12"
              fill="none"
              class="shrink-0"
              aria-hidden="true"
            >
              <path
                d="M2.5 6.3L4.9 8.7L9.5 3.6"
                stroke="currentColor"
                stroke-width="1.6"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </button>

          <div class="my-1 border-t border-[var(--p-line-subtle)]" />

          <button
            type="button"
            role="menuitem"
            data-testid="switch-mode-manage-btn"
            class="meso-popover-item"
            style="color: var(--p-text-2);"
            @click="onOpenManagerFromPopover"
          >
            <span>管理模式与顺序...</span>
          </button>
        </div>
      </Transition>
    </Teleport>

    <!-- Top-Right Concentric Meso Overflow Menu -->
    <Teleport to="body">
      <Transition name="popover-fade">
        <div
          v-if="moreMenuOpen"
          ref="moreMenuRef"
          role="menu"
          aria-label="更多键位操作"
          data-side="bottom"
          data-testid="studio-more-popover"
          class="meso-popover-menu"
          :style="moreMenuStyle"
        >
          <button
            type="button"
            role="menuitem"
            data-testid="studio-more-manage-modes-btn"
            class="meso-popover-item"
            @click="onMoreManageModes"
          >
            <span>管理模式与切换...</span>
          </button>
          <div class="my-1 border-t border-[var(--p-line-subtle)]" />
          <button
            type="button"
            role="menuitem"
            data-testid="studio-save-preset-btn"
            class="meso-popover-item"
            @click="onMoreSavePreset"
          >
            <span>保存当前方案</span>
          </button>
          <button
            type="button"
            role="menuitem"
            data-testid="studio-import-preset-btn"
            class="meso-popover-item"
            @click="onMoreImportPreset"
          >
            <span>导入方案 JSON</span>
          </button>
          <button
            type="button"
            role="menuitem"
            data-testid="studio-export-current-btn"
            class="meso-popover-item"
            @click="onMoreExportCurrent"
          >
            <span>导出当前方案</span>
          </button>
          <div class="my-1 border-t border-[var(--p-line-subtle)]" />
          <button
            type="button"
            role="menuitem"
            data-testid="reset-layer-btn"
            class="meso-popover-item"
            @click="onMoreResetLayer"
          >
            <span>恢复当前层默认</span>
          </button>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>

<style scoped>
.studio-scene-trigger {
  background: var(--p-field);
  box-shadow: var(--p-ring);
}

.studio-scene-trigger:hover {
  background: var(--p-field-hover);
}

.studio-manage-btn {
  background: var(--p-field);
  box-shadow: var(--p-ring);
}

.studio-manage-btn:hover {
  background: var(--p-field-hover);
  color: var(--p-text);
}
</style>

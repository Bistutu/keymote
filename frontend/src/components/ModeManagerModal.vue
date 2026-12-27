<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, toRef, watch } from "vue";
import {
  MODE_TEMPLATES,
  createLayerFromTemplate,
  duplicateLayer,
  type ModeTemplateId,
} from "../lib/layerTemplates";
import {
  LAYER_SWITCH_OPTIONS,
  applyLayerSwitchModeClient,
  describeKnobRotaryMode,
  detectLayerSwitchMode,
  stripLayerPrefix,
} from "../lib/studioHelpers";
import { useDialogFocus } from "../lib/useDialogFocus";
import {
  MAX_KEYMAP_LAYERS,
  MIN_KEYMAP_LAYERS,
  type ConcreteLayerSwitchMode,
  type LayerConfig,
  type LayerSwitchMode,
} from "../types/studio";
import MacSelect, { type MacSelectOption } from "./ui/MacSelect.vue";
import MacSwitch from "./ui/MacSwitch.vue";

const props = defineProps<{
  open: boolean;
  layers: LayerConfig[];
  activeLayer: number;
}>();

const emit = defineEmits<{
  close: [];
  save: [layers: LayerConfig[], activeLayer: number];
}>();

const draftLayers = ref<LayerConfig[]>([]);
const draftActiveLayer = ref(0);
const draftSwitchMode = ref<LayerSwitchMode>("knob_long");
const draftBidirectional = ref(false);
const switchModeTouched = ref(false);

const addMenuOpen = ref(false);
const addBtnRef = ref<HTMLButtonElement | null>(null);
const addPopoverRef = ref<HTMLDivElement | null>(null);
const addPopoverStyle = ref<Record<string, string>>({});
const listRef = ref<HTMLDivElement | null>(null);
const dialogRef = ref<HTMLDivElement | null>(null);

useDialogFocus({
  open: toRef(props, "open"),
  dialogRef,
  trapDisabled: () => addMenuOpen.value,
});

const canAddMore = computed(() => draftLayers.value.length < MAX_KEYMAP_LAYERS);
const canDelete = computed(() => draftLayers.value.length > MIN_KEYMAP_LAYERS);

const showBidirectionalToggle = computed(
  () =>
    draftLayers.value.length >= 3 &&
    (draftSwitchMode.value === "k3_short" || draftSwitchMode.value === "knob_press")
);

const switchSelectOptions = computed<MacSelectOption[]>(() => {
  const base: MacSelectOption[] = LAYER_SWITCH_OPTIONS.map((opt) => ({
    value: opt.value,
    label: opt.label,
  }));
  if (draftSwitchMode.value === "custom") {
    return [{ value: "custom", label: "自定义（各模式不同）", disabled: true }, ...base];
  }
  return base;
});

const switchHelperNote = computed(() => {
  if (draftLayers.value.length <= 1) {
    return "当前仅 1 个模式，添加更多模式后可选择硬件切换方式";
  }
  if (draftSwitchMode.value === "custom") {
    return "各模式切换键位不同，选择上方方式可一键统一同步到全部模式";
  }
  if (draftSwitchMode.value === "manual") {
    return "已关闭物理键切模式，可通过顶栏标签或菜单栏随时切换";
  }
  if (showBidirectionalToggle.value && draftBidirectional.value) {
    return "单击顺向轮换模式，双击立即返回上一模式，已同步到全部模式";
  }
  return "保存后会将所选切换方式统一同步到列表中的全部模式";
});

// 打开弹窗时从当前状态深拷贝草稿并探测统一切换方式
watch(
  () => props.open,
  (isOpen) => {
    addMenuOpen.value = false;
    if (!isOpen) return;
    // Step 1: 深拷贝图层数组，剥离后端快照的 Layer N 前缀并规整活动索引
    const cloned = JSON.parse(JSON.stringify(props.layers)) as LayerConfig[];
    draftLayers.value = cloned.map((layer, idx) => ({
      ...layer,
      index: idx,
      name: stripLayerPrefix(layer.name),
    }));
    draftActiveLayer.value = Math.max(0, Math.min(cloned.length - 1, props.activeLayer));

    // Step 2: 检测当前统一的硬件切换方式与双向开关状态
    const detected = detectLayerSwitchMode(cloned);
    draftSwitchMode.value = detected.mode;
    draftBidirectional.value = detected.bidirectional;
    switchModeTouched.value = false;
  },
  { immediate: true }
);

// 计算“+ 添加模式”浮层菜单锚定在按钮正下方的固定视口坐标
function updateAddPopoverPosition() {
  // Step 1: 读取触发按钮位置并限定浮层右对齐与视口边距
  const btn = addBtnRef.value;
  if (!btn) return;
  const rect = btn.getBoundingClientRect();
  const width = 186;
  const left = Math.max(8, Math.min(Math.round(rect.right - width), window.innerWidth - width - 8));

  // Step 2: 写入固定定位样式避免被对话框容器裁切
  addPopoverStyle.value = {
    position: "fixed",
    left: `${left}px`,
    top: `${Math.round(rect.bottom + 6)}px`,
    width: `${width}px`,
    transformOrigin: "top right",
  };
}

// 关闭添加模式浮层并按需归还焦点
function closeAddMenu(restoreFocus = false) {
  if (!addMenuOpen.value) return;
  addMenuOpen.value = false;
  if (restoreFocus) {
    addBtnRef.value?.focus();
  }
}

// 切换添加模式模板菜单的展开与收起状态
async function toggleAddMenu() {
  // Step 1: 达上限或已展开时直接收起，否则先定位并展开模板浮层
  if (!canAddMore.value) return;
  if (addMenuOpen.value) {
    closeAddMenu(false);
    return;
  }
  updateAddPopoverPosition();
  addMenuOpen.value = true;
  await nextTick();
  updateAddPopoverPosition();
}

// 滚动模式列表至底部以便用户立即看到新添加或复制的模式
async function scrollListToBottom() {
  await nextTick();
  const el = listRef.value;
  if (el) el.scrollTop = el.scrollHeight;
}

// 从预设模板追加新模式，并在标准切换模式下自动接入切模式键位
async function onAddTemplate(templateId: ModeTemplateId) {
  // Step 1: 校验上限并关闭添加菜单
  closeAddMenu(false);
  if (!canAddMore.value) return;

  // Step 2: 创建已预接线的新模式并设为当前草稿活动项
  const created = createLayerFromTemplate(
    templateId,
    draftLayers.value,
    draftSwitchMode.value,
    draftBidirectional.value
  );
  draftLayers.value = [...draftLayers.value, created];
  draftActiveLayer.value = draftLayers.value.length - 1;
  await scrollListToBottom();
}

// 复制指定索引或当前激活的模式并追加到列表末尾
async function onDuplicateLayer(index: number) {
  // Step 1: 校验上限并选取源模式配置
  closeAddMenu(false);
  if (!canAddMore.value) return;
  const source = draftLayers.value[index] ?? draftLayers.value[draftActiveLayer.value];
  if (!source) return;

  // Step 2: 生成防撞名副本并滚动列表定位到新行
  const copy = duplicateLayer(source, draftLayers.value);
  draftLayers.value = [...draftLayers.value, copy];
  draftActiveLayer.value = draftLayers.value.length - 1;
  await scrollListToBottom();
}

// 上下移动指定模式行并同步更新草稿活动模式索引
function onMoveLayer(index: number, delta: -1 | 1) {
  // Step 1: 检查交换目标边界
  const target = index + delta;
  if (target < 0 || target >= draftLayers.value.length) return;

  // Step 2: 执行相邻行交换并保持活动索引始终跟随原模式
  const next = draftLayers.value.slice();
  const temp = next[index];
  next[index] = next[target];
  next[target] = temp;
  draftLayers.value = next.map((layer, idx) => ({ ...layer, index: idx }));
  if (draftActiveLayer.value === index) {
    draftActiveLayer.value = target;
  } else if (draftActiveLayer.value === target) {
    draftActiveLayer.value = index;
  }
}

// 删除指定模式（最少保留 1 档）并安全钳位草稿活动索引
function onDeleteLayer(index: number) {
  // Step 1: 阻止删空模式列表
  if (!canDelete.value) return;
  const next = draftLayers.value.filter((_, idx) => idx !== index);
  draftLayers.value = next.map((layer, idx) => ({ ...layer, index: idx }));

  // Step 2: 删除当前项或前序项时顺移/钳位活动索引
  if (draftActiveLayer.value > index) {
    draftActiveLayer.value -= 1;
  } else if (draftActiveLayer.value >= draftLayers.value.length) {
    draftActiveLayer.value = Math.max(0, draftLayers.value.length - 1);
  }
}

// 切换统一硬件模式触发方式并标记为已主动调整
function onSwitchModeChange(value: string | number) {
  const mode = String(value) as LayerSwitchMode;
  if (mode === "custom") return;
  draftSwitchMode.value = mode;
  switchModeTouched.value = true;
}

// 切换“双击返回上一模式”开关并标记为已主动调整
function onBidirectionalChange(enabled: boolean) {
  draftBidirectional.value = enabled;
  switchModeTouched.value = true;
}

// 规整草稿名称、索引及切换方式后提交保存事件
function onSave() {
  // Step 1: 深拷贝草稿，剥离前缀并为留空的模式名补齐默认序号名
  let finalLayers = (JSON.parse(JSON.stringify(draftLayers.value)) as LayerConfig[]).map(
    (layer, idx) => ({
      ...layer,
      index: idx,
      name: stripLayerPrefix(layer.name) || `模式 ${idx + 1}`,
    })
  );

  // Step 2: 若用户主动更改过切换方式则统一同步到全部模式
  if (switchModeTouched.value && draftSwitchMode.value !== "custom") {
    finalLayers = applyLayerSwitchModeClient(
      finalLayers,
      draftSwitchMode.value as ConcreteLayerSwitchMode,
      draftBidirectional.value
    );
  }
  const clampedActive = Math.max(0, Math.min(finalLayers.length - 1, draftActiveLayer.value));
  emit("save", finalLayers, clampedActive);
}

// 捕获阶段优先拦截 Escape：先关闭添加模板浮层，再关闭整个管理弹窗
function onDocumentKeydown(ev: KeyboardEvent) {
  // Step 1: 添加模板浮层打开时优先消费 Escape 并归还焦点
  if (!props.open || ev.key !== "Escape") return;
  if (addMenuOpen.value) {
    ev.preventDefault();
    ev.stopPropagation();
    closeAddMenu(true);
    return;
  }
  if (ev.defaultPrevented) return;
  ev.preventDefault();
  ev.stopPropagation();
  emit("close");
}

// 点击添加浮层与触发按钮外部时收起模板浮层
function onDocumentPointerDown(ev: PointerEvent) {
  if (!addMenuOpen.value) return;
  const target = ev.target as Node | null;
  if (!target) return;
  if (addBtnRef.value?.contains(target) || addPopoverRef.value?.contains(target)) return;
  closeAddMenu(false);
}

// 窗口尺寸变化时自动关闭添加浮层
function onWindowResize() {
  closeAddMenu(false);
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
});
</script>

<template>
  <Teleport to="body">
    <Transition name="modal-fade">
      <div
        v-if="open"
        class="fixed inset-0 z-50 flex items-center justify-center p-4"
        style="background: var(--p-scrim);"
        data-testid="mode-manager-modal"
        @click.self="closeAddMenu(false); emit('close')"
      >
        <div
          ref="dialogRef"
          role="dialog"
          aria-modal="true"
          aria-labelledby="mode-manager-title"
          class="modal-panel flex max-h-[calc(100vh-32px)] w-full max-w-[468px] flex-col overflow-hidden rounded-[14px] bg-[var(--p-elevated)]"
          style="box-shadow: var(--p-dialog-shadow);"
        >
          <!-- Header -->
          <div class="flex shrink-0 items-center justify-between gap-3 px-5 pt-4 pb-3">
            <h3
              id="mode-manager-title"
              class="text-[15.5px] font-semibold tracking-[-0.015em] text-[var(--p-text)]"
            >
              模式与切换
            </h3>
            <button
              type="button"
              data-testid="mode-manager-close-btn"
              aria-label="关闭模式与切换弹窗"
              class="meso-icon-btn"
              @click="closeAddMenu(false); emit('close')"
            >
              <svg width="13" height="13" viewBox="0 0 14 14" fill="none" aria-hidden="true">
                <path
                  d="M3.5 3.5l7 7M10.5 3.5l-7 7"
                  stroke="currentColor"
                  stroke-width="1.45"
                  stroke-linecap="round"
                />
              </svg>
            </button>
          </div>

          <!-- Body -->
          <div class="min-h-0 flex-1 space-y-4 overflow-y-auto overscroll-contain px-5 pb-4">
            <!-- Section 1: Mode List -->
            <section>
              <div class="mb-2 flex items-center justify-between gap-2">
                <div class="flex items-baseline gap-1.5 pl-0.5">
                  <span class="text-[13px] font-semibold text-[var(--p-text)]">模式列表</span>
                  <span class="text-[11.5px] text-[var(--p-text-3)] tabular-nums">
                    {{ draftLayers.length }}/{{ MAX_KEYMAP_LAYERS }}
                  </span>
                </div>

                <button
                  ref="addBtnRef"
                  type="button"
                  data-testid="mode-add-btn"
                  :disabled="!canAddMore"
                  aria-haspopup="menu"
                  :aria-expanded="addMenuOpen"
                  class="ui-btn-compact"
                  @click.stop="toggleAddMenu"
                >
                  <svg width="11" height="11" viewBox="0 0 14 14" fill="none" aria-hidden="true">
                    <path d="M7 2.8v8.4M2.8 7h8.4" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" />
                  </svg>
                  <span>添加模式</span>
                </button>
              </div>

              <div
                ref="listRef"
                class="meso-group max-h-[224px] overflow-y-auto overscroll-contain"
              >
                <div
                  v-for="(layer, idx) in draftLayers"
                  :key="layer.id ?? idx"
                  :data-testid="`mode-row-${idx}`"
                  class="mode-row flex min-h-[44px] items-center gap-2 px-3 py-1.5"
                >
                  <!-- Active Index Badge -->
                  <button
                    type="button"
                    :title="idx === draftActiveLayer ? '当前编辑模式' : '设为当前活动模式'"
                    :aria-label="`选中模式 ${idx + 1}`"
                    class="mode-index-badge ui-pressable flex h-[22px] w-[22px] shrink-0 items-center justify-center rounded-[6px] text-[11.5px] font-semibold tabular-nums cursor-pointer"
                    :class="idx === draftActiveLayer ? 'is-active' : ''"
                    @click="draftActiveLayer = idx"
                  >
                    {{ idx + 1 }}
                  </button>

                  <!-- Inline Rename Input -->
                  <input
                    v-model="layer.name"
                    type="text"
                    maxlength="16"
                    :data-testid="`mode-name-input-${idx}`"
                    :aria-label="`模式 ${idx + 1} 名称`"
                    class="mode-name-input min-w-0 flex-1 rounded-[6px] px-2 py-1 text-[13.5px] font-medium text-[var(--p-text)]"
                  />

                  <!-- Quiet Rotary Summary -->
                  <span class="hidden shrink-0 text-[11.5px] text-[var(--p-text-3)] sm:inline">
                    {{ describeKnobRotaryMode(layer) }}
                  </span>

                  <!-- Monochrome Actions -->
                  <div class="flex shrink-0 items-center gap-0.5">
                    <button
                      type="button"
                      :data-testid="`mode-move-up-${idx}`"
                      :disabled="idx === 0"
                      aria-label="上移模式"
                      title="上移"
                      class="meso-icon-btn !h-6 !w-6"
                      @click="onMoveLayer(idx, -1)"
                    >
                      <svg width="11" height="11" viewBox="0 0 14 14" fill="none" aria-hidden="true">
                        <path d="M3.5 8.6L7 5.1l3.5 3.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
                      </svg>
                    </button>
                    <button
                      type="button"
                      :data-testid="`mode-move-down-${idx}`"
                      :disabled="idx === draftLayers.length - 1"
                      aria-label="下移模式"
                      title="下移"
                      class="meso-icon-btn !h-6 !w-6"
                      @click="onMoveLayer(idx, 1)"
                    >
                      <svg width="11" height="11" viewBox="0 0 14 14" fill="none" aria-hidden="true">
                        <path d="M3.5 5.4L7 8.9l3.5-3.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
                      </svg>
                    </button>
                    <button
                      type="button"
                      :data-testid="`mode-duplicate-${idx}`"
                      :disabled="!canAddMore"
                      aria-label="复制模式"
                      title="复制"
                      class="meso-icon-btn !h-6 !w-6"
                      @click="onDuplicateLayer(idx)"
                    >
                      <svg width="11" height="11" viewBox="0 0 14 14" fill="none" aria-hidden="true">
                        <rect x="4.8" y="4.8" width="6.8" height="6.8" rx="1.4" stroke="currentColor" stroke-width="1.3" />
                        <path d="M9.2 4.8V3.4a1.2 1.2 0 00-1.2-1.2H3.4a1.2 1.2 0 00-1.2 1.2V8a1.2 1.2 0 001.2 1.2h1.4" stroke="currentColor" stroke-width="1.3" />
                      </svg>
                    </button>
                    <button
                      type="button"
                      :data-testid="`mode-delete-${idx}`"
                      :disabled="!canDelete"
                      aria-label="删除模式"
                      title="删除"
                      class="meso-icon-btn !h-6 !w-6"
                      @click="onDeleteLayer(idx)"
                    >
                      <svg width="11" height="11" viewBox="0 0 14 14" fill="none" aria-hidden="true">
                        <path d="M3.2 4h7.6M5.2 4V2.9a.7.7 0 01.7-.7h2.2a.7.7 0 01.7.7V4M4.4 4l.5 7.1a.9.9 0 00.9.8h2.4a.9.9 0 00.9-.8L9.6 4" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round" />
                      </svg>
                    </button>
                  </div>
                </div>
              </div>
            </section>

            <!-- Section 2: Hardware Switch Mode -->
            <section>
              <div class="mb-2 pl-0.5 text-[13px] font-semibold text-[var(--p-text)]">
                硬件切换方式
              </div>

              <div class="meso-group">
                <div class="meso-row-compact min-h-[44px]">
                  <span class="meso-row-title">切换方式</span>
                  <MacSelect
                    test-id="mode-switch-select"
                    aria-label="硬件模式切换方式"
                    :disabled="draftLayers.length <= 1"
                    :model-value="draftSwitchMode"
                    :options="switchSelectOptions"
                    @update:model-value="onSwitchModeChange"
                  />
                </div>

                <div
                  v-if="showBidirectionalToggle"
                  class="meso-row-compact min-h-[44px]"
                >
                  <span class="meso-row-title">双击返回上一模式</span>
                  <MacSwitch
                    test-id="mode-bidirectional-switch"
                    aria-label="双击返回上一模式"
                    :model-value="draftBidirectional"
                    @update:model-value="onBidirectionalChange"
                  />
                </div>
              </div>

              <p class="mt-2 truncate pl-0.5 text-[12px] text-[var(--p-text-3)]">
                {{ switchHelperNote }}
              </p>
            </section>
          </div>

          <!-- Footer -->
          <div
            class="flex shrink-0 items-center justify-end gap-2 px-5 py-3"
            style="border-top: 1px solid var(--p-line-subtle);"
          >
            <button
              type="button"
              class="ui-btn-secondary"
              @click="closeAddMenu(false); emit('close')"
            >
              取消
            </button>
            <button
              type="button"
              data-testid="mode-manager-save-btn"
              class="ui-btn-primary"
              @click="onSave"
            >
              保存更改
            </button>
          </div>
        </div>
      </div>
    </Transition>

    <!-- Add Mode Template Popover (Concentric 10px outer / 6px item) -->
    <Transition name="popover-fade">
      <div
        v-if="open && addMenuOpen"
        ref="addPopoverRef"
        role="menu"
        aria-label="选择要添加的模式模板"
        data-side="bottom"
        data-testid="mode-add-popover"
        class="meso-popover-menu"
        :style="addPopoverStyle"
      >
        <button
          v-for="tpl in MODE_TEMPLATES"
          :key="tpl.id"
          type="button"
          role="menuitem"
          :data-testid="`mode-template-${tpl.id}`"
          class="meso-popover-item"
          @click="onAddTemplate(tpl.id)"
        >
          <span>{{ tpl.name }}</span>
          <span class="text-[11.5px] font-normal text-[var(--p-text-3)]">{{ tpl.rotaryLabel }}</span>
        </button>

        <div class="my-1 border-t border-[var(--p-line-subtle)]" />

        <button
          type="button"
          role="menuitem"
          data-testid="mode-template-duplicate-current"
          class="meso-popover-item"
          @click="onDuplicateLayer(draftActiveLayer)"
        >
          <span>复制当前模式</span>
        </button>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.mode-row + .mode-row {
  border-top: 1px solid var(--p-line-subtle);
}

.mode-index-badge {
  background: var(--p-field);
  color: var(--p-text-2);
}

.mode-index-badge.is-active {
  background: var(--p-accent-soft);
  color: var(--p-accent);
}

.mode-name-input {
  border: 0;
  background: transparent;
  transition: background-color var(--dur-instant) var(--ease-out-quart);
}

.mode-name-input:hover {
  background: var(--p-field);
}

.mode-name-input:focus {
  background: var(--p-field);
  outline: 2px solid var(--p-accent);
  outline-offset: 0;
}
</style>

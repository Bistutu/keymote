<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, toRef, watch } from "vue";
import { BUILTIN_KEYMAP_PRESETS } from "../lib/mockData";
import {
  buildSmartScenarios,
  getPresetShortName,
  getPresetTagline,
} from "../lib/studioHelpers";
import { useDialogFocus } from "../lib/useDialogFocus";
import type { KeymapPresetInfo, LayerConfig } from "../types/studio";

type LibraryTab = "builtin" | "custom";

const props = defineProps<{
  open: boolean;
  presets: KeymapPresetInfo[];
  activePresetId: string;
  currentLayer: LayerConfig | null;
}>();

const emit = defineEmits<{
  close: [];
  applyPreset: [presetId: string];
  openSavePreset: [editing: KeymapPresetInfo | null];
  openImportPreset: [];
  exportPreset: [presetId: string, title: string];
  deletePreset: [presetId: string];
}>();

const libraryTab = ref<LibraryTab>("builtin");
const cardMenuPreset = ref<KeymapPresetInfo | null>(null);
const popoverStyle = ref<Record<string, string>>({});
const popoverSide = ref<"top" | "bottom">("bottom");
const popoverRef = ref<HTMLDivElement | null>(null);
const dialogRef = ref<HTMLDivElement | null>(null);

useDialogFocus({
  open: toRef(props, "open"),
  dialogRef,
  trapDisabled: () => Boolean(cardMenuPreset.value),
});

const allPresets = computed<KeymapPresetInfo[]>(() =>
  props.presets && props.presets.length > 0 ? props.presets : BUILTIN_KEYMAP_PRESETS
);

const builtinPresets = computed<KeymapPresetInfo[]>(() =>
  allPresets.value.filter((p) => p.builtin !== false)
);

const customPresets = computed<KeymapPresetInfo[]>(() =>
  allPresets.value.filter((p) => p.builtin === false)
);

const footerSmartLegend = computed(() => {
  const row = buildSmartScenarios(props.currentLayer)[0];
  if (!row) return "";
  return `${row.label} · ${row.mapping}`;
});

// 打开弹窗时根据当前方案归属自动切换至内置或我的分组，并清理残留浮层
watch(
  () => props.open,
  (isOpen) => {
    cardMenuPreset.value = null;
    if (!isOpen) return;
    const isCustomActive = customPresets.value.some((p) => p.id === props.activePresetId);
    libraryTab.value = isCustomActive ? "custom" : "builtin";
  }
);

// 计算卡片操作菜单贴合触发按钮的固定坐标并避免底部裁切
function anchorPopover(triggerEl: HTMLElement, menuWidth = 136) {
  // Step 1: 读取触发按钮位置并决定向下或向上展开
  const rect = triggerEl.getBoundingClientRect();
  const left = Math.max(8, Math.min(Math.round(rect.right - menuWidth), window.innerWidth - menuWidth - 8));
  const spaceBelow = window.innerHeight - rect.bottom - 10;
  const openAbove = spaceBelow < 128 && rect.top > spaceBelow;
  popoverSide.value = openAbove ? "top" : "bottom";

  // Step 2: 写入固定定位样式
  if (openAbove) {
    popoverStyle.value = {
      position: "fixed",
      left: `${left}px`,
      bottom: `${Math.max(8, Math.round(window.innerHeight - rect.top + 6))}px`,
      width: `${menuWidth}px`,
    };
  } else {
    popoverStyle.value = {
      position: "fixed",
      left: `${left}px`,
      top: `${Math.round(rect.bottom + 6)}px`,
      width: `${menuWidth}px`,
    };
  }
}

// 收起卡片操作菜单浮层
function closeCardMenu() {
  cardMenuPreset.value = null;
}

// 切换某张方案卡片右上角「···」操作菜单
function toggleCardMenu(preset: KeymapPresetInfo, ev: MouseEvent) {
  const trigger = ev.currentTarget as HTMLElement | null;
  if (cardMenuPreset.value?.id === preset.id) {
    closeCardMenu();
    return;
  }
  if (trigger) anchorPopover(trigger, 136);
  cardMenuPreset.value = preset;
}

// 点击方案卡片立即应用该场景并关闭选择器弹窗
function onSelectPresetCard(preset: KeymapPresetInfo) {
  closeCardMenu();
  if (props.activePresetId !== preset.id) {
    emit("applyPreset", preset.id);
  }
  emit("close");
}

// 触发保存当前键位为新方案并收起选择器弹窗
function onSaveCurrent() {
  closeCardMenu();
  emit("close");
  emit("openSavePreset", null);
}

// 触发导入方案 JSON 弹窗并收起选择器弹窗
function onImport() {
  closeCardMenu();
  emit("close");
  emit("openImportPreset");
}

// 从卡片菜单导出对应方案 JSON
function onCardExport() {
  const target = cardMenuPreset.value;
  closeCardMenu();
  if (!target) return;
  emit("close");
  emit("exportPreset", target.id, target.name);
}

// 从卡片菜单重命名自定义方案
function onCardRename() {
  const target = cardMenuPreset.value;
  closeCardMenu();
  if (!target) return;
  emit("close");
  emit("openSavePreset", target);
}

// 从卡片菜单删除自定义方案并留在“我的”列表实时查看结果
function onCardDelete() {
  const target = cardMenuPreset.value;
  closeCardMenu();
  if (!target) return;
  emit("deletePreset", target.id);
}

// 捕获阶段优先拦截 Escape：若卡片菜单已展开则先关闭菜单，否则关闭整个弹窗
function onDocumentKeydown(ev: KeyboardEvent) {
  // Step 1: 优先关闭已展开的卡片操作菜单并阻止冒泡
  if (!props.open || ev.key !== "Escape") return;
  if (cardMenuPreset.value) {
    ev.preventDefault();
    ev.stopPropagation();
    closeCardMenu();
    return;
  }

  // Step 2: 菜单未展开且未被其他逻辑消费时关闭场景选择器弹窗
  if (ev.defaultPrevented) return;
  ev.preventDefault();
  ev.stopPropagation();
  emit("close");
}

// 点击浮层外部时收起卡片操作菜单
function onDocumentPointerDown(ev: PointerEvent) {
  if (!cardMenuPreset.value) return;
  const target = ev.target as Node | null;
  if (!target || popoverRef.value?.contains(target)) return;
  closeCardMenu();
}

onMounted(() => {
  document.addEventListener("keydown", onDocumentKeydown, true);
  document.addEventListener("pointerdown", onDocumentPointerDown, true);
  window.addEventListener("resize", closeCardMenu);
});

onUnmounted(() => {
  document.removeEventListener("keydown", onDocumentKeydown, true);
  document.removeEventListener("pointerdown", onDocumentPointerDown, true);
  window.removeEventListener("resize", closeCardMenu);
});
</script>

<template>
  <Teleport to="body">
    <Transition name="modal-fade">
      <div
        v-if="open"
        class="fixed inset-0 z-50 flex items-center justify-center p-4"
        style="background: var(--p-scrim);"
        data-testid="scene-picker-modal"
        @click.self="closeCardMenu(); emit('close')"
      >
        <div
          ref="dialogRef"
          role="dialog"
          aria-modal="true"
          aria-labelledby="scene-picker-title"
          class="modal-panel flex max-h-[calc(100vh-32px)] w-full max-w-[520px] flex-col overflow-hidden rounded-[14px] bg-[var(--p-elevated)]"
          style="box-shadow: var(--p-dialog-shadow);"
        >
          <!-- Header: Title + 2-Tab Segmented Filter + Close -->
          <div class="flex shrink-0 items-center justify-between gap-3 px-5 pt-4 pb-3">
            <h3
              id="scene-picker-title"
              class="shrink-0 text-[15.5px] font-semibold tracking-[-0.015em] text-[var(--p-text)]"
            >
              选择场景方案
            </h3>

            <div class="flex items-center gap-2">
              <div
                class="seg-track h-[28px] w-[152px]"
                style="--seg-count: 2;"
                :style="{ '--seg-index': libraryTab === 'builtin' ? 0 : 1 }"
                role="tablist"
                aria-label="场景方案分类"
              >
                <span class="seg-thumb" aria-hidden="true" />
                <button
                  type="button"
                  role="tab"
                  :aria-selected="libraryTab === 'builtin'"
                  data-testid="preset-filter-builtin"
                  class="seg-btn text-[12px] tabular-nums"
                  :class="libraryTab === 'builtin' ? 'is-active' : ''"
                  @click="closeCardMenu(); libraryTab = 'builtin'"
                >
                  内置 ({{ builtinPresets.length }})
                </button>
                <button
                  type="button"
                  role="tab"
                  :aria-selected="libraryTab === 'custom'"
                  data-testid="preset-filter-custom"
                  class="seg-btn text-[12px] tabular-nums"
                  :class="libraryTab === 'custom' ? 'is-active' : ''"
                  @click="closeCardMenu(); libraryTab = 'custom'"
                >
                  我的 ({{ customPresets.length }})
                </button>
              </div>

              <button
                type="button"
                data-testid="scene-picker-close-btn"
                aria-label="关闭场景方案弹窗"
                class="meso-icon-btn"
                @click="closeCardMenu(); emit('close')"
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
          </div>

          <!-- Body: Airy 2-Column Bento Grid -->
          <div class="min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 pt-0.5 pb-4">
            <!-- Built-In Scenes (8 Curated Scenes) -->
            <div
              v-if="libraryTab === 'builtin'"
              class="grid grid-cols-2 gap-2.5"
              data-testid="scene-presets-builtin"
            >
              <div
                v-for="preset in builtinPresets"
                :key="preset.id"
                role="button"
                tabindex="0"
                :data-testid="`preset-card-${preset.id}`"
                :aria-pressed="activePresetId === preset.id"
                class="scene-bento-card ui-pressable flex flex-col justify-between rounded-[12px] px-3.5 py-2.5 text-left cursor-pointer"
                :class="activePresetId === preset.id ? 'is-active' : ''"
                @click="onSelectPresetCard(preset)"
                @keydown.enter.prevent="onSelectPresetCard(preset)"
                @keydown.space.prevent="onSelectPresetCard(preset)"
              >
                <div class="flex items-center justify-between gap-2">
                  <div class="flex min-w-0 items-center gap-2">
                    <span class="scene-card-icon flex h-4 w-4 shrink-0 items-center justify-center">
                      <!-- classic_three_layer -->
                      <svg v-if="preset.id === 'classic_three_layer'" width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                        <rect x="2.2" y="2.2" width="4.6" height="4.6" rx="1.1" stroke="currentColor" stroke-width="1.3" />
                        <rect x="9.2" y="2.2" width="4.6" height="4.6" rx="1.1" stroke="currentColor" stroke-width="1.3" />
                        <rect x="2.2" y="9.2" width="11.6" height="4.6" rx="1.1" stroke="currentColor" stroke-width="1.3" />
                      </svg>
                      <!-- k3_mode_switch -->
                      <svg v-else-if="preset.id === 'k3_mode_switch'" width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                        <path d="M2.5 5.3L8 2.6l5.5 2.7L8 8 2.5 5.3zM2.5 8.4L8 11.1l5.5-2.7M2.5 11.3L8 14l5.5-2.7" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round" />
                      </svg>
                      <!-- k3_dual_mode -->
                      <svg v-else-if="preset.id === 'k3_dual_mode'" width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                        <path d="M3 5.5h10M10.5 3L13 5.5 10.5 8M13 10.5H3M5.5 8L3 10.5 5.5 13" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round" />
                      </svg>
                      <!-- vibe_coding_review -->
                      <svg v-else-if="preset.id === 'vibe_coding_review'" width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                        <path d="M3.2 8.4l3 3 6.6-6.8" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round" />
                      </svg>
                      <!-- voice_dictation_first -->
                      <svg v-else-if="preset.id === 'voice_dictation_first'" width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                        <rect x="6" y="2.2" width="4" height="7" rx="2" stroke="currentColor" stroke-width="1.3" />
                        <path d="M4 7.8a4 4 0 008 0M8 11.8v2M6 13.8h4" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" />
                      </svg>
                      <!-- multi_agent_commander -->
                      <svg v-else-if="preset.id === 'multi_agent_commander'" width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                        <circle cx="8" cy="8" r="5.5" stroke="currentColor" stroke-width="1.3" />
                        <path d="M8 5v3l2 1.5" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round" />
                      </svg>
                      <!-- deep_reading_focus -->
                      <svg v-else-if="preset.id === 'deep_reading_focus'" width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                        <path d="M2.6 3.5h3.9a1.5 1.5 0 011.5 1.5v7.6a1.2 1.2 0 00-1.2-1.2H2.6V3.5zM13.4 3.5H9.5A1.5 1.5 0 008 5v7.6a1.2 1.2 0 011.2-1.2h4.2V3.5z" stroke="currentColor" stroke-width="1.25" stroke-linejoin="round" />
                      </svg>
                      <!-- terminal_workflow -->
                      <svg v-else width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                        <rect x="2.2" y="2.8" width="11.6" height="10.4" rx="2" stroke="currentColor" stroke-width="1.25" />
                        <path d="M5 6.4L7 8 5 9.6M8.2 9.8h2.8" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round" />
                      </svg>
                    </span>
                    <span class="truncate text-[13.5px] font-semibold text-[var(--p-text)]">
                      {{ getPresetShortName(preset) }}
                    </span>
                  </div>

                  <div class="flex shrink-0 items-center gap-0.5">
                    <span
                      v-if="activePresetId === preset.id"
                      :data-testid="`preset-active-${preset.id}`"
                      class="flex h-5 w-5 items-center justify-center"
                      style="color: var(--p-accent);"
                      aria-label="当前使用中"
                    >
                      <svg width="13" height="13" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                        <path d="M2.4 6.2L4.9 8.7L9.6 3.5" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" />
                      </svg>
                    </span>
                    <button
                      type="button"
                      :data-testid="`preset-menu-${preset.id}`"
                      :aria-label="`${getPresetShortName(preset)} 更多操作`"
                      class="meso-icon-btn !h-5 !w-5"
                      @click.stop="toggleCardMenu(preset, $event)"
                    >
                      <svg width="12" height="12" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                        <circle cx="3.5" cy="8" r="1.2" fill="currentColor" />
                        <circle cx="8" cy="8" r="1.2" fill="currentColor" />
                        <circle cx="12.5" cy="8" r="1.2" fill="currentColor" />
                      </svg>
                    </button>
                  </div>
                </div>

                <div class="mt-1.5 flex items-center justify-between gap-2">
                  <span class="truncate text-[12px] text-[var(--p-text-2)]">
                    {{ getPresetTagline(preset) }}
                  </span>
                  <span class="shrink-0 text-[11px] text-[var(--p-text-3)] tabular-nums">
                    {{ preset.layerCount }}档
                  </span>
                </div>
              </div>
            </div>

            <!-- Custom User Scenes -->
            <div
              v-else
              class="grid grid-cols-2 gap-2.5"
              data-testid="scene-presets-custom"
            >
              <div
                v-for="preset in customPresets"
                :key="preset.id"
                role="button"
                tabindex="0"
                :data-testid="`preset-card-${preset.id}`"
                :aria-pressed="activePresetId === preset.id"
                class="scene-bento-card ui-pressable flex flex-col justify-between rounded-[12px] px-3.5 py-2.5 text-left cursor-pointer"
                :class="activePresetId === preset.id ? 'is-active' : ''"
                @click="onSelectPresetCard(preset)"
                @keydown.enter.prevent="onSelectPresetCard(preset)"
                @keydown.space.prevent="onSelectPresetCard(preset)"
              >
                <div class="flex items-center justify-between gap-2">
                  <div class="flex min-w-0 items-center gap-2">
                    <span class="scene-card-icon flex h-4 w-4 shrink-0 items-center justify-center">
                      <svg width="15" height="15" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                        <path d="M8 2.3l1.6 3.5 3.8.5-2.8 2.6.7 3.8L8 10.9l-3.3 1.8.7-3.8-2.8-2.6 3.8-.5L8 2.3z" stroke="currentColor" stroke-width="1.25" stroke-linejoin="round" />
                      </svg>
                    </span>
                    <span class="truncate text-[13.5px] font-semibold text-[var(--p-text)]">
                      {{ preset.name }}
                    </span>
                  </div>

                  <div class="flex shrink-0 items-center gap-0.5">
                    <span
                      v-if="activePresetId === preset.id"
                      :data-testid="`preset-active-${preset.id}`"
                      class="flex h-5 w-5 items-center justify-center"
                      style="color: var(--p-accent);"
                      aria-label="当前使用中"
                    >
                      <svg width="13" height="13" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                        <path d="M2.4 6.2L4.9 8.7L9.6 3.5" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" />
                      </svg>
                    </span>
                    <button
                      type="button"
                      :data-testid="`preset-menu-${preset.id}`"
                      :aria-label="`${preset.name} 更多操作`"
                      class="meso-icon-btn !h-5 !w-5"
                      @click.stop="toggleCardMenu(preset, $event)"
                    >
                      <svg width="12" height="12" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                        <circle cx="3.5" cy="8" r="1.2" fill="currentColor" />
                        <circle cx="8" cy="8" r="1.2" fill="currentColor" />
                        <circle cx="12.5" cy="8" r="1.2" fill="currentColor" />
                      </svg>
                    </button>
                  </div>
                </div>

                <div class="mt-1.5 flex items-center justify-between gap-2">
                  <span class="truncate text-[12px] text-[var(--p-text-2)]">
                    {{ getPresetTagline(preset) }}
                  </span>
                  <span class="shrink-0 text-[11px] text-[var(--p-text-3)] tabular-nums">
                    {{ preset.layerCount }}档
                  </span>
                </div>
              </div>

              <!-- Dashed Save Current Card -->
              <button
                type="button"
                data-testid="preset-save-card"
                class="scene-dashed-card ui-pressable flex min-h-[62px] items-center justify-center gap-1.5 rounded-[12px] px-3.5 py-2.5 text-[13px] font-medium text-[var(--p-text-2)] cursor-pointer"
                @click="onSaveCurrent"
              >
                <svg width="13" height="13" viewBox="0 0 14 14" fill="none" aria-hidden="true">
                  <path d="M7 2.8v8.4M2.8 7h8.4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                </svg>
                <span>保存当前方案</span>
              </button>

              <!-- Dashed Import Card When Empty -->
              <button
                v-if="customPresets.length === 0"
                type="button"
                data-testid="preset-import-card"
                class="scene-dashed-card ui-pressable flex min-h-[62px] items-center justify-center gap-1.5 rounded-[12px] px-3.5 py-2.5 text-[13px] font-medium text-[var(--p-text-2)] cursor-pointer"
                @click="onImport"
              >
                <span>导入 JSON</span>
              </button>
            </div>
          </div>

          <!-- Footer: Smart Legend + Quick Actions -->
          <div
            class="flex shrink-0 items-center justify-between gap-3 px-5 py-3"
            style="border-top: 1px solid var(--p-line-subtle);"
          >
            <div class="flex min-w-0 items-center gap-1.5 text-[12px] text-[var(--p-text-2)]">
              <span class="h-1.5 w-1.5 shrink-0 rounded-full status-dot-waiting" />
              <span class="truncate">{{ footerSmartLegend }}</span>
            </div>

            <div class="flex shrink-0 items-center gap-1.5">
              <button
                type="button"
                data-testid="preset-import-btn"
                class="ui-btn-compact"
                @click="onImport"
              >
                导入 JSON
              </button>
              <button
                type="button"
                data-testid="preset-save-current-btn"
                class="ui-btn-primary !h-[26px] !rounded-[6px] !px-2.5 !text-[12.5px]"
                @click="onSaveCurrent"
              >
                保存当前
              </button>
            </div>
          </div>
        </div>
      </div>
    </Transition>

    <!-- Card Action Popover (Concentric 10px menu / 6px item) -->
    <Transition name="popover-fade">
      <div
        v-if="open && cardMenuPreset"
        ref="popoverRef"
        role="menu"
        :data-side="popoverSide"
        data-testid="preset-action-popover"
        class="meso-popover-menu"
        :style="popoverStyle"
      >
        <button
          type="button"
          role="menuitem"
          :data-testid="`preset-export-${cardMenuPreset.id}`"
          class="meso-popover-item"
          @click="onCardExport"
        >
          <span>导出 JSON</span>
        </button>
        <template v-if="cardMenuPreset.builtin === false">
          <button
            type="button"
            role="menuitem"
            :data-testid="`preset-edit-${cardMenuPreset.id}`"
            class="meso-popover-item"
            @click="onCardRename"
          >
            <span>重命名</span>
          </button>
          <div class="my-1 border-t border-[var(--p-line-subtle)]" />
          <button
            type="button"
            role="menuitem"
            :data-testid="`preset-delete-${cardMenuPreset.id}`"
            class="meso-popover-item"
            style="color: var(--p-red);"
            @click="onCardDelete"
          >
            <span>删除</span>
          </button>
        </template>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.scene-bento-card {
  background: var(--p-card);
  box-shadow: var(--p-ring);
}

.scene-bento-card:hover {
  background: var(--p-field-hover);
}

.scene-bento-card.is-active {
  background: var(--p-accent-soft);
  box-shadow: var(--p-accent-pill-ring);
}

.scene-card-icon {
  color: var(--p-text-2);
}

.scene-bento-card.is-active .scene-card-icon {
  color: var(--p-accent);
}

.scene-dashed-card {
  background: transparent;
  border: 1px dashed var(--p-line);
}

.scene-dashed-card:hover {
  background: var(--p-hover);
  color: var(--p-text);
}
</style>

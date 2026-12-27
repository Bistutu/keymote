import { nextTick, onMounted, onUnmounted, watch, type Ref } from "vue";

export interface DialogFocusOptions {
  open: Ref<boolean>;
  dialogRef: Ref<HTMLElement | null>;
  initialFocus?: () => HTMLElement | null | undefined;
  restoreFocusSelector?: () => string | null | undefined;
  trapDisabled?: () => boolean;
}

// 收集弹窗容器内当前可见且可聚焦的交互元素列表
export function getDialogFocusableElements(root: HTMLElement | null): HTMLElement[] {
  // Step 1: 查询全部原生可聚焦元素并过滤掉不可见节点
  if (!root) return [];
  const selector =
    'button:not(:disabled), [href], input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])';
  return Array.from(root.querySelectorAll<HTMLElement>(selector)).filter(
    (el) => el.offsetParent !== null || el.getClientRects().length > 0
  );
}

// 解析弹窗关闭后应恢复焦点的目标元素（优先原触发元素，失效时回退至选择器）
function resolveReturnTarget(
  previouslyFocused: HTMLElement | null,
  restoreFocusSelector?: () => string | null | undefined
): HTMLElement | null {
  // Step 1: 优先恢复仍在 DOM 中连接且非 body 的原触发元素
  if (
    previouslyFocused &&
    previouslyFocused.isConnected &&
    previouslyFocused !== document.body
  ) {
    return previouslyFocused;
  }

  // Step 2: 原触发元素已卸载时回退查询外部指定选择器
  const selector = restoreFocusSelector?.();
  if (!selector) return null;
  return document.querySelector<HTMLElement>(selector);
}

// 为弹窗提供 Tab 循环焦点陷阱与打开/关闭焦点记录恢复能力
export function useDialogFocus(options: DialogFocusOptions) {
  let previouslyFocused: HTMLElement | null = null;

  // 拦截 Tab 与 Shift+Tab 将焦点约束在弹窗首尾可聚焦元素之间
  function onKeydown(ev: KeyboardEvent) {
    // Step 1: 仅在弹窗打开且未禁用焦点陷阱时处理 Tab 键
    if (!options.open.value || ev.key !== "Tab" || options.trapDisabled?.()) return;
    const root = options.dialogRef.value;
    const focusables = getDialogFocusableElements(root);
    if (!root || focusables.length === 0) return;

    // Step 2: 抵达首尾边界时循环回绕焦点至另一端
    const first = focusables[0];
    const last = focusables[focusables.length - 1];
    const active = document.activeElement as HTMLElement | null;
    if (ev.shiftKey) {
      if (!active || active === first || !root.contains(active)) {
        ev.preventDefault();
        last.focus();
      }
      return;
    }
    if (!active || active === last || !root.contains(active)) {
      ev.preventDefault();
      first.focus();
    }
  }

  // 根据弹窗开关状态记录/聚焦初始元素或恢复关闭前焦点
  watch(
    options.open,
    async (isOpen) => {
      // Step 1: 打开时记录原焦点元素并在挂载后聚焦首个目标控件
      if (isOpen) {
        const active = document.activeElement as HTMLElement | null;
        previouslyFocused = active && active !== document.body ? active : null;
        await nextTick();
        const explicit = options.initialFocus?.();
        if (explicit) {
          explicit.focus();
          return;
        }
        const first = getDialogFocusableElements(options.dialogRef.value)[0];
        first?.focus();
        return;
      }

      // Step 2: 关闭时安全恢复焦点并清空历史引用
      const target = resolveReturnTarget(previouslyFocused, options.restoreFocusSelector);
      previouslyFocused = null;
      target?.focus();
    },
    { immediate: true }
  );

  onMounted(() => {
    window.addEventListener("keydown", onKeydown);
  });

  onUnmounted(() => {
    window.removeEventListener("keydown", onKeydown);
  });
}

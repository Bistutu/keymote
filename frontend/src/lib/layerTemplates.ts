import type { ConcreteLayerSwitchMode, LayerConfig, LayerSwitchMode } from "../types/studio.ts";
import { applyLayerSwitchModeClient, stripLayerPrefix } from "./studioHelpers.ts";

export type ModeTemplateId = "scroll" | "session" | "app" | "workspace" | "review";

export interface ModeTemplate {
  id: ModeTemplateId;
  name: string;
  subtitle: string;
  rotaryLabel: string;
  build: () => LayerConfig;
}

export const MODE_TEMPLATES: ModeTemplate[] = [
  {
    id: "scroll",
    name: "对话滚动",
    subtitle: "旋转旋钮上下滚动浏览长对话",
    rotaryLabel: "滚屏",
    // 构建对话滚动模式模板的默认键位与旋钮配置
    build: () => ({
      index: 0,
      id: "scroll-mode",
      name: "对话滚动",
      subtitle: "旋转旋钮上下滚屏浏览对话；K1 语音，K2 发送 / 双击追加，K3 取消 / 新建",
      keys: [
        { label: "按住说话 (豆包)", mode: "push_to_talk", short: "voice_toggle", double: "none", long: "dictation" },
        { label: "确认 / 发送", mode: "tap_hold", short: "smart_confirm", double: "append_send", long: "focus" },
        { label: "取消 / 新建", mode: "tap_hold", short: "smart_cancel", double: "none", long: "new_chat" },
      ],
      knob: {
        cw: "scroll_down",
        ccw: "scroll_up",
        press: "focus",
        doublePress: "next_session",
        longPress: "next_layer",
      },
    }),
  },
  {
    id: "session",
    name: "会话切换",
    subtitle: "旋转旋钮切换上一 / 下一对话会话",
    rotaryLabel: "上下会话",
    // 构建会话切换模式模板的默认键位与旋钮配置
    build: () => ({
      index: 0,
      id: "session-mode",
      name: "会话切换",
      subtitle: "旋转旋钮切换上/下会话，双击旋钮打开快速会话搜索",
      keys: [
        { label: "按住说话 (豆包)", mode: "push_to_talk", short: "voice_toggle", double: "none", long: "dictation" },
        { label: "确认 / 发送", mode: "tap_hold", short: "smart_confirm", double: "smart_cancel", long: "new_chat" },
        { label: "快捷切换", mode: "tap_hold", short: "quick_switcher", double: "none", long: "new_chat" },
      ],
      knob: {
        cw: "next_session",
        ccw: "prev_session",
        press: "focus",
        doublePress: "quick_switcher",
        longPress: "next_layer",
      },
    }),
  },
  {
    id: "app",
    name: "应用切换",
    subtitle: "旋转旋钮轮换当前控制的 AI 应用",
    rotaryLabel: "切应用",
    // 构建应用切换模式模板的默认键位与旋钮配置
    build: () => ({
      index: 0,
      id: "app-mode",
      name: "应用切换",
      subtitle: "旋转旋钮在已启用的 AI 应用间轮换，双击旋钮切换自动跟随 / 锁定",
      keys: [
        { label: "按住说话 (豆包)", mode: "push_to_talk", short: "voice_toggle", double: "none", long: "dictation" },
        { label: "确认 / 发送", mode: "tap_hold", short: "smart_confirm", double: "smart_cancel", long: "focus" },
        { label: "跟随 / 锁定", mode: "tap_hold", short: "toggle_follow_mode", double: "none", long: "new_chat" },
      ],
      knob: {
        cw: "cycle_target",
        ccw: "prev_target",
        press: "focus",
        doublePress: "toggle_follow_mode",
        longPress: "next_layer",
      },
    }),
  },
  {
    id: "workspace",
    name: "工作区",
    subtitle: "快捷控制侧边栏、终端与命令面板",
    rotaryLabel: "滚屏",
    // 构建工作区效率模式模板的默认键位与旋钮配置
    build: () => ({
      index: 0,
      id: "workspace-mode",
      name: "工作区",
      subtitle: "控制侧边栏、终端与命令面板，提高桌面编程效率",
      keys: [
        { label: "侧边栏", mode: "tap_hold", short: "toggle_sidebar", double: "none", long: "toggle_diff" },
        { label: "终端", mode: "tap_hold", short: "toggle_terminal", double: "none", long: "toggle_mode" },
        { label: "命令面板", mode: "tap_hold", short: "command_palette", double: "none", long: "new_chat" },
      ],
      knob: {
        cw: "scroll_down",
        ccw: "scroll_up",
        press: "focus",
        doublePress: "quick_switcher",
        longPress: "next_layer",
      },
    }),
  },
  {
    id: "review",
    name: "代码审查",
    subtitle: "专注批准 / 拒绝变更与 Diff 审查",
    rotaryLabel: "滚屏",
    // 构建代码审查模式模板的默认键位与旋钮配置
    build: () => ({
      index: 0,
      id: "review-mode",
      name: "代码审查",
      subtitle: "K2 批准或发送、双击拒绝；K3 查看 Diff 或切换终端",
      keys: [
        { label: "按住说话 (豆包)", mode: "push_to_talk", short: "voice_toggle", double: "none", long: "dictation" },
        { label: "批准 / 发送", mode: "tap_hold", short: "smart_confirm", double: "smart_cancel", long: "toggle_mode" },
        { label: "Diff / 终端", mode: "tap_hold", short: "toggle_diff", double: "toggle_terminal", long: "new_chat" },
      ],
      knob: {
        cw: "scroll_down",
        ccw: "scroll_up",
        press: "focus",
        doublePress: "toggle_diff",
        longPress: "next_layer",
      },
    }),
  },
];

// 生成不与现有模式列表冲突的唯一 ID
function ensureUniqueLayerId(baseId: string, existingLayers: LayerConfig[]): string {
  // Step 1: 收集现有 ID 集合，优先保留原基准 ID
  const used = new Set(existingLayers.map((layer) => layer.id || "").filter(Boolean));
  const cleanBase = baseId.trim() || "custom-mode";
  if (!used.has(cleanBase)) return cleanBase;

  // Step 2: 冲突时递增数字后缀直至唯一
  let suffix = 2;
  while (used.has(`${cleanBase}-${suffix}`)) {
    suffix += 1;
  }
  return `${cleanBase}-${suffix}`;
}

// 生成不与现有模式列表冲突的唯一中文名称
function ensureUniqueLayerName(baseName: string, existingLayers: LayerConfig[]): string {
  // Step 1: 收集已剥离前缀的现有名称集合，优先保留原基准名称
  const used = new Set(existingLayers.map((layer) => stripLayerPrefix(layer.name)).filter(Boolean));
  const cleanBase = stripLayerPrefix(baseName) || "新模式";
  if (!used.has(cleanBase)) return cleanBase;

  // Step 2: 冲突时递增数字后缀直至唯一
  let suffix = 2;
  while (used.has(`${cleanBase} ${suffix}`)) {
    suffix += 1;
  }
  return `${cleanBase} ${suffix}`;
}

// 从内置模板创建新功能层，并自动接入当前统一的硬件切换方式
export function createLayerFromTemplate(
  templateId: ModeTemplateId,
  existingLayers: LayerConfig[],
  switchMode: LayerSwitchMode,
  bidirectional: boolean
): LayerConfig {
  // Step 1: 查找目标模板（未知 ID 回退滚动模板）并分配唯一 ID 与中文名
  const tpl = MODE_TEMPLATES.find((item) => item.id === templateId) ?? MODE_TEMPLATES[0];
  const raw = tpl.build();
  const baseLayer: LayerConfig = {
    ...raw,
    index: existingLayers.length,
    id: ensureUniqueLayerId(raw.id || `${templateId}-mode`, existingLayers),
    name: ensureUniqueLayerName(raw.name, existingLayers),
  };

  // Step 2: 若当前为统一标准切换方式则预先接入切模式绑定，避免新模式无法切出
  if (switchMode === "custom") {
    return baseLayer;
  }
  const combined = [...existingLayers, baseLayer];
  const wired = applyLayerSwitchModeClient(
    combined,
    switchMode as ConcreteLayerSwitchMode,
    bidirectional && combined.length >= 3
  );
  return wired[wired.length - 1];
}

// 深拷贝指定功能层并生成带唯一 ID 与副本名称的新模式
export function duplicateLayer(source: LayerConfig, existingLayers: LayerConfig[]): LayerConfig {
  // Step 1: 深拷贝源配置，剥离叠加的 Layer N 前缀并计算唯一 ID 与防撞名副本标题
  const cloned = JSON.parse(JSON.stringify(source)) as LayerConfig;
  const baseId = (source.id || `mode-${source.index + 1}`).replace(/-copy(?:-\d+)?$/, "");
  const baseName = stripLayerPrefix(source.name) || `模式 ${source.index + 1}`;

  // Step 2: 返回已分配新序号与唯一标识的副本配置
  return {
    ...cloned,
    index: existingLayers.length,
    id: ensureUniqueLayerId(`${baseId}-copy`, existingLayers),
    name: ensureUniqueLayerName(`${baseName} 副本`, existingLayers),
  };
}

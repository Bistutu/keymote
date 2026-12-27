package config

import (
	"fmt"
	"strings"
)

// 统一的硬件模式切换触发方式常量。
const (
	LayerSwitchKnobLong   = "knob_long"
	LayerSwitchKnobDouble = "knob_double"
	LayerSwitchKnobPress  = "knob_press"
	LayerSwitchK3Short    = "k3_short"
	LayerSwitchK3Double   = "k3_double"
	LayerSwitchK3Long     = "k3_long"
	LayerSwitchManual     = "manual"
	LayerSwitchCustom     = "custom"
)

// DetectLayerSwitchMode 按优先级识别所有图层当前采用的统一模式切换方式及是否启用双向切层。
func DetectLayerSwitchMode(layers []LayerConfig) (mode string, bidirectional bool) {
	// Step 1: 空图层回退到经典默认的长按旋钮切换。
	if len(layers) == 0 {
		return LayerSwitchKnobLong, false
	}

	// Step 2: 依次检查 K3 短按、旋钮长按、旋钮双击、旋钮短按、K3 双击与 K3 长按统一模式。
	if allLayersMatch(layers, isK3ShortSwitchLayer) {
		return LayerSwitchK3Short, allLayersMatch(layers, isK3DoublePrevLayer)
	}
	if allLayersMatch(layers, func(l LayerConfig) bool { return isAction(l.Knob.LongPress, "next_layer") }) {
		return LayerSwitchKnobLong, false
	}
	if allLayersMatch(layers, func(l LayerConfig) bool { return l.Knob.EffectiveDoublePress() == "next_layer" }) {
		return LayerSwitchKnobDouble, false
	}
	if allLayersMatch(layers, func(l LayerConfig) bool { return isAction(l.Knob.Press, "next_layer") }) {
		return LayerSwitchKnobPress, allLayersMatch(layers, func(l LayerConfig) bool { return l.Knob.EffectiveDoublePress() == "prev_layer" })
	}
	if allLayersMatch(layers, isK3DoubleSwitchLayer) {
		return LayerSwitchK3Double, false
	}
	if allLayersMatch(layers, isK3LongSwitchLayer) {
		return LayerSwitchK3Long, false
	}

	// Step 3: 若全部按键与旋钮均不含切层动作则判定为手动切换，否则视为自定义混编。
	if !anyLayerHasSwitchBinding(layers) {
		return LayerSwitchManual, false
	}
	return LayerSwitchCustom, false
}

// ApplyLayerSwitchMode 将指定统一模式切换触发方式应用到全部图层，并返回深拷贝结果。
func ApplyLayerSwitchMode(layers []LayerConfig, mode string, bidirectional bool) ([]LayerConfig, error) {
	// Step 1: 规范化并校验模式为 7 种具体切层方式之一（拒绝未知值与 custom）。
	norm := strings.ToLower(strings.TrimSpace(mode))
	if !isConcreteLayerSwitchMode(norm) {
		return nil, fmt.Errorf("不支持的模式切换方式 %q", mode)
	}

	// Step 2: 深拷贝并规范化图层，先清理原有切层绑定（仅 k3_* 允许改动 K3 PTT 槽位）。
	out := normalizeLayers(cloneLayers(layers))
	targetK3 := norm == LayerSwitchK3Short || norm == LayerSwitchK3Double || norm == LayerSwitchK3Long
	enableBidir := bidirectional && len(out) >= 3
	for i := range out {
		clearLayerSwitchBindings(&out[i], targetK3)
		applyModeToLayer(&out[i], norm, enableBidir)
	}
	return out, nil
}

// DefaultLayerTemplateByID 在全部内置预设中按图层 ID（忽略大小写与首尾空白）查找默认模板深拷贝。
func DefaultLayerTemplateByID(id string) (LayerConfig, bool) {
	// Step 1: 过滤空标识，遍历内置预设查找首个匹配的图层模板。
	norm := strings.ToLower(strings.TrimSpace(id))
	if norm == "" {
		return LayerConfig{}, false
	}
	for _, preset := range BuiltinKeymapPresets() {
		for _, layer := range preset.Layers {
			if strings.ToLower(strings.TrimSpace(layer.ID)) == norm {
				return cloneLayers([]LayerConfig{layer})[0], true
			}
		}
	}
	return LayerConfig{}, false
}

// isConcreteLayerSwitchMode 判断模式字符串是否属于 7 种可执行的具体切换方式。
func isConcreteLayerSwitchMode(mode string) bool {
	switch mode {
	case LayerSwitchKnobLong, LayerSwitchKnobDouble, LayerSwitchKnobPress,
		LayerSwitchK3Short, LayerSwitchK3Double, LayerSwitchK3Long, LayerSwitchManual:
		return true
	default:
		return false
	}
}

// clearLayerSwitchBindings 清理单层内既有 next_layer/prev_layer 绑定并回填安全默认动作。
func clearLayerSwitchBindings(layer *LayerConfig, targetK3 bool) {
	// Step 1: 清理旋钮上的切层动作并回填安全默认绑定。
	if isLayerSwitchAction(layer.Knob.LongPress) {
		layer.Knob.LongPress = "toggle_follow_mode"
	}
	if isLayerSwitchAction(layer.Knob.DoublePress) {
		layer.Knob.DoublePress = "none"
	}
	if isLayerSwitchAction(layer.Knob.Press) {
		layer.Knob.Press = "focus"
	}
	if isLayerSwitchAction(layer.Knob.CW) {
		layer.Knob.CW = "scroll_down"
	}
	if isLayerSwitchAction(layer.Knob.CCW) {
		layer.Knob.CCW = "scroll_up"
	}

	// Step 2: 清理按键上的切层动作，默认绝不触碰 push_to_talk 按键槽位。
	for i := range layer.Keys {
		if isSlotPTT(layer.Keys[i]) && !(targetK3 && i == 2) {
			continue
		}
		clearKeySlotSwitchBindings(&layer.Keys[i])
	}
}

// clearKeySlotSwitchBindings 将单个按键槽位中的 next_layer/prev_layer 替换为安全默认动作。
func clearKeySlotSwitchBindings(slot *KeySlotConfig) {
	// Step 1: 恢复短按切层绑定及对应的切换模式文案。
	if isLayerSwitchAction(slot.Short) {
		slot.Short = "smart_cancel"
		label := strings.TrimSpace(slot.Label)
		if label == "切换模式" || strings.HasPrefix(label, "切回") {
			slot.Label = "取消 / 停止"
		}
	}
	// Step 2: 恢复双击与长按上的切层绑定。
	if isLayerSwitchAction(slot.Double) {
		slot.Double = "none"
	}
	if isLayerSwitchAction(slot.Long) {
		slot.Long = "new_chat"
	}
}

// applyModeToLayer 将已校验的具体切层模式写入单个规范化图层。
func applyModeToLayer(layer *LayerConfig, mode string, bidirectional bool) {
	// Step 1: 按目标触发方式写入对应旋钮或 K3 按键槽位（manual 保持已清理状态）。
	switch mode {
	case LayerSwitchKnobLong:
		layer.Knob.LongPress = "next_layer"
	case LayerSwitchKnobDouble:
		layer.Knob.DoublePress = "next_layer"
	case LayerSwitchKnobPress:
		layer.Knob.Press = "next_layer"
		if bidirectional {
			layer.Knob.DoublePress = "prev_layer"
		}
	case LayerSwitchK3Short:
		layer.Keys[2].Mode = KeyModeTapHold
		layer.Keys[2].Short = "next_layer"
		layer.Keys[2].Label = "切换模式"
		if bidirectional {
			layer.Keys[2].Double = "prev_layer"
		}
	case LayerSwitchK3Double:
		layer.Keys[2].Mode = KeyModeTapHold
		layer.Keys[2].Double = "next_layer"
	case LayerSwitchK3Long:
		layer.Keys[2].Mode = KeyModeTapHold
		layer.Keys[2].Long = "next_layer"
	}
}

// allLayersMatch 判断切片内全部图层是否都满足给定断言。
func allLayersMatch(layers []LayerConfig, pred func(LayerConfig) bool) bool {
	for _, l := range layers {
		if !pred(l) {
			return false
		}
	}
	return true
}

// isK3ShortSwitchLayer 判断图层是否满足 K3 非 PTT 且短按绑定 next_layer。
func isK3ShortSwitchLayer(l LayerConfig) bool {
	return len(l.Keys) >= 3 && !isSlotPTT(l.Keys[2]) && isAction(l.Keys[2].Short, "next_layer")
}

// isK3DoublePrevLayer 判断图层是否满足 K3 非 PTT 且双击绑定 prev_layer。
func isK3DoublePrevLayer(l LayerConfig) bool {
	return len(l.Keys) >= 3 && !isSlotPTT(l.Keys[2]) && l.Keys[2].EffectiveDouble() == "prev_layer"
}

// isK3DoubleSwitchLayer 判断图层是否满足 K3 非 PTT 且双击绑定 next_layer。
func isK3DoubleSwitchLayer(l LayerConfig) bool {
	return len(l.Keys) >= 3 && !isSlotPTT(l.Keys[2]) && l.Keys[2].EffectiveDouble() == "next_layer"
}

// isK3LongSwitchLayer 判断图层是否满足 K3 非 PTT 且长按绑定 next_layer。
func isK3LongSwitchLayer(l LayerConfig) bool {
	return len(l.Keys) >= 3 && !isSlotPTT(l.Keys[2]) && isAction(l.Keys[2].Long, "next_layer")
}

// anyLayerHasSwitchBinding 检测任意图层的任意按键或旋钮槽位是否包含 next_layer/prev_layer。
func anyLayerHasSwitchBinding(layers []LayerConfig) bool {
	// Step 1: 逐层检查旋钮与全部按键槽位的手势动作。
	for _, l := range layers {
		if isLayerSwitchAction(l.Knob.CW) || isLayerSwitchAction(l.Knob.CCW) ||
			isLayerSwitchAction(l.Knob.Press) || isLayerSwitchAction(l.Knob.EffectiveDoublePress()) ||
			isLayerSwitchAction(l.Knob.LongPress) {
			return true
		}
		for _, k := range l.Keys {
			if isLayerSwitchAction(k.Short) || isLayerSwitchAction(k.EffectiveDouble()) || isLayerSwitchAction(k.Long) {
				return true
			}
		}
	}
	return false
}

// isSlotPTT 判断按键槽位是否处于 push_to_talk 模式。
func isSlotPTT(slot KeySlotConfig) bool {
	return strings.EqualFold(strings.TrimSpace(slot.Mode), KeyModePushToTalk)
}

// isAction 在忽略首尾空白后比较动作标识符。
func isAction(raw, target string) bool {
	return strings.TrimSpace(raw) == target
}

// isLayerSwitchAction 判断动作字符串是否为切层动作（next_layer 或 prev_layer）。
func isLayerSwitchAction(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	return trimmed == "next_layer" || trimmed == "prev_layer"
}

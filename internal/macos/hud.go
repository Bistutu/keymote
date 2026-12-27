package macos

import (
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// HUDPosition 定义悬浮提示窗在目标屏幕上的展示位置。
type HUDPosition string

const (
	HUDPositionNotch  HUDPosition = "notch"
	HUDPositionTop    HUDPosition = "top"
	HUDPositionBottom HUDPosition = "bottom"
)

// HUDPayload 描述悬浮提示窗的文案、徽标、步骤进度与动效参数。
type HUDPayload struct {
	Title         string
	Subtitle      string
	Badge         string
	StepIndex     int
	StepCount     int
	AccentHex     string
	Position      HUDPosition
	Duration      time.Duration
	ReducedMotion bool
}

// HUDRect 表示 AppKit 左下角坐标系下的矩形区域。
type HUDRect struct {
	X, Y, W, H float64
}

// HUDPoint 表示 AppKit 左下角坐标系下的二维屏幕坐标点。
type HUDPoint struct {
	X, Y float64
}

// HUDScreenInfo 描述单个显示器的几何区域、安全区刘海高度与主屏标记。
type HUDScreenInfo struct {
	Frame        HUDRect
	VisibleFrame HUDRect
	TopSafeInset float64
	IsPrimary    bool
}

// HUDLayout 表示已解析完成的悬浮提示窗位置、灵动岛融合状态与圆角参数。
type HUDLayout struct {
	Frame           HUDRect
	NotchFused      bool
	ContentTopInset float64
	CornerRadius    float64
}

const (
	defaultHUDDuration    = 1400 * time.Millisecond
	hudFadeInDuration     = 120 * time.Millisecond
	hudFadeOutDuration    = 220 * time.Millisecond
	hudFadeOutGrace       = 25 * time.Millisecond
	hudMinWidth           = 180.0
	hudSideMarginTotal    = 32.0
	hudTopFloatingGap     = 14.0
	hudBottomOffset       = 72.0
	hudNotchExtraTopInset = 4.0
	hudNotchCornerRadius  = 22.0
	hudPillCornerRadius   = 18.0
	hudMaxStepDots        = 8

	defaultHUDAccentR = 1.0
	defaultHUDAccentG = 140.0 / 255.0 // #FF8C1A Keymote 暖琥珀强调色
	defaultHUDAccentB = 26.0 / 255.0
)

// rectContainsHalfOpen 判断坐标点是否位于半开矩形区间 [X, X+W) x [Y, Y+H) 内。
func rectContainsHalfOpen(r HUDRect, pt HUDPoint) bool {
	if r.W <= 0 || r.H <= 0 {
		return false
	}
	return pt.X >= r.X && pt.X < r.X+r.W && pt.Y >= r.Y && pt.Y < r.Y+r.H
}

// rectContainsInclusive 判断坐标点是否位于闭区间 [X, X+W] x [Y, Y+H] 内。
func rectContainsInclusive(r HUDRect, pt HUDPoint) bool {
	if r.W <= 0 || r.H <= 0 {
		return false
	}
	return pt.X >= r.X && pt.X <= r.X+r.W && pt.Y >= r.Y && pt.Y <= r.Y+r.H
}

// findScreenContaining 返回包含目标坐标点的显示器索引，未命中时返回 -1。
func findScreenContaining(screens []HUDScreenInfo, pt *HUDPoint) int {
	// Step 1: 优先使用半开区间匹配，避免相邻显示器公共边界产生归属歧义。
	if pt == nil {
		return -1
	}
	for i, s := range screens {
		if rectContainsHalfOpen(s.Frame, *pt) {
			return i
		}
	}
	// Step 2: 回退闭区间匹配，覆盖光标紧贴最右或最顶外边缘的场景。
	for i, s := range screens {
		if rectContainsInclusive(s.Frame, *pt) {
			return i
		}
	}
	return -1
}

// SelectHUDScreen 按“当前活跃窗口中心 -> 鼠标光标 -> 主屏 -> 索引 0”优先级选择目标显示器。
func SelectHUDScreen(screens []HUDScreenInfo, frontWinCenter *HUDPoint, mouseLoc *HUDPoint) int {
	// Step 1: 优先匹配前景窗口所在屏幕，其次回退鼠标所在屏幕。
	if len(screens) == 0 {
		return -1
	}
	if idx := findScreenContaining(screens, frontWinCenter); idx >= 0 {
		return idx
	}
	if idx := findScreenContaining(screens, mouseLoc); idx >= 0 {
		return idx
	}
	// Step 2: 两类坐标均未命中时回退主屏，若无主屏标记则返回首屏索引 0。
	for i, s := range screens {
		if s.IsPrimary {
			return i
		}
	}
	return 0
}

// normalizeHUDPosition 将空值或未知位置字符串规范化为默认灵动岛/顶部位置。
func normalizeHUDPosition(pos HUDPosition) HUDPosition {
	// Step 1: 统一小写去空白并匹配合法枚举值，未知值回退 notch。
	switch HUDPosition(strings.ToLower(strings.TrimSpace(string(pos)))) {
	case "", HUDPositionNotch:
		return HUDPositionNotch
	case HUDPositionTop:
		return HUDPositionTop
	case HUDPositionBottom:
		return HUDPositionBottom
	default:
		return HUDPositionNotch
	}
}

// ComputeHUDLayout 根据目标屏幕几何、安全区刘海高度与期望尺寸计算最终悬浮窗布局。
func ComputeHUDLayout(screen HUDScreenInfo, pos HUDPosition, desiredW, desiredH float64) HUDLayout {
	// Step 1: 规范化展示位置并在可见区域缺失时回退为屏幕完整 Frame。
	normPos := normalizeHUDPosition(pos)
	vis := screen.VisibleFrame
	if vis.W <= 0 || vis.H <= 0 {
		vis = screen.Frame
	}

	// Step 2: 钳制宽度至 min(desiredW, VisibleFrame.W-32) 且空间允许时保持至少 180pt。
	w := desiredW
	if w < hudMinWidth {
		w = hudMinWidth
	}
	maxW := vis.W - hudSideMarginTotal
	if maxW > 0 {
		if w > maxW {
			w = maxW
		}
	} else if vis.W > 0 && w > vis.W {
		w = vis.W
	}
	h := desiredH
	if h <= 0 {
		h = 44
	}

	// Step 3: 命中灵动岛模式且屏幕存在刘海安全区时，贴合屏幕顶边并预留顶部内容安全距。
	if normPos == HUDPositionNotch && screen.TopSafeInset > 0 {
		contentTopInset := screen.TopSafeInset + hudNotchExtraTopInset
		totalH := h + contentTopInset
		x := screen.Frame.X + (screen.Frame.W-w)/2
		y := screen.Frame.Y + screen.Frame.H - totalH
		return HUDLayout{
			Frame:           HUDRect{X: x, Y: y, W: w, H: totalH},
			NotchFused:      true,
			ContentTopInset: contentTopInset,
			CornerRadius:    hudNotchCornerRadius,
		}
	}

	// Step 4: 底部经典悬浮窗模式，水平居中并钳制在可见区域之内。
	if normPos == HUDPositionBottom {
		x := vis.X + (vis.W-w)/2
		y := vis.Y + hudBottomOffset
		if vis.H > 0 {
			if y+h > vis.Y+vis.H {
				y = vis.Y + vis.H - h
			}
			if y < vis.Y {
				y = vis.Y
			}
		}
		return HUDLayout{
			Frame:           HUDRect{X: x, Y: y, W: w, H: h},
			NotchFused:      false,
			ContentTopInset: 0,
			CornerRadius:    hudPillCornerRadius,
		}
	}

	// Step 5: 顶部悬浮胶囊模式（显式 top 或无刘海屏幕上的 notch 模式）。
	x := vis.X + (vis.W-w)/2
	y := vis.Y + vis.H - h - hudTopFloatingGap
	if vis.H > 0 && y < vis.Y {
		y = vis.Y
	}
	return HUDLayout{
		Frame:           HUDRect{X: x, Y: y, W: w, H: h},
		NotchFused:      false,
		ContentTopInset: 0,
		CornerRadius:    hudPillCornerRadius,
	}
}

// cgPointToAppKit 将 CoreGraphics 左上角屏幕坐标转换为 AppKit 左下角屏幕坐标。
func cgPointToAppKit(pt HUDPoint, primaryScreenHeight float64) HUDPoint {
	return HUDPoint{
		X: pt.X,
		Y: primaryScreenHeight - pt.Y,
	}
}

// parseHUDAccentHex 解析十六进制强调色字符串，非法或为空时回退 Keymote 琥珀色。
func parseHUDAccentHex(hex string) (r, g, b float64, ok bool) {
	// Step 1: 清洗前缀并展开 3 位简写十六进制颜色。
	s := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) != 6 {
		return defaultHUDAccentR, defaultHUDAccentG, defaultHUDAccentB, false
	}
	// Step 2: 解析 24 位 RGB 整数并归一化至 0..1 浮点通道。
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return defaultHUDAccentR, defaultHUDAccentG, defaultHUDAccentB, false
	}
	r = float64((v>>16)&0xFF) / 255.0
	g = float64((v>>8)&0xFF) / 255.0
	b = float64(v&0xFF) / 255.0
	return r, g, b, true
}

// hudStepDots 计算步骤指示点数量（最多 8 个）及当前高亮索引。
func hudStepDots(stepIndex, stepCount int) (count int, active int) {
	// Step 1: 少于等于 1 步时不展示进度点，并限制显示点上限为 8 个。
	if stepCount <= 1 {
		return 0, -1
	}
	count = stepCount
	if count > hudMaxStepDots {
		count = hudMaxStepDots
	}
	// Step 2: 钳制越界索引，并在总步数超过 8 时按比例映射到可见点位。
	if stepIndex < 0 {
		return count, 0
	}
	if stepIndex >= stepCount {
		return count, count - 1
	}
	if stepCount <= hudMaxStepDots {
		return count, stepIndex
	}
	active = int(math.Round(float64(stepIndex) * float64(count-1) / float64(stepCount-1)))
	if active < 0 {
		active = 0
	}
	if active >= count {
		active = count - 1
	}
	return count, active
}

// estimateHUDTextWidth 估算中英文混排文本在指定字号下的水平像素宽度。
func estimateHUDTextWidth(text string, fontSize float64, bold bool) float64 {
	// Step 1: 按字符宽窄分类累加水平宽度，兼容拉丁字母与 CJK 全角字符。
	if text == "" {
		return 0
	}
	asciiFactor := 0.56
	if bold {
		asciiFactor = 0.60
	}
	width := 0.0
	for _, r := range text {
		switch {
		case r == ' ':
			width += fontSize * 0.30
		case r >= 0x1100:
			width += fontSize * 1.02
		case r >= 'A' && r <= 'Z':
			width += fontSize * (asciiFactor + 0.08)
		default:
			width += fontSize * asciiFactor
		}
	}
	return width
}

// computeHUDPreferredSize 根据标题、副标题、徽标、步骤点及灵动岛模式计算期望宽高。
func computeHUDPreferredSize(payload HUDPayload, notchFused bool) (desiredW, desiredH float64) {
	// Step 1: 依据副标题是否存在确定单行或双行内容区高度，并估算主副文本宽度。
	title := strings.TrimSpace(payload.Title)
	subtitle := strings.TrimSpace(payload.Subtitle)
	badge := strings.TrimSpace(payload.Badge)

	desiredH = 44.0
	if subtitle != "" {
		desiredH = 56.0
	}
	textW := math.Max(estimateHUDTextWidth(title, 14.0, true), estimateHUDTextWidth(subtitle, 11.5, false))

	// Step 2: 汇总右侧徽标与步骤点占用宽度，并按灵动岛/悬浮胶囊范围钳制总宽。
	trailingW := 0.0
	if badge != "" {
		badgeW := math.Max(30.0, estimateHUDTextWidth(badge, 11.0, true)+14.0)
		trailingW = math.Max(trailingW, badgeW)
	}
	if dotCount, _ := hudStepDots(payload.StepIndex, payload.StepCount); dotCount > 0 {
		dotsW := float64(dotCount)*6.0 + float64(dotCount-1)*4.0
		trailingW = math.Max(trailingW, dotsW)
	}

	desiredW = 16.0 + 8.0 + 10.0 + textW + 16.0
	if trailingW > 0 {
		desiredW += 14.0 + trailingW
	}
	minW, maxW := 210.0, 440.0
	if notchFused {
		minW, maxW = 260.0, 460.0
	}
	if desiredW < minW {
		desiredW = minW
	}
	if desiredW > maxW {
		desiredW = maxW
	}
	return math.Ceil(desiredW), desiredH
}

// hudBackend 抽象平台层悬浮窗展示、淡出与隐藏操作。
type hudBackend interface {
	show(payload HUDPayload, gen uint64) bool
	fadeOut(gen uint64)
	hide(gen uint64)
}

// hudController 以代数守卫协调高频 ShowHUD 更新与自动隐藏/淡出定时器。
type hudController struct {
	mu           sync.Mutex
	gen          atomic.Uint64
	visible      bool
	hideTimer    *time.Timer
	fadeOutTimer *time.Timer
	fadeOutDelay time.Duration

	backendMu sync.RWMutex
	backend   hudBackend
}

var defaultHUDController = newHUDController(newPlatformHUDBackend())

// newHUDController 创建绑定指定平台后端的悬浮窗生命周期控制器。
func newHUDController(backend hudBackend) *hudController {
	return &hudController{
		fadeOutDelay: hudFadeOutDuration + hudFadeOutGrace,
		backend:      backend,
	}
}

// isCurrentGen 判断给定代数是否仍为当前最新的悬浮窗状态代数。
func (c *hudController) isCurrentGen(gen uint64) bool {
	return c.gen.Load() == gen
}

// getBackend 在读锁下返回当前活跃的平台渲染后端。
func (c *hudController) getBackend() hudBackend {
	c.backendMu.RLock()
	b := c.backend
	c.backendMu.RUnlock()
	return b
}

// setBackend 替换平台渲染后端并返回原后端（供单元测试注入使用）。
func (c *hudController) setBackend(b hudBackend) hudBackend {
	c.backendMu.Lock()
	prev := c.backend
	c.backend = b
	c.backendMu.Unlock()
	return prev
}

// stopTimersLocked 在持锁状态下停止并清空自动隐藏与淡出收尾定时器。
func (c *hudController) stopTimersLocked() {
	// Step 1: 依次停止已挂载的延迟隐藏定时器与淡出完成定时器。
	if c.hideTimer != nil {
		c.hideTimer.Stop()
		c.hideTimer = nil
	}
	if c.fadeOutTimer != nil {
		c.fadeOutTimer.Stop()
		c.fadeOutTimer = nil
	}
}

// Show 原地展示或更新悬浮窗并重置代数守卫的自动隐藏定时器。
func (c *hudController) Show(payload HUDPayload) bool {
	// Step 1: 无头模式下直接短路返回，不触碰任何 AppKit 资源。
	if IsHeadlessMode() {
		return false
	}

	// Step 2: 补齐默认展示时长与规范化位置，获取平台后端。
	if payload.Duration <= 0 {
		payload.Duration = defaultHUDDuration
	}
	payload.Position = normalizeHUDPosition(payload.Position)
	backend := c.getBackend()
	if backend == nil {
		return false
	}

	// Step 3: 递增代数并取消旧定时器后调用平台后端原地渲染。
	c.mu.Lock()
	gen := c.gen.Add(1)
	c.stopTimersLocked()
	c.mu.Unlock()

	if !backend.show(payload, gen) {
		return false
	}

	// Step 4: 若未被更新的调用抢占，则记录可见状态并启动新一轮自动隐藏计时。
	c.mu.Lock()
	if c.gen.Load() == gen {
		c.visible = true
		c.hideTimer = time.AfterFunc(payload.Duration, func() {
			c.onAutoHide(gen, payload.ReducedMotion)
		})
	}
	c.mu.Unlock()
	return true
}

// onAutoHide 在停留时长到期后触发平滑淡出或（在减弱动态效果下）立即隐藏。
func (c *hudController) onAutoHide(gen uint64, reducedMotion bool) {
	// Step 1: 校验代数与可见状态，防并发过期定时器误触发。
	c.mu.Lock()
	if c.gen.Load() != gen || !c.visible {
		c.mu.Unlock()
		return
	}
	c.hideTimer = nil
	backend := c.getBackend()
	if reducedMotion || backend == nil {
		c.visible = false
		c.mu.Unlock()
		if backend != nil && !IsHeadlessMode() {
			backend.hide(gen)
		}
		return
	}

	// Step 2: 启动淡出收尾定时器并通知平台层开始平滑淡出动画。
	fadeDelay := c.fadeOutDelay
	if fadeDelay <= 0 {
		fadeDelay = hudFadeOutDuration + hudFadeOutGrace
	}
	c.fadeOutTimer = time.AfterFunc(fadeDelay, func() {
		c.onFadeOutComplete(gen)
	})
	c.mu.Unlock()

	if !IsHeadlessMode() {
		backend.fadeOut(gen)
	}
}

// onFadeOutComplete 在淡出动画结束后校验代数并令平台层彻底移出窗口。
func (c *hudController) onFadeOutComplete(gen uint64) {
	// Step 1: 核对代数后清理状态并调用平台隐藏接口。
	c.mu.Lock()
	if c.gen.Load() != gen {
		c.mu.Unlock()
		return
	}
	c.fadeOutTimer = nil
	c.visible = false
	backend := c.getBackend()
	c.mu.Unlock()

	if backend != nil && !IsHeadlessMode() {
		backend.hide(gen)
	}
}

// Hide 立即取消所有挂起定时器并隐藏当前悬浮窗。
func (c *hudController) Hide() {
	// Step 1: 递增代数、停止全部计时器并通知平台后端立即移出窗口。
	c.mu.Lock()
	gen := c.gen.Add(1)
	c.stopTimersLocked()
	c.visible = false
	backend := c.getBackend()
	c.mu.Unlock()

	if backend != nil && !IsHeadlessMode() {
		backend.hide(gen)
	}
}

// ShowHUD 展示或原地更新原生悬浮提示窗，无头模式或不支持平台立即返回 false。
func ShowHUD(payload HUDPayload) bool {
	return defaultHUDController.Show(payload)
}

// HideHUD 立即隐藏原生悬浮提示窗并取消待执行的自动隐藏任务。
func HideHUD() {
	defaultHUDController.Hide()
}

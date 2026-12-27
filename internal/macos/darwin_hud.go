//go:build darwin

package macos

import (
	"context"
	"math"
	"runtime"
	"strings"
	"structs"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	nsWindowStyleMaskBorderless         uint64 = 0
	nsWindowStyleMaskNonactivatingPanel uint64 = 1 << 7
	nsBackingStoreBuffered              uint64 = 2
	nsWindowAnimationBehaviorNone       int64  = 2

	nsHUDWindowLevelFloating int64 = 25 // NSStatusWindowLevel
	nsHUDWindowLevelNotch    int64 = 27 // 高于菜单栏与状态栏以贴合硬件刘海

	nsWindowCollectionBehaviorCanJoinAllSpaces    uint64 = 1 << 0
	nsWindowCollectionBehaviorStationary          uint64 = 1 << 4
	nsWindowCollectionBehaviorIgnoresCycle        uint64 = 1 << 6
	nsWindowCollectionBehaviorFullScreenAuxiliary uint64 = 1 << 8

	nsHUDCollectionBehavior = nsWindowCollectionBehaviorCanJoinAllSpaces |
		nsWindowCollectionBehaviorStationary |
		nsWindowCollectionBehaviorIgnoresCycle |
		nsWindowCollectionBehaviorFullScreenAuxiliary

	nsVisualEffectMaterialHUDWindow        int64 = 13
	nsVisualEffectBlendingModeBehindWindow int64 = 0
	nsVisualEffectStateActive              int64 = 1

	nsLineBreakByTruncatingTail uint64 = 4
	nsTextAlignmentLeft         int64  = 0

	caCornerMaskBottom uint64 = (1 << 0) | (1 << 1)                         // kCALayerMinXMinYCorner | kCALayerMaxXMinYCorner
	caCornerMaskAll    uint64 = (1 << 0) | (1 << 1) | (1 << 2) | (1 << 3) // 四角全部圆角

	hudDispatchTimeout = 500 * time.Millisecond
	hudAXQueryTimeout  = 80 * time.Millisecond
)

type nsPoint struct {
	_ structs.HostLayout
	X float64
	Y float64
}

type nsRect struct {
	_ structs.HostLayout
	X float64
	Y float64
	W float64
	H float64
}

type nsEdgeInsets struct {
	_      structs.HostLayout
	Top    float64
	Left   float64
	Bottom float64
	Right  float64
}

// nsTextAlignmentCenter 按当前 CPU 架构 ABI 返回正确的 NSTextAlignmentCenter 枚举值。
func nsTextAlignmentCenter() int64 {
	if runtime.GOARCH == "amd64" {
		return 2
	}
	return 1
}

type darwinHUDAPIs struct {
	initOnce sync.Once
	ready    bool

	// 按架构绑定的 objc_msgSend / objc_msgSend_stret 包装函数。
	msgSendRect                   func(recv, sel uintptr) nsRect
	msgSendEdgeInsets             func(recv, sel uintptr) nsEdgeInsets
	msgSendPoint                  func(recv, sel uintptr) nsPoint
	msgSendInitPanel              func(recv, sel uintptr, rect nsRect, styleMask uint64, backing uint64, deferFlag uint8) uintptr
	msgSendInitWithFrame          func(recv, sel uintptr, frame nsRect) uintptr
	msgSendSetFrame               func(recv, sel uintptr, frame nsRect)
	msgSendSetFrameDisplayAnimate func(recv, sel uintptr, frame nsRect, display uint8, animate uint8)
	msgSendVoid0                  func(recv, sel uintptr)
	msgSendVoid1                  func(recv, sel, arg1 uintptr)
	msgSendSetBool                func(recv, sel uintptr, v uint8)
	msgSendSetInt                 func(recv, sel uintptr, v int64)
	msgSendSetUInt                func(recv, sel uintptr, v uint64)
	msgSendSetFloat               func(recv, sel uintptr, v float64)
	msgSendRGBA                   func(recv, sel uintptr, r, g, b, a float64) uintptr
	msgSendFontWeight             func(recv, sel uintptr, size, weight float64) uintptr

	// 导出全局符号与字重常量。
	symNSApp                uintptr
	appearanceVibrantDark   uintptr
	appearanceDarkAqua      uintptr
	caCornerCurveContinuous uintptr
	fontWeightRegular       float64
	fontWeightMedium        float64
	fontWeightSemibold      float64

	// ObjC 类指针。
	clsNSPanel            uintptr
	clsNSView             uintptr
	clsNSVisualEffectView uintptr
	clsNSTextField        uintptr
	clsNSColor            uintptr
	clsNSFont             uintptr
	clsNSScreen           uintptr
	clsNSEvent            uintptr
	clsNSAppearance       uintptr
	clsNSAnimationContext uintptr
	clsKeymoteHUDPanel    uintptr

	// 进程生命周期内保活 purego 回调 IMP 句柄。
	impCanBecomeKey  uintptr
	impCanBecomeMain uintptr

	// ObjC 选择器缓存。
	selRespondsToSelector        uintptr
	selScreens                   uintptr
	selFrame                     uintptr
	selVisibleFrame              uintptr
	selSafeAreaInsets            uintptr
	selMouseLocation             uintptr
	selInitWithContentRect       uintptr
	selInitWithFrame             uintptr
	selSetFrame                  uintptr
	selSetFrameDisplayAnimate    uintptr
	selSetContentView            uintptr
	selAddSubview                uintptr
	selSetLevel                  uintptr
	selSetCollectionBehavior     uintptr
	selSetIgnoresMouseEvents     uintptr
	selSetHidesOnDeactivate      uintptr
	selSetOpaque                 uintptr
	selSetBackgroundColor        uintptr
	selSetHasShadow              uintptr
	selInvalidateShadow          uintptr
	selSetReleasedWhenClosed     uintptr
	selSetBecomesKeyOnlyIfNeeded uintptr
	selSetMovable                uintptr
	selSetAnimationBehavior      uintptr
	selSetAlphaValue             uintptr
	selOrderFrontRegardless      uintptr
	selOrderOut                  uintptr
	selSetAppearance             uintptr
	selAppearanceNamed           uintptr
	selClearColor                uintptr
	selColorWithSRGBRGBA         uintptr
	selCGColor                   uintptr
	selSetWantsLayer             uintptr
	selLayer                     uintptr
	selSetCornerRadius           uintptr
	selSetMaskedCorners          uintptr
	selSetCornerCurve            uintptr
	selSetMasksToBounds          uintptr
	selSetBorderWidth            uintptr
	selSetBorderColor            uintptr
	selSetHidden                 uintptr
	selSetMaterial               uintptr
	selSetBlendingMode           uintptr
	selSetState                  uintptr
	selSetBezeled                uintptr
	selSetBordered               uintptr
	selSetDrawsBackground        uintptr
	selSetEditable               uintptr
	selSetSelectable             uintptr
	selSetStringValue            uintptr
	selSetTextColor              uintptr
	selSetFont                   uintptr
	selSetAlignment              uintptr
	selSetLineBreakMode          uintptr
	selSetMaximumNumberOfLines   uintptr
	selSystemFontOfSizeWeight    uintptr
	selMonoDigitFontOfSizeWeight uintptr
	selBeginGrouping             uintptr
	selEndGrouping               uintptr
	selCurrentContext            uintptr
	selSetDuration               uintptr
	selAnimator                  uintptr
	selCanBecomeKeyWindow        uintptr
	selCanBecomeMainWindow       uintptr
}

var hudAPI darwinHUDAPIs

// readGlobalFloat64 通过 memcpy 安全读取导出的 C double 符号，缺失时返回默认值。
func readGlobalFloat64(sym uintptr, fallback float64) float64 {
	if sym == 0 || darwinLib.memcpy == nil {
		return fallback
	}
	var out float64
	darwinLib.memcpy(unsafe.Pointer(&out), sym, unsafe.Sizeof(out))
	return out
}

// load 按需一次性加载 AppKit、QuartzCore 与 ObjC 运行时符号并注册 KeymoteHUDPanel 子类。
func (h *darwinHUDAPIs) load() bool {
	// Step 1: 在 sync.Once 内打开依赖动态库并按阶段绑定消息函数、全局常量、类与选择器。
	h.initOnce.Do(func() {
		if err := darwinLib.load(); err != nil || !darwinLib.objcReady {
			return
		}
		objcLib, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		appKitLib, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		quartzLib, _ := purego.Dlopen("/System/Library/Frameworks/QuartzCore.framework/QuartzCore", purego.RTLD_LAZY|purego.RTLD_GLOBAL)

		if !h.registerMsgSendFuncs(objcLib) {
			return
		}
		h.loadSymbolsAndWeights(appKitLib, quartzLib)
		h.loadClassesAndWindowSelectors()
		h.loadViewAndTextSelectors()
		h.clsKeymoteHUDPanel = h.ensurePanelClass()

		h.ready = h.clsKeymoteHUDPanel != 0 &&
			h.clsNSView != 0 &&
			h.clsNSTextField != 0 &&
			h.clsNSColor != 0 &&
			h.clsNSScreen != 0 &&
			h.clsNSEvent != 0
	})
	return h.ready
}

// registerMsgSendFuncs 绑定各签名的 objc_msgSend 函数，并在 amd64 上为大结构体返回绑定 objc_msgSend_stret。
func (h *darwinHUDAPIs) registerMsgSendFuncs(objcLib uintptr) bool {
	// Step 1: 解析 objc_msgSend，并在 amd64 平台解析 objc_msgSend_stret 以兼容 32B 结构体返回。
	msgSendSym, err := purego.Dlsym(objcLib, "objc_msgSend")
	if err != nil || msgSendSym == 0 {
		return false
	}
	stretSym := msgSendSym
	if runtime.GOARCH == "amd64" {
		s, sErr := purego.Dlsym(objcLib, "objc_msgSend_stret")
		if sErr != nil || s == 0 {
			return false
		}
		stretSym = s
	}

	// Step 2: 注册所有强类型 ObjC 消息发送包装函数。
	purego.RegisterFunc(&h.msgSendRect, stretSym)
	purego.RegisterFunc(&h.msgSendEdgeInsets, stretSym)
	purego.RegisterFunc(&h.msgSendPoint, msgSendSym)
	purego.RegisterFunc(&h.msgSendInitPanel, msgSendSym)
	purego.RegisterFunc(&h.msgSendInitWithFrame, msgSendSym)
	purego.RegisterFunc(&h.msgSendSetFrame, msgSendSym)
	purego.RegisterFunc(&h.msgSendSetFrameDisplayAnimate, msgSendSym)
	purego.RegisterFunc(&h.msgSendVoid0, msgSendSym)
	purego.RegisterFunc(&h.msgSendVoid1, msgSendSym)
	purego.RegisterFunc(&h.msgSendSetBool, msgSendSym)
	purego.RegisterFunc(&h.msgSendSetInt, msgSendSym)
	purego.RegisterFunc(&h.msgSendSetUInt, msgSendSym)
	purego.RegisterFunc(&h.msgSendSetFloat, msgSendSym)
	purego.RegisterFunc(&h.msgSendRGBA, msgSendSym)
	purego.RegisterFunc(&h.msgSendFontWeight, msgSendSym)
	return true
}

// loadSymbolsAndWeights 读取 AppKit 与 QuartzCore 导出的外观、圆角曲线与系统字重常量。
func (h *darwinHUDAPIs) loadSymbolsAndWeights(appKitLib, quartzLib uintptr) {
	// Step 1: 读取 NSApp 指针、暗色外观名与连续圆角曲线常量。
	if sym, err := purego.Dlsym(appKitLib, "NSApp"); err == nil {
		h.symNSApp = sym
	}
	if sym, err := purego.Dlsym(appKitLib, "NSAppearanceNameVibrantDark"); err == nil {
		h.appearanceVibrantDark = darwinLib.readGlobalPtr(sym)
	}
	if sym, err := purego.Dlsym(appKitLib, "NSAppearanceNameDarkAqua"); err == nil {
		h.appearanceDarkAqua = darwinLib.readGlobalPtr(sym)
	}
	if quartzLib != 0 {
		if sym, err := purego.Dlsym(quartzLib, "kCACornerCurveContinuous"); err == nil {
			h.caCornerCurveContinuous = darwinLib.readGlobalPtr(sym)
		}
	}

	// Step 2: 读取标准系统字重浮点值，缺失时保留 macOS 默认常量。
	h.fontWeightRegular = 0.0
	h.fontWeightMedium = 0.23
	h.fontWeightSemibold = 0.30
	if sym, err := purego.Dlsym(appKitLib, "NSFontWeightRegular"); err == nil {
		h.fontWeightRegular = readGlobalFloat64(sym, h.fontWeightRegular)
	}
	if sym, err := purego.Dlsym(appKitLib, "NSFontWeightMedium"); err == nil {
		h.fontWeightMedium = readGlobalFloat64(sym, h.fontWeightMedium)
	}
	if sym, err := purego.Dlsym(appKitLib, "NSFontWeightSemibold"); err == nil {
		h.fontWeightSemibold = readGlobalFloat64(sym, h.fontWeightSemibold)
	}
}

// loadClassesAndWindowSelectors 缓存 AppKit 窗口/屏幕/事件相关类指针与选择器。
func (h *darwinHUDAPIs) loadClassesAndWindowSelectors() {
	// Step 1: 解析核心 AppKit 类句柄。
	h.clsNSPanel = darwinLib.objcGetClass("NSPanel")
	h.clsNSView = darwinLib.objcGetClass("NSView")
	h.clsNSVisualEffectView = darwinLib.objcGetClass("NSVisualEffectView")
	h.clsNSTextField = darwinLib.objcGetClass("NSTextField")
	h.clsNSColor = darwinLib.objcGetClass("NSColor")
	h.clsNSFont = darwinLib.objcGetClass("NSFont")
	h.clsNSScreen = darwinLib.objcGetClass("NSScreen")
	h.clsNSEvent = darwinLib.objcGetClass("NSEvent")
	h.clsNSAppearance = darwinLib.objcGetClass("NSAppearance")
	h.clsNSAnimationContext = darwinLib.objcGetClass("NSAnimationContext")

	// Step 2: 注册窗口属性、屏幕查询与动画上下文选择器。
	sel := darwinLib.selRegisterName
	h.selRespondsToSelector = sel("respondsToSelector:")
	h.selScreens = sel("screens")
	h.selFrame = sel("frame")
	h.selVisibleFrame = sel("visibleFrame")
	h.selSafeAreaInsets = sel("safeAreaInsets")
	h.selMouseLocation = sel("mouseLocation")
	h.selInitWithContentRect = sel("initWithContentRect:styleMask:backing:defer:")
	h.selInitWithFrame = sel("initWithFrame:")
	h.selSetFrame = sel("setFrame:")
	h.selSetFrameDisplayAnimate = sel("setFrame:display:animate:")
	h.selSetContentView = sel("setContentView:")
	h.selAddSubview = sel("addSubview:")
	h.selSetLevel = sel("setLevel:")
	h.selSetCollectionBehavior = sel("setCollectionBehavior:")
	h.selSetIgnoresMouseEvents = sel("setIgnoresMouseEvents:")
	h.selSetHidesOnDeactivate = sel("setHidesOnDeactivate:")
	h.selSetOpaque = sel("setOpaque:")
	h.selSetBackgroundColor = sel("setBackgroundColor:")
	h.selSetHasShadow = sel("setHasShadow:")
	h.selInvalidateShadow = sel("invalidateShadow")
	h.selSetReleasedWhenClosed = sel("setReleasedWhenClosed:")
	h.selSetBecomesKeyOnlyIfNeeded = sel("setBecomesKeyOnlyIfNeeded:")
	h.selSetMovable = sel("setMovable:")
	h.selSetAnimationBehavior = sel("setAnimationBehavior:")
	h.selSetAlphaValue = sel("setAlphaValue:")
	h.selOrderFrontRegardless = sel("orderFrontRegardless")
	h.selOrderOut = sel("orderOut:")
	h.selBeginGrouping = sel("beginGrouping")
	h.selEndGrouping = sel("endGrouping")
	h.selCurrentContext = sel("currentContext")
	h.selSetDuration = sel("setDuration:")
	h.selAnimator = sel("animator")
	h.selCanBecomeKeyWindow = sel("canBecomeKeyWindow")
	h.selCanBecomeMainWindow = sel("canBecomeMainWindow")
}

// loadViewAndTextSelectors 缓存图层、毛玻璃效果、颜色、字体与文本标签选择器。
func (h *darwinHUDAPIs) loadViewAndTextSelectors() {
	// Step 1: 注册外观、颜色与 CALayer 样式配置选择器。
	sel := darwinLib.selRegisterName
	h.selSetAppearance = sel("setAppearance:")
	h.selAppearanceNamed = sel("appearanceNamed:")
	h.selClearColor = sel("clearColor")
	h.selColorWithSRGBRGBA = sel("colorWithSRGBRed:green:blue:alpha:")
	h.selCGColor = sel("CGColor")
	h.selSetWantsLayer = sel("setWantsLayer:")
	h.selLayer = sel("layer")
	h.selSetCornerRadius = sel("setCornerRadius:")
	h.selSetMaskedCorners = sel("setMaskedCorners:")
	h.selSetCornerCurve = sel("setCornerCurve:")
	h.selSetMasksToBounds = sel("setMasksToBounds:")
	h.selSetBorderWidth = sel("setBorderWidth:")
	h.selSetBorderColor = sel("setBorderColor:")
	h.selSetHidden = sel("setHidden:")

	// Step 2: 注册毛玻璃视图与 NSTextField/NSFont 排版选择器。
	h.selSetMaterial = sel("setMaterial:")
	h.selSetBlendingMode = sel("setBlendingMode:")
	h.selSetState = sel("setState:")
	h.selSetBezeled = sel("setBezeled:")
	h.selSetBordered = sel("setBordered:")
	h.selSetDrawsBackground = sel("setDrawsBackground:")
	h.selSetEditable = sel("setEditable:")
	h.selSetSelectable = sel("setSelectable:")
	h.selSetStringValue = sel("setStringValue:")
	h.selSetTextColor = sel("setTextColor:")
	h.selSetFont = sel("setFont:")
	h.selSetAlignment = sel("setAlignment:")
	h.selSetLineBreakMode = sel("setLineBreakMode:")
	h.selSetMaximumNumberOfLines = sel("setMaximumNumberOfLines:")
	h.selSystemFontOfSizeWeight = sel("systemFontOfSize:weight:")
	h.selMonoDigitFontOfSizeWeight = sel("monospacedDigitSystemFontOfSize:weight:")
}

// ensurePanelClass 动态注册继承自 NSPanel 的 KeymoteHUDPanel 子类并覆写永不抢占焦点方法。
func (h *darwinHUDAPIs) ensurePanelClass() uintptr {
	// Step 1: 已注册时直接复用，避免重复创建 ObjC 类对。
	const className = "KeymoteHUDPanel"
	if existing := darwinLib.objcGetClass(className); existing != 0 {
		return existing
	}
	if h.clsNSPanel == 0 || darwinLib.objcAllocateClassPair == nil ||
		darwinLib.objcRegisterClassPair == nil || darwinLib.classAddMethod == nil {
		return 0
	}

	// Step 2: 覆写 canBecomeKeyWindow 与 canBecomeMainWindow 恒返回 NO 并完成注册。
	cls := darwinLib.objcAllocateClassPair(h.clsNSPanel, className, 0)
	if cls == 0 {
		return 0
	}
	h.impCanBecomeKey = purego.NewCallback(func(_, _ uintptr) uintptr { return 0 })
	h.impCanBecomeMain = purego.NewCallback(func(_, _ uintptr) uintptr { return 0 })
	darwinLib.classAddMethod(cls, h.selCanBecomeKeyWindow, h.impCanBecomeKey, "c@:")
	darwinLib.classAddMethod(cls, h.selCanBecomeMainWindow, h.impCanBecomeMain, "c@:")
	darwinLib.objcRegisterClassPair(cls)
	return cls
}

// hasRunningNSApp 检查当前进程是否已初始化 AppKit NSApp 单例。
func (h *darwinHUDAPIs) hasRunningNSApp() bool {
	if h.symNSApp == 0 {
		return false
	}
	return darwinLib.readGlobalPtr(h.symNSApp) != 0
}

// srgbColor 构造自动释放的 sRGB NSColor 对象。
func (h *darwinHUDAPIs) srgbColor(r, g, b, a float64) uintptr {
	return h.msgSendRGBA(h.clsNSColor, h.selColorWithSRGBRGBA, r, g, b, a)
}

// cgColor 从 NSColor 提取 CGColorRef 句柄供 CALayer 属性使用。
func (h *darwinHUDAPIs) cgColor(nsColor uintptr) uintptr {
	if nsColor == 0 {
		return 0
	}
	return darwinLib.objcMsgSend0(nsColor, h.selCGColor)
}

// queryScreens 枚举当前所有已连接 NSScreen 的 Frame、VisibleFrame 与顶部刘海安全区高度。
func (h *darwinHUDAPIs) queryScreens() []HUDScreenInfo {
	// Step 1: 读取 NSScreen.screens 数组并校验屏幕数量。
	if !h.ready {
		return nil
	}
	arr := darwinLib.objcMsgSend0(h.clsNSScreen, h.selScreens)
	if arr == 0 {
		return nil
	}
	count := int(darwinLib.objcMsgSendUInt(arr, darwinLib.selCount))
	if count <= 0 {
		return nil
	}

	// Step 2: 逐屏读取几何矩形并在支持 macOS 12+ safeAreaInsets 时提取顶部安全区高度。
	out := make([]HUDScreenInfo, 0, count)
	for i := 0; i < count; i++ {
		scr := darwinLib.objcMsgSend1(arr, darwinLib.selObjectAtIndex, uintptr(i))
		if scr == 0 {
			continue
		}
		fr := h.msgSendRect(scr, h.selFrame)
		vis := h.msgSendRect(scr, h.selVisibleFrame)
		topSafe := 0.0
		if darwinLib.objcMsgSendBool1(scr, h.selRespondsToSelector, h.selSafeAreaInsets) != 0 {
			insets := h.msgSendEdgeInsets(scr, h.selSafeAreaInsets)
			if insets.Top > 0 {
				topSafe = insets.Top
			}
		}
		out = append(out, HUDScreenInfo{
			Frame:        HUDRect{X: fr.X, Y: fr.Y, W: fr.W, H: fr.H},
			VisibleFrame: HUDRect{X: vis.X, Y: vis.Y, W: vis.W, H: vis.H},
			TopSafeInset: topSafe,
			IsPrimary:    i == 0,
		})
	}
	return out
}

// queryMouseLocation 读取 NSEvent.mouseLocation 返回的 AppKit 坐标点。
func (h *darwinHUDAPIs) queryMouseLocation() *HUDPoint {
	if !h.ready {
		return nil
	}
	pt := h.msgSendPoint(h.clsNSEvent, h.selMouseLocation)
	return &HUDPoint{X: pt.X, Y: pt.Y}
}

// queryFrontmostWindowCenterCG 在主线程之外通过 AX 查询当前前景聚焦窗口中心点（CG 坐标系）。
func queryFrontmostWindowCenterCG() (HUDPoint, bool) {
	// Step 1: 未授予辅助功能权限时直接跳过 AX 查询，零开销回退鼠标/主屏定位。
	if darwinLib.axIsProcessTrusted == nil || darwinLib.axIsProcessTrusted() == 0 {
		return HUDPoint{}, false
	}

	// Step 2: 以有界超时复用窗口矩形缓存读取前景窗口中心坐标。
	ctx, cancel := context.WithTimeout(context.Background(), hudAXQueryTimeout)
	defer cancel()
	exec := &DarwinExecutor{}
	pt, sz, ok := exec.frontmostFocusedWindowRect(ctx)
	if !ok || sz.W <= 0 || sz.H <= 0 {
		return HUDPoint{}, false
	}
	return HUDPoint{
		X: pt.X + sz.W/2,
		Y: pt.Y + sz.H/2,
	}, true
}

// darwinHUDBackend 维护单个常驻非激活 NSPanel 实例及其可复用子视图。
type darwinHUDBackend struct {
	panel         uintptr
	rootView      uintptr
	effectView    uintptr
	surfaceView   uintptr
	accentDot     uintptr
	titleLabel    uintptr
	subtitleLabel uintptr
	badgePill     uintptr
	badgeLabel    uintptr
	dotViews      [hudMaxStepDots]uintptr

	panelShown     bool
	lastNotchFused bool
	lastFrame      HUDRect
}

// newPlatformHUDBackend 创建 macOS 原生 AppKit 悬浮窗后端实例。
func newPlatformHUDBackend() hudBackend {
	return &darwinHUDBackend{}
}

// canDispatchMainThread 判断当前环境是否具备主线程调度器或已位于 AppKit 主线程。
func canDispatchMainThread() bool {
	return getMainThreadDispatcher() != nil || isMainThread()
}

// resolveActiveWindowCenterCG 读取当前活跃窗口中心坐标，位于主线程时仅读取无阻塞缓存。
func resolveActiveWindowCenterCG() (HUDPoint, bool) {
	// Step 1: 后台线程直接执行带缓存的 AX 查询，避免主线程等待 IPC。
	if !isMainThread() {
		return queryFrontmostWindowCenterCG()
	}
	// Step 2: 已在主线程时仅查 250ms 内存缓存，确保不阻塞 UI 事件循环。
	if darwinLib.axIsProcessTrusted != nil && darwinLib.axIsProcessTrusted() != 0 {
		if front, ok := workspaceObs.cachedFrontmost(); ok && front.PID > 0 {
			if pt, sz, hit := scrollWinCache.get(front.PID, time.Now()); hit && sz.W > 0 && sz.H > 0 {
				return HUDPoint{X: pt.X + sz.W/2, Y: pt.Y + sz.H/2}, true
			}
		}
	}
	return HUDPoint{}, false
}

// show 在目标屏幕上原地更新并展示常驻悬浮提示窗。
func (b *darwinHUDBackend) show(payload HUDPayload, gen uint64) bool {
	// Step 1: 校验运行模式、主线程可用性与 AppKit 符号加载状态。
	if IsHeadlessMode() || !canDispatchMainThread() || !hudAPI.load() {
		return false
	}
	winCenterCG, hasWinCenter := resolveActiveWindowCenterCG()

	// Step 2: 派发至 AppKit 主线程计算屏幕布局、原地更新子视图并展示窗口。
	ctx, cancel := context.WithTimeout(context.Background(), hudDispatchTimeout)
	defer cancel()
	shown := false
	err := runOnMainThreadIfAvailable(ctx, func() {
		if !defaultHUDController.isCurrentGen(gen) {
			return
		}
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		pool := darwinLib.objcAutoreleasePoolPush()
		defer darwinLib.objcAutoreleasePoolPop(pool)

		if !hudAPI.hasRunningNSApp() {
			return
		}
		layout, ok := resolveTargetHUDLayoutMain(payload, winCenterCG, hasWinCenter)
		if !ok || !b.ensurePanelMain(layout) {
			return
		}
		b.applyPayloadMain(payload, layout)
		b.presentMain(payload.ReducedMotion)
		shown = true
	})
	return err == nil && shown
}

// resolveTargetHUDLayoutMain 在主线程查询显示器与鼠标坐标，选出目标屏并计算最终 HUD 布局。
func resolveTargetHUDLayoutMain(payload HUDPayload, winCenterCG HUDPoint, hasWinCenter bool) (HUDLayout, bool) {
	// Step 1: 枚举显示器并将 CG 窗口中心转换为 AppKit 坐标系。
	screens := hudAPI.queryScreens()
	if len(screens) == 0 {
		return HUDLayout{}, false
	}
	var frontCenter *HUDPoint
	if hasWinCenter {
		primaryH := screens[0].Frame.H
		for _, s := range screens {
			if s.IsPrimary && s.Frame.H > 0 {
				primaryH = s.Frame.H
				break
			}
		}
		if primaryH > 0 {
			pt := cgPointToAppKit(winCenterCG, primaryH)
			frontCenter = &pt
		}
	}

	// Step 2: 选择目标屏幕并按灵动岛/悬浮胶囊规则计算布局矩形。
	screenIdx := SelectHUDScreen(screens, frontCenter, hudAPI.queryMouseLocation())
	if screenIdx < 0 || screenIdx >= len(screens) {
		return HUDLayout{}, false
	}
	targetScreen := screens[screenIdx]
	notchFused := normalizeHUDPosition(payload.Position) == HUDPositionNotch && targetScreen.TopSafeInset > 0
	desiredW, desiredH := computeHUDPreferredSize(payload, notchFused)
	return ComputeHUDLayout(targetScreen, payload.Position, desiredW, desiredH), true
}

// fadeOut 在 AppKit 主线程为匹配代数的常驻悬浮窗执行平滑淡出动画。
func (b *darwinHUDBackend) fadeOut(gen uint64) {
	// Step 1: 校验运行状态后派发至主线程执行 220ms 透明度淡出。
	if IsHeadlessMode() || !canDispatchMainThread() || !hudAPI.ready {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), hudDispatchTimeout)
	defer cancel()

	_ = runOnMainThreadIfAvailable(ctx, func() {
		if !defaultHUDController.isCurrentGen(gen) || b.panel == 0 || !b.panelShown {
			return
		}
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		pool := darwinLib.objcAutoreleasePoolPush()
		defer darwinLib.objcAutoreleasePoolPop(pool)

		b.animateAlphaMain(0.0, hudFadeOutDuration.Seconds())
	})
}

// hide 在 AppKit 主线程校验代数后立即将常驻悬浮窗移出屏幕。
func (b *darwinHUDBackend) hide(gen uint64) {
	// Step 1: 校验运行状态后派发至主线程清零透明度并调用 orderOut。
	if IsHeadlessMode() || !canDispatchMainThread() || !hudAPI.ready {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), hudDispatchTimeout)
	defer cancel()

	_ = runOnMainThreadIfAvailable(ctx, func() {
		if !defaultHUDController.isCurrentGen(gen) || b.panel == 0 {
			return
		}
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		pool := darwinLib.objcAutoreleasePoolPush()
		defer darwinLib.objcAutoreleasePoolPop(pool)

		hudAPI.msgSendSetFloat(b.panel, hudAPI.selSetAlphaValue, 0.0)
		hudAPI.msgSendVoid1(b.panel, hudAPI.selOrderOut, 0)
		b.panelShown = false
	})
}

// ensurePanelMain 惰性创建单个常驻非激活 KeymoteHUDPanel 及其背景与内容子视图。
func (b *darwinHUDBackend) ensurePanelMain(layout HUDLayout) bool {
	// Step 1: 已创建常驻面板时直接复用，避免重复创建与泄漏。
	if b.panel != 0 {
		return true
	}
	h := &hudAPI
	frame := nsRect{X: layout.Frame.X, Y: layout.Frame.Y, W: layout.Frame.W, H: layout.Frame.H}
	bounds := nsRect{X: 0, Y: 0, W: layout.Frame.W, H: layout.Frame.H}
	darkApp := h.resolveDarkAppearance()

	// Step 2: 创建非激活透明面板，并挂载根视图、背景毛玻璃层与全部内容子视图。
	panel := h.createPanelMain(frame, darkApp)
	if panel == 0 {
		return false
	}
	rootView := h.newView(bounds)
	h.msgSendSetBool(rootView, h.selSetWantsLayer, 1)
	h.msgSendVoid1(panel, h.selSetContentView, rootView)

	effectView, surfaceView := h.createBackdropViewsMain(rootView, bounds, darkApp)
	b.panel = panel
	b.rootView = rootView
	b.effectView = effectView
	b.surfaceView = surfaceView
	b.createContentViewsMain(rootView)
	return true
}

// createPanelMain 实例化并配置无边框、非激活、穿透鼠标且覆盖全屏空间的 KeymoteHUDPanel。
func (h *darwinHUDAPIs) createPanelMain(frame nsRect, darkApp uintptr) uintptr {
	// Step 1: 分配并初始化 KeymoteHUDPanel 实例。
	allocPanel := darwinLib.objcMsgSend0(h.clsKeymoteHUDPanel, darwinLib.selAlloc)
	if allocPanel == 0 {
		return 0
	}
	panel := h.msgSendInitPanel(
		allocPanel,
		h.selInitWithContentRect,
		frame,
		nsWindowStyleMaskBorderless|nsWindowStyleMaskNonactivatingPanel,
		nsBackingStoreBuffered,
		0,
	)
	if panel == 0 {
		return 0
	}

	// Step 2: 配置透明背景、穿透点击、禁用系统动画与全空间展示行为。
	h.msgSendSetBool(panel, h.selSetIgnoresMouseEvents, 1)
	h.msgSendSetBool(panel, h.selSetHidesOnDeactivate, 0)
	h.msgSendSetBool(panel, h.selSetOpaque, 0)
	h.msgSendSetBool(panel, h.selSetHasShadow, 1)
	h.msgSendSetBool(panel, h.selSetReleasedWhenClosed, 0)
	h.msgSendSetBool(panel, h.selSetBecomesKeyOnlyIfNeeded, 1)
	h.msgSendSetBool(panel, h.selSetMovable, 0)
	h.msgSendSetInt(panel, h.selSetAnimationBehavior, nsWindowAnimationBehaviorNone)
	h.msgSendSetUInt(panel, h.selSetCollectionBehavior, nsHUDCollectionBehavior)
	h.msgSendVoid1(panel, h.selSetBackgroundColor, darwinLib.objcMsgSend0(h.clsNSColor, h.selClearColor))
	h.msgSendSetFloat(panel, h.selSetAlphaValue, 0.0)
	if darkApp != 0 {
		h.msgSendVoid1(panel, h.selSetAppearance, darkApp)
	}
	return panel
}

// createBackdropViewsMain 创建浮层所需的毛玻璃背景视图与半透明/纯黑表面层。
func (h *darwinHUDAPIs) createBackdropViewsMain(rootView uintptr, bounds nsRect, darkApp uintptr) (effectView, surfaceView uintptr) {
	// Step 1: 创建暗色 HUD 材质 NSVisualEffectView 作为悬浮胶囊底衬。
	if h.clsNSVisualEffectView != 0 {
		if allocEV := darwinLib.objcMsgSend0(h.clsNSVisualEffectView, darwinLib.selAlloc); allocEV != 0 {
			if ev := h.msgSendInitWithFrame(allocEV, h.selInitWithFrame, bounds); ev != 0 {
				h.msgSendSetBool(ev, h.selSetWantsLayer, 1)
				h.msgSendSetInt(ev, h.selSetMaterial, nsVisualEffectMaterialHUDWindow)
				h.msgSendSetInt(ev, h.selSetBlendingMode, nsVisualEffectBlendingModeBehindWindow)
				h.msgSendSetInt(ev, h.selSetState, nsVisualEffectStateActive)
				if darkApp != 0 {
					h.msgSendVoid1(ev, h.selSetAppearance, darkApp)
				}
				h.msgSendVoid1(rootView, h.selAddSubview, ev)
				effectView = ev
			}
		}
	}

	// Step 2: 叠加负责色调与 1pt 细描边的表面视图。
	surfaceView = h.newView(bounds)
	h.msgSendSetBool(surfaceView, h.selSetWantsLayer, 1)
	h.msgSendVoid1(rootView, h.selAddSubview, surfaceView)
	return effectView, surfaceView
}

// createContentViewsMain 创建可复用的强调圆点、主副标题、徽标胶囊与最多 8 个步骤指示点。
func (b *darwinHUDBackend) createContentViewsMain(rootView uintptr) {
	// Step 1: 创建前置强调圆点以及主/副标题 NSTextField。
	h := &hudAPI
	b.accentDot = h.newView(nsRect{X: 16, Y: 18, W: 8, H: 8})
	h.msgSendSetBool(b.accentDot, h.selSetWantsLayer, 1)
	if layer := darwinLib.objcMsgSend0(b.accentDot, h.selLayer); layer != 0 {
		h.msgSendSetFloat(layer, h.selSetCornerRadius, 4.0)
		h.msgSendSetBool(layer, h.selSetMasksToBounds, 1)
	}
	h.msgSendVoid1(rootView, h.selAddSubview, b.accentDot)

	titleFont := h.msgSendFontWeight(h.clsNSFont, h.selSystemFontOfSizeWeight, 14.0, h.fontWeightSemibold)
	b.titleLabel = h.newLabel(nsRect{X: 34, Y: 12, W: 160, H: 20}, titleFont, h.srgbColor(1, 1, 1, 0.96), nsTextAlignmentLeft)
	h.msgSendVoid1(rootView, h.selAddSubview, b.titleLabel)

	subFont := h.msgSendFontWeight(h.clsNSFont, h.selSystemFontOfSizeWeight, 11.5, h.fontWeightRegular)
	b.subtitleLabel = h.newLabel(nsRect{X: 34, Y: 6, W: 160, H: 16}, subFont, h.srgbColor(1, 1, 1, 0.72), nsTextAlignmentLeft)
	h.msgSendVoid1(rootView, h.selAddSubview, b.subtitleLabel)

	// Step 2: 创建右侧等宽数字徽标胶囊与预分配步骤点视图池。
	b.badgePill = h.newView(nsRect{X: 0, Y: 0, W: 36, H: 20})
	h.msgSendSetBool(b.badgePill, h.selSetWantsLayer, 1)
	if layer := darwinLib.objcMsgSend0(b.badgePill, h.selLayer); layer != 0 {
		h.msgSendSetFloat(layer, h.selSetCornerRadius, 6.0)
		h.msgSendSetBool(layer, h.selSetMasksToBounds, 1)
		h.msgSendVoid1(layer, h.selSetBackgroundColor, h.cgColor(h.srgbColor(1, 1, 1, 0.11)))
	}
	badgeFont := h.msgSendFontWeight(h.clsNSFont, h.selMonoDigitFontOfSizeWeight, 11.0, h.fontWeightMedium)
	if badgeFont == 0 {
		badgeFont = h.msgSendFontWeight(h.clsNSFont, h.selSystemFontOfSizeWeight, 11.0, h.fontWeightMedium)
	}
	b.badgeLabel = h.newLabel(nsRect{X: 0, Y: 2, W: 36, H: 16}, badgeFont, h.srgbColor(1, 1, 1, 0.88), nsTextAlignmentCenter())
	h.msgSendVoid1(b.badgePill, h.selAddSubview, b.badgeLabel)
	h.msgSendVoid1(rootView, h.selAddSubview, b.badgePill)

	for i := 0; i < hudMaxStepDots; i++ {
		dv := h.newView(nsRect{X: 0, Y: 0, W: 5, H: 5})
		h.msgSendSetBool(dv, h.selSetWantsLayer, 1)
		h.msgSendSetBool(dv, h.selSetHidden, 1)
		h.msgSendVoid1(rootView, h.selAddSubview, dv)
		b.dotViews[i] = dv
	}
}

// resolveDarkAppearance 获取暗色毛玻璃 NSAppearance 实例，优先 VibrantDark，回退 DarkAqua。
func (h *darwinHUDAPIs) resolveDarkAppearance() uintptr {
	// Step 1: 依次尝试 NSAppearanceNameVibrantDark 与 NSAppearanceNameDarkAqua。
	if h.clsNSAppearance == 0 || h.selAppearanceNamed == 0 {
		return 0
	}
	if h.appearanceVibrantDark != 0 {
		if app := darwinLib.objcMsgSend1(h.clsNSAppearance, h.selAppearanceNamed, h.appearanceVibrantDark); app != 0 {
			return app
		}
	}
	if h.appearanceDarkAqua != 0 {
		if app := darwinLib.objcMsgSend1(h.clsNSAppearance, h.selAppearanceNamed, h.appearanceDarkAqua); app != 0 {
			return app
		}
	}
	return 0
}

// newView 按给定矩形分配并初始化一个普通 NSView。
func (h *darwinHUDAPIs) newView(frame nsRect) uintptr {
	alloc := darwinLib.objcMsgSend0(h.clsNSView, darwinLib.selAlloc)
	if alloc == 0 {
		return 0
	}
	return h.msgSendInitWithFrame(alloc, h.selInitWithFrame, frame)
}

// newLabel 创建不可编辑、透明背景、单行尾部省略的 NSTextField 标签。
func (h *darwinHUDAPIs) newLabel(frame nsRect, font, color uintptr, align int64) uintptr {
	// Step 1: 分配并初始化 NSTextField，关闭边框与背景绘制。
	alloc := darwinLib.objcMsgSend0(h.clsNSTextField, darwinLib.selAlloc)
	if alloc == 0 {
		return 0
	}
	tf := h.msgSendInitWithFrame(alloc, h.selInitWithFrame, frame)
	if tf == 0 {
		return 0
	}
	h.msgSendSetBool(tf, h.selSetBezeled, 0)
	h.msgSendSetBool(tf, h.selSetBordered, 0)
	h.msgSendSetBool(tf, h.selSetDrawsBackground, 0)
	h.msgSendSetBool(tf, h.selSetEditable, 0)
	h.msgSendSetBool(tf, h.selSetSelectable, 0)

	// Step 2: 应用单行截断、对齐方式、字体与文本颜色。
	h.msgSendSetUInt(tf, h.selSetLineBreakMode, nsLineBreakByTruncatingTail)
	if darwinLib.objcMsgSendBool1(tf, h.selRespondsToSelector, h.selSetMaximumNumberOfLines) != 0 {
		h.msgSendSetInt(tf, h.selSetMaximumNumberOfLines, 1)
	}
	h.msgSendSetInt(tf, h.selSetAlignment, align)
	if font != 0 {
		h.msgSendVoid1(tf, h.selSetFont, font)
	}
	if color != 0 {
		h.msgSendVoid1(tf, h.selSetTextColor, color)
	}
	return tf
}

// setLabelText 设置 NSTextField 文本内容并立即释放临时 CFStringRef 防止内存泄漏。
func (h *darwinHUDAPIs) setLabelText(tf uintptr, text string) {
	// Step 1: 构造临时 CFStringRef 写入标签并在返回前释放。
	if tf == 0 {
		return
	}
	cf := darwinLib.cfStr(text)
	if cf == 0 {
		return
	}
	defer darwinLib.cfRelease(cf)
	h.msgSendVoid1(tf, h.selSetStringValue, cf)
}

// configureLayerCorners 为 CALayer 配置圆角半径、角位掩码、连续圆角曲线与裁剪开关。
func (h *darwinHUDAPIs) configureLayerCorners(layer uintptr, radius float64, cornerMask uint64) {
	// Step 1: 设置基础圆角与裁剪，并在系统支持时启用 maskedCorners 与连续曲线。
	if layer == 0 {
		return
	}
	h.msgSendSetFloat(layer, h.selSetCornerRadius, radius)
	h.msgSendSetBool(layer, h.selSetMasksToBounds, 1)
	if darwinLib.objcMsgSendBool1(layer, h.selRespondsToSelector, h.selSetMaskedCorners) != 0 {
		h.msgSendSetUInt(layer, h.selSetMaskedCorners, cornerMask)
	}
	if h.caCornerCurveContinuous != 0 &&
		darwinLib.objcMsgSendBool1(layer, h.selRespondsToSelector, h.selSetCornerCurve) != 0 {
		h.msgSendVoid1(layer, h.selSetCornerCurve, h.caCornerCurveContinuous)
	}
}

// applyPayloadMain 在主线程原地刷新常驻面板窗口层级、背景材质、强调色、文案与步骤点布局。
func (b *darwinHUDBackend) applyPayloadMain(payload HUDPayload, layout HUDLayout) {
	// Step 1: 更新窗口层级与屏幕矩形并调整背景表面样式。
	h := &hudAPI
	bounds := nsRect{X: 0, Y: 0, W: layout.Frame.W, H: layout.Frame.H}
	level := nsHUDWindowLevelFloating
	if layout.NotchFused {
		level = nsHUDWindowLevelNotch
	}
	h.msgSendSetInt(b.panel, h.selSetLevel, level)
	h.msgSendSetFrameDisplayAnimate(
		b.panel,
		h.selSetFrameDisplayAnimate,
		nsRect{X: layout.Frame.X, Y: layout.Frame.Y, W: layout.Frame.W, H: layout.Frame.H},
		1,
		0,
	)
	h.msgSendSetFrame(b.rootView, h.selSetFrame, bounds)
	b.applySurfaceStyleMain(bounds, layout)

	// Step 2: 在刘海安全区下方的内容区域排布强调圆点、右侧徽标/步骤点及主副标题。
	contentH := math.Max(32.0, layout.Frame.H-layout.ContentTopInset)
	accentR, accentG, accentB, _ := parseHUDAccentHex(payload.AccentHex)
	accentColor := h.srgbColor(accentR, accentG, accentB, 1.0)
	h.msgSendSetFrame(b.accentDot, h.selSetFrame, nsRect{
		X: 16.0,
		Y: math.Round((contentH - 8.0) / 2.0),
		W: 8.0,
		H: 8.0,
	})
	if dotLayer := darwinLib.objcMsgSend0(b.accentDot, h.selLayer); dotLayer != 0 {
		h.msgSendVoid1(dotLayer, h.selSetBackgroundColor, h.cgColor(accentColor))
	}

	rightEdge := layout.Frame.W - 16.0
	trailingW := b.layoutTrailingControlsMain(payload, contentH, rightEdge, accentColor)
	b.layoutTextColumnMain(payload, contentH, rightEdge, trailingW)

	// Step 3: 当窗口尺寸或灵动岛融合状态变化时刷新窗口阴影遮罩。
	if b.lastFrame != layout.Frame || b.lastNotchFused != layout.NotchFused {
		h.msgSendVoid0(b.panel, h.selInvalidateShadow)
		b.lastFrame = layout.Frame
		b.lastNotchFused = layout.NotchFused
	}
}

// applySurfaceStyleMain 切换灵动岛纯黑底圆角表面与悬浮暗色毛玻璃胶囊表面。
func (b *darwinHUDBackend) applySurfaceStyleMain(bounds nsRect, layout HUDLayout) {
	// Step 1: 依据是否贴合刘海设置根图层圆角掩码并控制毛玻璃层显隐。
	h := &hudAPI
	cornerMask := caCornerMaskAll
	if layout.NotchFused {
		cornerMask = caCornerMaskBottom
	}
	if rootLayer := darwinLib.objcMsgSend0(b.rootView, h.selLayer); rootLayer != 0 {
		h.configureLayerCorners(rootLayer, layout.CornerRadius, cornerMask)
	}
	if b.effectView != 0 {
		h.msgSendSetFrame(b.effectView, h.selSetFrame, bounds)
		if layout.NotchFused {
			h.msgSendSetBool(b.effectView, h.selSetHidden, 1)
		} else {
			h.msgSendSetBool(b.effectView, h.selSetHidden, 0)
			if evLayer := darwinLib.objcMsgSend0(b.effectView, h.selLayer); evLayer != 0 {
				h.configureLayerCorners(evLayer, layout.CornerRadius, caCornerMaskAll)
			}
		}
	}

	// Step 2: 更新前景表面层矩形、背景色与 1pt 细描边（灵动岛模式顶部延伸 2pt 隐藏顶边线）。
	surfaceRect := bounds
	if layout.NotchFused {
		surfaceRect.H += 2.0
	}
	h.msgSendSetFrame(b.surfaceView, h.selSetFrame, surfaceRect)
	if surfLayer := darwinLib.objcMsgSend0(b.surfaceView, h.selLayer); surfLayer != 0 {
		h.configureLayerCorners(surfLayer, layout.CornerRadius, cornerMask)
		h.msgSendSetFloat(surfLayer, h.selSetBorderWidth, 1.0)
		if layout.NotchFused {
			bg := h.srgbColor(11.0/255.0, 12.0/255.0, 14.0/255.0, 0.96)
			border := h.srgbColor(1.0, 1.0, 1.0, 0.12)
			h.msgSendVoid1(surfLayer, h.selSetBackgroundColor, h.cgColor(bg))
			h.msgSendVoid1(surfLayer, h.selSetBorderColor, h.cgColor(border))
		} else {
			bg := h.srgbColor(24.0/255.0, 25.0/255.0, 28.0/255.0, 0.72)
			border := h.srgbColor(1.0, 1.0, 1.0, 0.14)
			h.msgSendVoid1(surfLayer, h.selSetBackgroundColor, h.cgColor(bg))
			h.msgSendVoid1(surfLayer, h.selSetBorderColor, h.cgColor(border))
		}
	}
}

// layoutTrailingControlsMain 布局右侧徽标胶囊与步骤进度点，并返回右侧列占用宽度。
func (b *darwinHUDBackend) layoutTrailingControlsMain(payload HUDPayload, contentH, rightEdge float64, accentColor uintptr) float64 {
	// Step 1: 计算徽标与步骤点宽度，并更新徽标胶囊显隐与文案。
	h := &hudAPI
	badge := strings.TrimSpace(payload.Badge)
	dotCount, activeDot := hudStepDots(payload.StepIndex, payload.StepCount)

	badgeW := 0.0
	if badge != "" {
		badgeW = math.Ceil(estimateHUDTextWidth(badge, 11.0, true) + 14.0)
		if badgeW < 30.0 {
			badgeW = 30.0
		}
		if badgeW > 96.0 {
			badgeW = 96.0
		}
		pillH := 20.0
		pillY := math.Round((contentH - pillH) / 2.0)
		if dotCount > 0 {
			pillH = 18.0
			pillY = math.Round(contentH/2.0 + 1.0)
		}
		h.msgSendSetBool(b.badgePill, h.selSetHidden, 0)
		h.msgSendSetFrame(b.badgePill, h.selSetFrame, nsRect{X: rightEdge - badgeW, Y: pillY, W: badgeW, H: pillH})
		h.msgSendSetFrame(b.badgeLabel, h.selSetFrame, nsRect{X: 2.0, Y: math.Round((pillH - 14.0) / 2.0), W: badgeW - 4.0, H: 15.0})
		h.setLabelText(b.badgeLabel, badge)
	} else {
		h.msgSendSetBool(b.badgePill, h.selSetHidden, 1)
	}

	// Step 2: 排布步骤指示点行并返回右侧列最大占用宽度。
	dotsW := 0.0
	if dotCount > 0 {
		dotsW = float64(dotCount)*6.0 + float64(dotCount-1)*4.0
	}
	dotsCenterY := contentH / 2.0
	if badge != "" {
		dotsCenterY = contentH/2.0 - 7.0
	}
	b.layoutStepDotsMain(dotCount, activeDot, rightEdge-dotsW, dotsCenterY, accentColor)
	return math.Max(badgeW, dotsW)
}

// layoutStepDotsMain 逐个更新步骤指示点的显隐、尺寸、圆角与激活强调色。
func (b *darwinHUDBackend) layoutStepDotsMain(dotCount, activeDot int, dotsStartX, dotsCenterY float64, accentColor uintptr) {
	// Step 1: 遍历 8 个预分配点视图，按当前步骤数设置显隐与激活高亮。
	h := &hudAPI
	inactiveColor := h.srgbColor(1.0, 1.0, 1.0, 0.28)
	for i := 0; i < hudMaxStepDots; i++ {
		dv := b.dotViews[i]
		if dv == 0 {
			continue
		}
		if i >= dotCount {
			h.msgSendSetBool(dv, h.selSetHidden, 1)
			continue
		}
		h.msgSendSetBool(dv, h.selSetHidden, 0)
		size, col := 5.0, inactiveColor
		if i == activeDot {
			size, col = 6.0, accentColor
		}
		dotX := dotsStartX + float64(i)*10.0 + (6.0-size)/2.0
		dotY := math.Round(dotsCenterY - size/2.0)
		h.msgSendSetFrame(dv, h.selSetFrame, nsRect{X: dotX, Y: dotY, W: size, H: size})
		if l := darwinLib.objcMsgSend0(dv, h.selLayer); l != 0 {
			h.msgSendSetFloat(l, h.selSetCornerRadius, size/2.0)
			h.msgSendSetBool(l, h.selSetMasksToBounds, 1)
			h.msgSendVoid1(l, h.selSetBackgroundColor, h.cgColor(col))
		}
	}
}

// layoutTextColumnMain 在强调圆点与右侧列之间排布主标题与可选副标题。
func (b *darwinHUDBackend) layoutTextColumnMain(payload HUDPayload, contentH, rightEdge, trailingW float64) {
	// Step 1: 计算可用文本列宽度并写入主标题。
	h := &hudAPI
	textX := 34.0
	textRight := rightEdge
	if trailingW > 0 {
		textRight = rightEdge - trailingW - 12.0
	}
	textW := math.Max(40.0, textRight-textX)
	h.setLabelText(b.titleLabel, strings.TrimSpace(payload.Title))

	// Step 2: 依据是否存在副标题切换双行或单行垂直居中排布。
	subtitle := strings.TrimSpace(payload.Subtitle)
	if subtitle != "" {
		h.msgSendSetFrame(b.titleLabel, h.selSetFrame, nsRect{X: textX, Y: math.Round(contentH/2.0 + 1.0), W: textW, H: 19.0})
		h.msgSendSetBool(b.subtitleLabel, h.selSetHidden, 0)
		h.msgSendSetFrame(b.subtitleLabel, h.selSetFrame, nsRect{X: textX, Y: math.Round(contentH/2.0 - 16.0), W: textW, H: 16.0})
		h.setLabelText(b.subtitleLabel, subtitle)
		return
	}
	h.msgSendSetFrame(b.titleLabel, h.selSetFrame, nsRect{X: textX, Y: math.Round((contentH-20.0)/2.0) - 1.0, W: textW, H: 20.0})
	h.msgSendSetBool(b.subtitleLabel, h.selSetHidden, 1)
}

// presentMain 以不抢占焦点的方式将常驻面板置前，并按减弱动态效果设置执行即时显示或平滑淡入。
func (b *darwinHUDBackend) presentMain(reducedMotion bool) {
	// Step 1: 首次展示时先置前窗口（orderFrontRegardless），再执行 120ms 淡入或即时满不透明。
	h := &hudAPI
	wasShown := b.panelShown
	b.panelShown = true

	if !wasShown {
		if reducedMotion {
			h.msgSendSetFloat(b.panel, h.selSetAlphaValue, 1.0)
			h.msgSendVoid0(b.panel, h.selOrderFrontRegardless)
			return
		}
		h.msgSendSetFloat(b.panel, h.selSetAlphaValue, 0.0)
		h.msgSendVoid0(b.panel, h.selOrderFrontRegardless)
		b.animateAlphaMain(1.0, hudFadeInDuration.Seconds())
		return
	}

	// Step 2: 已展示状态下的连续更新直接保持置前并无闪烁恢复不透明度至 1.0。
	h.msgSendVoid0(b.panel, h.selOrderFrontRegardless)
	if reducedMotion {
		h.msgSendSetFloat(b.panel, h.selSetAlphaValue, 1.0)
		return
	}
	b.animateAlphaMain(1.0, 0.08)
}

// animateAlphaMain 通过 NSAnimationContext 在主线程平滑插值调整面板透明度。
func (b *darwinHUDBackend) animateAlphaMain(targetAlpha, durationSec float64) {
	// Step 1: 启动动画分组并设置时长，通过 panel.animator 写入目标透明度。
	h := &hudAPI
	if h.clsNSAnimationContext == 0 {
		h.msgSendSetFloat(b.panel, h.selSetAlphaValue, targetAlpha)
		return
	}
	h.msgSendVoid0(h.clsNSAnimationContext, h.selBeginGrouping)
	if ctx := darwinLib.objcMsgSend0(h.clsNSAnimationContext, h.selCurrentContext); ctx != 0 {
		h.msgSendSetFloat(ctx, h.selSetDuration, durationSec)
	}
	if anim := darwinLib.objcMsgSend0(b.panel, h.selAnimator); anim != 0 {
		h.msgSendSetFloat(anim, h.selSetAlphaValue, targetAlpha)
	} else {
		h.msgSendSetFloat(b.panel, h.selSetAlphaValue, targetAlpha)
	}
	h.msgSendVoid0(h.clsNSAnimationContext, h.selEndGrouping)
}

// verifyPlatformHUDRuntime 验证 purego AppKit 符号加载、KeymoteHUDPanel 非聚焦覆写与屏幕结构体 ABI。
func verifyPlatformHUDRuntime() (ready bool, screens []HUDScreenInfo, canKey bool, canMain bool) {
	// Step 1: 加载 HUD 运行时并在自动释放池中读取屏幕几何与鼠标坐标。
	if !hudAPI.load() {
		return false, nil, false, false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := darwinLib.objcAutoreleasePoolPush()
	defer darwinLib.objcAutoreleasePoolPop(pool)

	screens = hudAPI.queryScreens()
	_ = hudAPI.queryMouseLocation()

	// Step 2: 直接验证 KeymoteHUDPanel 的 canBecomeKeyWindow 与 canBecomeMainWindow IMP 返回 NO。
	type boolIMP func(recv, sel uintptr) uint8
	var fnKey, fnMain boolIMP
	if hudAPI.impCanBecomeKey != 0 {
		purego.RegisterFunc(&fnKey, hudAPI.impCanBecomeKey)
		canKey = fnKey(0, hudAPI.selCanBecomeKeyWindow) != 0
	}
	if hudAPI.impCanBecomeMain != 0 {
		purego.RegisterFunc(&fnMain, hudAPI.impCanBecomeMain)
		canMain = fnMain(0, hudAPI.selCanBecomeMainWindow) != 0
	}
	return true, screens, canKey, canMain
}

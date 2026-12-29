package main

import (
	"fmt"
	"log"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"keymote/internal/app"
	"keymote/internal/config"
	"keymote/internal/targets"
)

// initTray 创建顶部菜单栏托盘图标（不挂静态 NSMenu），通过点击动态弹出菜单规避 macOS 26 静态菜单冲突与弱引用回收。
func (rt *desktopRuntime) initTray() {
	// Step 1: 构建初始轻量标量摘要并创建 2x Retina 模板托盘图标，保持 Menu 为空以接收左右键点击。
	initialTray := app.BuildTraySummary(rt.svc)
	initialSig := traySignature(initialTray)
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "keymote-tray",
		Icon:           makeTemplateTrayIcon(),
		IconIsTemplate: true,
		ToolTip:        formatTrayToolTip(initialTray, rt.displayVer),
	})
	if err != nil {
		log.Printf("tray init warning: %v", err)
	}
	rt.trayIcon = tray

	// Step 2: 注册左右键动态弹出菜单回调，启动 ToolTip 合流协程并绑定摘要推送回调。
	if tray != nil {
		tray.OnClick(rt.showTrayMenu)
		tray.OnRightClick(rt.showTrayMenu)
	}
	go rt.runTrayWorker(initialSig)
	app.SetTraySummaryCallback(rt.svc, rt.enqueueTraySummary)
}

// showTrayMenu 在主线程按当前实时摘要构建原生菜单、强引用保活后弹出，并在退出追踪后立即卸下恢复点击监听。
func (rt *desktopRuntime) showTrayMenu() {
	// Step 1: 退出中或托盘未就绪时跳过弹出，否则按实时状态构建全新菜单并写入强引用字段防 GC 回收弱指针。
	if rt.quitting.Load() || rt.trayIcon == nil {
		return
	}
	st := app.BuildTraySummary(rt.svc)
	menu := rt.buildTrayMenu(st)
	rt.setActiveTrayMenu(menu)
	defer func() {
		// Step 2: 追踪结束时先保活菜单，再恢复 statusItem.menu=nil 并释放强引用，确保后续左右键点击继续生效。
		runtime.KeepAlive(menu)
		if !rt.quitting.Load() && rt.trayIcon != nil {
			rt.trayIcon.SetMenu(nil)
		}
		rt.setActiveTrayMenu(nil)
	}()

	// Step 3: 临时挂载并弹出菜单（PopUpMenu 在嵌套事件循环中阻塞直到用户选择或取消）。
	rt.trayIcon.SetMenu(menu)
	rt.trayIcon.PopUpMenu()
}

// setActiveTrayMenu 在互斥锁保护下更新或清除当前弹出菜单的强引用，防止 mygo 弱引用表提前回收菜单项。
func (rt *desktopRuntime) setActiveTrayMenu(m *mygo.Menu) {
	rt.trayMenuMu.Lock()
	rt.activeTrayMenu = m
	rt.trayMenuMu.Unlock()
}

// runTrayWorker 串行消费托盘摘要，仅在可见字段签名变化时刷新悬停 ToolTip，避免后台线程调用 SetMenu。
func (rt *desktopRuntime) runTrayWorker(lastSig string) {
	// Step 1: 循环监听退出信号或最新托盘摘要事件。
	for {
		select {
		case <-rt.trayStopCh:
			return
		case st := <-rt.trayCh:
			if rt.quitting.Load() || rt.trayIcon == nil {
				return
			}
			// Step 2: 对比标量签名，仅在内容变化时更新菜单栏图标悬停提示。
			sig := traySignature(st)
			if sig == lastSig {
				continue
			}
			lastSig = sig
			rt.trayIcon.SetToolTip(formatTrayToolTip(st, rt.displayVer))
		}
	}
}

// enqueueTraySummary 以覆盖最新策略将托盘摘要投入长度 1 通道，绝不阻塞广播热路径。
func (rt *desktopRuntime) enqueueTraySummary(st app.TraySummary) {
	// Step 1: 退出中直接丢弃，否则尝试非阻塞入队。
	if rt.quitting.Load() {
		return
	}
	select {
	case rt.trayCh <- st:
		return
	default:
	}

	// Step 2: 队列已满时弹出旧摘要并写入最新摘要实现零阻塞合流。
	select {
	case <-rt.trayCh:
	default:
	}
	select {
	case rt.trayCh <- st:
	default:
	}
}

// buildTrayMenu 根据轻量 TraySummary 构建 macOS 顶部菜单栏原生下拉菜单。
func (rt *desktopRuntime) buildTrayMenu(st app.TraySummary) *mygo.Menu {
	// Step 1: 构建顶部中文设备与目标状态标题及打开主窗口入口。
	items := []*mygo.MenuItem{
		{ID: "status-header", Label: formatTrayStatusHeader(st), Disabled: true},
		mygo.Separator(),
		{ID: "open", Label: "打开 Keymote", Click: func(*mygo.MenuItem, *mygo.Window) { rt.showMainWindow() }},
		mygo.Separator(),
	}

	// Step 2: 追加各功能层单选项，点击后异步切换活动层。
	for idx, name := range st.LayerNames {
		layerIdx := idx
		items = append(items, &mygo.MenuItem{
			ID:      fmt.Sprintf("layer-%d", layerIdx),
			Label:   fmt.Sprintf("%d · %s", layerIdx+1, name),
			Type:    mygo.MenuItemRadio,
			Checked: st.ActiveLayer == layerIdx,
			Click:   func(*mygo.MenuItem, *mygo.Window) { go func() { _, _ = rt.svc.SetLayer(layerIdx) }() },
		})
	}

	// Step 3: 追加自动跟随开关、语音键跳窗开关、安全断开 AU05 与退出应用菜单项。
	autoFollow := st.RoutingMode == config.RoutingAutoFollow
	items = append(items,
		mygo.Separator(),
		&mygo.MenuItem{
			ID:      "auto-follow",
			Label:   "自动跟随前景 AI 应用",
			Type:    mygo.MenuItemCheckbox,
			Checked: autoFollow,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				next := string(config.RoutingLocked)
				if !autoFollow {
					next = string(config.RoutingAutoFollow)
				}
				go func() { _, _ = rt.svc.SetRoutingMode(next) }()
			},
		},
		&mygo.MenuItem{
			ID:      "ptt-jump-target",
			Label:   "语音键按下跳转到目标应用",
			Type:    mygo.MenuItemCheckbox,
			Checked: st.PTTJumpToTarget,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				next := !st.PTTJumpToTarget
				go rt.togglePTTJumpToTarget(next)
			},
		},
		&mygo.MenuItem{
			ID:    "safe-disconnect",
			Label: "安全断开 AU05（归还离线预设）",
			Click: func(*mygo.MenuItem, *mygo.Window) { go func() { _, _ = rt.svc.SafeDisconnectDevice() }() },
		},
		mygo.Separator(),
		&mygo.MenuItem{
			ID:    "quit",
			Label: "退出 Keymote",
			Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() },
		},
	)
	return mygo.NewMenu(items)
}

// togglePTTJumpToTarget 读取当前完整 PTT 配置并仅翻转 JumpToTargetApp 字段后持久化保存。
func (rt *desktopRuntime) togglePTTJumpToTarget(next bool) {
	// Step 1: 保留其余 PTT 参数不变，仅更新 JumpToTargetApp 开关并写入服务。
	if rt.svc == nil {
		return
	}
	ptt := rt.svc.GetSnapshot().PTT
	ptt.JumpToTargetApp = next
	_, _ = rt.svc.UpdatePTTConfig(ptt)
}

// formatTrayStatusHeader 生成中文托盘顶部状态摘要，展示 AU05 连接/电量、目标应用与中文运行态。
func formatTrayStatusHeader(st app.TraySummary) string {
	// Step 1: 优先区分虚拟模拟器与真实 AU05 的连接、休眠及电量状态。
	deviceLabel := "AU05 未连接"
	switch {
	case strings.EqualFold(st.DeviceTransport, "virtual"):
		deviceLabel = "虚拟 AU05"
	case !st.DeviceConnected:
		deviceLabel = "AU05 未连接"
	case !st.DeviceOnline:
		deviceLabel = "AU05 休眠中"
	case st.BatteryLevel > 0:
		deviceLabel = fmt.Sprintf("AU05 在线 %d%%", st.BatteryLevel)
	default:
		deviceLabel = "AU05 在线"
	}

	// Step 2: 拼接目标名称与中文化 Agent 运行状态。
	targetLabel := strings.TrimSpace(st.ActiveTargetName)
	if targetLabel == "" {
		targetLabel = strings.TrimSpace(st.ActiveTargetID)
	}
	if targetLabel == "" {
		targetLabel = "未选定"
	}
	return fmt.Sprintf("%s · 目标: %s (%s)", deviceLabel, targetLabel, agentStatusChineseLabel(st.ActiveStatus))
}

// agentStatusChineseLabel 将规范化 AgentStatus 映射为托盘菜单使用的简洁中文状态标签。
func agentStatusChineseLabel(status targets.AgentStatus) string {
	// Step 1: 枚举所有标准运行状态并回退到“未知”避免暴露原始英文枚举。
	switch status {
	case targets.StatusRunning:
		return "运行中"
	case targets.StatusWaitingApproval:
		return "待确认"
	case targets.StatusDone:
		return "已完成"
	case targets.StatusError:
		return "出错"
	case targets.StatusIdle:
		return "空闲"
	case targets.StatusOffline:
		return "离线"
	default:
		return "未知"
	}
}

// formatTrayToolTip 生成菜单栏图标悬停提示文本，包含版本号与实时中文状态摘要。
func formatTrayToolTip(st app.TraySummary, ver string) string {
	return fmt.Sprintf("Keymote v%s · %s", ver, formatTrayStatusHeader(st))
}

// traySignature 计算托盘菜单与悬停提示可见字段的紧凑签名，用于跳过无变化刷新。
func traySignature(st app.TraySummary) string {
	// Step 1: 拼接目标、状态、路由、语音跳窗、设备状态/电量、活动层与层名称列表生成稳定签名。
	var b strings.Builder
	b.WriteString(st.ActiveTargetID)
	b.WriteByte('|')
	b.WriteString(st.ActiveTargetName)
	b.WriteByte('|')
	b.WriteString(string(st.ActiveStatus))
	b.WriteByte('|')
	b.WriteString(string(st.RoutingMode))
	fmt.Fprintf(&b, "|%v|%v|%v|%v|%s|%d|%d",
		st.AutoJumpOnKey,
		st.PTTJumpToTarget,
		st.DeviceConnected,
		st.DeviceOnline,
		st.DeviceTransport,
		st.BatteryLevel,
		st.ActiveLayer,
	)
	for _, name := range st.LayerNames {
		b.WriteByte('|')
		b.WriteString(name)
	}
	return b.String()
}

package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"keymote/internal/au05"
	"keymote/internal/macos"
)

// RunSelfCheck 执行系统一键就绪自检，测量前景/进程探测耗时并检查权限、豆包输入法、目标、Hook 与硬件。
func (s *StudioService) RunSelfCheck() SelfCheckReport {
	// Step 1: 失效音频输入缓存，测量 FrontmostApp 与 RunningApps 探测延迟并采集基础权限/设备状态。
	s.invalidateAudioInputCache()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	tFront := time.Now()
	front, _ := s.exec.FrontmostApp(ctx)
	frontUs := time.Since(tFront).Microseconds()
	tRun := time.Now()
	_, _ = s.exec.RunningApps(ctx)
	runUs := time.Since(tRun).Microseconds()

	perms := s.exec.CheckPermissions()
	dev := s.au05Mgr.State()
	if dev.InputMonitoringGranted {
		perms.InputMonitoring = true
	}

	// Step 2: 汇总权限、豆包输入法、语音麦克风、运行中 AI 目标、Hook 服务与 AU05 硬件 7 项诊断结果。
	items := make([]SelfCheckItem, 0, 7)
	items = append(items, buildPermissionSelfCheckItems(perms)...)
	items = append(items, s.buildDoubaoSelfCheckItem())
	if audioItem, ok := s.buildAudioInputSelfCheckItem(); ok {
		items = append(items, audioItem)
	}
	items = append(items, s.buildEnvironmentSelfCheckItems(ctx, front.Name, dev)...)

	// Step 3: 返回带时间戳与延迟指标的自检报告。
	return SelfCheckReport{
		CheckedAt:          time.Now().UTC(),
		FrontmostLatencyUs: frontUs,
		RunningLatencyUs:   runUs,
		Items:              items,
	}
}

// buildPermissionSelfCheckItems 生成辅助功能与输入监控两项权限诊断条目。
func buildPermissionSelfCheckItems(perms macos.PermissionStatus) []SelfCheckItem {
	// Step 1: 构造辅助功能与输入监控对应的 pass/warn 状态说明。
	axItem := SelfCheckItem{
		ID:     "accessibility",
		Label:  "辅助功能权限",
		Status: "warn",
		Detail: "尚未授权，请在系统设置中勾选 Keymote",
	}
	if perms.Accessibility {
		axItem.Status = "pass"
		axItem.Detail = "已授权，快捷键、豆包右 Option 与输入框定位可用"
	}

	imItem := SelfCheckItem{
		ID:     "input_monitoring",
		Label:  "输入监控权限",
		Status: "warn",
		Detail: "尚未授权（虚拟模拟器模式不受影响）",
	}
	if perms.InputMonitoring {
		imItem.Status = "pass"
		imItem.Detail = "已就绪，可直连 AU05 硬件按键信号"
	}
	return []SelfCheckItem{axItem, imItem}
}

// buildDoubaoSelfCheckItem 检测系统已启用的输入源中是否包含豆包语音输入法。
func (s *StudioService) buildDoubaoSelfCheckItem() SelfCheckItem {
	// Step 1: 读取当前配置的输入源 ID 并扫描系统输入法列表。
	sources := s.exec.ListInputSourceIDs()
	s.mu.RLock()
	wantIME := strings.ToLower(strings.TrimSpace(s.cfg.PTT.InputSourceID))
	s.mu.RUnlock()

	for _, id := range sources {
		low := strings.ToLower(id)
		if (wantIME != "" && strings.Contains(low, wantIME)) || strings.Contains(low, "doubao") {
			return SelfCheckItem{
				ID:     "doubao_ime",
				Label:  "豆包语音输入法",
				Status: "pass",
				Detail: fmt.Sprintf("已检测到输入源：%s", id),
			}
		}
	}

	// Step 2: 未命中豆包输入源时给出友好降级提示。
	return SelfCheckItem{
		ID:     "doubao_ime",
		Label:  "豆包语音输入法",
		Status: "warn",
		Detail: "未检测到豆包输入法，仍可通过右 Option 或自定义热键触发语音",
	}
}

// buildAudioInputSelfCheckItem 只读探测系统默认麦克风，优先识别 AU05 2.4GHz USB 接收器与预热状态。
func (s *StudioService) buildAudioInputSelfCheckItem() (SelfCheckItem, bool) {
	// Step 1: 仅在执行器支持只读音频输入探测时执行检查。
	inspector, ok := s.exec.(macos.AudioInputInspector)
	if !ok {
		return SelfCheckItem{}, false
	}
	summary := inspector.InspectAudioInputs()

	// Step 2: 按无麦克风、AU05 默认/未设为默认、蓝牙通道与常规设备顺序生成诊断条目。
	if !summary.HasInput {
		return SelfCheckItem{
			ID:     "audio_input",
			Label:  "语音麦克风",
			Status: "warn",
			Detail: "未检测到可用麦克风（请插入 AU05 2.4GHz 接收器或连接外接麦克风）",
		}, true
	}
	if au05Dev := findAU05AudioInput(summary); au05Dev != nil {
		if au05Dev.IsDefault {
			detail := "已就绪：AU05 2.4GHz 接收器麦克风（USB 通道）"
			if warmer, ok := s.exec.(macos.AudioInputWarmer); ok && warmer.IsAU05AudioWarmupActive() {
				detail = "已就绪：AU05 2.4GHz 接收器麦克风（USB 通道已预热）"
			}
			return SelfCheckItem{ID: "audio_input", Label: "语音麦克风", Status: "pass", Detail: detail}, true
		}
		return SelfCheckItem{
			ID:     "audio_input",
			Label:  "语音麦克风",
			Status: "warn",
			Detail: fmt.Sprintf("检测到 AU05 接收器麦克风，但当前默认输入是「%s」，建议在系统声音设置中切为 AU05", resolveDefaultAudioInputName(summary)),
		}, true
	}
	if summary.DefaultDevice != nil && summary.DefaultDevice.Transport == "bluetooth" {
		return SelfCheckItem{
			ID:     "audio_input",
			Label:  "语音麦克风",
			Status: "pass",
			Detail: fmt.Sprintf("默认麦克风：%s（蓝牙通道有唤醒与收尾延迟，建议保持 ≥450ms 松开收尾缓冲）", summary.DefaultDevice.Name),
		}, true
	}
	return SelfCheckItem{
		ID:     "audio_input",
		Label:  "语音麦克风",
		Status: "pass",
		Detail: fmt.Sprintf("默认麦克风：%s", resolveDefaultAudioInputName(summary)),
	}, true
}

// findAU05AudioInput 在输入设备列表中查找 AU05 2.4GHz USB 麦克风并优先返回默认设备。
func findAU05AudioInput(summary macos.AudioInputSummary) *macos.AudioInputDevice {
	// Step 1: 优先匹配已设为默认的 AU05 设备，再回退到首个 AU05 设备或默认设备指针。
	var found *macos.AudioInputDevice
	for i := range summary.Devices {
		d := &summary.Devices[i]
		if !macos.IsAU05AudioInput(*d) {
			continue
		}
		if d.IsDefault {
			return d
		}
		if found == nil {
			found = d
		}
	}
	if found == nil && summary.DefaultDevice != nil && macos.IsAU05AudioInput(*summary.DefaultDevice) {
		return summary.DefaultDevice
	}
	return found
}

// resolveDefaultAudioInputName 从音频输入汇总中提取默认设备名称并回退到首个设备或通用文案。
func resolveDefaultAudioInputName(summary macos.AudioInputSummary) string {
	if summary.DefaultDevice != nil && strings.TrimSpace(summary.DefaultDevice.Name) != "" {
		return summary.DefaultDevice.Name
	}
	if len(summary.Devices) > 0 && strings.TrimSpace(summary.Devices[0].Name) != "" {
		return summary.Devices[0].Name
	}
	return "已连接输入设备"
}

// buildEnvironmentSelfCheckItems 生成运行中 AI 工具、本地 Hook 服务与 AU05 连接状态诊断项。
func (s *StudioService) buildEnvironmentSelfCheckItems(ctx context.Context, frontName string, dev au05.DeviceState) []SelfCheckItem {
	// Step 1: 收集当前运行中的受支持 AI 应用列表。
	runningNames := make([]string, 0, 4)
	for _, info := range s.targetMgr.ListTargets(ctx) {
		if info.Running {
			runningNames = append(runningNames, info.Name)
		}
	}
	targetItem := SelfCheckItem{ID: "ai_targets", Label: "AI 工具探测", Status: "warn", Detail: "当前未检测到运行中的受支持 AI 应用"}
	if len(runningNames) > 0 {
		detail := fmt.Sprintf("检测到 %d 个运行中的 AI 工具：%s", len(runningNames), strings.Join(runningNames, "、"))
		if frontName != "" {
			detail += fmt.Sprintf("（当前前景：%s）", frontName)
		}
		targetItem.Status = "pass"
		targetItem.Detail = detail
	}

	// Step 2: 检查本地回环 Hook 服务监听状态与 AU05 硬件连接状态。
	s.mu.RLock()
	hookRunning := s.hookRunning
	s.mu.RUnlock()
	hookItem := SelfCheckItem{ID: "hook_server", Label: "状态同步服务", Status: "warn", Detail: "本地监听未启动"}
	if hookRunning {
		hookItem.Status = "pass"
		hookItem.Detail = fmt.Sprintf("本地监听中 (%s)", s.hookSrv.BaseURL())
	}

	return []SelfCheckItem{targetItem, hookItem, buildDeviceSelfCheckItem(dev)}
}

// buildDeviceSelfCheckItem 根据 AU05 连接模式与在线状态生成硬件自检条目。
func buildDeviceSelfCheckItem(dev au05.DeviceState) SelfCheckItem {
	// Step 1: 已连接时区分实机在线、虚拟模拟器与休眠态；未连接时返回引导提示。
	if dev.Connected {
		devDetail := "AU05 实机在线"
		if dev.Mode == au05.ModeVirtual {
			devDetail = "虚拟模拟器运行中"
		} else if !dev.DeviceOnline {
			devDetail = "接收器在线，设备本体休眠中"
		}
		return SelfCheckItem{ID: "au05_device", Label: "AU05 硬件连接", Status: "pass", Detail: devDetail}
	}
	hint := defaultIfEmpty(dev.ConnectionHint, "未检测到 AU05，可插上接收器或切换虚拟模拟器")
	return SelfCheckItem{ID: "au05_device", Label: "AU05 硬件连接", Status: "warn", Detail: hint}
}

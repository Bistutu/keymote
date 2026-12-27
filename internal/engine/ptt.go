package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"keymote/internal/au05"
	"keymote/internal/config"
	"keymote/internal/macos"
	"keymote/internal/targets"
)

// pttTargetPlan 保存 startPTT 解析后的目标信息、焦点快捷键提示与是否允许自动聚焦输入框。
type pttTargetPlan struct {
	targetID            string
	targetName          string
	primaryBundleID     string
	focusHint           []string
	allowAutoFocusInput bool
}

// startPTT 启动一次按住说话（Push-to-Talk）会话：解析目标、可选聚焦与切换输入法，并按下触发修饰键。
func (e *ActionEngine) startPTT(ctx context.Context, source string, control au05.ControlID, targetOverride string, pendingTokens ...uint64) ActivityEntry {
	// Step 1: 解析可选预占位令牌，释放旧会话并在锁内登记待激活会话，确保中途松键可立即中止。
	var pendingToken uint64
	if len(pendingTokens) > 0 {
		pendingToken = pendingTokens[0]
	}
	e.releaseActivePTTPreserveHeld(ctx)
	pttCtx, sess, pttCfg, autoJump, layerIdx, activateWait, preCanceled := e.beginPendingPTTSession(ctx, source, control, pendingToken)

	entry := ActivityEntry{
		ID:          e.nextID(),
		Timestamp:   e.nowFn(),
		Source:      source,
		Control:     control.String(),
		Gesture:     "ptt_start",
		LayerIndex:  layerIdx,
		ActionID:    targets.ActionPushToTalk,
		ActionLabel: actionLabel(targets.ActionPushToTalk),
		OK:          true,
	}
	if preCanceled {
		entry.Message = "按住说话在触发前已松开"
		e.appendActivity(entry)
		return entry
	}
	if e.exec == nil {
		e.clearPendingPTTSession(sess, true)
		entry.OK = false
		entry.Message = "macOS 执行器未初始化"
		e.appendActivity(entry)
		return entry
	}

	// Step 2: 解析目标上下文（全局前景模式或显式路由/锁定目标）并在必要时激活窗口。
	plan, early, aborted := e.resolvePTTTarget(pttCtx, sess, entry, pttCfg, autoJump, targetOverride, activateWait)
	if aborted {
		return early
	}
	entry.TargetID = plan.targetID
	entry.TargetName = plan.targetName

	if e.isSessionCanceled(sess) || pttCtx.Err() != nil {
		e.clearPendingPTTSession(sess, false)
		entry.Message = "按住说话在唤醒阶段已取消"
		e.appendActivity(entry)
		return entry
	}

	// Step 3: 可选自动聚焦输入框与切换输入法，再次校验未取消后按下触发键。
	details := e.preparePTTInputAndIME(pttCtx, pttCfg, plan)
	if e.isSessionCanceled(sess) || pttCtx.Err() != nil {
		e.clearPendingPTTSession(sess, false)
		entry.Message = "按住说话在触发前已松开"
		e.appendActivity(entry)
		return entry
	}
	if err := e.exec.HoldKeyDown(pttCtx, pttCfg.TriggerKeys); err != nil {
		e.clearPendingPTTSession(sess, true)
		entry.OK = false
		if errors.Is(err, macos.ErrAccessibilityRequired) {
			entry.Message = "按住说话需要 macOS 辅助功能权限，请在「设置 › 权限」重新授予辅助功能权限"
		} else {
			entry.Message = fmt.Sprintf("按住说话触发失败: %v", err)
		}
		e.appendActivity(entry)
		return entry
	}

	// Step 4: 提交按住状态、启动看门狗并通知 LED/UI 回调。
	return e.commitPTTHoldSession(sess, entry, pttCfg, plan.primaryBundleID, details)
}

// beginPendingPTTSession 在锁内消费预占位令牌并初始化待确认的 PTT 会话与可取消上下文。
func (e *ActionEngine) beginPendingPTTSession(
	ctx context.Context,
	source string,
	control au05.ControlID,
	pendingToken uint64,
) (context.Context, *activePTTSession, config.PTTConfig, bool, int, time.Duration, bool) {
	// Step 1: 检查并发松键/安全释放是否已提前取消本次预占位令牌。
	e.mu.Lock()
	defer e.mu.Unlock()

	layerIdx := e.activeLayer
	if pendingToken != 0 {
		if e.pendingPTTTokens[control] == pendingToken {
			delete(e.pendingPTTTokens, control)
		}
		if e.pendingPTTCanceled[pendingToken] {
			delete(e.pendingPTTCanceled, pendingToken)
			delete(e.heldPTTControls, control)
			delete(e.suppressGesture, control)
			delete(e.longSuppressed, control)
			return nil, nil, config.PTTConfig{}, false, layerIdx, 0, true
		}
	}

	// Step 2: 取消待执行的自动发送定时器并快照当前 PTT/路由配置。
	e.cancelAutoSendLocked()
	pttCfg := e.cfg.PTT
	pttCfg.TriggerKeys = append([]string(nil), e.cfg.PTT.TriggerKeys...)
	autoJump := e.cfg.AutoJumpOnKey
	activateWait := e.pttActivateWait

	// Step 3: 登记 pending 会话，使并发松键可立即感知并取消。
	maxHold := time.Duration(pttCfg.MaxHoldSec) * time.Second
	if maxHold <= 0 {
		maxHold = time.Duration(config.DefaultPTTMaxHoldSec) * time.Second
	}
	pttCtx, cancelFn := context.WithCancel(ctx)
	token := pendingToken
	if token == 0 {
		token = e.seq.Add(1)
	}
	sess := &activePTTSession{
		control:       control,
		source:        source,
		triggerKeys:   append([]string(nil), pttCfg.TriggerKeys...),
		autoSend:      pttCfg.AutoSendOnRelease,
		autoSendDelay: time.Duration(pttCfg.AutoSendDelayMs) * time.Millisecond,
		releaseDelay:  time.Duration(pttCfg.ReleaseDelayMs) * time.Millisecond,
		maxHold:       maxHold,
		startedAt:     e.nowFn(),
		cancelFn:      cancelFn,
		token:         token,
		held:          false,
	}
	e.activePTT = sess
	return pttCtx, sess, pttCfg, autoJump, layerIdx, activateWait, false
}

// clearPendingPTTSession 清理尚未进入按住状态的 pending 会话，并在失败时按需重置抑制表。
func (e *ActionEngine) clearPendingPTTSession(sess *activePTTSession, clearSuppression bool) {
	// Step 1: 取消上下文并在锁内清理活跃会话指针。
	if sess.cancelFn != nil {
		sess.cancelFn()
	}
	e.mu.Lock()
	if e.activePTT == sess {
		e.activePTT = nil
	}
	if clearSuppression {
		delete(e.heldPTTControls, sess.control)
		delete(e.suppressGesture, sess.control)
		delete(e.longSuppressed, sess.control)
	}
	e.mu.Unlock()
}

// resolvePTTTarget 根据自动跳转开关与锁定模式选择全局前景 PTT 或定向路由 PTT 方案。
func (e *ActionEngine) resolvePTTTarget(
	pttCtx context.Context,
	sess *activePTTSession,
	entry ActivityEntry,
	pttCfg config.PTTConfig,
	autoJump bool,
	targetOverride string,
	activateWait time.Duration,
) (pttTargetPlan, ActivityEntry, bool) {
	// Step 1: Bug #2 — 仅在未开启自动跳转、未显式锁定目标且无目标覆写时进入全局前景模式。
	globalForeground := !autoJump &&
		(e.targetMgr == nil || e.targetMgr.RoutingMode() != config.RoutingLocked) &&
		targetOverride == ""
	if globalForeground {
		return e.resolveGlobalForegroundPTTTarget(pttCtx, sess, entry, pttCfg)
	}
	return e.resolveRoutedPTTTarget(pttCtx, sess, entry, pttCfg, targetOverride, activateWait)
}

// resolveGlobalForegroundPTTTarget 在全局前景模式下零切窗识别前景应用，拦截 Studio 自身与禁用目标。
func (e *ActionEngine) resolveGlobalForegroundPTTTarget(
	pttCtx context.Context,
	sess *activePTTSession,
	entry ActivityEntry,
	pttCfg config.PTTConfig,
) (pttTargetPlan, ActivityEntry, bool) {
	// Step 1: 获取当前前景应用并优先拦截 Keymote 自身（Bug #5）与已禁用目标（Bug #4）。
	front, _ := e.exec.FrontmostApp(pttCtx)
	if isValidFrontmostApp(front) {
		if isKeymoteApp(front) {
			e.clearPendingPTTSession(sess, false)
			entry.TargetID = "foreground"
			entry.TargetName = "Keymote"
			entry.OK = true
			entry.Message = "当前前景为 Keymote，按旋钮切往目标 AI 应用后再按住说话"
			e.appendActivity(entry)
			return pttTargetPlan{}, entry, true
		}
		if e.targetMgr != nil {
			if disabledName, isDisabled := e.targetMgr.IsFrontmostDisabledTarget(front); isDisabled {
				e.clearPendingPTTSession(sess, false)
				entry.TargetName = disabledName
				entry.OK = false
				entry.Message = fmt.Sprintf("「%s」未启用，请在应用设置中开启生效", disabledName)
				e.appendActivity(entry)
				return pttTargetPlan{}, entry, true
			}
		}
	}

	// Step 2: 匹配已启用 AI 目标（支持 Bug #10 聚焦快捷键覆写），否则作为通用前景应用直通。
	var adapter targets.TargetAdapter
	if e.targetMgr != nil && isValidFrontmostApp(front) {
		adapter = e.targetMgr.MatchFrontmostTarget(front)
	}
	if adapter != nil {
		return pttTargetPlan{
			targetID:            adapter.ID(),
			targetName:          adapter.Name(),
			primaryBundleID:     front.BundleID,
			focusHint:           e.resolvePTTFocusHint(adapter),
			allowAutoFocusInput: pttCfg.AutoFocusInput,
		}, entry, false
	}

	name := strings.TrimSpace(front.Name)
	if name == "" {
		name = "当前前景应用"
	}
	return pttTargetPlan{
		targetID:            "foreground",
		targetName:          name,
		primaryBundleID:     front.BundleID,
		allowAutoFocusInput: false,
	}, entry, false
}

// resolveRoutedPTTTarget 在自动跳转、目标锁定或目标覆写模式下解析并激活目标应用。
func (e *ActionEngine) resolveRoutedPTTTarget(
	pttCtx context.Context,
	sess *activePTTSession,
	entry ActivityEntry,
	pttCfg config.PTTConfig,
	targetOverride string,
	activateWait time.Duration,
) (pttTargetPlan, ActivityEntry, bool) {
	// Step 1: 解析覆写目标或当前激活/锁定目标并校验启用状态。
	var adapter targets.TargetAdapter
	if e.targetMgr != nil {
		if targetOverride != "" {
			if a, ok := e.targetMgr.Get(targetOverride); ok {
				adapter = a
			}
		}
		if adapter == nil {
			adapter = e.targetMgr.ActiveTarget()
		}
	}
	if adapter != nil && !e.isTargetEnabled(adapter.ID()) {
		e.clearPendingPTTSession(sess, true)
		entry.TargetID = adapter.ID()
		entry.TargetName = adapter.Name()
		entry.OK = false
		entry.Message = fmt.Sprintf("「%s」未启用，请在应用设置中开启生效", adapter.Name())
		e.appendActivity(entry)
		return pttTargetPlan{}, entry, true
	}
	if adapter == nil && e.targetMgr != nil && len(e.targetMgr.ListTargets(pttCtx)) > 0 {
		e.clearPendingPTTSession(sess, true)
		entry.OK = false
		entry.Message = "当前没有已启用的 AI 目标应用，请在应用设置中开启生效"
		e.appendActivity(entry)
		return pttTargetPlan{}, entry, true
	}
	if adapter == nil {
		return pttTargetPlan{
			targetID:            "system",
			targetName:          "当前应用",
			allowAutoFocusInput: pttCfg.AutoFocusInput,
		}, entry, false
	}

	// Step 2: 激活目标窗口并计算实际前景 BundleID 与聚焦快捷键提示（Bug #10）。
	primaryBundleID := e.activatePTTTargetIfNeeded(pttCtx, adapter, activateWait)
	return pttTargetPlan{
		targetID:            adapter.ID(),
		targetName:          adapter.Name(),
		primaryBundleID:     primaryBundleID,
		focusHint:           e.resolvePTTFocusHint(adapter),
		allowAutoFocusInput: pttCfg.AutoFocusInput,
	}, entry, false
}

// resolvePTTFocusHint 解析目标应用的输入框聚焦快捷键提示：用户自定义覆写优先于适配器默认提示（Bug #10）。
func (e *ActionEngine) resolvePTTFocusHint(adapter targets.TargetAdapter) []string {
	// Step 1: 优先读取用户为该应用录制的 focus_input 快捷键覆写。
	if ov := e.shortcutOverride(adapter.ID(), targets.ActionFocusInput); len(ov) > 0 {
		return ov
	}
	if hp, ok := adapter.(targets.FocusInputHintProvider); ok {
		return hp.FocusInputShortcut()
	}
	return nil
}

// activatePTTTargetIfNeeded 在目标尚未置前且满足进程前提时激活目标窗口，并返回匹配的前景 BundleID。
func (e *ActionEngine) activatePTTTargetIfNeeded(pttCtx context.Context, adapter targets.TargetAdapter, activateWait time.Duration) string {
	// Step 1: 对 RequireProcess 类 CLI 目标，进程未运行时不弹出空终端窗口。
	rule := adapter.MatchRule()
	primaryBundleID := ""
	if len(rule.BundleIDs) > 0 {
		primaryBundleID = rule.BundleIDs[0]
	}
	canFocus := true
	if strings.TrimSpace(rule.RequireProcess) != "" {
		if run, err := adapter.DetectRunning(pttCtx); err != nil || !run {
			canFocus = false
			primaryBundleID = ""
		}
	}

	// Step 2: 若已置前直接复用实际 BundleID，否则激活后刷新实际前景宿主 BundleID。
	alreadyFront := false
	if canFocus {
		if front, err := e.exec.FrontmostApp(pttCtx); err == nil {
			for _, bid := range rule.BundleIDs {
				if strings.EqualFold(front.BundleID, bid) {
					alreadyFront = true
					primaryBundleID = front.BundleID
					break
				}
			}
		}
	}
	if canFocus && !alreadyFront {
		_ = adapter.ExecuteAction(pttCtx, targets.ActionFocus, nil)
		if activateWait > 0 {
			select {
			case <-pttCtx.Done():
			case <-time.After(activateWait):
			}
		}
		if front, err := e.exec.FrontmostApp(pttCtx); err == nil && front.BundleID != "" {
			for _, bid := range rule.BundleIDs {
				if strings.EqualFold(front.BundleID, bid) {
					primaryBundleID = front.BundleID
					break
				}
			}
		}
	}
	return primaryBundleID
}

// effectivePTTFocusTimeout 返回有效的输入框聚焦超时时长，未配置或非正值时回退默认值。
func (e *ActionEngine) effectivePTTFocusTimeout() time.Duration {
	e.mu.RLock()
	timeout := e.pttFocusTimeout
	e.mu.RUnlock()
	if timeout <= 0 {
		return defaultPTTFocusTimeout
	}
	return timeout
}

// CancelPendingPTT 仅取消尚未进入按住状态的待激活 PTT 会话，绝不影响已按住会话及其释放尾延迟。
func (e *ActionEngine) CancelPendingPTT(control au05.ControlID) bool {
	// Step 1: 在互斥锁内校验会话仍处于 pending 状态并原子标记为已取消。
	e.mu.Lock()
	sess := e.activePTT
	if sess == nil || sess.control != control || sess.held || sess.canceled {
		e.mu.Unlock()
		return false
	}
	sess.canceled = true
	cancelFn := sess.cancelFn
	e.mu.Unlock()

	// Step 2: 在锁外调用上下文取消函数，立即打断慢聚焦或输入源稳定等待。
	if cancelFn != nil {
		cancelFn()
	}
	return true
}

// preparePTTInputAndIME 按配置执行带超时的输入框聚焦与输入法切换，并返回活动详情标签。
func (e *ActionEngine) preparePTTInputAndIME(pttCtx context.Context, pttCfg config.PTTConfig, plan pttTargetPlan) []string {
	// Step 1: 使用独立子超时执行输入框聚焦，聚焦超时不中止主 PTT 上下文与后续按键触发。
	var details []string
	if plan.allowAutoFocusInput {
		focusCtx, focusCancel := context.WithTimeout(pttCtx, e.effectivePTTFocusTimeout())
		focusRes, focusErr := e.exec.FocusInputBox(focusCtx, plan.primaryBundleID, plan.focusHint)
		timedOut := errors.Is(focusErr, context.DeadlineExceeded) || focusCtx.Err() == context.DeadlineExceeded
		focusCancel()
		if focusRes.Method != "" {
			details = append(details, "聚焦:"+focusRes.Method)
		} else if timedOut {
			details = append(details, "聚焦:超时跳过")
		}
	}
	// Step 2: 按需切换输入法，仅在实际发生切换且配置了稳定等待时短暂等待。
	if pttCfg.SwitchInputSource && strings.TrimSpace(pttCfg.InputSourceID) != "" {
		if detail := e.switchPTTInputSource(pttCtx, pttCfg); detail != "" {
			details = append(details, detail)
		}
	}
	return details
}

// switchPTTInputSource 执行输入法切换，并在发生真实切换且配置了 settle 时间时短暂等待系统生效。
func (e *ActionEngine) switchPTTInputSource(pttCtx context.Context, pttCfg config.PTTConfig) string {
	// Step 1: 优先调用支持变更检测的接口，避免已是目标输入法时无谓等待。
	var (
		changed bool
		err     error
	)
	if detector, ok := e.exec.(macos.InputSourceChangeDetector); ok {
		changed, err = detector.SelectInputSourceIfNeeded(pttCtx, pttCfg.InputSourceID)
	} else {
		err = e.exec.SelectInputSource(pttCtx, pttCfg.InputSourceID)
		changed = err == nil
	}
	if err != nil {
		return "输入法切换跳过"
	}

	// Step 2: 仅在实际切换且配置了正值 settle 时长时等待，并响应上游取消。
	if changed && pttCfg.InputSourceSettleMs > 0 {
		timer := time.NewTimer(time.Duration(pttCfg.InputSourceSettleMs) * time.Millisecond)
		select {
		case <-pttCtx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
	}
	return "输入法:" + pttCfg.InputSourceID
}

// commitPTTHoldSession 提交按住状态、启动最长按住看门狗并处理并发松键补偿释放。
func (e *ActionEngine) commitPTTHoldSession(
	sess *activePTTSession,
	entry ActivityEntry,
	pttCfg config.PTTConfig,
	primaryBundleID string,
	details []string,
) ActivityEntry {
	// Step 1: 校验会话在 HoldKeyDown 期间未被并发取消，若已取消则立即补偿释放修饰键。
	maxHold := time.Duration(pttCfg.MaxHoldSec) * time.Second
	if maxHold <= 0 {
		maxHold = time.Duration(config.DefaultPTTMaxHoldSec) * time.Second
	}

	e.mu.Lock()
	if e.activePTT != sess || sess.canceled {
		if sess.watchdog != nil {
			sess.watchdog.Stop()
			sess.watchdog = nil
		}
		if sess.releaseTimer != nil {
			sess.releaseTimer.Stop()
			sess.releaseTimer = nil
		}
		sess.releasing = false
		if e.activePTT == sess {
			e.activePTT = nil
		}
		e.mu.Unlock()
		if sess.cancelFn != nil {
			sess.cancelFn()
		}
		_ = e.exec.HoldKeyUp(context.Background(), pttCfg.TriggerKeys)
		entry.Message = "按住说话在按下瞬间已松开并安全释放"
		e.appendActivity(entry)
		return entry
	}
	sess.targetID = entry.TargetID
	sess.targetName = entry.TargetName
	sess.targetBundleID = primaryBundleID
	sess.maxHold = maxHold
	sess.held = true
	token := sess.token
	sess.watchdog = time.AfterFunc(maxHold, func() {
		e.releasePTTSession(context.Background(), token, "watchdog_timeout", false)
	})
	ledHook := e.ledHook
	pttHook := e.pttHook
	e.mu.Unlock()

	// Step 2: 同步 LED/UI 状态并写入开始活动（注意：ptt_start 绝不计入完成动作统计）。
	if ledHook != nil {
		ledHook(au05.LEDModeAlwaysOn)
	}
	if pttHook != nil {
		pttHook(true)
	}

	keyDesc := strings.Join(pttCfg.TriggerKeys, "+")
	if len(details) > 0 {
		entry.Message = fmt.Sprintf("按住说话开始 (%s · %s)", keyDesc, strings.Join(details, " · "))
	} else {
		entry.Message = fmt.Sprintf("按住说话开始 (%s)", keyDesc)
	}
	e.appendActivity(entry)
	return entry
}

// isSessionCanceled 检查指定 PTT 会话是否已被替换或标记取消。
func (e *ActionEngine) isSessionCanceled(sess *activePTTSession) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.activePTT != sess || sess.canceled
}

// resumePTTFromReleaseTailLocked 在持锁状态下取消释放尾定时器并无缝恢复按住状态与看门狗。
func (e *ActionEngine) resumePTTFromReleaseTailLocked(sess *activePTTSession, control au05.ControlID) {
	// Step 1: 停止释放尾定时器并递增代数，阻止已竞态触发的旧回调误释放会话。
	if sess.releaseTimer != nil {
		sess.releaseTimer.Stop()
		sess.releaseTimer = nil
	}
	sess.releasing = false
	sess.releaseGen++

	// Step 2: 重置最长按住看门狗并恢复手势抑制状态。
	if sess.watchdog != nil {
		sess.watchdog.Stop()
		sess.watchdog = nil
	}
	maxHold := sess.maxHold
	if maxHold <= 0 {
		maxHold = time.Duration(config.DefaultPTTMaxHoldSec) * time.Second
	}
	token := sess.token
	sess.watchdog = time.AfterFunc(maxHold, func() {
		e.releasePTTSession(context.Background(), token, "watchdog_timeout", false)
	})
	e.heldPTTControls[control] = true
	e.suppressGesture[control] = true
	delete(e.longSuppressed, control)
}

// schedulePTTReleaseTailLocked 在持锁状态下启动或重置释放尾延迟定时器。
func (e *ActionEngine) schedulePTTReleaseTailLocked(sess *activePTTSession, allowAutoSend bool) {
	// Step 1: 标记进入释放尾窗口、递增代数并替换旧定时器。
	sess.releasing = true
	sess.releaseGen++
	token := sess.token
	gen := sess.releaseGen
	if sess.releaseTimer != nil {
		sess.releaseTimer.Stop()
		sess.releaseTimer = nil
	}
	sess.releaseTimer = time.AfterFunc(sess.releaseDelay, func() {
		e.finalizePTTSessionInternal(token, gen, true, "key_up", allowAutoSend)
	})
}

// releasePTTSession 释放活跃 PTT 会话；正常松键且配置了尾延迟时先进入可取消的释放尾窗口。
func (e *ActionEngine) releasePTTSession(_ context.Context, token uint64, reason string, allowAutoSend bool) *ActivityEntry {
	// Step 1: 仅对正常松键且已进入按住状态的会话应用释放尾延迟，安全释放与超时立即执行。
	if reason == "key_up" {
		e.mu.Lock()
		sess := e.activePTT
		if sess != nil && (token == 0 || sess.token == token) && sess.held && !sess.canceled && sess.releaseDelay > 0 {
			e.schedulePTTReleaseTailLocked(sess, allowAutoSend)
			e.mu.Unlock()
			return nil
		}
		e.mu.Unlock()
	}
	return e.finalizePTTSession(token, reason, allowAutoSend)
}

// finalizePTTSession 立即执行 PTT 会话摘除、修饰键释放、UI 复位及释放后自动发送。
func (e *ActionEngine) finalizePTTSession(token uint64, reason string, allowAutoSend bool) *ActivityEntry {
	return e.finalizePTTSessionInternal(token, 0, false, reason, allowAutoSend)
}

// finalizePTTSessionInternal 执行实际的 PTT 释放逻辑，可选校验释放尾代数以防竞态误释放。
func (e *ActionEngine) finalizePTTSessionInternal(token, releaseGen uint64, checkReleaseGen bool, reason string, allowAutoSend bool) *ActivityEntry {
	// Step 1: 加锁摘除活跃会话并停止看门狗与释放尾定时器。
	sess, wasHeld, layerIdx, ledHook, pttHook := e.detachActivePTTSession(token, allowAutoSend, checkReleaseGen, releaseGen)
	if sess == nil {
		return nil
	}
	if sess.cancelFn != nil {
		sess.cancelFn()
	}

	heldMs := e.nowFn().Sub(sess.startedAt).Milliseconds()
	if heldMs < 0 {
		heldMs = 0
	}
	entry := ActivityEntry{
		ID:          e.nextID(),
		Timestamp:   e.nowFn(),
		Source:      sess.source,
		Control:     sess.control.String(),
		Gesture:     "ptt_stop",
		LayerIndex:  layerIdx,
		TargetID:    sess.targetID,
		TargetName:  sess.targetName,
		ActionID:    targets.ActionPushToTalk,
		ActionLabel: actionLabel(targets.ActionPushToTalk),
		OK:          true,
	}

	// Step 2: 若松键发生在 HoldKeyDown 之前，则仅复位状态且不触发语音动作统计。
	if !wasHeld {
		if pttHook != nil {
			pttHook(false)
		}
		if ledHook != nil {
			ledHook(au05.LEDModeWorking)
		}
		entry.Message = fmt.Sprintf("按住说话已取消 (%dms)", heldMs)
		e.appendActivity(entry)
		return &entry
	}

	// Step 3: 使用不可取消后台上下文释放修饰键，立即复位 LED/UI，并在实际释放后再调度自动发送。
	var releaseErr error
	if e.exec != nil {
		releaseErr = e.exec.HoldKeyUp(context.Background(), sess.triggerKeys)
	}
	if ledHook != nil {
		ledHook(au05.LEDModeWorking)
	}
	if pttHook != nil {
		pttHook(false)
	}

	autoSendScheduled := e.handlePTTAutoSend(sess, releaseErr, allowAutoSend)
	if releaseErr != nil {
		entry.OK = false
		entry.Message = fmt.Sprintf("按住说话释放失败: %v", releaseErr)
	} else {
		entry.Message = formatPTTReleaseMessage(sess.triggerKeys, reason, autoSendScheduled, heldMs)
	}

	// Step 4: 记录活动流，仅在真正按住且成功释放时触发单次语音动作统计（Bug #1）。
	e.appendActivity(entry)
	if releaseErr == nil && entry.Source != "hook" {
		e.notifyActionCounted(targets.ActionPushToTalk)
	}
	return &entry
}

// detachActivePTTSession 在锁内原子摘除匹配的活跃 PTT 会话并提取回调引用。
func (e *ActionEngine) detachActivePTTSession(
	token uint64,
	allowAutoSend bool,
	checkReleaseGen bool,
	releaseGen uint64,
) (*activePTTSession, bool, int, func(au05.LEDMode), func(bool)) {
	// Step 1: 匹配会话令牌（及可选释放尾代数）并重置活跃槽位与全部定时器。
	e.mu.Lock()
	defer e.mu.Unlock()

	sess := e.activePTT
	if sess == nil || (token != 0 && sess.token != token) {
		return nil, false, 0, nil, nil
	}
	if checkReleaseGen && (!sess.releasing || sess.releaseGen != releaseGen) {
		return nil, false, 0, nil, nil
	}
	sess.canceled = true
	wasHeld := sess.held
	sess.held = false
	sess.releasing = false
	if sess.watchdog != nil {
		sess.watchdog.Stop()
		sess.watchdog = nil
	}
	if sess.releaseTimer != nil {
		sess.releaseTimer.Stop()
		sess.releaseTimer = nil
	}
	e.activePTT = nil
	if !allowAutoSend {
		e.cancelAutoSendLocked()
	}
	return sess, wasHeld, e.activeLayer, e.ledHook, e.pttHook
}

// handlePTTAutoSend 在松键成功且开启自动发送时立即发送或按延迟调度回车发送。
func (e *ActionEngine) handlePTTAutoSend(sess *activePTTSession, releaseErr error, allowAutoSend bool) bool {
	// Step 1: 仅当释放无错、允许自动发送且执行器可用时触发。
	if releaseErr != nil || !allowAutoSend || !sess.autoSend || e.exec == nil {
		return false
	}
	if sess.autoSendDelay <= 0 {
		return e.tryAutoSend(sess.targetBundleID)
	}
	e.scheduleAutoSend(sess.autoSendDelay, sess.targetBundleID)
	return true
}

// formatPTTReleaseMessage 生成按住说话结束时的可读活动消息。
func formatPTTReleaseMessage(triggerKeys []string, reason string, autoSendScheduled bool, heldMs int64) string {
	// Step 1: 按释放原因拼接触发键描述与持续时长。
	keyDesc := strings.Join(triggerKeys, "+")
	switch {
	case reason == "watchdog_timeout":
		return fmt.Sprintf("按住说话超时自动释放 (%s · %dms)", keyDesc, heldMs)
	case reason == "safety_release":
		return fmt.Sprintf("按住说话安全释放 (%s · %dms)", keyDesc, heldMs)
	case autoSendScheduled:
		return fmt.Sprintf("按住说话结束并自动发送 (%s · %dms)", keyDesc, heldMs)
	default:
		return fmt.Sprintf("按住说话结束 (%s · %dms)", keyDesc, heldMs)
	}
}

// tryAutoSend 校验前景应用未切走后发送回车键完成自动发送。
func (e *ActionEngine) tryAutoSend(expectedBundleID string) bool {
	// Step 1: 确认执行器存在且前台应用仍为本次语音目标。
	if e.exec == nil {
		return false
	}
	if expectedBundleID != "" {
		if front, err := e.exec.FrontmostApp(context.Background()); err == nil && front.BundleID != "" {
			if !strings.EqualFold(front.BundleID, expectedBundleID) {
				return false
			}
		}
	}
	return e.exec.SendShortcut(context.Background(), []string{"return"}) == nil
}

// scheduleAutoSend 延迟触发自动发送，并绑定代数防止已被新操作取消的定时器误触发。
func (e *ActionEngine) scheduleAutoSend(delay time.Duration, expectedBundleID string) {
	// Step 1: 重置旧定时器并记录当前代数。
	e.mu.Lock()
	e.cancelAutoSendLocked()
	gen := e.autoSendGen
	e.autoSendTimer = time.AfterFunc(delay, func() {
		e.mu.Lock()
		if e.autoSendGen != gen || e.activePTT != nil {
			e.mu.Unlock()
			return
		}
		e.autoSendTimer = nil
		e.mu.Unlock()
		_ = e.tryAutoSend(expectedBundleID)
	})
	e.mu.Unlock()
}

// ResetHeldControls 清空所有已追踪的按住 PTT 控件、预占位令牌与手势抑制状态（用于断连/休眠/退出）。
func (e *ActionEngine) ResetHeldControls() {
	// Step 1: 锁内将所有待启动的 PTT 预占位令牌标记为取消，并清空按住与抑制映射。
	e.mu.Lock()
	for ctrl, tok := range e.pendingPTTTokens {
		if e.pendingPTTCanceled == nil {
			e.pendingPTTCanceled = make(map[uint64]bool)
		}
		e.pendingPTTCanceled[tok] = true
		delete(e.pendingPTTTokens, ctrl)
	}
	clear(e.heldPTTControls)
	clear(e.suppressGesture)
	clear(e.longSuppressed)
	e.mu.Unlock()
}

// releaseActivePTTPreserveHeld 安全释放当前 PTT 并取消自动发送，但保留仍按住键的手势抑制。
func (e *ActionEngine) releaseActivePTTPreserveHeld(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	e.mu.Lock()
	e.cancelAutoSendLocked()
	e.mu.Unlock()
	e.releasePTTSession(ctx, 0, "safety_release", false)
}

// ReleaseActivePTT 幂等地释放任何按住的 PTT 触发键、取消待发送定时器并清空按住抑制状态。
func (e *ActionEngine) ReleaseActivePTT(ctx context.Context) {
	e.releaseActivePTTPreserveHeld(ctx)
	e.ResetHeldControls()
}

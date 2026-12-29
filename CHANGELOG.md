# Changelog

All notable changes to **Keymote** (formerly Vibe Key Studio) will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.5.6] - 2026-12-29

### Added

- **1–8 个自定义模式与统一模式切换方式 (PR #13)**：
  - 放开灵活模式数量至 1–8 个，支持统一的模式切换方式配置与前端/后端同步管理。
- **会话切换旋钮灵敏度配置 (PR #14)**：
  - 新增 `DevicePrefs.SessionSwitchDetents`（默认 `3`，范围 `1..8`），仅对旋钮 `prev_session`/`next_session` 做格数分频，在转向、空闲 >1200ms、切层/改配置或按键时重置；滚屏与非旋钮绑定保持 1:1，UI `SimulateInput` 跳过分频。
  - 在「设置」与「按键与旋钮 › 旋钮检查器」新增旋钮灵敏度调节控件。
- **原生 macOS 屏幕与灵动岛 HUD 浮层 (PR #15)**：
  - 基于 purego AppKit 新增零抢焦点 `NSPanel` HUD（`internal/macos/hud.go`、`darwin_hud.go`），支持灵动岛贴合刘海（`notch`，默认）、顶部（`top`）与底部（`bottom`）三种位置，适配竖屏、副屏与全屏空间且兼容 `arm64`/`amd64` ABI。
  - 新增 `HUDPosition` 配置、`SetHUDPosition`/`PreviewHUD` RPC 及 `/api/hud-position`、`/api/hud/preview` 路由，提供切层与目标锁定的富内容 HUD 提示，主窗口在后台时依然显示原生 HUD，并在「设置 › 通用」新增位置选择器与预览按钮。

### Changed & Fixed

- **语音键（PTT）默认不跳转窗口 (PR #16)**：
  - 新增 `PTTConfig.JumpToTargetApp`（JSON `jumpToTargetApp`，默认 `false`），按住语音键默认仅在当前前台输入框触发语音，不切走当前窗口；仅在显式开启或 UI 定向快捷测试时路由/激活目标。
  - 按键模式设为 `push_to_talk` 时自动清理遗留的 `ShortTarget`/`DoubleTarget`/`LongTarget` 覆盖（`config.Normalize`、`buildKeySlotsFromView`、`DeviceStudioView`）。
  - 在「设置 › 语音输入」与「按键与旋钮 › K1 语音键」新增开关并更新硬件预览提示为「预览 · 当前输入框（右 Option）」。
- **macOS 26.2 顶部菜单栏托盘点击与窗口唤醒修复 (PR #16)**：
  - 移除静态 `TrayOptions.Menu` 并改为左右键动态 `SetMenu(m) -> PopUpMenu() -> SetMenu(nil)`，解决 AppKit 吞掉 `mygoTrayClicked:` 导致点击无响应的问题。
  - 在 `desktopRuntime` 中对活动菜单加锁强引用并配合 `runtime.KeepAlive`，消除 `mygo` 弱引用表提前回收与后台 `SetMenu` 竞态导致菜单项点击失效的问题（后台协程仅更新 `ToolTip`）。
  - 托盘菜单升级为中文实时状态头（AU05 连接/休眠/电量、目标应用与中文运行态）、简洁 `1 · <名称>` 层单选项与「语音键按下跳转到目标应用」快捷开关；修复 `showMainWindow()` 缺失 `App.Show()`（Cmd+H 取消隐藏）与 `App.Focus()` 的问题。
- **陈旧按键目标覆盖与预览标签修复 (PR #14)**：
  - 双击继承 `ShortTarget` 并在保存时清理陈旧 `DoubleTarget`，配置规范化自动修复孤立 `DoubleTarget`，前后端统一修复过期的目标名称与按住说话键位预览标签。

## [0.5.5] - 2026-12-27

### Fixed

- **硬件、macOS 与服务稳定性修复 (PR #9)**：
  - USB 拔出时在 `handleRemoved` 立即调用 `cfRunLoopStop` 退出 30 秒 RunLoop 等待，恢复即时重连扫描。
  - 修复启动期退出导致已关闭 `StudioService` / `au05.Manager` 被复活的竞态问题。
  - 将 CoreAudio HAL 音频预热与自动选麦移出 HID 按键边沿路径，仅在 `Connected`/`DeviceOnline` 变化时异步合并触发。
  - `ImportConfig` 切换传输模式前先执行 `ReleaseActivePTT`，并清理预热失败标记、失效音频缓存及同步预热状态。
  - 连接状态下硬件寄存器写入失败时回滚对应配置字段（不覆盖并发修改），确保重试同一参数会真正重新下发 HID 写指令。
  - 在 `au05.DeviceState` 新增 `StandbyRead`/`SleepRead` 标志，保留硬件上报的真实 `0`（禁用）待机/休眠时间。
  - 在 `GestureRecognizer` 复用 `doubleTimer` 中新增 `pendingSingleDueAt` 守卫，避免旧定时器回调在双击窗口届满前提前触发短按。
- **引擎、预设与目标适配器修复 (PR #10)**：
  - `ResetLayer` 按当前预设（含编辑后按层 ID 序列匹配内置场景）恢复默认层，并拒绝越界层索引（不再向 2 层预设追加第 3 层）。
  - 补全 v0.5.4 四个新图层（`deep-read`、`read-jump`、`term-debug`、`term-sessions`）的 `defaultDoublePress` 默认值，避免加载/导入时丢失旋钮双击动作。
  - `append_send` 优先派生目标自身声明的 `send` 快捷键（修复 Zed `cmd+return` 双连发，并兼容自定义档案）。
  - `mergeCursorHooks` 全量去重重复 Cursor 钩子条目，且 `entryContainsMarker` 校验尾部边界，杜绝 `/v1/hook/codex` 误匹配 `/v1/hook/codex-custom` 及端口 `1786` 误匹配 `17865`。
  - 审批态（`waiting_approval`）下 `classic_three_layer` K2 动态预览保留「等待审批 · 双击追加」提示。
  - 在 `classifyInputEvent` 持锁预登记 pending PTT token，消除并发 `GestureUp` 早于 `startPTT` 到达时被吞掉的窗口。
- **前端 UI/UX 与交互修复 (PR #11)**：
  - 实机按住说话测试记录精确 `heldPttControl`，避免切槽或卸载时卡住 `pttActive`。
  - `SettingsView` 与 `DeviceStudioView` 改用字段级/值差量同步，阻止无关 SSE 推送覆盖未保存 `hwForm` 编辑或清空自定义语音热键输入。
  - 配置导出仅在 `bridge.exportConfig()` 成功返回后显示绿色「已导出」提示。
  - 删除当前浏览的自定义应用后自动重定向回应用列表，新建重名自定义应用准确定位到新创建的 ID。
  - 新增 `useDialogFocus` 共享 composable，为弹窗统一补齐 `Tab` 焦点圈、焦点恢复与 `Escape` 层叠 `defaultPrevented` 守卫；阻止 `CustomProfileModal` 保存中点击遮罩关闭。
  - `StatsView` 重置统计新增行内二次确认（`重置统计` → `确认重置？`，3.5 秒/失焦/Escape 自动取消）。
  - `quickstartRows` 补充 K2 双击提示（`双击追加` / `双击取消`）；`SettingsView` 自定义语音热键输入框补全 `data-testid`/`placeholder`/`aria-label`。
  - `MacSelect` 的 `Home`/`End` 快捷键跳过禁用项；`selectAU05AudioInput()` 归位至 `StudioBridge` 接口；麦克风劫持一键切换失败后允许再次重试提示。

## [0.5.4] - 2026-12-27

### Added & Changed

- **「按键与旋钮」极简重构、8 套内置场景融合与「追加发送 (`append_send`)」**：
  - 删除独立的「场景配方」侧栏页（`RecipesView.vue`），左侧栏精简为 4 项（`首页`、`按键与旋钮`、`AI 应用`、`使用统计`）。
  - 新增居中 Meso 弹窗「选择场景方案（`ScenePickerModal.vue`）」，提供 `内置 (8)` / `我的` 分段切换与 2 列 Bento 卡片布局，支持一键切换、保存当前、重命名、删除及 JSON 导入导出；新增 2 套内置场景：`沉浸阅读 · 长对话`（`deep_reading_focus`）与 `终端调试 · 高效流`（`terminal_workflow`）。
  - 重构 `DeviceStudioView.vue` 为更克制的单栏顶部控制条（场景触发胶囊 + 图层切换 + `···` 菜单）、精简左舱键位说明（移除底部冗长实时事件滚条）与单行「实机测试」操作条，确保 `780×550` / `880×620` / `1080×760` 全视口浅深色零竖向滚动条与零文案截断。
  - 新增动作 `append_send`（「追加发送（二次确认）」），无条件发送 `return` → `120ms` → `return` 双回车序列，绕过 `waiting_approval` → `opt+return` 分流；`classic_three_layer` 第 1 层 K2 默认双击绑定为 `append_send`，键帽副标题与预览提示精简为「双击追加」。
- **AU05 2.4GHz 语音防截断与防麦克风劫持优化 (PR #7)**：
  - 新增可配置的松开延后时间（`releaseDelayMs`）、输入法切换稳定等待（`inputSourceSettleMs`）与 AU05 2.4GHz 接收器音频通道预热（`micWarmupEnabled`），消除语音开头吞字与收尾截断。
  - 新增跨平台音频预热实现（`darwin_audio.go` / `audio_other.go`）、防麦克风劫持守卫与对应 `SettingsView.vue` 设置项。

## [0.5.3] - 2026-12-27

### Added & Changed

- **多方案键位库与自定义导入导出 (PR #5)**：
  - 保留「经典默认（`classic_three_layer`）」作为出厂默认布局，同时内置 6 套差异化键位方案（经典默认、K3 切模式三档、K3 双模极简、代码审查 · 审批流、语音优先 · 轻对话、多 AI 指挥台）。
  - 支持用户自定义键位方案的原子持久化（`~/.config/keymote/keymap-presets/*.json`）、保存、重命名、删除以及 `keymote.keymap-preset/v1` JSON 双向导出导入（含 ID 碰撞自动去重与内置保护）。
  - 重构「场景配方」为一屏零滚动条 Meso 2×3 Bento 卡片布局与紧凑 4-chip 键位条，并在「按键与旋钮」中提供分组方案选择器与动态 2/3 档切换。
- **WorkBuddy 内置支持与旋钮二次切回修复 (PR #3)**：
  - 将 WorkBuddy 纳入内置一级 AI 应用（Slot #3），支持自动识别、跟随与快捷键操控。
  - 修复 macOS 上旋钮二次按压切回上一前景应用的边界问题，提升往返切窗稳定性。
- **全新菜单栏表盘模板图标 (PR #4)**：
  - macOS 顶部状态栏图标升级为与 Keymote 圆润触感表盘品牌一致的原生矢量模板图标，自适应浅色/深色菜单栏。

### Fixed

- **智能取消与离散旋钮手感优化 (PR #5)**：
  - 修复 `smart_cancel` 在空闲/离线状态下误触发 `new_chat` 的问题，统一解析为干净的取消/停止（`Esc`），避免 K2 双击取消意外新建对话。
  - 限制旋钮突发合流仅作用于连续滚屏绑定，会话切换与应用切换等离散导航保持严格 1:1 逐格步进；切层活动日志与 HUD 通知附带可读的旋钮模式摘要。
  - 修复旧版或自定义配置反序列化时预置图层切片复用导致默认值泄漏的边界问题。

## [0.5.2] - 2026-12-26

### Changed & Added

- **Rebrand to Keymote (`go.mod`, `mygo.json`, `internal/config/`, `internal/targets/`, `scripts/`, `frontend/`, Docs)**:
  - Renamed brand, repository (`https://github.com/Bistutu/keymote`), Go module (`keymote`), macOS bundle identifier (`dev.keymote.app`), and release artifacts (`Keymote.app`, `Keymote-<version>-darwin-{arm64,amd64}.{dmg,zip}`) to **Keymote** while preserving accurate `Ulanzi AU05 Vibe Key` physical hardware naming.
  - Switched default configuration directory to `~/.config/keymote` with automatic, one-time, non-destructive migration from `~/.config/vibe-key-studio` (`config.json`, `usage_stats.json`, `profiles/*.json`) and transparent legacy hook upgrade/uninstall compatibility.
- **New Sunlit Tactile Round-Dial macOS App Icon (`assets/icon.png`, `assets/icon.icns`)**:
  - Packaged the `#10` sunlit butter-yellow / golden-amber & cream-white tactile dial icon as a full 10-resolution Apple HIG continuous superellipse squircle (`16×16` through `512×512@2x`), mirrored into the sidebar footer badge, Settings › About mark, and favicon.
- **Cohesive Sunlit Warm Meso Light & Dark Theme (`frontend/src/style.css`, `frontend/src/`)**:
  - Aligned Light (`#f5f3ee` linen-porcelain shell, `#e06d00` tangerine-amber accent, honey-gold voice accents) and Dark (`#23221f` / `#1a1917` warm charcoal-obsidian, `#ff9824` luminous amber) themes to the `#10` palette, with distinct warm coral-red (`#dc4437` / `#ff6b5f`) permission alerts for instant contrast.
- **Typography, Spatial Stability & Help Polish (`frontend/src/`)**:
  - Applied a harmonious `+1px` macOS Retina typography scale bump (`14px` base/nav/rows, `13px` controls/pills, `12.5px` subtitles) with zero Home scrollbars across `780×550`, `880×620`, and `1080×760`.
  - Made the Home horizontal target pill bar 100% spatially stable (fixed canonical order for the first 3 enabled apps; overflow locks morph only the 4th pill) and added a concentric floating Meso popover above `···` (`管理应用 ›` + overflow apps).
  - Replaced the bottom-left `?` diagnostic jump with a concentric floating Meso Help popover (`快速上手` modal, `权限引导`, `GitHub 仓库`, `关于 Keymote`) and simplified `设置 › 权限` into deduplicated, human-readable `连接检测` rows (`AU05 硬件`, `豆包语音输入法`, `AI 应用`, `状态同步`).

## [0.5.1] - 2026-12-26

### Changed & Added

- **Dead-Center Home Hero & Horizontal Target Pill Bar (`frontend/src/components/HomeView.vue`, `App.vue`)**:
  - Restored dead-center vertical symmetry on Home with a clean single-row horizontal target pill bar (`✦ 自动 | Antigravity | Codex | ... | ···`) right beneath the AU05 Hero CTA — zero scrollbars, zero external OS window launches, and zero redundant cards across `780×550`, `880×620`, and `1080×760`.
  - Deduplicated sleeping battery subtitle in the Home battery card.
- **Pure-Meso Simplified `RecipesView` (`frontend/src/components/RecipesView.vue`)**:
  - Replaced 12 nested white boxes and the raw-enum preview simulator with two crisp 3-row Meso grouped cards (`按键模式` in physical `旋钮 · K1 · K2 · K3` order with dynamic mode-switch hint + `智能场景` for `等待确认` / `运行中` / `空闲`).
- **Rate-Limited Hardware Failure HUD, Clickable In-App Toast & Amber GPU Breathing Beacon (`internal/app/`, `internal/engine/`, `frontend/src/`)**:
  - Added immediate rate-limited (`30s` cooldown) macOS HUD notifications on missing Accessibility hardware failures (and 2-in-10s alert for repeated non-Accessibility failures), plus a clickable in-app toast opening `PermissionGuideModal` directly.
  - Updated stale Accessibility guidance copy to `设置 › 权限` and added a pure-GPU `.amber-beacon` breathing ring on `topbar-accessibility-pill` and the Settings footer indicator (automatically halted under reduced motion).

### Fixed

- **CI & Release Test Determinism (`scripts/e2e-regression.mjs`, `internal/app/service_test.go`)**:
  - Switched Playwright navigation in `scripts/e2e-regression.mjs` from `waitUntil: "networkidle"` to `"domcontentloaded"` so persistent SSE `/api/events` streams never trigger a 30-second CI timeout.
  - Added bounded telemetry readiness polling in `TestStudioService_AutoJumpOnKeyAndHiddenWindowZeroBroadcast` and host-TCC-independent `InputMonitoring` assertions in `TestStudioService_RefreshPermissionsSyncsState` for deterministic runs on `macos-15-intel` GitHub runners.

## [0.5.0] - 2026-12-26

### Fixed

- **Unbounded Persisted Usage Statistics (`internal/stats/`, `internal/engine/`, `internal/app/`, `frontend/`)**:
  - Decoupled usage statistics into a dedicated `internal/stats.Store` persisted atomically to `usage_stats.json` (debounced async saves + synchronous `Flush()` on quit, local-midnight rollover preserving lifetime `totalActions`, unbounded monotonic `todayTaps`, `todayVoice`, `totalActions`, and 24-hour `hourlyActivity`).
  - Wired `(*ActionEngine).SetActionCountedCallback` so completed user actions increment statistics accurately without being capped at the 100-entry activity ring or wiped by `清空记录` (`ClearActivities`).
  - Added explicit `ResetUsageStats` RPC, `POST /api/stats/reset` HTTP bridge route, and `重置统计` action in `StatsView.vue`, and labeled the activity feed `最近活动（最近 100 条）`.
- **Target Routing, Disabled Guard, PTT Safety & Webhook Correctness (`internal/targets/`, `internal/engine/`, `frontend/`)**:
  - Fixed `RoutingLocked` being overridden by Global Foreground Mode when `AutoJumpOnKey == false` (`ExecuteAction` & `startPTT`).
  - Fixed webhook URL mismatch between `SettingsView.vue` and `HookServer` (updated UI display & copy URL to `/v1/hook/<target>` and added `/hook/` alias for backward compatibility).
  - Enforced disabled-target protection (`IsFrontmostDisabledTarget`) across global-foreground shortcuts, rotary scroll, and Push-to-Talk, and blocked Push-to-Talk from triggering into Vibe Key Studio's own WebView.
  - Honored per-app `focus_input` shortcut overrides inside Push-to-Talk (`resolvePTTFocusHint`) and respected `skipActivate` on `ActionFocusInput`.
- **macOS Workspace, AU05 Hardware & Settings Reliability (`internal/macos/`, `internal/au05/`, `internal/app/`, `internal/config/`, `frontend/`)**:
  - Fixed `NSWorkspace` observer `seedRunning` to capture per-PID `(PID, BundleID, Name)` tuples (eliminating ghost running apps) and marshaled observer registration onto the AppKit main thread.
  - Fixed AU05 heartbeat reconnect race against `SafeDisconnect`/`HandleSystemSleep`/`Close`, added immediate `OpBattery` + `OpCharging` refresh on `OpDeviceOnline` wake, and added `RetryInterface2Seize()` automatically invoked when macOS Input Monitoring transitions `false → true`.
  - Added event-driven permission refresh on window focus/show/restore/activate (plus low-frequency polling only while permissions are missing).
  - Fixed `ImportConfig` to re-sync theme, window style, hide-Dock-on-close, and transport mode; fixed `DeleteCustomProfile` to clean orphaned `ShortcutOverrides` and `DisabledTargets`; fixed `UpdateDeviceSettings` & `SettingsView.vue` to perform diff-only HID EEPROM register writes so gesture-feel adjustments never rewrite untouched hardware registers; mapped forward `Delete` (`⌦`) distinctly from `Backspace` (`⌫`); aligned `DoublePressMs` ceiling to `500 ms` across `config` and `au05`.

### Changed

- **Decoupled Modular Architecture & 100% Code-Quality Gatekeeper (`scripts/check_code_quality.py`)**:
  - Decomposed monolithic files across Go & frontend into cohesive single-responsibility modules: root desktop shell (`main.go`, `window_desktop.go`, `tray_desktop.go`, `tray_icon.go`), `internal/app/` (12 files), `internal/au05/` (`gesture.go`, `manager_loop.go`, `transport_seize_darwin.go`), `internal/macos/` (7 `darwin_*.go` modules), `internal/config/` (6 files), `internal/stats/` (new package), `internal/targets/` (8 files), `internal/engine/` (7 files), and `frontend/src/lib/` (`bridgeTypes.ts`, `mockBridge.ts`, `bridge.ts`).
  - Added automated zero-dependency code-quality gatekeeper (`scripts/check_code_quality.py`) enforcing `<= 80` lines per function, Chinese documentation comments on every function, and Chinese numbered step comments on every non-trivial function (`>= 8` body lines) — verified **0 violations across all 1,250 production functions (max 76 lines)**.

## [0.4.0] - 2026-12-26

### Fixed & Added

- **Real AU05 Hardware Battery (`100%` + Voltage) & WorkBuddy Popup Suppression (`internal/au05/`, `cmd/au05-probe/`)**:
  - Fixed real AU05 `OpBattery` (`81 01 02 11 [mv_lo] [mv_hi] [pct] [chg]`) parsing where low-byte millivolts (`0x1018` = `4120 mV`) were previously misread as `24%`; now decodes exact `pt[6]` percentage (`100%`) + `BatteryVoltageMV` (`4.12V`) and fixes `ParseVersionReply` (`1.4.6` instead of `65.0.0`).
  - Eliminated WorkBuddy-edition (`AU05-X`) popup interruptions via optional non-fatal Interface 2 (`PrimaryUsagePage 0x0C`) `IOHIDDeviceOpen(kIOHIDOptionsTypeSeizeDevice)` (gracefully skipped without failing Interface 3 when Input Monitoring is not granted, and synchronously released on Close / SafeDisconnect / Sleep) plus unconditional `Software Online` keepalive re-arming even from standby.
- **Default Global Foreground Mode (`internal/config/`, `internal/engine/`, `internal/app/`)**:
  - Added `AutoJumpOnKey` (default `false`, configurable in `设置 › 通用`): Key 1 (Doubao Push-to-Talk), Knob Scroll, and Keys 2/3 act directly on whichever app is currently frontmost (using adapted AI shortcuts when an enabled AI app is active, or universal `Return`/`Escape` fallbacks in Chrome/WeChat/Notes — never hijacking focus away!), while Knob Short Press (`ActionFocus`) remains the dedicated explicit Show / Toggle-Back AI App button.
  - Added `com.openai.chat` as secondary fallback bundle ID for Codex alongside primary `com.openai.codex`.
- **100×–18,000× First-Principles Performance Architecture (`internal/macos/`, `internal/au05/`, `internal/targets/`, `internal/engine/`, `internal/app/`, `main.go`, `frontend/`)**:
  - Event-driven macOS `NSWorkspace` observer (`DidActivate`/`DidLaunch`/`DidTerminate`): cached `FrontmostApp` **`4.03 ns / 0 B / 0 allocs`** (**858×** faster vs `3.46 µs`), zero-alloc `purego.SyscallN` filtered CLI scan (`0 allocs/op` vs `14,661`, `0 ns` when no CLI target enabled), 120× fewer HID RunLoop wakeups (`connectedSec` `0.25s → 30s`), and 60s standby telemetry.
  - Zero-work hidden-in-tray & O(1) monotonic revision dirty-check: `BenchmarkBroadcastHiddenWindowSkip` **`20.67 ns / 0 B / 0 allocs`** (**17,953×** faster vs `371 µs / 283 KB`), `BenchmarkBroadcastDirtyCheckSkip` **`20.91 ns / 0 B / 0 allocs`** (**17,747×**), `BenchmarkGetSnapshot` **`5.84 µs / 46 allocs`** (**44.7×** faster, zero JSON deep copies), `[100]ActivityEntry` ring buffer & static action map (`0 B/op`), pre-interned AX `CFStringRef` keys + 250ms scroll rect cache (`53.1 ns, 0 allocs`) + 60s Tier-2 composer coord cache (`52.2 ns, 0 allocs`), single-marshal SSE fan-out, and Vue `shallowRef` + diff-guarded DOM/storage sync.
- **Airy 5-Item Meso Sidebar IA, `AppsView` Hub & Animated macOS TCC Permission Guide (`frontend/`)**:
  - Simplified the sidebar from a 9-app wall to 5 calm top-level items (`首页`, `按键与旋钮`, `AI 应用`, `场景配方`, `使用统计`) + single quiet active-context pill + unmistakable **`配置按键与旋钮 ›`** CTA under the Home AU05 Hero.
  - Added dedicated **`AppsView.vue` Hub** (search, `全部/已启用/运行中` filter, inline `生效` switches, `+ 添加自定义`, in-app drill-down with zero OS window launches).
  - Added calm Home Permission Banner and 2-tab GPU-animated **`PermissionGuideModal` / `PermissionGuidePanel`** (`首次授权` & `重装后已勾选仍无效？` demonstrating `−` remove stale signature → `+` re-add → switch ON → green `✓`) with zero-waste 1s auto-poll gated strictly on unauthorized visibility. Passed `audit_meso_ui.py --strict` with **0 errors, 0 warnings**.

## [0.3.0] - 2026-12-26

### Changed & Added

- **Meso-Inspired Native macOS 2-Pane Floating Sheet UI (`frontend/`, `.interface-design/system.md`)**:
  - Re-architected the studio around a calm `880×620` (`760×540` min) 2-pane floating sheet shell (`#f4f4f3` / `#252627` collapsible monochrome sidebar + inset `14px` rounded main sheet with `< >` breadcrumb navigation, subtle `0.5px` sub-pixel rings, and Light/Dark parity).
  - Upgraded native macOS controls to Apple system blue (`#1a7cff` / `#3d8bff`) `36×20px` switches, compact `⌃⌄` pop-up selects, borderless grouped settings cards, and GPU-only interruptible motion (`transform`/`opacity`, zero `transition-all`).
  - Added the above-the-fold **Home Bento Dashboard** (time-aware greeting, vertical CNC AU05 showcase, active AI target card, live 24-hour tap & voice `UsageStats` histogram, and Apple Green battery ring) alongside dedicated **Device Studio**, **Recipes**, **Stats**, **AI App Profile**, and **Settings** sidebar views.
  - Enforced zero-surprise product behavior: clicking any app in the `AI 应用` sidebar opens its in-app profile without focusing/popping external macOS windows (`POST /api/locked-target`), and clicking/holding the on-screen AU05 chassis runs pure virtual preview separate from explicit opt-in Inspector test triggers.
  - Added **Per-App Enable** (`DisabledTargets`, `SetTargetEnabled`, `POST /api/target/enabled`) with per-app toggles in both `AI 应用` profiles and `设置 › AI 集成`, compact active-app `MacSelect` on Home, and dimmed `已停用` indicators in the sidebar (auto-follow & hardware dispatch safely skip disabled targets).
  - Upgraded `ActionFocus` (**显示 / 切回目标应用**) to toggle cleanly: pressing once shows the target AI app and remembers the previous foreground app; pressing again while already frontmost switches back (or calls zero-fork `NSRunningApplication.hide` via `purego`), while keeping Push-to-Talk strictly focus-only.
- **Real-Hardware AU05 Stability, Open Personalization, Scroll Targeting & Verified Shortcuts (`internal/au05/`, `internal/macos/`, `internal/engine/`, `internal/targets/`, `frontend/`)**:
  - Hardened AU05 2.4 GHz reliability: automatic `Software Online` (`01 01 10 00 03`) re-arm on connect/wake/30s keepalive, serialized `sendMu` USB OUT writes with consecutive-failure reconnect, bitmask `(pt[3] & 0x01) != 0` input parsing, and stale-hold recovery on dropped RF `Up` packets.
  - Added full **Open Personalization**: Short/Double/Long gesture matrix across all 4 controls (`Key 1–3` + `Knob Press`, `0ms` latency preserved when unset/PTT), click-to-record **Per-App Shortcut Overrides** (`ShortcutOverrides`, `SetTargetActionShortcut`, `ResetTargetShortcuts`, 1-click reset) on any built-in or custom app, live trigger feedback bar in Device Studio, and live **Gesture & Scroll Feel** settings (`longPressMs`, `doublePressMs`, `scrollStep`, `naturalScroll`) applied without restart.
  - Fixed macOS rotary scroll & shortcut dispatch: `SendScroll` now uses an isolated private `CGEventSource`, clears held modifier flags, and targets the frontmost AI app's `AXFocusedWindow` (with debounced cursor restore) while `inputWorker` coalesces rapid scroll detents; `SendShortcut` adds `8ms` key hold, `DeviceMaskLeft*` + `NumericPad`/`SecondaryFn` flags, and `95ms` app-switch settle.
  - Verified and aligned built-in shortcuts against installed macOS apps (`Antigravity` `⌥↑`/`⌥↓` session cycling, `Codex` `⌘⌥[`/`⌘⌥]` & `⌘⌥B` & AX Tier 2 focus, `T3 Code` `⌃Tab`/`⌘⇧A`, `Cursor` `⌘[`/`⌘]`/`⌘.`/`⌘⌥'`, `Windsurf`, `Zed`, `Claude Desktop`, `Claude Code`, `OpenCode`) across all 9 built-in profiles.
- **Native macOS Window Material, Aspect-Locked Resize, Dragging, Dock Policy & CI Reliability (`main.go`, `internal/config/`, `internal/app/`, `.github/workflows/ci.yml`)**:
  - Fixed real macOS `.app` titlebar dragging (`--app-region: drag` / `--app-region: no-drag` for `mygo@v0.11.1`), switched to `TitleBarHidden` + `TrafficLightPosition {16, 16}` + `StateKey: "main-v3-meso-prop"`, locked aspect-ratio resizing (`880×620`, min `780×550`, max `1080×760`, `SetAspectRatio(880/620)`, `DisableMaximize` / `DisableFullScreen`), and scaled views proportionally via CSS container queries.
  - Added persisted **Window Style** (`素白 solid` / `玻璃 glass` / `通透 translucent` mapped to `VibrancyNone` / `VibrancyGlass` / `VibrancyHUD`) and **Hide Dock Icon on Close** (`关闭时隐藏程序坞图标`, switching `ActivationPolicyAccessory` on hide and `ActivationPolicyRegular` on show).
  - Pinned `.github/workflows/ci.yml` `e2e` job to `ubuntu-24.04` (fixing Playwright Chromium installation on GitHub's `ubuntu-latest` Ubuntu 26.04 rollover) and updated `scripts/e2e-regression.mjs` for full Meso `880×620` & `760×540` coverage.

## [0.2.0] - 2026-12-25

### Changed & Added

- **Weave Native macOS GUI & Authentic Vertical CNC AU05 Hardware Silhouette (`frontend/`, `assets/`)**:
  - Redesigned studio UI with calm flat Weave macOS Light & Dark visual tokens, native `MacSelect` (focus-trapped keyboard navigation & Escape handling) and `MacSwitch` controls, and crisp typography fitting `1120×740` and `940×640`.
  - Upgraded the interactive hardware deck and macOS app icon (`assets/icon.{svg,png,icns}`, plus 2× Retina vertical menu-bar tray icon) to match the real vertical brushed-silver CNC AU05 Vibe Key silhouette with dynamic amber Approve / rose Reject keycaps.
  - Refined into a compact `860×580` Design Engineering macOS UI (`.interface-design/system.md`) with GPU-only interruptible motion, safe virtual preview stage (separated from real-machine PTT test), and a first-class Dock + Menu-Bar Tray `.dmg` installer.
  - Added non-destructive custom profile editing, keyboard accessibility (`role="tablist"`/`"radiogroup"`, `aria-pressed`, `focus-visible` outlines), and zero-flash `system` theme hydration.
- **Multi-Round Adversarial Security, Concurrency & FFI Hardening (`internal/*`, `main.go`, `scripts/`, `.github/workflows/`)**:
  - **AU05 & macOS FFI (`internal/au05`, `internal/macos`)**: Eliminated disconnected CPU busy-spin (`stopCh` timer backoff), fixed `SendReport` vs `IOHIDDeviceClose` UAF with `ioMu`, fixed `unsafe.Pointer` Rule 4 compliance, serialized manager lifecycle & Write-ACK/Read-Back queries, hardened Carbon `TIS` main-thread marshaling & `HoldKeyUp` guaranteed release, and fixed `NSWorkspace` headless cache + multi-monitor `AXUIElement` bounds.
  - **Engine, Targets & Config (`internal/config`, `internal/targets`, `internal/engine`)**: Made `StudioService` sole owner of `config.json` with coalesced broadcast/tray/input/LED workers and serialized sleep/wake/quit lifecycle; added reserved built-in ID protection, safe-by-default `ImportBundle` (rejecting untrusted `cli`/`applescript`, dangerous URL schemes, and non-loopback SSRF), non-ASCII Chinese profile ID derivation, `0o700`/`0o600` atomic storage with `Sync()`, symlink-preserving & deduplicating `HookInstaller`, and CORS/CSRF + `MaxBytesReader` + target validation on `HookServer` & authenticated loopback `HTTPBridge`.
  - **Verification & Release CI/CD**: Verified **0 data races** (`CGO_ENABLED=1 go test -race -count=1 ./...`) across all 6 packages, live authenticated full-stack E2E (`scripts/e2e-regression.mjs`), inside-out Developer ID signing + pre-packaging notarization in `scripts/package-macos.sh`, and `actions/setup-go@v7` across `ci.yml` & `release.yml`.

## [0.1.0] - 2026-12-25

### Added

- **Pure-Go (`CGO_ENABLED=0`) Ulanzi AU05 Vibe Key HID Driver (`internal/au05`)**:
  - Granular `IOKit.framework` Vendor Interface 3 (`VID 0xFFF1`, `PID 0x00DD`, `Usage Page 0xFFFC`, Report `0x55`) driver via `ebitengine/purego` — no Ulanzi Studio required.
  - Zero-allocation (`0 allocs/op`) 32-round TEA/ECB codec & input parser, `20ms` mechanical switch debounce (`0ms` initial key-down latency for PTT), `Software Online` handoff, 1 Hz heartbeat, macOS Sleep/Wake & exit synchronous `Software Offline` restoration, App Nap protection, telemetry & read-before-write device settings, and a built-in `VirtualTransport` hardware simulator.
  - Strictly read-only `cmd/au05-probe` diagnostic CLI with `--json` output.
- **Doubao Voice Input Push-to-Talk & 3-Tier Input Box Auto-Focus (`internal/macos`, `internal/engine`, `internal/config`)**:
  - Configurable Hold-to-Talk on AU05 keys (default Layer 1 Key 1 → Right Option `right_opt` via `kCGEventFlagsChanged`), optional Carbon `TISSelectInputSource` switch for Doubao IME (`com.bytedance.inputmethod.doubaoime` + child mode fallback), optional auto-send on release, and safety release watchdog.
  - 3-tier `FocusInputBox`: Tier 0 (`0ms` already-focused/terminal) → Tier 1 (native app shortcut) → Tier 2 (`AXUIElement` with `AXManualAccessibility=true` + cursor-restoring click fallback).
  - Pure-Go `NSWorkspace` + `proc_listallpids` zero-fork automation (`FrontmostApp ~3.5 µs` / >4,000× vs subprocess) and `cmd/real-check` diagnostics.
- **9 Built-in AI Assistants, Custom Profiles & Config Backup (`internal/targets`, `internal/engine`, `internal/config`)**:
  - Built-in support for **Antigravity**, **Codex** (`ChatGPT.app`), **Claude Desktop**, **T3 Code** (with zero-subprocess cached SQLite + WAL status probe), **Claude Code (CLI)** (Alacritty / WezTerm / Kitty / iTerm2 / Terminal / Ghostty / Warp / Tabby with `RequireProcess` guard), **Cursor**, **Windsurf**, **Zed**, and **OpenCode**.
  - Single-pass bulk `PollOnce()`, sticky **Auto-Follow Active App** + **Locked Target** routing, zero-code Custom Profile CRUD, and atomic **Config Export / Import** bundles with pre-write validation.
  - Local loopback Hook Receiver (`127.0.0.1:17865`) and safe, idempotent 1-click Hook Installers (with `.bak` backups) for Antigravity, Codex, Claude Code, and Cursor.
- **Restrained Modern UI, Animations, Testing & CI/CD (`frontend/`, `internal/app/`, `scripts/`, `.github/workflows/`)**:
  - Apple / Raycast-inspired Vue 3 + Tailwind CSS v4 studio UI with **Light / Dark / System** themes, dynamic context-aware keycaps (`Approve` / `Reject` / `Stop`), spring micro-animations with `reducedMotion` / `prefers-reduced-motion` support, 3-step readiness card, One-Click System Self-Check, Reset Layer Defaults, and zero-waste dirty-checked SSE broadcasts.
  - Full test pyramid: Go unit tests, benchmarks, 10,000-event leak-free soak tests, frontend unit tests, committed full-stack Playwright/CDP E2E suite (`make test-e2e`), `ubuntu-latest` CI (`ci.yml`), and `macos-15-intel` dual-arch (`arm64` & `amd64`) GitHub Release packaging (`release.yml`).

//go:build !darwin

package macos

type noopHUDBackend struct{}

// newPlatformHUDBackend 在非 macOS 平台上返回空操作悬浮窗后端。
func newPlatformHUDBackend() hudBackend {
	return noopHUDBackend{}
}

// show 在非 macOS 平台上不执行任何操作并返回 false。
func (noopHUDBackend) show(HUDPayload, uint64) bool { return false }

// fadeOut 在非 macOS 平台上为空操作。
func (noopHUDBackend) fadeOut(uint64) {}

// hide 在非 macOS 平台上为空操作。
func (noopHUDBackend) hide(uint64) {}

// verifyPlatformHUDRuntime 在非 macOS 平台上返回未就绪状态。
func verifyPlatformHUDRuntime() (ready bool, screens []HUDScreenInfo, canKey bool, canMain bool) {
	return false, nil, false, false
}

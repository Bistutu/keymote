//go:build !darwin

package macos

// InspectAudioInputs 在非 macOS 平台上返回空的音频输入设备汇总。
func (u *unsupportedExecutor) InspectAudioInputs() AudioInputSummary {
	return AudioInputSummary{}
}

// StartAU05AudioWarmup 在非 macOS 平台上为空操作并返回未激活状态。
func (u *unsupportedExecutor) StartAU05AudioWarmup() (bool, error) {
	return false, nil
}

// StopAU05AudioWarmup 在非 macOS 平台上为空操作。
func (u *unsupportedExecutor) StopAU05AudioWarmup() {}

// IsAU05AudioWarmupActive 在非 macOS 平台上始终返回 false。
func (u *unsupportedExecutor) IsAU05AudioWarmupActive() bool {
	return false
}

// SetDefaultAudioInputToAU05 在非 macOS 平台上返回不支持该平台的错误。
func (u *unsupportedExecutor) SetDefaultAudioInputToAU05() (string, error) {
	return "", ErrUnsupportedPlatform
}

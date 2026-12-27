//go:build darwin

package macos

import (
	"fmt"
	"structs"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

var (
	kAudioObjectSystemObject uint32 = 1

	kAudioObjectPropertyScopeGlobal = fourCC('g', 'l', 'o', 'b')
	kAudioDevicePropertyScopeInput  = fourCC('i', 'n', 'p', 't')
	kAudioObjectPropertyElementMain = uint32(0)

	kAudioHardwarePropertyDefaultInputDevice = fourCC('d', 'I', 'n', ' ')
	kAudioHardwarePropertyDevices            = fourCC('d', 'e', 'v', '#')
	kAudioDevicePropertyStreams              = fourCC('s', 't', 'm', '#')
	kAudioDevicePropertyDeviceNameCFString   = fourCC('l', 'n', 'a', 'm')
	kAudioDevicePropertyTransportType        = fourCC('t', 'r', 'a', 'n')
)

type audioObjectPropertyAddress struct {
	_        structs.HostLayout
	Selector uint32
	Scope    uint32
	Element  uint32
}

type coreAudioAPIs struct {
	initOnce         sync.Once
	ready            bool
	ioProcReady      bool
	getPropDataSize  func(objectID uint32, addr *audioObjectPropertyAddress, qualSize uint32, qualData unsafe.Pointer, outSize *uint32) int32
	getPropData      func(objectID uint32, addr *audioObjectPropertyAddress, qualSize uint32, qualData unsafe.Pointer, ioSize *uint32, outData unsafe.Pointer) int32
	setPropData      func(objectID uint32, addr *audioObjectPropertyAddress, qualSize uint32, qualData unsafe.Pointer, dataSize uint32, data unsafe.Pointer) int32
	createIOProcID   func(deviceID uint32, proc uintptr, clientData uintptr, outProcID *uintptr) int32
	destroyIOProcID  func(deviceID uint32, ioProcID uintptr) int32
	audioDeviceStart func(deviceID uint32, procID uintptr) int32
	audioDeviceStop  func(deviceID uint32, procID uintptr) int32
}

var (
	coreAudioLib coreAudioAPIs

	audioWarmupCallbackOnce sync.Once
	audioWarmupCallbackPtr  uintptr
	audioWarmupMu           sync.Mutex
	audioWarmupActive       bool
	audioWarmupDeviceID     uint32
	audioWarmupProcID       uintptr
)

// load 按需一次性加载 CoreAudio 框架，绑定只读查询符号及可选的无录音 IOProc 预热符号。
func (c *coreAudioAPIs) load() bool {
	// Step 1: 在 sync.Once 内打开 CoreAudio 框架并注册必需的只读属性查询符号。
	c.initOnce.Do(func() {
		lib, err := purego.Dlopen("/System/Library/Frameworks/CoreAudio.framework/CoreAudio", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		if _, err := purego.Dlsym(lib, "AudioObjectGetPropertyDataSize"); err != nil {
			return
		}
		if _, err := purego.Dlsym(lib, "AudioObjectGetPropertyData"); err != nil {
			return
		}
		purego.RegisterLibFunc(&c.getPropDataSize, lib, "AudioObjectGetPropertyDataSize")
		purego.RegisterLibFunc(&c.getPropData, lib, "AudioObjectGetPropertyData")
		c.ready = true

		// Step 2: 尽最大努力绑定可选的默认输入切换与 IOProc 符号，缺失时不影响只读设备枚举。
		if _, err := purego.Dlsym(lib, "AudioObjectSetPropertyData"); err == nil {
			purego.RegisterLibFunc(&c.setPropData, lib, "AudioObjectSetPropertyData")
		}
		c.loadOptionalIOProcSymbols(lib)
	})
	return c.ready
}

// loadOptionalIOProcSymbols 按需探测并绑定 CoreAudio IOProc 启停符号。
func (c *coreAudioAPIs) loadOptionalIOProcSymbols(lib uintptr) {
	// Step 1: 逐一检查 4 个 IOProc 导出符号，全部存在时才启用预热能力。
	syms := []string{
		"AudioDeviceCreateIOProcID",
		"AudioDeviceDestroyIOProcID",
		"AudioDeviceStart",
		"AudioDeviceStop",
	}
	for _, s := range syms {
		if _, err := purego.Dlsym(lib, s); err != nil {
			return
		}
	}
	purego.RegisterLibFunc(&c.createIOProcID, lib, "AudioDeviceCreateIOProcID")
	purego.RegisterLibFunc(&c.destroyIOProcID, lib, "AudioDeviceDestroyIOProcID")
	purego.RegisterLibFunc(&c.audioDeviceStart, lib, "AudioDeviceStart")
	purego.RegisterLibFunc(&c.audioDeviceStop, lib, "AudioDeviceStop")
	c.ioProcReady = true
}

// getAudioWarmupIOProc 创建并缓存进程级唯一空 AudioDeviceIOProc 回调（零读取、零录音、零分配）。
func getAudioWarmupIOProc() uintptr {
	audioWarmupCallbackOnce.Do(func() {
		audioWarmupCallbackPtr = purego.NewCallback(func(device uint32, now, inputData, inputTime, outputData, outputTime, clientData uintptr) int32 {
			return 0
		})
	})
	return audioWarmupCallbackPtr
}

// queryDefaultAudioInputDeviceID 查询系统当前默认音频输入设备 ID，无可用设备时返回 0。
func queryDefaultAudioInputDeviceID() uint32 {
	// Step 1: 查询 kAudioHardwarePropertyDefaultInputDevice 属性并校验返回字节大小。
	addr := audioObjectPropertyAddress{
		Selector: kAudioHardwarePropertyDefaultInputDevice,
		Scope:    kAudioObjectPropertyScopeGlobal,
		Element:  kAudioObjectPropertyElementMain,
	}
	var devID uint32
	size := uint32(unsafe.Sizeof(devID))
	if coreAudioLib.getPropData(kAudioObjectSystemObject, &addr, 0, nil, &size, unsafe.Pointer(&devID)) != 0 {
		return 0
	}
	if size < uint32(unsafe.Sizeof(devID)) {
		return 0
	}
	return devID
}

// queryAudioDeviceIDs 枚举系统全部音频设备 ID，空系统或查询失败时安全返回 nil。
func queryAudioDeviceIDs() []uint32 {
	// Step 1: 先获取属性字节大小并计算设备数量。
	addr := audioObjectPropertyAddress{
		Selector: kAudioHardwarePropertyDevices,
		Scope:    kAudioObjectPropertyScopeGlobal,
		Element:  kAudioObjectPropertyElementMain,
	}
	var size uint32
	if coreAudioLib.getPropDataSize(kAudioObjectSystemObject, &addr, 0, nil, &size) != 0 || size == 0 {
		return nil
	}
	elemSize := uint32(unsafe.Sizeof(uint32(0)))
	count := size / elemSize
	if count == 0 {
		return nil
	}

	// Step 2: 分配缓冲区并读取全部设备 ID 列表。
	ids := make([]uint32, count)
	if coreAudioLib.getPropData(kAudioObjectSystemObject, &addr, 0, nil, &size, unsafe.Pointer(&ids[0])) != 0 {
		return nil
	}
	actual := int(size / elemSize)
	if actual > len(ids) {
		actual = len(ids)
	}
	return ids[:actual]
}

// audioDeviceHasInputStreams 判断指定音频设备是否具备至少一个输入流。
func audioDeviceHasInputStreams(deviceID uint32) bool {
	addr := audioObjectPropertyAddress{
		Selector: kAudioDevicePropertyStreams,
		Scope:    kAudioDevicePropertyScopeInput,
		Element:  kAudioObjectPropertyElementMain,
	}
	var size uint32
	return coreAudioLib.getPropDataSize(deviceID, &addr, 0, nil, &size) == 0 && size > 0
}

// queryAudioDeviceName 读取音频设备的本地化 CFString 名称并及时释放引用。
func queryAudioDeviceName(deviceID uint32) string {
	// Step 1: 读取 kAudioDevicePropertyDeviceNameCFString 并通过 CFRelease 归还引用。
	addr := audioObjectPropertyAddress{
		Selector: kAudioDevicePropertyDeviceNameCFString,
		Scope:    kAudioObjectPropertyScopeGlobal,
		Element:  kAudioObjectPropertyElementMain,
	}
	var nameRef uintptr
	size := uint32(unsafe.Sizeof(nameRef))
	if coreAudioLib.getPropData(deviceID, &addr, 0, nil, &size, unsafe.Pointer(&nameRef)) != 0 || nameRef == 0 {
		return fmt.Sprintf("Audio Input %d", deviceID)
	}
	defer darwinLib.cfRelease(nameRef)
	if size < uint32(unsafe.Sizeof(nameRef)) {
		return fmt.Sprintf("Audio Input %d", deviceID)
	}
	if name, ok := darwinLib.goStr(nameRef); ok && name != "" {
		return name
	}
	return fmt.Sprintf("Audio Input %d", deviceID)
}

// queryAudioDeviceTransport 读取音频设备的传输类型并映射为统一分类字符串。
func queryAudioDeviceTransport(deviceID uint32) string {
	// Step 1: 查询 kAudioDevicePropertyTransportType 四字符码并转换分类。
	addr := audioObjectPropertyAddress{
		Selector: kAudioDevicePropertyTransportType,
		Scope:    kAudioObjectPropertyScopeGlobal,
		Element:  kAudioObjectPropertyElementMain,
	}
	var transport uint32
	size := uint32(unsafe.Sizeof(transport))
	if coreAudioLib.getPropData(deviceID, &addr, 0, nil, &size, unsafe.Pointer(&transport)) != 0 {
		return "other"
	}
	if size < uint32(unsafe.Sizeof(transport)) {
		return "other"
	}
	return mapAudioTransportType(transport)
}

// findAU05USBInputDeviceID 查找 Ulanzi AU05 2.4GHz USB 接收器输入设备 ID（存在多个时优先默认输入设备）。
func findAU05USBInputDeviceID() uint32 {
	// Step 1: 枚举所有含输入流的音频设备并匹配 AU05 USB 接收器。
	defaultID := queryDefaultAudioInputDeviceID()
	deviceIDs := queryAudioDeviceIDs()
	var fallbackID uint32
	for _, devID := range deviceIDs {
		if devID == 0 || !audioDeviceHasInputStreams(devID) {
			continue
		}
		dev := AudioInputDevice{
			Name:      queryAudioDeviceName(devID),
			Transport: queryAudioDeviceTransport(devID),
		}
		if !IsAU05AudioInput(dev) {
			continue
		}
		if defaultID != 0 && devID == defaultID {
			return devID
		}
		if fallbackID == 0 {
			fallbackID = devID
		}
	}
	return fallbackID
}

// stopAudioWarmupLocked 在持有 audioWarmupMu 时停止并销毁当前活动的无录音 IOProc。
func stopAudioWarmupLocked() {
	// Step 1: 读取并清空全局预热状态，再按顺序停止与销毁 IOProc。
	if !audioWarmupActive {
		audioWarmupDeviceID = 0
		audioWarmupProcID = 0
		return
	}
	devID := audioWarmupDeviceID
	procID := audioWarmupProcID
	audioWarmupActive = false
	audioWarmupDeviceID = 0
	audioWarmupProcID = 0
	if coreAudioLib.ioProcReady && devID != 0 && procID != 0 {
		_ = coreAudioLib.audioDeviceStop(devID, procID)
		_ = coreAudioLib.destroyIOProcID(devID, procID)
	}
}

// InspectAudioInputs 通过纯 Go CoreAudio 只读枚举系统音频输入设备及默认麦克风状态。
func (e *DarwinExecutor) InspectAudioInputs() AudioInputSummary {
	// Step 1: 确保 CoreFoundation（释放 CFString）与 CoreAudio 符号就绪。
	if err := darwinLib.load(); err != nil {
		return AudioInputSummary{}
	}
	if !coreAudioLib.load() {
		return AudioInputSummary{}
	}

	// Step 2: 查询默认输入设备与全部设备列表，仅保留含输入流的设备。
	defaultID := queryDefaultAudioInputDeviceID()
	deviceIDs := queryAudioDeviceIDs()
	if len(deviceIDs) == 0 {
		return AudioInputSummary{}
	}
	var summary AudioInputSummary
	for _, devID := range deviceIDs {
		if devID == 0 || !audioDeviceHasInputStreams(devID) {
			continue
		}
		dev := AudioInputDevice{
			Name:      queryAudioDeviceName(devID),
			Transport: queryAudioDeviceTransport(devID),
			IsDefault: defaultID != 0 && devID == defaultID,
		}
		summary.Devices = append(summary.Devices, dev)
		if dev.IsDefault {
			cp := dev
			summary.DefaultDevice = &cp
		}
	}
	summary.HasInput = len(summary.Devices) > 0
	return summary
}

// StartAU05AudioWarmup 在 AU05 2.4GHz USB 接收器音频设备上启动幂等无录音 IOProc 预热。
func (e *DarwinExecutor) StartAU05AudioWarmup() (bool, error) {
	// Step 1: 校验框架与可选 IOProc 符号可用性。
	if err := darwinLib.load(); err != nil {
		return false, err
	}
	if !coreAudioLib.load() || !coreAudioLib.ioProcReady {
		return false, nil
	}

	// Step 2: 锁内匹配 AU05 设备，若同设备已预热则直接返回，若切换设备则先停止旧 IOProc。
	audioWarmupMu.Lock()
	defer audioWarmupMu.Unlock()
	devID := findAU05USBInputDeviceID()
	if devID == 0 {
		stopAudioWarmupLocked()
		return false, nil
	}
	if audioWarmupActive && audioWarmupDeviceID == devID {
		return true, nil
	}
	if audioWarmupActive {
		stopAudioWarmupLocked()
	}

	// Step 3: 创建并启动空 AudioDeviceIOProc，启动失败时立即销毁句柄避免泄漏。
	var procID uintptr
	if status := coreAudioLib.createIOProcID(devID, getAudioWarmupIOProc(), 0, &procID); status != 0 || procID == 0 {
		return false, fmt.Errorf("AudioDeviceCreateIOProcID(%d) failed with OSStatus %d", devID, status)
	}
	if status := coreAudioLib.audioDeviceStart(devID, procID); status != 0 {
		_ = coreAudioLib.destroyIOProcID(devID, procID)
		return false, fmt.Errorf("AudioDeviceStart(%d) failed with OSStatus %d", devID, status)
	}
	audioWarmupActive = true
	audioWarmupDeviceID = devID
	audioWarmupProcID = procID
	return true, nil
}

// StopAU05AudioWarmup 幂等停止并销毁当前活动的 AU05 音频通道预热 IOProc。
func (e *DarwinExecutor) StopAU05AudioWarmup() {
	audioWarmupMu.Lock()
	stopAudioWarmupLocked()
	audioWarmupMu.Unlock()
}

// IsAU05AudioWarmupActive 返回当前是否正在运行 AU05 音频通道预热 IOProc。
func (e *DarwinExecutor) IsAU05AudioWarmupActive() bool {
	audioWarmupMu.Lock()
	active := audioWarmupActive
	audioWarmupMu.Unlock()
	return active
}

// SetDefaultAudioInputToAU05 通过 CoreAudio HAL 将系统默认音频输入设备切换为 AU05 USB 接收器（零麦克风 TCC 权限）。
func (e *DarwinExecutor) SetDefaultAudioInputToAU05() (string, error) {
	// Step 1: 校验框架与 AudioObjectSetPropertyData 可用性。
	if err := darwinLib.load(); err != nil {
		return "", err
	}
	if !coreAudioLib.load() || coreAudioLib.setPropData == nil {
		return "", fmt.Errorf("AudioObjectSetPropertyData unavailable")
	}

	// Step 2: 定位 AU05 2.4GHz USB 输入设备 ID 并写入系统默认输入属性。
	devID := findAU05USBInputDeviceID()
	if devID == 0 {
		return "", ErrAudioInputNotFound
	}
	addr := audioObjectPropertyAddress{
		Selector: kAudioHardwarePropertyDefaultInputDevice,
		Scope:    kAudioObjectPropertyScopeGlobal,
		Element:  kAudioObjectPropertyElementMain,
	}
	size := uint32(unsafe.Sizeof(devID))
	if status := coreAudioLib.setPropData(kAudioObjectSystemObject, &addr, 0, nil, size, unsafe.Pointer(&devID)); status != 0 {
		return "", fmt.Errorf("AudioObjectSetPropertyData(defaultInput=%d) failed with OSStatus %d", devID, status)
	}
	return queryAudioDeviceName(devID), nil
}

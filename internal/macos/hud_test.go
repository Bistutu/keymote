package macos

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func almostEqual(a, b float64) bool {
	return math.Abs(a-b) < 1e-6
}

func TestSelectHUDScreen(t *testing.T) {
	// Setup:
	// 0: Secondary portrait display on the left:  [-1080, 0) x [-200, 1720)
	// 1: Primary MacBook Pro notched display:     [0, 1512)  x [0, 982)
	// 2: Secondary external landscape on right:   [1512, 4072) x [0, 1440)
	screens := []HUDScreenInfo{
		{
			Frame:        HUDRect{X: -1080, Y: -200, W: 1080, H: 1920},
			VisibleFrame: HUDRect{X: -1080, Y: -200, W: 1080, H: 1895},
			TopSafeInset: 0,
			IsPrimary:    false,
		},
		{
			Frame:        HUDRect{X: 0, Y: 0, W: 1512, H: 982},
			VisibleFrame: HUDRect{X: 0, Y: 70, W: 1512, H: 874},
			TopSafeInset: 32,
			IsPrimary:    true,
		},
		{
			Frame:        HUDRect{X: 1512, Y: 0, W: 2560, H: 1440},
			VisibleFrame: HUDRect{X: 1512, Y: 0, W: 2560, H: 1415},
			TopSafeInset: 0,
			IsPrimary:    false,
		},
	}

	t.Run("empty screens returns -1", func(t *testing.T) {
		if got := SelectHUDScreen(nil, &HUDPoint{10, 10}, &HUDPoint{10, 10}); got != -1 {
			t.Fatalf("SelectHUDScreen(nil) = %d, want -1", got)
		}
	})

	t.Run("frontWinCenter on portrait secondary beats mouse on primary", func(t *testing.T) {
		winCenter := &HUDPoint{X: -540, Y: 800}
		mouse := &HUDPoint{X: 700, Y: 500}
		if got := SelectHUDScreen(screens, winCenter, mouse); got != 0 {
			t.Fatalf("SelectHUDScreen = %d, want 0 (portrait secondary)", got)
		}
	})

	t.Run("frontWinCenter on right external beats mouse on primary", func(t *testing.T) {
		winCenter := &HUDPoint{X: 2500, Y: 720}
		mouse := &HUDPoint{X: 200, Y: 200}
		if got := SelectHUDScreen(screens, winCenter, mouse); got != 2 {
			t.Fatalf("SelectHUDScreen = %d, want 2 (right external)", got)
		}
	})

	t.Run("shared vertical edge resolves unambiguously to right screen", func(t *testing.T) {
		// X == 0 is the boundary between screen 0 [-1080, 0) and screen 1 [0, 1512).
		pt := &HUDPoint{X: 0, Y: 500}
		if got := SelectHUDScreen(screens, pt, nil); got != 1 {
			t.Fatalf("SelectHUDScreen at shared edge X=0 -> %d, want 1", got)
		}
		// X == 1512 is the boundary between screen 1 [0, 1512) and screen 2 [1512, 4072).
		pt2 := &HUDPoint{X: 1512, Y: 500}
		if got := SelectHUDScreen(screens, pt2, nil); got != 2 {
			t.Fatalf("SelectHUDScreen at shared edge X=1512 -> %d, want 2", got)
		}
	})

	t.Run("outer rightmost edge falls back to inclusive match", func(t *testing.T) {
		pt := &HUDPoint{X: 4072, Y: 1440}
		if got := SelectHUDScreen(screens, nil, pt); got != 2 {
			t.Fatalf("SelectHUDScreen at outer edge -> %d, want 2", got)
		}
	})

	t.Run("fallback to mouseLoc when frontWinCenter is nil or outside", func(t *testing.T) {
		mouse := &HUDPoint{X: -300, Y: 100}
		if got := SelectHUDScreen(screens, nil, mouse); got != 0 {
			t.Fatalf("SelectHUDScreen(nil win, mouse on 0) = %d, want 0", got)
		}
		outsideWin := &HUDPoint{X: 99999, Y: 99999}
		if got := SelectHUDScreen(screens, outsideWin, mouse); got != 0 {
			t.Fatalf("SelectHUDScreen(outside win, mouse on 0) = %d, want 0", got)
		}
	})

	t.Run("fallback to primary screen when both points nil or outside", func(t *testing.T) {
		if got := SelectHUDScreen(screens, nil, nil); got != 1 {
			t.Fatalf("SelectHUDScreen(nil, nil) = %d, want 1 (IsPrimary)", got)
		}
		outside := &HUDPoint{X: -9999, Y: -9999}
		if got := SelectHUDScreen(screens, outside, outside); got != 1 {
			t.Fatalf("SelectHUDScreen(outside, outside) = %d, want 1 (IsPrimary)", got)
		}
	})

	t.Run("fallback to index 0 when no screen marked IsPrimary", func(t *testing.T) {
		noPrimary := []HUDScreenInfo{
			{Frame: HUDRect{X: 0, Y: 0, W: 1920, H: 1080}},
			{Frame: HUDRect{X: 1920, Y: 0, W: 1920, H: 1080}},
		}
		if got := SelectHUDScreen(noPrimary, nil, nil); got != 0 {
			t.Fatalf("SelectHUDScreen(no primary) = %d, want 0", got)
		}
	})
}

func TestComputeHUDLayout(t *testing.T) {
	notchedMBP := HUDScreenInfo{
		Frame:        HUDRect{X: 0, Y: 0, W: 1512, H: 982},
		VisibleFrame: HUDRect{X: 0, Y: 70, W: 1512, H: 874},
		TopSafeInset: 32,
		IsPrimary:    true,
	}
	external4K := HUDScreenInfo{
		Frame:        HUDRect{X: 1512, Y: 0, W: 2560, H: 1440},
		VisibleFrame: HUDRect{X: 1512, Y: 48, W: 2560, H: 1367},
		TopSafeInset: 0,
		IsPrimary:    false,
	}
	portraitDisplay := HUDScreenInfo{
		Frame:        HUDRect{X: -1080, Y: -200, W: 1080, H: 1920},
		VisibleFrame: HUDRect{X: -1080, Y: -200, W: 1080, H: 1895},
		TopSafeInset: 0,
		IsPrimary:    false,
	}

	t.Run("notch position on notched display fuses Dynamic Island to top", func(t *testing.T) {
		for _, pos := range []HUDPosition{HUDPositionNotch, ""} {
			got := ComputeHUDLayout(notchedMBP, pos, 300, 48)
			if !got.NotchFused {
				t.Fatalf("pos=%q: NotchFused = false, want true", pos)
			}
			wantInset := 36.0 // TopSafeInset (32) + 4
			if !almostEqual(got.ContentTopInset, wantInset) {
				t.Errorf("pos=%q: ContentTopInset = %v, want %v", pos, got.ContentTopInset, wantInset)
			}
			wantH := 48.0 + wantInset
			wantX := (1512.0 - 300.0) / 2.0
			wantY := 982.0 - wantH
			if !almostEqual(got.Frame.X, wantX) || !almostEqual(got.Frame.Y, wantY) ||
				!almostEqual(got.Frame.W, 300) || !almostEqual(got.Frame.H, wantH) {
				t.Errorf("pos=%q: Frame = %+v, want {X:%v Y:%v W:300 H:%v}", pos, got.Frame, wantX, wantY, wantH)
			}
			if !almostEqual(got.Frame.Y+got.Frame.H, notchedMBP.Frame.Y+notchedMBP.Frame.H) {
				t.Errorf("Dynamic Island top edge (%v) must flush-align with screen top (%v)",
					got.Frame.Y+got.Frame.H, notchedMBP.Frame.Y+notchedMBP.Frame.H)
			}
			if !almostEqual(got.CornerRadius, 22) {
				t.Errorf("pos=%q: CornerRadius = %v, want 22", pos, got.CornerRadius)
			}
		}
	})

	t.Run("notch position on non-notched display degrades cleanly to top capsule", func(t *testing.T) {
		got := ComputeHUDLayout(external4K, HUDPositionNotch, 320, 44)
		if got.NotchFused {
			t.Fatalf("NotchFused = true on non-notched screen, want false")
		}
		if got.ContentTopInset != 0 {
			t.Errorf("ContentTopInset = %v, want 0", got.ContentTopInset)
		}
		if !almostEqual(got.CornerRadius, 18) {
			t.Errorf("CornerRadius = %v, want 18", got.CornerRadius)
		}
		wantX := 1512.0 + (2560.0-320.0)/2.0
		wantY := 48.0 + 1367.0 - 44.0 - 14.0
		if !almostEqual(got.Frame.X, wantX) || !almostEqual(got.Frame.Y, wantY) ||
			!almostEqual(got.Frame.W, 320) || !almostEqual(got.Frame.H, 44) {
			t.Errorf("Frame = %+v, want {X:%v Y:%v W:320 H:44}", got.Frame, wantX, wantY)
		}
	})

	t.Run("explicit top position on notched display stays floating below menu bar", func(t *testing.T) {
		got := ComputeHUDLayout(notchedMBP, HUDPositionTop, 280, 44)
		if got.NotchFused {
			t.Fatalf("HUDPositionTop should not fuse to notch")
		}
		if got.ContentTopInset != 0 {
			t.Errorf("ContentTopInset = %v, want 0", got.ContentTopInset)
		}
		wantX := (1512.0 - 280.0) / 2.0
		wantY := 70.0 + 874.0 - 44.0 - 14.0
		if !almostEqual(got.Frame.X, wantX) || !almostEqual(got.Frame.Y, wantY) {
			t.Errorf("Frame = %+v, want X=%v Y=%v", got.Frame, wantX, wantY)
		}
		if !almostEqual(got.CornerRadius, 18) {
			t.Errorf("CornerRadius = %v, want 18", got.CornerRadius)
		}
	})

	t.Run("bottom position centers on VisibleFrame at +72pt", func(t *testing.T) {
		got := ComputeHUDLayout(notchedMBP, HUDPositionBottom, 300, 56)
		if got.NotchFused || got.ContentTopInset != 0 || !almostEqual(got.CornerRadius, 18) {
			t.Fatalf("unexpected bottom style: %+v", got)
		}
		wantX := (1512.0 - 300.0) / 2.0
		wantY := 70.0 + 72.0
		if !almostEqual(got.Frame.X, wantX) || !almostEqual(got.Frame.Y, wantY) ||
			!almostEqual(got.Frame.W, 300) || !almostEqual(got.Frame.H, 56) {
			t.Errorf("Frame = %+v, want {X:%v Y:%v W:300 H:56}", got.Frame, wantX, wantY)
		}
	})

	t.Run("bottom position clamps inside short VisibleFrame", func(t *testing.T) {
		shortScreen := HUDScreenInfo{
			Frame:        HUDRect{X: 0, Y: 0, W: 800, H: 100},
			VisibleFrame: HUDRect{X: 0, Y: 10, W: 800, H: 90},
		}
		got := ComputeHUDLayout(shortScreen, HUDPositionBottom, 260, 50)
		// 10 + 72 + 50 = 132 > 100, so clamped to 10 + 90 - 50 = 50.
		if !almostEqual(got.Frame.Y, 50) {
			t.Errorf("clamped bottom Frame.Y = %v, want 50", got.Frame.Y)
		}
	})

	t.Run("portrait and narrow displays clamp width safely without overflowing", func(t *testing.T) {
		// Portrait 1080w with huge desiredW=1200 -> 1080 - 32 = 1048.
		got := ComputeHUDLayout(portraitDisplay, HUDPositionTop, 1200, 44)
		if !almostEqual(got.Frame.W, 1048) {
			t.Errorf("portrait clamped W = %v, want 1048", got.Frame.W)
		}
		if got.Frame.X < portraitDisplay.VisibleFrame.X ||
			got.Frame.X+got.Frame.W > portraitDisplay.VisibleFrame.X+portraitDisplay.VisibleFrame.W {
			t.Errorf("portrait HUD overflows VisibleFrame: frame=%+v vis=%+v", got.Frame, portraitDisplay.VisibleFrame)
		}

		// Narrow 220w display -> maxW = 188 (>= 180).
		narrow := HUDScreenInfo{
			Frame:        HUDRect{X: 0, Y: 0, W: 220, H: 600},
			VisibleFrame: HUDRect{X: 0, Y: 0, W: 220, H: 575},
		}
		gotNarrow := ComputeHUDLayout(narrow, HUDPositionTop, 360, 44)
		if !almostEqual(gotNarrow.Frame.W, 188) {
			t.Errorf("narrow 220w clamped W = %v, want 188", gotNarrow.Frame.W)
		}

		// Ultra-narrow 200w display -> maxW = 168 (< 180, never overflows VisibleFrame.W - 32).
		ultraNarrow := HUDScreenInfo{
			Frame:        HUDRect{X: 0, Y: 0, W: 200, H: 600},
			VisibleFrame: HUDRect{X: 0, Y: 0, W: 200, H: 575},
		}
		gotUltra := ComputeHUDLayout(ultraNarrow, HUDPositionTop, 360, 44)
		if !almostEqual(gotUltra.Frame.W, 168) {
			t.Errorf("ultra-narrow 200w clamped W = %v, want 168", gotUltra.Frame.W)
		}

		// Small desiredW=100 on wide screen -> floored to 180.
		gotMin := ComputeHUDLayout(external4K, HUDPositionTop, 100, 44)
		if !almostEqual(gotMin.Frame.W, 180) {
			t.Errorf("small desiredW floored W = %v, want 180", gotMin.Frame.W)
		}
	})
}

func TestCGPointToAppKit(t *testing.T) {
	const primaryH = 982.0
	cases := []struct {
		name string
		cg   HUDPoint
		want HUDPoint
	}{
		{"primary center", HUDPoint{756, 491}, HUDPoint{756, 491}},
		{"primary top-left", HUDPoint{0, 0}, HUDPoint{0, 982}},
		{"upper external screen (negative cgY)", HUDPoint{500, -540}, HUDPoint{500, 1522}},
		{"lower external screen (cgY > primaryH)", HUDPoint{500, 1200}, HUDPoint{500, -218}},
		{"left portrait screen", HUDPoint{-540, 300}, HUDPoint{-540, 682}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := cgPointToAppKit(tc.cg, primaryH)
			if !almostEqual(got.X, tc.want.X) || !almostEqual(got.Y, tc.want.Y) {
				t.Errorf("cgPointToAppKit(%+v, %v) = %+v, want %+v", tc.cg, primaryH, got, tc.want)
			}
		})
	}
}

func TestParseHUDAccentHex(t *testing.T) {
	r, g, b, ok := parseHUDAccentHex("#FF8C1A")
	if !ok || !almostEqual(r, 1.0) || !almostEqual(g, 140.0/255.0) || !almostEqual(b, 26.0/255.0) {
		t.Fatalf("parseHUDAccentHex(#FF8C1A) = (%v,%v,%v,%v)", r, g, b, ok)
	}
	r, g, b, ok = parseHUDAccentHex("0af")
	if !ok || !almostEqual(r, 0) || !almostEqual(g, 0xAA/255.0) || !almostEqual(b, 1.0) {
		t.Fatalf("parseHUDAccentHex(0af) = (%v,%v,%v,%v)", r, g, b, ok)
	}
	r, g, b, ok = parseHUDAccentHex("invalid")
	if ok || !almostEqual(r, defaultHUDAccentR) || !almostEqual(g, defaultHUDAccentG) || !almostEqual(b, defaultHUDAccentB) {
		t.Fatalf("parseHUDAccentHex(invalid) should fallback to Keymote amber, got (%v,%v,%v,%v)", r, g, b, ok)
	}
}

func TestHUDStepDots(t *testing.T) {
	cases := []struct {
		idx, count int
		wantCount  int
		wantActive int
	}{
		{0, 0, 0, -1},
		{0, 1, 0, -1},
		{1, 3, 3, 1},
		{-2, 4, 4, 0},
		{99, 4, 4, 3},
		{0, 12, 8, 0},
		{11, 12, 8, 7},
		{6, 12, 8, 4},
	}
	for _, tc := range cases {
		gotC, gotA := hudStepDots(tc.idx, tc.count)
		if gotC != tc.wantCount || gotA != tc.wantActive {
			t.Errorf("hudStepDots(%d,%d) = (%d,%d), want (%d,%d)",
				tc.idx, tc.count, gotC, gotA, tc.wantCount, tc.wantActive)
		}
	}
}

func TestComputeHUDPreferredSize(t *testing.T) {
	wSingle, hSingle := computeHUDPreferredSize(HUDPayload{Title: "Chrome"}, false)
	if hSingle != 44 || wSingle < 210 {
		t.Errorf("single line size = (%v, %v), want w>=210, h=44", wSingle, hSingle)
	}
	wSub, hSub := computeHUDPreferredSize(HUDPayload{
		Title:     "切换到 VS Code",
		Subtitle:  "工作区 2 · 代码编辑",
		Badge:     "2/4",
		StepIndex: 1,
		StepCount: 4,
	}, true)
	if hSub != 56 || wSub < 260 || wSub > 460 {
		t.Errorf("notched two-line size = (%v, %v), want w in [260,460], h=56", wSub, hSub)
	}
}

type fakeHUDBackend struct {
	mu           sync.Mutex
	showCalls    []HUDPayload
	showGens     []uint64
	fadeOutGens  []uint64
	hideGens     []uint64
	showResult   bool
	onShow       func(HUDPayload, uint64)
	fadeOutCh    chan uint64
	hideCh       chan uint64
}

func newFakeHUDBackend() *fakeHUDBackend {
	return &fakeHUDBackend{
		showResult: true,
		fadeOutCh:  make(chan uint64, 32),
		hideCh:     make(chan uint64, 32),
	}
}

func (f *fakeHUDBackend) show(p HUDPayload, gen uint64) bool {
	f.mu.Lock()
	f.showCalls = append(f.showCalls, p)
	f.showGens = append(f.showGens, gen)
	cb := f.onShow
	res := f.showResult
	f.mu.Unlock()
	if cb != nil {
		cb(p, gen)
	}
	return res
}

func (f *fakeHUDBackend) fadeOut(gen uint64) {
	f.mu.Lock()
	f.fadeOutGens = append(f.fadeOutGens, gen)
	f.mu.Unlock()
	select {
	case f.fadeOutCh <- gen:
	default:
	}
}

func (f *fakeHUDBackend) hide(gen uint64) {
	f.mu.Lock()
	f.hideGens = append(f.hideGens, gen)
	f.mu.Unlock()
	select {
	case f.hideCh <- gen:
	default:
	}
}

func TestHUDControllerHeadlessShortCircuit(t *testing.T) {
	prevHeadless := IsHeadlessMode()
	SetHeadlessMode(true)
	defer SetHeadlessMode(prevHeadless)

	fake := newFakeHUDBackend()
	ctrl := newHUDController(fake)

	if ok := ctrl.Show(HUDPayload{Title: "Should not show"}); ok {
		t.Fatalf("ctrl.Show returned true in headless mode, want false")
	}
	ctrl.Hide()

	// Also verify exported ShowHUD / HideHUD directly in headless mode.
	if ok := ShowHUD(HUDPayload{Title: "Headless"}); ok {
		t.Fatalf("ShowHUD returned true in headless mode, want false")
	}
	HideHUD()

	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.showCalls) != 0 || len(fake.hideGens) != 0 {
		t.Fatalf("backend should never be called in headless mode: shows=%d hides=%d",
			len(fake.showCalls), len(fake.hideGens))
	}
}

func TestHUDControllerLifecycleAndGenerationGuard(t *testing.T) {
	prevHeadless := IsHeadlessMode()
	SetHeadlessMode(false)
	defer SetHeadlessMode(prevHeadless)

	t.Run("normal fade-out then hide after duration", func(t *testing.T) {
		fake := newFakeHUDBackend()
		ctrl := newHUDController(fake)
		ctrl.fadeOutDelay = 25 * time.Millisecond

		if !ctrl.Show(HUDPayload{Title: "Volume", Duration: 30 * time.Millisecond}) {
			t.Fatalf("Show returned false")
		}
		select {
		case gen := <-fake.fadeOutCh:
			if gen != 1 {
				t.Errorf("fadeOut gen = %d, want 1", gen)
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatalf("timed out waiting for fadeOut")
		}
		select {
		case gen := <-fake.hideCh:
			if gen != 1 {
				t.Errorf("hide gen = %d, want 1", gen)
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatalf("timed out waiting for hide after fadeOut")
		}
	})

	t.Run("ReducedMotion skips fadeOut and hides immediately", func(t *testing.T) {
		fake := newFakeHUDBackend()
		ctrl := newHUDController(fake)
		ctrl.fadeOutDelay = 30 * time.Millisecond

		if !ctrl.Show(HUDPayload{Title: "Instant", Duration: 25 * time.Millisecond, ReducedMotion: true}) {
			t.Fatalf("Show returned false")
		}
		select {
		case gen := <-fake.hideCh:
			if gen != 1 {
				t.Errorf("hide gen = %d, want 1", gen)
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatalf("timed out waiting for immediate hide")
		}
		fake.mu.Lock()
		fadeCount := len(fake.fadeOutGens)
		fake.mu.Unlock()
		if fadeCount != 0 {
			t.Errorf("ReducedMotion should not trigger fadeOut, got %d calls", fadeCount)
		}
	})

	t.Run("rapid consecutive ShowHUD cancels old timers without premature hide", func(t *testing.T) {
		fake := newFakeHUDBackend()
		ctrl := newHUDController(fake)
		ctrl.fadeOutDelay = 20 * time.Millisecond

		for i := 0; i < 5; i++ {
			if !ctrl.Show(HUDPayload{
				Title:     "Step",
				StepIndex: i,
				StepCount: 5,
				Duration:  45 * time.Millisecond,
			}) {
				t.Fatalf("Show %d returned false", i)
			}
			time.Sleep(15 * time.Millisecond)
		}

		// No fadeOut/hide should have fired during the rapid updates.
		fake.mu.Lock()
		earlyFades := len(fake.fadeOutGens)
		earlyHides := len(fake.hideGens)
		fake.mu.Unlock()
		if earlyFades != 0 || earlyHides != 0 {
			t.Fatalf("rapid updates triggered premature fade/hide: fades=%d hides=%d", earlyFades, earlyHides)
		}

		// Only the final generation (5) should fade out and hide.
		select {
		case gen := <-fake.fadeOutCh:
			if gen != 5 {
				t.Errorf("fadeOut gen = %d, want 5", gen)
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatalf("timed out waiting for final fadeOut")
		}
		select {
		case gen := <-fake.hideCh:
			if gen != 5 {
				t.Errorf("hide gen = %d, want 5", gen)
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatalf("timed out waiting for final hide")
		}
	})

	t.Run("Show during fade-out cancels pending orderOut", func(t *testing.T) {
		fake := newFakeHUDBackend()
		ctrl := newHUDController(fake)
		ctrl.fadeOutDelay = 60 * time.Millisecond

		ctrl.Show(HUDPayload{Title: "First", Duration: 20 * time.Millisecond})
		select {
		case <-fake.fadeOutCh:
		case <-time.After(500 * time.Millisecond):
			t.Fatalf("timed out waiting for first fadeOut")
		}

		// Interrupt mid-fade-out with a new Show!
		ctrl.Show(HUDPayload{Title: "Second", Duration: 120 * time.Millisecond})

		// Wait past first fadeOutDelay (60ms) — hide for gen 1 must NOT fire.
		time.Sleep(80 * time.Millisecond)
		fake.mu.Lock()
		hides := append([]uint64(nil), fake.hideGens...)
		fake.mu.Unlock()
		if len(hides) != 0 {
			t.Fatalf("interrupted fadeOut should not hide panel, got hides=%v", hides)
		}

		ctrl.Hide()
	})

	t.Run("explicit Hide cancels armed timer", func(t *testing.T) {
		fake := newFakeHUDBackend()
		ctrl := newHUDController(fake)
		ctrl.Show(HUDPayload{Title: "CancelMe", Duration: 40 * time.Millisecond})
		ctrl.Hide()

		select {
		case gen := <-fake.hideCh:
			if gen != 2 {
				t.Errorf("explicit Hide gen = %d, want 2", gen)
			}
		case <-time.After(200 * time.Millisecond):
			t.Fatalf("explicit Hide did not call backend.hide")
		}

		time.Sleep(70 * time.Millisecond)
		fake.mu.Lock()
		fades := len(fake.fadeOutGens)
		fake.mu.Unlock()
		if fades != 0 {
			t.Errorf("explicit Hide should cancel auto-hide timer, got %d fadeOuts", fades)
		}
	})
}

func TestHUDControllerConcurrentRace(t *testing.T) {
	prevHeadless := IsHeadlessMode()
	SetHeadlessMode(false)
	defer SetHeadlessMode(prevHeadless)

	fake := newFakeHUDBackend()
	ctrl := newHUDController(fake)
	ctrl.fadeOutDelay = 10 * time.Millisecond

	var wg sync.WaitGroup
	var shows atomic.Int64
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				if ctrl.Show(HUDPayload{
					Title:         "Concurrent",
					Subtitle:      "Stress",
					Badge:         "1/4",
					StepIndex:     i % 4,
					StepCount:     4,
					Duration:      15 * time.Millisecond,
					ReducedMotion: i%2 == 0,
				}) {
					shows.Add(1)
				}
				if i%7 == 0 {
					ctrl.Hide()
				}
				time.Sleep(time.Millisecond)
			}
		}(g)
	}
	wg.Wait()
	ctrl.Hide()
	if shows.Load() == 0 {
		t.Fatalf("expected concurrent Show calls to succeed")
	}
}

func TestDarwinHUDRuntimeVerification(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS-only runtime verification")
	}

	// Verify purego AppKit loading, KeymoteHUDPanel non-focus-stealing overrides, and NSScreen ABI.
	ready, screens, canKey, canMain := verifyPlatformHUDRuntime()
	if !ready {
		t.Fatalf("darwin HUD AppKit runtime failed to load")
	}
	if canKey {
		t.Errorf("KeymoteHUDPanel.canBecomeKeyWindow returned YES, must be NO")
	}
	if canMain {
		t.Errorf("KeymoteHUDPanel.canBecomeMainWindow returned YES, must be NO")
	}
	for i, s := range screens {
		if s.Frame.W <= 0 || s.Frame.H <= 0 {
			t.Errorf("screen[%d] returned invalid Frame: %+v", i, s.Frame)
		}
		if s.TopSafeInset < 0 || s.TopSafeInset > 200 {
			t.Errorf("screen[%d] returned implausible TopSafeInset: %v", i, s.TopSafeInset)
		}
		// Ensure ComputeHUDLayout produces valid geometry for real attached displays.
		for _, pos := range []HUDPosition{HUDPositionNotch, HUDPositionTop, HUDPositionBottom} {
			layout := ComputeHUDLayout(s, pos, 300, 48)
			if layout.Frame.W <= 0 || layout.Frame.H <= 0 {
				t.Errorf("screen[%d] pos=%s produced invalid layout: %+v", i, pos, layout)
			}
		}
	}

	// Verify non-main-thread without dispatcher safely refuses to touch AppKit UI.
	prevHeadless := IsHeadlessMode()
	SetHeadlessMode(false)
	defer SetHeadlessMode(prevHeadless)
	prevMode := testIsMainThreadMode.Swap(1)
	defer testIsMainThreadMode.Store(prevMode)
	SetMainThreadDispatcher(nil)

	if ok := ShowHUD(HUDPayload{Title: "NoMainThread"}); ok {
		t.Fatalf("ShowHUD off main thread with no dispatcher should return false")
	}
}

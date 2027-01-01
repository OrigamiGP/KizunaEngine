package tactics

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"kizuna/enginego/core"
)

var (
	_ core.Engine           = (*Session)(nil)
	_ core.OpenerExtras     = (*Session)(nil)
	_ core.Closer           = (*Session)(nil)
	_ core.StepReporter     = (*Session)(nil)
	_ core.TextRunReporter  = (*Session)(nil)
	_ core.OptionSetter     = (*Session)(nil)
	_ core.GalleryComposer  = (*Session)(nil)
	_ core.GalleryUnlocker  = (*Session)(nil)
	_ core.TitleMenuExposer = (*Session)(nil)
	_ core.KeyReceiver      = (*Session)(nil)
	_ core.WheelReceiver    = (*Session)(nil)
)

func TestUnpackTacticsLZSSLiteral(t *testing.T) {
	// Flag byte 0xFF (8 literal bytes) + "TACTICS!"
	src := append([]byte{0xFF}, []byte("TACTICS!")...)
	out := unpackTacticsLZSS(src, 8)
	if string(out) != "TACTICS!" {
		t.Fatalf("got %q, want TACTICS!", string(out))
	}
}

func TestDecodeDDS32ColorOrder(t *testing.T) {
	raw := make([]byte, 128+4)
	copy(raw[:4], "DDS ")
	binary.LittleEndian.PutUint32(raw[12:16], 1)  // height
	binary.LittleEndian.PutUint32(raw[16:20], 1)  // width
	binary.LittleEndian.PutUint32(raw[88:92], 32) // bpp
	// BGRA skin pixel: B=0xB0, G=0xD0, R=0xFF, A=0xFF
	raw[128], raw[129], raw[130], raw[131] = 0xB0, 0xD0, 0xFF, 0xFF

	img, err := decodeDDS32(raw)
	if err != nil {
		t.Fatalf("decodeDDS32 failed: %v", err)
	}
	if img.Pix[0] != 0xFF || img.Pix[1] != 0xD0 || img.Pix[2] != 0xB0 || img.Pix[3] != 0xFF {
		t.Fatalf("unexpected RGBA pixel: %x %x %x %x", img.Pix[0], img.Pix[1], img.Pix[2], img.Pix[3])
	}
}

func TestComposeWritesBGRAAndSkinTonePreserved(t *testing.T) {
	s := New()
	if !s.ComposeWritesBGRA() {
		t.Fatal("ComposeWritesBGRA must return true so capi does not swap RGBA into cyan")
	}
	s.ui = uiNone
	s.layers[2].SolidFill = true
	s.layers[2].Visible = true
	s.layers[2].R, s.layers[2].G, s.layers[2].B, s.layers[2].A = 0xF8, 0xC8, 0xA8, 0xFF
	s.dirty = true

	buf := make([]byte, screenWidth*screenHeight*4)
	dirty, err := s.Compose(unsafe.Pointer(&buf[0]), len(buf))
	if err != nil || !dirty {
		t.Fatalf("Compose failed: dirty=%v err=%v", dirty, err)
	}
	if buf[0] != 0xF8 || buf[1] != 0xC8 || buf[2] != 0xA8 || buf[3] != 0xFF {
		t.Fatalf("color channel corrupted: got %x %x %x %x", buf[0], buf[1], buf[2], buf[3])
	}
}

func TestAudioProtocolConstantsAndStopSE(t *testing.T) {
	s := New()
	s.stopSE(3)
	evs := s.Audio()
	if len(evs) != 1 {
		t.Fatalf("expected 1 audio event, got %d", len(evs))
	}
	if evs[0].Kind != audioKindStopSE {
		t.Fatalf("stopSE emitted Kind=%d, want %d (stopSE)", evs[0].Kind, audioKindStopSE)
	}
	if evs[0].Channel != audioChSEBase+3 || evs[0].Group != audioNoTarget {
		t.Fatalf("unexpected stopSE routing: ch=%d group=0x%x", evs[0].Channel, evs[0].Group)
	}

	// Advance must emit stopVoice so voices do not overlap across clicks
	s.ui = uiNone
	s.step = core.StepAwaitInput
	s.frames = nil
	_, _ = s.Advance()
	evs = s.Audio()
	if len(evs) == 0 || evs[0].Kind != audioKindStopVoice || evs[0].Channel != audioChVoice {
		t.Fatalf("Advance did not emit stopVoice: %+v", evs)
	}
}

func TestEnterTitleUsesBGM12AndStartDoesNotDoubleEmit(t *testing.T) {
	tmp := t.TempDir()
	oggDir := filepath.Join(tmp, "ogg")
	if err := os.MkdirAll(oggDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, fn := range []string{"bgm_01.ogg", "bgm_12.ogg"} {
		if err := os.WriteFile(filepath.Join(oggDir, fn), []byte("OggS"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := New()
	s.dir = tmp
	s.bgmNames = []string{"ogg\\bgm_01.ogg", "ogg\\bgm_12.ogg"}
	s.enterTitle()
	if s.bgm != "ogg\\bgm_12.ogg" {
		t.Fatalf("title BGM = %q, want ogg\\bgm_12.ogg", s.bgm)
	}
	evs := s.Audio()
	if len(evs) != 2 || evs[0].Kind != audioKindStopAll || evs[1].Kind != audioKindBGM {
		t.Fatalf("unexpected enterTitle audio events: %+v", evs)
	}
	// Start(0) when already on title must not double-emit stopAll+BGM
	_, _ = s.Start(0)
	if extra := s.Audio(); len(extra) != 0 {
		t.Fatalf("Start(0) emitted duplicate audio events: %+v", extra)
	}
}

func TestVMStackOperandOrder(t *testing.T) {
	writeWords := func(words ...uint32) []byte {
		b := make([]byte, len(words)*4)
		for i, w := range words {
			binary.LittleEndian.PutUint32(b[i*4:], w)
		}
		return b
	}
	// PUSH 10, PUSH 3, SUB -> 10 - 3 = 7
	s := New()
	f := &scriptFrame{Script: "test.bin", PC: 0}
	buf := writeWords(
		13, 0, 10, // PUSH imm 10
		13, 0, 3, // PUSH imm 3
		16, // SUB -> 10 - 3 = 7
	)
	for f.PC < len(buf) {
		s.execOne(f, buf)
	}
	if got := s.popExpr(); got != 7 {
		t.Fatalf("10 - 3 = %d, want 7", got)
	}

	// PUSH 2, PUSH 5, LT -> 2 < 5 == 1
	f.PC = 0
	buf = writeWords(13, 0, 2, 13, 0, 5, 26)
	for f.PC < len(buf) {
		s.execOne(f, buf)
	}
	if got := s.popExpr(); got != 1 {
		t.Fatalf("2 < 5 = %d, want 1", got)
	}

	// PUSH 2, PUSH 5, GT -> 2 > 5 == 0
	f.PC = 0
	buf = writeWords(13, 0, 2, 13, 0, 5, 28)
	for f.PC < len(buf) {
		s.execOne(f, buf)
	}
	if got := s.popExpr(); got != 0 {
		t.Fatalf("2 > 5 = %d, want 0", got)
	}
}

func TestSystemMenuSlidersTogglesAndReplayReturn(t *testing.T) {
	tmp := t.TempDir()
	s := New()
	s.dir = tmp
	s.ui = uiSystem
	s.bgm = "ogg\\bgm_12.ogg"

	// Click BGM slider at 5 segments (origin x=78, y=125 -> x=78+5*19-10 = 163)
	_, _ = s.Pointer(ptrTap, 163, 125)
	if s.userCfg.BGMLevel != 5 {
		t.Fatalf("BGMLevel = %d, want 5", s.userCfg.BGMLevel)
	}
	evs := s.Audio()
	if len(evs) != 1 || evs[0].Kind != audioKindVolume || evs[0].Channel != audioChBGM {
		t.Fatalf("expected live BGM volume event, got %+v", evs)
	}

	// Toggle SkipAll -> true
	_, _ = s.Pointer(ptrTap, 600, 245)
	if !s.userCfg.SkipAll || !s.State().SkipUnread {
		t.Fatalf("expected SkipAll=true and State.SkipUnread=true")
	}

	// Reload config into a fresh session to verify persistence
	s2 := New()
	s2.dir = tmp
	s2.loadUserConfig()
	if s2.userCfg.BGMLevel != 5 || !s2.userCfg.SkipAll {
		t.Fatalf("persisted config mismatch: %+v", s2.userCfg)
	}

	// In replay mode, clicking bottom-left (8..243, 576) returns to uiReplay (RecSystemMenu.bin)
	s.inReplay = true
	s.ui = uiSystem
	_, _ = s.Pointer(ptrTap, 100, 580)
	if s.ui != uiReplay || s.inReplay {
		t.Fatalf("expected return to uiReplay, got ui=%v inReplay=%v", s.ui, s.inReplay)
	}
}

func TestUIWindowFiveRightSideIconsAndBacklog(t *testing.T) {
	s := New()
	s.ui = uiNone
	s.msgVisible = true
	s.showMessageFrame = true
	s.curSpeaker = "巫女"
	s.curText = "测试对白"
	s.recordDialogueWait("a_001.bin", 120)

	if !s.State().MessageUnread {
		t.Fatal("first time viewing line should set MessageUnread=true")
	}
	s.recordDialogueWait("a_001.bin", 120)
	if s.State().MessageUnread {
		t.Fatal("second time viewing same line should set MessageUnread=false")
	}
	list := s.TextList()
	if len(list) != 1 || list[0].Text != "【巫女】测试对白" {
		t.Fatalf("unexpected backlog: %+v", list)
	}

	// Hover move (ptrMove=0) updates hover coordinates
	_, _ = s.Pointer(ptrMove, 770, 500)
	if !s.hoverValid || s.hoverX != 770 || s.hoverY != 500 {
		t.Fatalf("ptrMove hover not tracked")
	}

	// Auto button (764, 489)
	_, _ = s.Pointer(ptrTap, 772, 495)
	if s.State().HostRequest != "auto" {
		t.Fatalf("Auto icon HostRequest = %q, want auto", s.State().HostRequest)
	}
	// Skip button (764, 513)
	_, _ = s.Pointer(ptrTap, 772, 520)
	if s.State().HostRequest != "skip" {
		t.Fatalf("Skip icon HostRequest = %q, want skip", s.State().HostRequest)
	}
	// Wheel up -> backlog
	_, _ = s.Wheel(1)
	if s.State().HostRequest != "backlog" {
		t.Fatalf("Wheel(+1) HostRequest = %q, want backlog", s.State().HostRequest)
	}
	// Hide button (763, 441)
	_, _ = s.Pointer(ptrTap, 770, 448)
	if !s.hideMsgBox {
		t.Fatal("Hide icon did not hide message box")
	}
	// Clicking while hidden restores message box
	_, _ = s.Pointer(ptrTap, 400, 300)
	if s.hideMsgBox {
		t.Fatal("Tap while hidden did not restore message box")
	}
	// System menu button (764, 536)
	_, _ = s.Pointer(ptrTap, 772, 545)
	if s.ui != uiSystem {
		t.Fatalf("System icon did not open uiSystem: ui=%v", s.ui)
	}
}

func TestSaveLoadFullStateAndNoDuplicateTitleSummary(t *testing.T) {
	tmp := t.TempDir()
	oggDir := filepath.Join(tmp, "ogg")
	if err := os.MkdirAll(oggDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, fn := range []string{"bgm_03.ogg", "se_loop_rain.ogg", "v001.ogg"} {
		if err := os.WriteFile(filepath.Join(oggDir, fn), []byte("OggS"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	s := New()
	s.dir = tmp
	s.frames = []scriptFrame{{Script: "a_001.bin", PC: 512}}
	s.curSpeaker = "咲夜"
	s.curText = "雨声还在继续。"
	s.msgVisible = true
	s.globalFlags[7] = true
	s.globalVars[3] = 42
	s.cgFlags[11] = true
	s.globalDirty = true
	s.bgm = "ogg\\bgm_03.ogg"
	s.bgmVol = 0.6
	s.lastVoiceRel = "ogg\\v001.ogg"
	s.activeSE[2] = savedSE{Name: "ogg\\se_loop_rain.ogg", Vol: 0.5, Loop: true}

	// Pass Flutter's generic "存档" placeholder; must be ignored so real summary is saved
	if err := s.Save(0, "存档"); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	slots := s.Slots()
	if !slots[0].Exists {
		t.Fatal("slot 0 should exist")
	}
	if slots[0].Title != "本篇 a_001" {
		t.Fatalf("slot Title = %q, want 本篇 a_001", slots[0].Title)
	}
	if slots[0].Summary != "咲夜：雨声还在继续。" {
		t.Fatalf("slot Summary = %q, want 咲夜：雨声还在继续。", slots[0].Summary)
	}
	if slots[0].Title == slots[0].Summary {
		t.Fatal("slot Title and Summary must not be identical duplicates")
	}

	// Load into a fresh session and verify BGM + ActiveSE + Voice + Globals restored
	s2 := New()
	s2.dir = tmp
	if _, err := s2.Load(0); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !s2.globalFlags[7] || s2.globalVars[3] != 42 || !s2.cgFlags[11] {
		t.Fatalf("globals not restored: flags=%v vars=%v cg=%v", s2.globalFlags, s2.globalVars, s2.cgFlags)
	}
	evs := s2.Audio()
	var sawBGM, sawSE, sawVoice bool
	for _, ev := range evs {
		switch ev.Kind {
		case audioKindBGM:
			sawBGM = true
		case audioKindSE:
			if ev.Channel == audioChSEBase+2 && ev.Loop {
				sawSE = true
			}
		case audioKindVoice:
			sawVoice = true
		}
	}
	if !sawBGM || !sawSE || !sawVoice {
		t.Fatalf("Load did not restore all audio streams: bgm=%v se=%v voice=%v evs=%+v", sawBGM, sawSE, sawVoice, evs)
	}
}

func TestOp58CameraShakeWaitWithoutStoppingVoice(t *testing.T) {
	writeWords := func(words ...uint32) []byte {
		b := make([]byte, len(words)*4)
		for i, w := range words {
			binary.LittleEndian.PutUint32(b[i*4:], w)
		}
		return b
	}
	f32 := math.Float32bits
	buf := writeWords(
		58, f32(0), f32(30), // camOffset = (0, 30)
		61, 3,               // waitMode = 3
		62, 3,               // waitFrames = 3 (50ms)
		1, 2,                // SET_RET = 2
		0,                   // YIELD -> StepWait(50ms)
		58, f32(0), f32(-27),
		61, 3,
		62, 3,
		1, 2,
		0,
		58, f32(0), f32(0),
		1, 1, // wait for dialogue click
		0,
	)

	s := New()
	s.ui = uiNone
	s.scripts["shake.bin"] = buf
	s.frames = []scriptFrame{{Script: "shake.bin", PC: 0}}
	s.step = core.StepContinue

	st, err := s.Run(64)
	if err != nil || st != core.StepWait || s.State().WaitMs != 50 || s.camOffsetY != 30 {
		t.Fatalf("step 1 mismatch: st=%v err=%v waitMs=%d camY=%v", st, err, s.State().WaitMs, s.camOffsetY)
	}

	// Advancing from StepWait must NOT emit stopVoice
	_ = s.Audio()
	st, err = s.Advance()
	if err != nil || st != core.StepWait || s.camOffsetY != -27 {
		t.Fatalf("step 2 mismatch: st=%v err=%v camY=%v", st, err, s.camOffsetY)
	}
	for _, ev := range s.Audio() {
		if ev.Kind == audioKindStopVoice {
			t.Fatalf("Advance during StepWait must not cut off playing voice: %+v", ev)
		}
	}

	st, err = s.Advance()
	if err != nil || st != core.StepAwaitInput || s.camOffsetY != 0 {
		t.Fatalf("step 3 mismatch: st=%v err=%v camY=%v", st, err, s.camOffsetY)
	}
}

func TestOp93Op95Op97SmoothTweensAndOp139VariableArgs(t *testing.T) {
	writeWords := func(words ...uint32) []byte {
		b := make([]byte, len(words)*4)
		for i, w := range words {
			binary.LittleEndian.PutUint32(b[i*4:], w)
		}
		return b
	}
	f32 := math.Float32bits
	// Test op=93 white flash fade-in (12f), op=95 pos tween (12f), op=97 scale tween (12f),
	// plus op=139 type=0 (8 args) and type=4 (6 args) landing cleanly on op=34 SET_LFLAG(99)
	buf := writeWords(
		93, 2, 12, 255, 255, 255, 255,
		95, 13, 12, f32(500), f32(700),
		97, 13, 12, f32(1.5), f32(1.5),
		139, 0, 0, 0, 1, 20, 24, 24, 2, // 8 args
		139, 4, 0, 5, 1, 64, 64,        // 6 args
		34, 99,                         // SET_LFLAG(99) -> proves PC did not drift!
		1, 1,
		0,
	)

	s := New()
	s.ui = uiNone
	s.layers[13].X, s.layers[13].Y = 400, 600
	s.layers[13].ScaleX, s.layers[13].ScaleY = 1.0, 1.0
	s.scripts["fx.bin"] = buf
	s.frames = []scriptFrame{{Script: "fx.bin", PC: 0}}
	s.step = core.StepContinue

	_, err := s.Run(128)
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if !s.localFlags[99] {
		t.Fatal("op=139 variable-length parsing drifted PC; SET_LFLAG(99) was not reached")
	}
	if !s.State().Animating {
		t.Fatal("active op=93/95/97 tweens must report State().Animating=true")
	}

	// Halfway through 12 frames = 100ms
	s.advanceEffectsBy(100 * time.Millisecond)
	l2, hasC := s.effectiveLayer(2)
	if !hasC || l2.A < 120 || l2.A > 136 {
		t.Fatalf("halfway flash alpha expected ~128, got %d (hasC=%v)", l2.A, hasC)
	}
	l13, _ := s.effectiveLayer(13)
	if math.Abs(float64(l13.X-450)) > 2 || math.Abs(float64(l13.ScaleX-1.25)) > 0.02 {
		t.Fatalf("halfway pos/scale expected (450, 1.25), got (%v, %v)", l13.X, l13.ScaleX)
	}

	// Finish remaining 120ms -> tweens complete and Animating clears
	s.advanceEffectsBy(120 * time.Millisecond)
	if s.State().Animating {
		t.Fatal("State().Animating must become false after tweens finish")
	}
}

func TestUIProfileIsolation(t *testing.T) {
	s := New()
	s.dir = "/games/inraku"
	if got := s.detectUIProfile(); got != uiProfileInraku800 {
		t.Fatalf("inraku detectUIProfile() = %d, want uiProfileInraku800", got)
	}
	s.dir = "/games/other_tactics_title"
	s.binArc = nil
	s.resArc = nil
	if got := s.detectUIProfile(); got != uiProfileGeneric {
		t.Fatalf("unknown tactics title detectUIProfile() = %d, want uiProfileGeneric", got)
	}
	s.uiProfile = uiProfileGeneric
	s.ui = uiTitle
	s.renderTitle()
	if len(s.textRuns) != 6 {
		t.Fatalf("generic tactics title fallback expected 6 button runs, got %d", len(s.textRuns))
	}
}

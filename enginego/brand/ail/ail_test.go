package ail

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"kizuna/enginego/core"
)

// Compile-time assertions for all KizunaEngine interfaces implemented by Session.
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
	_ core.MovieExposer     = (*Session)(nil)
	_ core.MovieFinisher    = (*Session)(nil)
	_ core.YesNoPrompter    = (*Session)(nil)
)

func TestRouteResourceID(t *testing.T) {
	cases := []struct {
		id       int
		vol, idx int
	}{
		{0, 0, 0},
		{999, 0, 999},
		{1000, 1, 0},
		{1520, 1, 520},
		{2000, 2, 0},
		{2511, 2, 511},
		{2512, 3, 0},
	}
	for _, tc := range cases {
		v, idx := routeResourceID(tc.id)
		if v != tc.vol || idx != tc.idx {
			t.Errorf("routeResourceID(%d) = (%d,%d), want (%d,%d)", tc.id, v, idx, tc.vol, tc.idx)
		}
	}
}

func TestDecompressLZSS(t *testing.T) {
	// 8 literal bytes 'A'..'H' (flag byte 0x00), then back-reference copy of 4 bytes from 0xFEE (flag bit 0 = 1).
	// Offset 0xFEE: b1=0xEE, b2=(0xF<<4)|(4-3)=0xF1.
	src := []byte{
		0x00, 'A', 'B', 'C', 'D', 'E', 'F', 'G', 'H',
		0x01, 0xEE, 0xF1,
	}
	got := decompressLZSS(src, 12)
	want := "ABCDEFGHABCD"
	if string(got) != want {
		t.Fatalf("decompressLZSS = %q, want %q", string(got), want)
	}
}

func TestExtractAudioData(t *testing.T) {
	// Construct a minimal RIFF WAVE header with fmt_tag=0x0055 (MP3) and data payload.
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(44))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0x0055)) // MP3 tag
	buf.Write(make([]byte, 14))
	buf.WriteString("data")
	mp3Payload := []byte{0xFF, 0xFB, 0x90, 0x00, 0x11, 0x22}
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(mp3Payload)))
	buf.Write(mp3Payload)

	data, ext := extractAudioData(buf.Bytes())
	if ext != ".mp3" {
		t.Fatalf("ext = %q, want .mp3", ext)
	}
	if !bytes.Equal(data, mp3Payload) {
		t.Fatalf("extracted MP3 payload mismatch")
	}

	// PCM WAV (fmt_tag=1) should stay .wav intact.
	pcm := append([]byte(nil), buf.Bytes()...)
	binary.LittleEndian.PutUint16(pcm[20:22], 1)
	data2, ext2 := extractAudioData(pcm)
	if ext2 != ".wav" || !bytes.Equal(data2, pcm) {
		t.Fatalf("PCM WAV should keep .wav and full header, got ext=%q", ext2)
	}
}

func TestTextDecodingAndTags(t *testing.T) {
	dir := t.TempDir()
	cfg := `{"character_substitution":{"enable":true,"source_characters":"亜","target_characters":"亚"}}`
	if err := os.WriteFile(filepath.Join(dir, "uif_config.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	td := loadTextDecoder(dir)
	// CP932 bytes for "亜" is 0x88, 0x9F.
	got := td.Decode([]byte{0x88, 0x9F})
	if got != "亚" {
		t.Fatalf("Decode(0x88 0x9F) = %q, want 亚", got)
	}

	pl := parseInlineTags("#2重点文本#0")
	if pl.text != "重点文本" || !pl.centered || pl.scale != 2 {
		t.Fatalf("parseInlineTags = %+v", pl)
	}
	if spk, ok := extractSpeaker("【摩白】"); !ok || spk != "摩白" {
		t.Fatalf("extractSpeaker = (%q, %v)", spk, ok)
	}
}

func TestSpritePosExact(t *testing.T) {
	x, y := spritePos(1, 300, 500)
	if x != 250 || y != 100 {
		t.Fatalf("pos 1 = (%d,%d), want (250,100)", x, y)
	}
	x, y = spritePos(0, 300, 500)
	if x != 50 || y != 100 {
		t.Fatalf("pos 0 = (%d,%d), want (50,100)", x, y)
	}
	x, y = spritePos(8, 300, 500) // offscreen bottom center
	if x != 250 || y != 600 {
		t.Fatalf("pos 8 = (%d,%d), want (250,600)", x, y)
	}
	x, y = spritePos(15, 300, 500) // offscreen top center
	if x != 250 || y != -500 {
		t.Fatalf("pos 15 = (%d,%d), want (250,-500)", x, y)
	}
}

func TestBitfieldAndExpr(t *testing.T) {
	s := New()
	s.setVar(0x10, 0x00F0, 5)
	if got := s.getVar(0x10, 0x00F0); got != 5 {
		t.Fatalf("bitfield get = %d, want 5", got)
	}
	// Negative clamp for non-0xFFFF mask.
	s.setVar(0x10, 0x000F, 0xFFFF)
	if got := s.getVar(0x10, 0x000F); got != 0 {
		t.Fatalf("negative clamp = %d, want 0", got)
	}
	// RPN: (10 + 5) * 2 = 30
	code := []byte{
		0x00, 0xFF, 10, 0,
		0x00, 0xFF, 5, 0,
		0x01, 20, // +
		0x00, 0xFF, 2, 0,
		0x01, 22, // *
		0xFF,
	}
	s.curScript = &scriptBin{id: 1, code: code}
	s.pc = 0
	v, err := s.evalExpr()
	if err != nil || v != 30 {
		t.Fatalf("evalExpr = (%d, %v), want (30, nil)", v, err)
	}
}

// --- Helpers to build a synthetic AIL game directory for full end-to-end verification ---

func encodeSolidPNG(w, h int, c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func buildArchive(entries [][]byte, flags uint16) []byte {
	var hdr bytes.Buffer
	_ = binary.Write(&hdr, binary.LittleEndian, uint32(len(entries)))
	var bodies bytes.Buffer
	for _, e := range entries {
		if len(e) == 0 {
			_ = binary.Write(&hdr, binary.LittleEndian, uint32(0))
			continue
		}
		_ = binary.Write(&hdr, binary.LittleEndian, uint32(6+len(e)))
		_ = binary.Write(&bodies, binary.LittleEndian, flags)
		_ = binary.Write(&bodies, binary.LittleEndian, uint32(len(e)))
		bodies.Write(e)
	}
	hdr.Write(bodies.Bytes())
	return hdr.Bytes()
}

func exprConst(v uint16) []byte {
	return []byte{0x00, 0xFF, byte(v), byte(v >> 8), 0xFF}
}

func buildScript(code []byte, strs []byte) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0)) // no labels
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(code)))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(strs)))
	buf.Write(code)
	buf.Write(strs)
	return buf.Bytes()
}

func TestEndToEndTitleDialogueSaveColorAndAudio(t *testing.T) {
	dir := t.TempDir()

	// Create Gall0.dat with slot 6 = skin-tone #F8C8A8 800x600 PNG, slot 7 = button sheet 480x116 PNG.
	skin := color.RGBA{0xF8, 0xC8, 0xA8, 0xFF}
	gall0Entries := make([][]byte, 8)
	gall0Entries[6] = encodeSolidPNG(800, 600, skin)
	gall0Entries[7] = encodeSolidPNG(480, 116, color.RGBA{0x80, 0x40, 0xA0, 0xFF})
	if err := os.WriteFile(filepath.Join(dir, "Gall0.dat"), buildArchive(gall0Entries, 8), 0o644); err != nil {
		t.Fatal(err)
	}

	// Create Gall2.dat with CG 2000 (skin-tone PNG).
	gall2Entries := [][]byte{encodeSolidPNG(800, 600, skin)}
	if err := os.WriteFile(filepath.Join(dir, "Gall2.dat"), buildArchive(gall2Entries, 8), 0o644); err != nil {
		t.Fatal(err)
	}

	// Create Pall0.dat with slot 0 = dialogue box 800x220 PNG.
	pall0Entries := [][]byte{encodeSolidPNG(800, 220, color.RGBA{0x20, 0x10, 0x30, 0xCC})}
	if err := os.WriteFile(filepath.Join(dir, "Pall0.dat"), buildArchive(pall0Entries, 16), 0o644); err != nil {
		t.Fatal(err)
	}

	// Create M01.mp3 dummy BGM.
	if err := os.WriteFile(filepath.Join(dir, "M01.mp3"), []byte{0xFF, 0xFB, 0x90, 0x00}, 0o644); err != nil {
		t.Fatal(err)
	}

	// Build sall[0] (Title): CMD_44(0,0), CMD_ac(6,7,0,0), CMD_6f(0,32,260,240,58), CMD_aa(0,1,"",32,260,0,0,240,58),
	// v[0]=CMD_6c(2,1,1,0,""), JUMP_SCRIPT(1)
	var sc0 bytes.Buffer
	sc0.WriteByte(0x00); sc0.WriteByte(0x44); sc0.Write(exprConst(0)); sc0.Write(exprConst(0))
	sc0.WriteByte(0x00); sc0.WriteByte(0xac); sc0.Write(exprConst(6)); sc0.Write(exprConst(7)); sc0.Write(exprConst(0)); sc0.Write(exprConst(0))
	sc0.WriteByte(0x00); sc0.WriteByte(0x6f); sc0.Write(exprConst(0)); sc0.Write(exprConst(32)); sc0.Write(exprConst(260)); sc0.Write(exprConst(240)); sc0.Write(exprConst(58))
	sc0.WriteByte(0x00); sc0.WriteByte(0xaa); sc0.Write(exprConst(0)); sc0.Write(exprConst(1)); _ = binary.Write(&sc0, binary.LittleEndian, uint16(0))
	sc0.Write(exprConst(32)); sc0.Write(exprConst(260)); sc0.Write(exprConst(0)); sc0.Write(exprConst(0)); sc0.Write(exprConst(240)); sc0.Write(exprConst(58))
	sc0.WriteByte(0x05); sc0.WriteByte(0x00); _ = binary.Write(&sc0, binary.LittleEndian, uint16(0xFFFF))
	sc0.WriteByte(0x6c); sc0.Write(exprConst(2)); sc0.Write(exprConst(1)); sc0.Write(exprConst(1)); sc0.Write(exprConst(0)); _ = binary.Write(&sc0, binary.LittleEndian, uint16(0))
	sc0.WriteByte(0x0a); sc0.Write(exprConst(1)) // jump to script 1

	// Build sall[1] (Gameplay): CMD_6e("Chapter1",0), CMD_17(2000), CMD_01("Hello"), CMD_04()
	var sc1 bytes.Buffer
	strs1 := []byte("Chapter1\x00Hello AIL\x00")
	sc1.WriteByte(0x00); sc1.WriteByte(0x6e); _ = binary.Write(&sc1, binary.LittleEndian, uint16(0)); sc1.Write(exprConst(0))
	sc1.WriteByte(0x00); sc1.WriteByte(0x17); sc1.Write(exprConst(2000))
	sc1.WriteByte(0x00); sc1.WriteByte(0x01); _ = binary.Write(&sc1, binary.LittleEndian, uint16(9))
	sc1.WriteByte(0x00); sc1.WriteByte(0x04)

	sallEntries := [][]byte{
		buildScript(sc0.Bytes(), []byte{0}),
		buildScript(sc1.Bytes(), strs1),
	}
	if err := os.WriteFile(filepath.Join(dir, "sall.snl"), buildArchive(sallEntries, 0), 0o644); err != nil {
		t.Fatal(err)
	}

	// Brand detection test
	if !(brand{}).Detect(dir) {
		t.Fatal("brand.Detect should return true for sall.snl + Gall0.dat")
	}

	s := New()
	if _, err := s.Open(dir); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	// 1. Title screen checks
	if s.CurrentStep() != core.StepAwaitTitle {
		t.Fatalf("step = %v, want StepAwaitTitle", s.CurrentStep())
	}
	if tm := s.TitleMenu(); len(tm) == 0 || tm[0].Key != "start" {
		t.Fatalf("unexpected TitleMenu: %+v", tm)
	}

	// 2. Color channel contract: Compose preserves RGBA #F8C8A8, ComposeWritesBGRA=true
	if !s.ComposeWritesBGRA() {
		t.Fatal("ComposeWritesBGRA must be true")
	}
	buf := make([]byte, screenWidth*screenHeight*4)
	ok, err := s.Compose(unsafe.Pointer(&buf[0]), len(buf))
	if !ok || err != nil {
		t.Fatalf("Compose failed: ok=%v err=%v", ok, err)
	}
	// Pixel (0,0) is outside button (32,260), so it must be pure skin #F8C8A8.
	if buf[0] != 0xF8 || buf[1] != 0xC8 || buf[2] != 0xA8 {
		t.Fatalf("Compose pixel(0,0) = (%02X,%02X,%02X), want (F8,C8,A8)", buf[0], buf[1], buf[2])
	}

	// 3. Gallery ComposeImages MUST pre-swap R/B for capi.go:frameResponse()
	gf, gok := s.ComposeImages([]string{"gall:2000"})
	if !gok || len(gf.Pixels) < 4 {
		t.Fatal("ComposeImages failed for gall:2000")
	}
	if gf.Pixels[0] != 0xA8 || gf.Pixels[1] != 0xC8 || gf.Pixels[2] != 0xF8 {
		t.Fatalf("ComposeImages pixel(0,0) = (%02X,%02X,%02X), want pre-swapped (A8,C8,F8)", gf.Pixels[0], gf.Pixels[1], gf.Pixels[2])
	}

	// 4. Audio protocol check for BGM played on title
	evs := s.Audio()
	if len(evs) == 0 || evs[0].Kind != audioKindBGM || evs[0].Group != audioNoTarget {
		t.Fatalf("unexpected title audio events: %+v", evs)
	}

	// 5. SelectTitleItem("start") enters gameplay, TitleMenu becomes nil, dialogue renders TextRuns
	step, err := s.SelectTitleItem("start")
	if err != nil || step != core.StepAwaitInput {
		t.Fatalf("SelectTitleItem(start) = (%v, %v), want StepAwaitInput", step, err)
	}
	if s.TitleMenu() != nil {
		t.Fatal("TitleMenu must be nil outside Title screen")
	}
	if !s.State().EngineMessageWindow || s.Choices() != nil {
		t.Fatalf("expected EngineMessageWindow=true and Choices=nil")
	}
	if !s.CgUnlockedByName("gall:2000") {
		t.Fatal("CMD_17(2000) should unlock CG 2000")
	}
	_, _ = s.Compose(unsafe.Pointer(&buf[0]), len(buf))
	if runs := s.TextRuns(); len(runs) == 0 || runs[0].Text != "Hello AIL" {
		t.Fatalf("unexpected dialogue TextRuns: %+v", runs)
	}

	// 6. Save & Load round-trip + distinct Title/Summary + SAVE00.DAT persistence
	if err := s.Save(0, ""); err != nil {
		t.Fatalf("Save(0) failed: %v", err)
	}
	slots := s.Slots()
	if !slots[0].Exists || slots[0].Title != "Chapter1" || slots[0].Summary != "Hello AIL" {
		t.Fatalf("unexpected slot[0]: %+v", slots[0])
	}
	if _, err := os.Stat(filepath.Join(dir, "savedata", "SAVE00.DAT")); err != nil {
		t.Fatalf("SAVE00.DAT not persisted: %v", err)
	}
	if _, err := s.Load(0); err != nil {
		t.Fatalf("Load(0) failed: %v", err)
	}

	// 7. Advance stops voice (kind=4), Close stops all (kind=9)
	_ = s.Audio()
	_, _ = s.Advance()
	evs = s.Audio()
	foundStopVoice := false
	for _, ev := range evs {
		if ev.Kind == audioKindStopVoice {
			foundStopVoice = true
		}
	}
	if !foundStopVoice {
		t.Fatalf("Advance should emit audioKindStopVoice(4), got %+v", evs)
	}
	_ = s.Close()
	evs = s.Audio()
	foundStopAll := false
	for _, ev := range evs {
		if ev.Kind == audioKindStopAll {
			foundStopAll = true
		}
	}
	if !foundStopAll {
		t.Fatalf("Close should emit audioKindStopAll(9), got %+v", evs)
	}
}

func TestUIProfileIsolation(t *testing.T) {
	s := New()
	s.assets = &assetStore{}
	s.dir = "/games/majutai"
	if got := s.detectUIProfile(); got != uiProfileMajutai800 {
		t.Fatalf("majutai detectUIProfile() = %d, want uiProfileMajutai800", got)
	}
	s.dir = "/games/other_ail_title"
	if got := s.detectUIProfile(); got != uiProfileGeneric {
		t.Fatalf("unknown AIL title detectUIProfile() = %d, want uiProfileGeneric", got)
	}
	s.uiProfile = uiProfileGeneric
	if got := s.Info().Title; got != "other_ail_title" {
		t.Fatalf("unknown AIL title Info().Title = %q, want other_ail_title", got)
	}
}

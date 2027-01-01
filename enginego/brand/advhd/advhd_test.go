package advhd

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
	"unsafe"

	"kizuna/enginego/core"
)

// Compile-time assertions for every KizunaEngine interface implemented by Session.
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
)

func rol2Bytes(src []byte) []byte {
	out := make([]byte, len(src))
	for i, b := range src {
		out[i] = (b << 2) | (b >> 6)
	}
	return out
}

func encodeTestPNG(w, h int, c color.RGBA) []byte {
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

func buildTestPNA(w, h int, pngData []byte) []byte {
	var buf bytes.Buffer
	buf.WriteString("PNAP")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(56))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(w))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(h))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(1))
	// Single layer entry (40 bytes)
	_ = binary.Write(&buf, binary.LittleEndian, int32(0)) // kind
	_ = binary.Write(&buf, binary.LittleEndian, int32(0)) // id
	_ = binary.Write(&buf, binary.LittleEndian, int32(0)) // x
	_ = binary.Write(&buf, binary.LittleEndian, int32(0)) // y
	_ = binary.Write(&buf, binary.LittleEndian, int32(w)) // w
	_ = binary.Write(&buf, binary.LittleEndian, int32(h)) // h
	_ = binary.Write(&buf, binary.LittleEndian, int32(0)) // reserved
	_ = binary.Write(&buf, binary.LittleEndian, math.Float64bits(1.0))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(pngData)))
	buf.Write(pngData)
	return buf.Bytes()
}

func buildTestArc(files map[string][]byte) []byte {
	var idx bytes.Buffer
	var body bytes.Buffer
	for name, data := range files {
		_ = binary.Write(&idx, binary.LittleEndian, uint32(len(data)))
		_ = binary.Write(&idx, binary.LittleEndian, uint32(body.Len()))
		u16 := utf16.Encode([]rune(name))
		for _, ch := range u16 {
			_ = binary.Write(&idx, binary.LittleEndian, ch)
		}
		_ = binary.Write(&idx, binary.LittleEndian, uint16(0))
		body.Write(data)
	}
	var out bytes.Buffer
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(files)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(idx.Len()))
	out.Write(idx.Bytes())
	out.Write(body.Bytes())
	return out.Bytes()
}

func TestEndToEndSkinToneBgMovieAndSaveLoad(t *testing.T) {
	dir := t.TempDir()

	// Skin-tone #F8C8A8 PNG & PNA to verify RGBA/BGRA channel integrity.
	skin := color.RGBA{0xF8, 0xC8, 0xA8, 0xFF}
	skinPNG := encodeTestPNG(1280, 720, skin)
	skinPNA := buildTestPNA(1280, 720, skinPNG)

	// Build s00_001.ws2:
	// 1) 0x33 bg01 SKIN.PNG 1 1
	// 2) 0x15 "%LC麻衣" 0
	// 3) 0x14 id=1 "char" "你好世界%K%P" 0
	// 4) 0x35 ev01 "P1MEV_AA.DAT" 1 1 1
	// 5) 0x3a ev01 1 0  (looping background movie!)
	// 6) 0x14 id=2 "char" "动态演出测试%K%P" 0
	// 7) 0x35 movie "ED.DAT" 1 1 1
	// 8) 0x3a movie 0 2 (blocking fullscreen movie!)
	// 9) 0xff + 8-byte tail
	var ws bytes.Buffer
	ws.WriteByte(0x33)
	ws.WriteString("bg01\x00SKIN.PNG\x00")
	ws.Write([]byte{1, 1})

	ws.WriteByte(0x15)
	ws.WriteString("%LC麻衣\x00")
	ws.WriteByte(0)

	ws.WriteByte(0x14)
	_ = binary.Write(&ws, binary.LittleEndian, uint32(1))
	ws.WriteString("char\x00你好世界%K%P\x00")
	ws.WriteByte(0)

	ws.WriteByte(0x35)
	ws.WriteString("ev01\x00P1MEV_AA.DAT\x00")
	ws.Write([]byte{1, 1, 1})

	ws.WriteByte(0x3A)
	ws.WriteString("ev01\x00")
	ws.Write([]byte{1, 0})

	ws.WriteByte(0x14)
	_ = binary.Write(&ws, binary.LittleEndian, uint32(2))
	ws.WriteString("char\x00动态演出测试%K%P\x00")
	ws.WriteByte(0)

	ws.WriteByte(0x35)
	ws.WriteString("movie\x00ED.DAT\x00")
	ws.Write([]byte{1, 1, 1})

	ws.WriteByte(0x3A)
	ws.WriteString("movie\x00")
	ws.Write([]byte{0, 2})

	ws.WriteByte(0xFF)
	ws.Write(make([]byte, 8))

	// Write Rio.arc (base), advhd.arc (UTF-8 override), Graphic.arc, and dummy mp4s.
	if err := os.WriteFile(filepath.Join(dir, "Rio.arc"), buildTestArc(map[string][]byte{
		"start.ws2": rol2Bytes(append([]byte{0xFF}, make([]byte, 8)...)),
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "advhd.arc"), buildTestArc(map[string][]byte{
		"s00_001.ws2": rol2Bytes(ws.Bytes()),
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Graphic.arc"), buildTestArc(map[string][]byte{
		"SKIN.PNG": skinPNG,
		"EV01.PNA": skinPNA,
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "P1MEV_AA.mp4"), []byte("mp4"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "ED.mp4"), []byte("mp4"), 0o644)

	// Verify brand detection.
	b, ok := core.Detect(dir)
	if !ok || b.ID() != "advhd" {
		t.Fatalf("core.Detect = (%v, %v), want advhd", b, ok)
	}

	s := New()
	defer s.Close()
	info, err := s.Open(dir)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if info.Width != 1280 || info.Height != 720 {
		t.Fatalf("unexpected info size %dx%d", info.Width, info.Height)
	}

	// Initially at Title menu.
	if s.CurrentStep() != core.StepAwaitTitle || len(s.TitleMenu()) != 6 {
		t.Fatalf("expected StepAwaitTitle with 6 items, got step=%v len=%d", s.CurrentStep(), len(s.TitleMenu()))
	}

	// Start new game via title menu -> stops at first UTF-8 dialogue with SKIN.PNG.
	step, err := s.SelectTitleItem("start")
	if err != nil || step != core.StepAwaitInput {
		t.Fatalf("SelectTitleItem(start) = (%v, %v), want StepAwaitInput", step, err)
	}
	if len(s.TitleMenu()) != 0 {
		t.Fatalf("TitleMenu() must be nil after leaving title")
	}
	txt := s.Text()
	if txt.Speaker != "麻衣" || txt.Text != "你好世界" {
		t.Fatalf("Text() = %+v, want Speaker=麻衣 Text=你好世界", txt)
	}

	// 1. Verify Compose preserves exact RGBA skin tone #F8C8A8 (with ComposeWritesBGRA=true).
	if !s.ComposeWritesBGRA() {
		t.Fatalf("ComposeWritesBGRA must be true")
	}
	buf := make([]byte, 1280*720*4)
	dirty, err := s.Compose(unsafe.Pointer(&buf[0]), len(buf))
	if err != nil || !dirty {
		t.Fatalf("Compose failed: dirty=%v err=%v", dirty, err)
	}
	// Check top-left pixel (above dialogue box) for exact #F8C8A8.
	if buf[0] != 0xF8 || buf[1] != 0xC8 || buf[2] != 0xA8 || buf[3] != 0xFF {
		t.Fatalf("Compose skin pixel = #%02X%02X%02X%02X, want #F8C8A8FF", buf[0], buf[1], buf[2], buf[3])
	}

	// 2. Verify ComposeImages pre-swaps R/B (#A8C8F8) to cancel capi.go frameResponse swapRB.
	cgFrame, ok := s.ComposeImages([]string{"EV01.PNA#0"})
	if !ok || len(cgFrame.Pixels) < 4 {
		t.Fatalf("ComposeImages failed")
	}
	if cgFrame.Pixels[0] != 0xA8 || cgFrame.Pixels[1] != 0xC8 || cgFrame.Pixels[2] != 0xF8 || cgFrame.Pixels[3] != 0xFF {
		t.Fatalf("ComposeImages pre-swapped pixel = #%02X%02X%02X%02X, want #A8C8F8FF",
			cgFrame.Pixels[0], cgFrame.Pixels[1], cgFrame.Pixels[2], cgFrame.Pixels[3])
	}

	// 3. Save at line 1, then advance to line 2 (looping BgMovie P1MEV_AA.mp4).
	if err := s.Save(1, ""); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	step, err = s.Advance()
	if err != nil || step != core.StepAwaitInput {
		t.Fatalf("Advance to BgMovie line = (%v, %v)", step, err)
	}
	st := s.State()
	if filepath.Base(st.BgMovie) != "P1MEV_AA.mp4" {
		t.Fatalf("State().BgMovie = %q, want P1MEV_AA.mp4", st.BgMovie)
	}
	// When BgMovie is active, top-left background pixels must be transparent (alpha=0) so video shows through.
	dirty, err = s.Compose(unsafe.Pointer(&buf[0]), len(buf))
	if err != nil || !dirty {
		t.Fatalf("Compose under BgMovie failed: %v", err)
	}
	if buf[3] != 0 {
		t.Fatalf("expected transparent canvas alpha=0 under BgMovie, got alpha=%d", buf[3])
	}

	// 4. Advance to blocking ED.mp4 cutscene.
	step, err = s.Advance()
	if err != nil || step != core.StepAwaitMovie {
		t.Fatalf("Advance to ED movie = (%v, %v), want StepAwaitMovie", step, err)
	}
	if filepath.Base(s.CurrentMovie()) != "ED.mp4" || s.MovieSerial() == 0 {
		t.Fatalf("CurrentMovie = %q serial=%d, want ED.mp4", s.CurrentMovie(), s.MovieSerial())
	}
	if _, err := s.FinishMovie(); err != nil {
		t.Fatalf("FinishMovie failed: %v", err)
	}

	// 5. Load slot 1 and verify full state restoration.
	step, err = s.Load(1)
	if err != nil || step != core.StepAwaitInput {
		t.Fatalf("Load(1) = (%v, %v)", step, err)
	}
	if s.Text().Text != "你好世界" || s.State().BgMovie != "" {
		t.Fatalf("Load(1) restored wrong state: text=%+v bgMovie=%q", s.Text(), s.State().BgMovie)
	}

	// 6. Verify 1:1 Title -> Gallery 5-button submenu & Native Sound Config (no crash!).
	s.enterTitle()
	if len(s.TitleMenu()) != 6 {
		t.Fatalf("expected 6 main title buttons, got %d", len(s.TitleMenu()))
	}
	if _, err := s.SelectTitleItem("museum"); err != nil {
		t.Fatal(err)
	}
	if len(s.TitleMenu()) != 5 || s.TitleMenu()[0].Key != "gallery_cg" {
		t.Fatalf("expected 5 gallery submenu buttons, got %+v", s.TitleMenu())
	}
	if _, err := s.SelectTitleItem("gallery_back"); err != nil {
		t.Fatal(err)
	}
	if len(s.TitleMenu()) != 6 {
		t.Fatalf("expected back to 6 main title buttons")
	}
	// Config opens native Sound Config UI directly instead of crashing host router.
	if _, err := s.SelectTitleItem("config"); err != nil {
		t.Fatal(err)
	}
	if s.uiMode != uiConfigSound {
		t.Fatalf("expected uiConfigSound, got %d", s.uiMode)
	}
	// Drag BGM slider and verify Compose succeeds cleanly.
	_, _ = s.Pointer(ptrDrag, 487, 167)
	dirty, err = s.Compose(unsafe.Pointer(&buf[0]), len(buf))
	if err != nil || !dirty {
		t.Fatalf("Compose in uiConfigSound failed: dirty=%v err=%v", dirty, err)
	}
	// Switch to TEXT tab (x=262..388, y=0..72) and verify sliders/toggles take effect live!
	_, _ = s.Pointer(ptrTap, 320, 36)
	if s.uiMode != uiConfigText {
		t.Fatalf("expected uiConfigText after tapping TEXT tab, got %d", s.uiMode)
	}
	_, _ = s.Pointer(ptrDrag, 967, 120) // autoSpeed ~ 50%
	_, _ = s.Pointer(ptrTap, 890, 210)  // スキップ -> 既読のみ (skipAll=false)
	if s.State().SkipUnread {
		t.Fatalf("expected SkipUnread=false after selecting 既読のみ")
	}
	_, _ = s.Pointer(ptrTap, 860, 250) // toggle ceaseSkipOnChoice -> false
	if s.State().CeaseSkip {
		t.Fatalf("expected CeaseSkip=false after toggling checkbox")
	}
	dirty, err = s.Compose(unsafe.Pointer(&buf[0]), len(buf))
	if err != nil || !dirty {
		t.Fatalf("Compose in uiConfigText failed: dirty=%v err=%v", dirty, err)
	}
}

func TestWPAPWebPDecodeAndTransitionWaitMs(t *testing.T) {
	// Real 2x2 lossless VP8L WebP with exact skin-tone #F8C8A8FF.
	webpBytes := []byte{
		0x52, 0x49, 0x46, 0x46, 0x1e, 0x00, 0x00, 0x00,
		0x57, 0x45, 0x42, 0x50, 0x56, 0x50, 0x38, 0x4c,
		0x11, 0x00, 0x00, 0x00, 0x2f, 0x01, 0x40, 0x00,
		0x00, 0x07, 0x50, 0xe4, 0xe2, 0x17, 0xb5, 0xff,
		0x81, 0x88, 0xe8, 0x7f, 0x00, 0x00,
	}
	var wpap bytes.Buffer
	wpap.WriteString("WPAP")
	_ = binary.Write(&wpap, binary.LittleEndian, uint32(0))
	_ = binary.Write(&wpap, binary.LittleEndian, uint32(2))
	_ = binary.Write(&wpap, binary.LittleEndian, uint32(2))
	_ = binary.Write(&wpap, binary.LittleEndian, uint32(1))
	_ = binary.Write(&wpap, binary.LittleEndian, int32(0))
	_ = binary.Write(&wpap, binary.LittleEndian, int32(0))
	_ = binary.Write(&wpap, binary.LittleEndian, int32(0))
	_ = binary.Write(&wpap, binary.LittleEndian, int32(0))
	_ = binary.Write(&wpap, binary.LittleEndian, int32(2))
	_ = binary.Write(&wpap, binary.LittleEndian, int32(2))
	_ = binary.Write(&wpap, binary.LittleEndian, int32(0))
	_ = binary.Write(&wpap, binary.LittleEndian, math.Float64bits(1.0))
	_ = binary.Write(&wpap, binary.LittleEndian, uint32(len(webpBytes)))
	wpap.Write(webpBytes)

	pa, err := parsePNA(wpap.Bytes())
	if err != nil {
		t.Fatalf("parsePNA(WPAP) failed: %v", err)
	}
	ci, _, ok := pa.decodeLayer(0)
	if !ok || ci == nil || len(ci.img.Pix) < 4 {
		t.Fatalf("decodeLayer(WPAP WebP) failed")
	}
	if ci.img.Pix[0] != 0xF8 || ci.img.Pix[1] != 0xC8 || ci.img.Pix[2] != 0xA8 || ci.img.Pix[3] != 0xFF {
		t.Fatalf("WPAP WebP pixel = #%02X%02X%02X%02X, want #F8C8A8FF",
			ci.img.Pix[0], ci.img.Pix[1], ci.img.Pix[2], ci.img.Pix[3])
	}

	// Verify State().WaitMs reports remaining transition duration (prevents 16ms flicker abort).
	s := New()
	s.transActive = true
	s.transDurMs = 500
	s.transProg = 0.2
	if got := s.State().WaitMs; got < 350 || got > 450 {
		t.Fatalf("State().WaitMs during transition = %d, want ~400", got)
	}

	// Verify finishing a replay (0x07 MAINMENU / EVRET) returns to uiGalleryReplay preserving galleryPage.
	s.inReplay = true
	s.galleryPage = 4
	s.returnToTitle()
	if s.uiMode != uiGalleryReplay || s.inTitle || s.galleryPage != 4 || s.inReplay {
		t.Fatalf("replay return state wrong: uiMode=%d inTitle=%v page=%d inReplay=%v",
			s.uiMode, s.inTitle, s.galleryPage, s.inReplay)
	}
}

func TestClassic1024V13ChigiriProfile(t *testing.T) {
	dir := t.TempDir()

	skin := color.RGBA{0xF8, 0xC8, 0xA8, 0xFF}
	skinPNG := encodeTestPNG(1024, 768, skin)
	titlePNA := buildTestPNA(1024, 768, skinPNG)

	// Build v1.3 A001.ws2 (0x11="685", 0x14="46868", 0x15="68" - NO trailing u8!).
	var ws bytes.Buffer
	ws.WriteByte(0x33)
	ws.WriteString("bg01\x00BG00A.PNG\x00")
	ws.Write([]byte{1, 1})

	ws.WriteByte(0x11)
	ws.WriteString("Wait01\x00")
	_ = binary.Write(&ws, binary.LittleEndian, float32(0.01))

	ws.WriteByte(0x15)
	ws.WriteString("%LC里緒\x00")

	ws.WriteByte(0x14)
	_ = binary.Write(&ws, binary.LittleEndian, uint32(1))
	ws.WriteString("char\x00「嗯……」%K%P\x00")

	ws.WriteByte(0xFF)
	ws.Write(make([]byte, 8))

	// Build cg_page01.ws2 with PNG CG + movie variant.
	var cg bytes.Buffer
	cg.WriteByte(0x01)
	cg.WriteByte(0x82)
	_ = binary.Write(&cg, binary.LittleEndian, uint16(105))
	_ = binary.Write(&cg, binary.LittleEndian, float32(1.0))
	_ = binary.Write(&cg, binary.LittleEndian, uint32(0))
	_ = binary.Write(&cg, binary.LittleEndian, uint32(0))
	cg.WriteByte(0x1C)
	cg.WriteString("openCgBrowser\x00ev1001a.png\x00")
	_ = binary.Write(&cg, binary.LittleEndian, uint16(0))
	cg.WriteByte(0)
	cg.WriteByte(0xFF)
	cg.Write(make([]byte, 8))

	// Build replay_exe.ws2 with var[101] page=4, var[110] slot=1 -> var[110]=16 -> C007.
	var rep bytes.Buffer
	rep.WriteByte(0x01)
	rep.WriteByte(0x82)
	_ = binary.Write(&rep, binary.LittleEndian, uint16(101))
	_ = binary.Write(&rep, binary.LittleEndian, float32(4.0))
	_ = binary.Write(&rep, binary.LittleEndian, uint32(0))
	_ = binary.Write(&rep, binary.LittleEndian, uint32(0))
	rep.WriteByte(0x01)
	rep.WriteByte(0x82)
	_ = binary.Write(&rep, binary.LittleEndian, uint16(110))
	_ = binary.Write(&rep, binary.LittleEndian, float32(1.0))
	_ = binary.Write(&rep, binary.LittleEndian, uint32(0))
	_ = binary.Write(&rep, binary.LittleEndian, uint32(0))
	rep.WriteByte(0x09)
	rep.WriteByte(0x00)
	_ = binary.Write(&rep, binary.LittleEndian, uint16(110))
	_ = binary.Write(&rep, binary.LittleEndian, float32(16.0))
	rep.WriteByte(0x07)
	rep.WriteString("C007\x00")
	rep.WriteByte(0xFF)
	rep.Write(make([]byte, 8))

	// VersionInfo.lua containing Lua 5.1 double 1.3; LegacyGame.lua with ".ogg" preceding "BGM18.ogg".
	verLua := []byte{0x1b, 'L', 'u', 'a', 'Q', 0x03, 0xcd, 0xcc, 0xcc, 0xcc, 0xcc, 0xcc, 0xf4, 0x3f}
	legLua := []byte("BgmPlay\x00systembgm\x00getSoundArcFileName\x00BGM\x00.ogg\x00BGM18.ogg\x00")
	infoLua := []byte("TorikoTheMotion\x00")

	if err := os.WriteFile(filepath.Join(dir, "Rio.arc"), buildTestArc(map[string][]byte{
		"cg_page01.ws2":  rol2Bytes(cg.Bytes()),
		"replay_exe.ws2": rol2Bytes(rep.Bytes()),
		"c007.ws2":       rol2Bytes(ws.Bytes()),
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "advhd.arc"), buildTestArc(map[string][]byte{
		"a001.ws2": rol2Bytes(ws.Bytes()),
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Script.arc"), buildTestArc(map[string][]byte{
		"VersionInfo.lua": verLua,
		"LegacyGame.lua":  legLua,
		"GameInfo.lua":    infoLua,
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SysGraphic.arc"), buildTestArc(map[string][]byte{
		"Sys_title.pna": titlePNA,
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Graphic.arc"), buildTestArc(map[string][]byte{
		"BG00A.PNG":   skinPNG,
		"ev1001a.png": skinPNG,
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Bgm.arc"), buildTestArc(map[string][]byte{
		"BGM18.ogg": []byte("OggS"),
	}), 0o644); err != nil {
		t.Fatal(err)
	}

	s := New()
	defer s.Close()
	info, err := s.Open(dir)
	if err != nil {
		t.Fatalf("Open 1024x768 v1.3 failed: %v", err)
	}
	if info.Width != 1024 || info.Height != 768 || info.Title != "虜ノ契 The Motion" {
		t.Fatalf("unexpected 1024 info: %+v", info)
	}
	if !s.ws2V13 || !s.classic1024 {
		t.Fatalf("expected ws2V13=true classic1024=true, got %v %v", s.ws2V13, s.classic1024)
	}
	if s.titleBGM != "BGM18.ogg" {
		t.Fatalf("titleBGM = %q, want BGM18.ogg", s.titleBGM)
	}
	if len(s.cgMetas) != 1 || len(s.replays) != 1 || s.replays[0].id != 16 || s.replays[0].page != 4 {
		t.Fatalf("catalogs mismatch: cg=%d replays=%+v", len(s.cgMetas), s.replays)
	}

	// Start A001.ws2 (v1.3 opcodes) and verify UTF-8 dialogue + skin-tone RGBA #F8C8A8.
	step, err := s.SelectTitleItem("start")
	if err != nil || step != core.StepAwaitInput {
		t.Fatalf("SelectTitleItem(start) = (%v, %v)", step, err)
	}
	if s.Text().Speaker != "里緒" || s.Text().Text != "「嗯……」" {
		t.Fatalf("v1.3 Text() = %+v", s.Text())
	}
	buf := make([]byte, 1024*768*4)
	dirty, err := s.Compose(unsafe.Pointer(&buf[0]), len(buf))
	if err != nil || !dirty {
		t.Fatalf("Compose 1024x768 failed: dirty=%v err=%v", dirty, err)
	}
	if buf[0] != 0xF8 || buf[1] != 0xC8 || buf[2] != 0xA8 || buf[3] != 0xFF {
		t.Fatalf("1024x768 Compose skin pixel = #%02X%02X%02X%02X, want #F8C8A8FF", buf[0], buf[1], buf[2], buf[3])
	}
	// Verify ComposeImages pre-swaps R/B for PNG CG as well.
	cgFrame, ok := s.ComposeImages([]string{"EV1001A.PNG"})
	if !ok || cgFrame.Pixels[0] != 0xA8 || cgFrame.Pixels[1] != 0xC8 || cgFrame.Pixels[2] != 0xF8 {
		t.Fatalf("ComposeImages PNG R/B pre-swap failed")
	}

	// Exercise 1024x768 Title -> Gallery -> Config -> Save/Load UI paths cleanly.
	s.enterTitle()
	_, _ = s.SelectTitleItem("museum")
	_, _ = s.SelectTitleItem("gallery_cg")
	_, _ = s.Compose(unsafe.Pointer(&buf[0]), len(buf))
	_, _ = s.Pointer(ptrTap, 890, 36) // 戻る
	_, _ = s.SelectTitleItem("config")
	if s.uiMode != uiConfigSystem {
		t.Fatalf("expected uiConfigSystem in 1024 profile, got %d", s.uiMode)
	}
	_, _ = s.Pointer(ptrDrag, 704, 463) // BGM slider ~ 50%
	_, _ = s.Compose(unsafe.Pointer(&buf[0]), len(buf))
}

func TestClassic1024ShirabeProfile(t *testing.T) {
	dir := t.TempDir()

	skin := color.RGBA{0xF8, 0xC8, 0xA8, 0xFF}
	skinPNG := encodeTestPNG(1024, 768, skin)
	titlePNA := buildTestPNA(1024, 768, skinPNG)

	// Build standard v2 SA0001.ws2 (0x11="6805", 0x14="468680", 0x15="680" WITH trailing u8!).
	var ws bytes.Buffer
	ws.WriteByte(0x33)
	ws.WriteString("bg01\x00BG_00A.PNG\x00")
	ws.Write([]byte{1, 1})

	ws.WriteByte(0x11)
	ws.WriteString("Wait01\x00")
	ws.WriteByte(0)
	_ = binary.Write(&ws, binary.LittleEndian, float32(0.01))

	ws.WriteByte(0x6E)
	ws.WriteString("@STKEYNAME\x00st01\x00")
	ws.WriteByte(0x6F)
	ws.WriteString("@STKEYNAME\x00")

	ws.WriteByte(0x15)
	ws.WriteString("%LF七绪\x00")
	ws.WriteByte(0)

	ws.WriteByte(0x14)
	_ = binary.Write(&ws, binary.LittleEndian, uint32(1))
	ws.WriteString("char\x00「大家又聚在一起了！」%K%P\x00")
	ws.WriteByte(0)

	ws.WriteByte(0xFF)
	ws.Write(make([]byte, 8))

	// start.ws2 uses standard v2 0x11 ("6805"), verifying detectWS2V13() does NOT misclassify
	// Shirabe as v1.3 even though VersionInfo.lua carries Lua constant 1.3.
	var stWS bytes.Buffer
	stWS.WriteByte(0x11)
	stWS.WriteString("Wait01\x00")
	stWS.WriteByte(0)
	_ = binary.Write(&stWS, binary.LittleEndian, float32(2.0))
	stWS.WriteByte(0x12)
	stWS.WriteString("Wait01\x00")
	stWS.WriteByte(0)
	stWS.WriteByte(0)
	stWS.WriteByte(0xFF)
	stWS.Write(make([]byte, 8))

	// CG_PAGE.ws2 with group 1 (1 missing + 1 valid), group 97 (PATCH01), group 113 (PATCH02).
	var cg bytes.Buffer
	addCG := func(gid float32, img string) {
		cg.WriteByte(0x01)
		cg.WriteByte(0x82)
		_ = binary.Write(&cg, binary.LittleEndian, uint16(105))
		_ = binary.Write(&cg, binary.LittleEndian, gid)
		_ = binary.Write(&cg, binary.LittleEndian, uint32(0))
		_ = binary.Write(&cg, binary.LittleEndian, uint32(0))
		cg.WriteByte(0x1C)
		cg.WriteString("openCgBrowser\x00" + img + "\x00")
		_ = binary.Write(&cg, binary.LittleEndian, uint16(0))
		cg.WriteByte(0)
	}
	addCG(1, "MISSING_M.PNG")
	addCG(1, "EVA001AM.PNG")
	addCG(97, "EVA001AM.PNG")
	addCG(113, "EVA001AM.PNG")
	cg.WriteByte(0xFF)
	cg.Write(make([]byte, 8))

	verLua := []byte{0x1b, 'L', 'u', 'a', 'Q', 0x03, 0xcd, 0xcc, 0xcc, 0xcc, 0xcc, 0xcc, 0xf4, 0x3f}
	legLua := []byte("BgmPlay\x00systembgm\x00getSoundArcFileName\x00.ogg\x00shirabe08.ogg\x00")
	infoLua := []byte("torikonosirabe_motion\x00")

	if err := os.WriteFile(filepath.Join(dir, "Rio.arc"), buildTestArc(map[string][]byte{
		"start.ws2":       rol2Bytes(stWS.Bytes()),
		"CG_PAGE.ws2":     rol2Bytes(cg.Bytes()),
		"CastOffCall.ws2": rol2Bytes(append([]byte{0xFF}, make([]byte, 8)...)),
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "AdvHD.arc"), buildTestArc(map[string][]byte{
		"sa0001.ws2": rol2Bytes(ws.Bytes()),
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Script.arc"), buildTestArc(map[string][]byte{
		"VersionInfo.lua": verLua,
		"LegacyGame.lua":  legLua,
		"GameInfo.lua":    infoLua,
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SysGraphic.arc"), buildTestArc(map[string][]byte{
		"Sys_title.pna":        titlePNA,
		"SYS_GalleryTHCG1.pna": titlePNA,
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Graphic.arc"), buildTestArc(map[string][]byte{
		"BG_00A.PNG":   skinPNG,
		"EVA001AM.PNG": skinPNG,
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Bgm.arc"), buildTestArc(map[string][]byte{
		"shirabe08.ogg": []byte("OggS"),
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Se.arc"), buildTestArc(map[string][]byte{
		"SYS01.ogg": []byte("OggS-ok"),
		"SYS02.ogg": []byte("OggS-cancel"),
		"SYS03.ogg": []byte("OggS-cursor"),
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SysVoice.arc"), buildTestArc(map[string][]byte{
		"title_a.ogg":  []byte("OggS-title"),
		"config_a.ogg": []byte("OggS-config"),
	}), 0o644); err != nil {
		t.Fatal(err)
	}

	s := New()
	defer s.Close()
	info, err := s.Open(dir)
	if err != nil {
		t.Fatalf("Open Shirabe 1024x768 failed: %v", err)
	}
	if info.Width != 1024 || info.Height != 768 {
		t.Fatalf("unexpected Shirabe size: %+v", info)
	}
	if s.ws2V13 {
		t.Fatalf("detectWS2V13 must return false for Shirabe standard v2 WS2")
	}
	if !s.shirabe1024 || s.classic1024 {
		t.Fatalf("expected shirabe1024=true classic1024=false, got %v %v", s.shirabe1024, s.classic1024)
	}
	if s.titleBGM != "shirabe08.ogg" {
		t.Fatalf("titleBGM = %q, want shirabe08.ogg", s.titleBGM)
	}
	if len(s.cgMetas) != 3 || len(s.cgMetas[0].variants) != 1 {
		t.Fatalf("expected 3 CG groups with missing PNG filtered out, got %+v", s.cgMetas)
	}
	if len(s.TitleMenu()) != 5 {
		t.Fatalf("expected 5 main title items, got %d", len(s.TitleMenu()))
	}

	// Start SA0001.ws2, verify v2 dialogue, 0x6F token clear, and exact #F8C8A8 RGBA.
	step, err := s.SelectTitleItem("start")
	if err != nil || step != core.StepAwaitInput {
		t.Fatalf("SelectTitleItem(start) = (%v, %v)", step, err)
	}
	if _, exists := s.tokens["@STKEYNAME"]; exists {
		t.Fatalf("expected 0x6F to clear @STKEYNAME token")
	}
	if s.Text().Speaker != "七绪" || s.Text().Text != "「大家又聚在一起了！」" {
		t.Fatalf("Shirabe Text() = %+v", s.Text())
	}
	buf := make([]byte, 1024*768*4)
	if dirty, err := s.Compose(unsafe.Pointer(&buf[0]), len(buf)); err != nil || !dirty {
		t.Fatalf("Compose Shirabe failed: dirty=%v err=%v", dirty, err)
	}
	if buf[0] != 0xF8 || buf[1] != 0xC8 || buf[2] != 0xA8 || buf[3] != 0xFF {
		t.Fatalf("Shirabe Compose skin pixel = #%02X%02X%02X%02X, want #F8C8A8FF", buf[0], buf[1], buf[2], buf[3])
	}
	if len(s.textRuns) < 2 || s.textRuns[0].Size != 32 || s.textRuns[1].Size != 30 {
		t.Fatalf("Shirabe dialogue font sizes = %+v, want fixed speaker=32 body=30", s.textRuns)
	}
	// Verify long 72-char dialogue keeps the exact same fixed 30px font in 3 lines without clipping.
	s.curText = "看到她展现出宛如可爱宠物般的动作，我想起了去年学园祭时，她听了我们弦乐部的演奏，表达了一起演奏的愿望，然后来到了清莲并向我们打招呼的那一天……。"
	s.dirty = true
	_, _ = s.Compose(unsafe.Pointer(&buf[0]), len(buf))
	if len(s.textRuns) != 4 || s.textRuns[1].Size != 30 {
		t.Fatalf("Shirabe long dialogue fixed-font runs = %+v, want 1 speaker + 3 lines at fixed Size=30", s.textRuns)
	}
	cgFrame, ok := s.ComposeImages([]string{"EVA001AM.PNG"})
	if !ok || cgFrame.Pixels[0] != 0xA8 || cgFrame.Pixels[1] != 0xC8 || cgFrame.Pixels[2] != 0xF8 {
		t.Fatalf("Shirabe ComposeImages R/B pre-swap failed")
	}

	// Exercise multi-page config (System/Text/Sound/Shortcut/Save/Load), UI SEs, SysVoice, and CastOff var[200] persistence.
	s.enterTitle()
	titleEvs := s.Audio()
	hasTitleVoice := false
	for _, ev := range titleEvs {
		if ev.Kind == audioKindVoice && ev.Channel == audioChVoice && strings.HasSuffix(ev.Path, "title_a.ogg") {
			hasTitleVoice = true
		}
	}
	if !hasTitleVoice {
		t.Fatalf("expected title_a.ogg system voice on enterTitle(), got %+v", titleEvs)
	}

	// ptrMove over first title button triggers cursor SE (SYS03.ogg) on isolated UI SE ring;
	// ptrPress must NOT double-trigger cursor SE.
	_, _ = s.Pointer(ptrMove, 800, 60)
	hoverEvs := s.Audio()
	if len(hoverEvs) != 1 || hoverEvs[0].Channel < audioChUISERingBase || !strings.HasSuffix(hoverEvs[0].Path, "sys03.ogg") {
		t.Fatalf("expected SYS03.ogg hover SE on isolated ring, got %+v", hoverEvs)
	}
	_, _ = s.Pointer(ptrPress, 800, 110)
	if pressEvs := s.Audio(); len(pressEvs) != 0 {
		t.Fatalf("ptrPress must not emit hover SE, got %+v", pressEvs)
	}

	_, _ = s.SelectTitleItem("config")
	if s.uiMode != uiConfigSystem {
		t.Fatalf("expected uiConfigSystem, got %d", s.uiMode)
	}
	cfgEvs := s.Audio()
	var hasOkSE, hasCfgVoice bool
	for _, ev := range cfgEvs {
		if ev.Kind == audioKindSE && ev.Channel >= audioChUISERingBase && strings.HasSuffix(ev.Path, "sys01.ogg") {
			hasOkSE = true
		}
		if ev.Kind == audioKindVoice && ev.Channel == audioChVoice && strings.HasSuffix(ev.Path, "config_a.ogg") {
			hasCfgVoice = true
		}
	}
	if !hasOkSE || !hasCfgVoice {
		t.Fatalf("expected SYS01.ogg click SE + config_a.ogg voice on config open, got %+v", cfgEvs)
	}
	_, _ = s.Pointer(ptrTap, 820, 626) // 裸 -> var[200]=1
	if s.castoffState != 1 || s.vars[200] != 1 {
		t.Fatalf("expected castoffState=1 var[200]=1, got %d %v", s.castoffState, s.vars[200])
	}
	_, _ = s.Pointer(ptrTap, 180, 20) // Text tab
	if s.uiMode != uiConfigText {
		t.Fatalf("expected uiConfigText, got %d", s.uiMode)
	}
	_, _ = s.Pointer(ptrTap, 280, 20) // Sound tab
	if s.uiMode != uiConfigSound {
		t.Fatalf("expected uiConfigSound, got %d", s.uiMode)
	}
	_, _ = s.Pointer(ptrTap, 380, 20) // Shortcut tab
	if s.uiMode != uiConfigShortcut {
		t.Fatalf("expected uiConfigShortcut, got %d", s.uiMode)
	}
	_, _ = s.Pointer(ptrTap, 680, 20) // Load tab
	if s.uiMode != uiLoad {
		t.Fatalf("expected uiLoad, got %d", s.uiMode)
	}
	_ = s.Audio()
	_, _ = s.Pointer(ptrTap, 180, 200) // Empty load slot -> cancel/error SYS02.ogg
	emptyEvs := s.Audio()
	if len(emptyEvs) != 1 || emptyEvs[0].Channel < audioChUISERingBase || !strings.HasSuffix(emptyEvs[0].Path, "sys02.ogg") {
		t.Fatalf("expected SYS02.ogg error SE on empty load slot, got %+v", emptyEvs)
	}
	_, _ = s.Compose(unsafe.Pointer(&buf[0]), len(buf))
	// Ensure startNewGame keeps persisted castoffState in var[200]!
	_, _ = s.SelectTitleItem("start")
	if s.vars[200] != 1 {
		t.Fatalf("expected var[200]=1 preserved after startNewGame, got %v", s.vars[200])
	}
}

// buildMultiLayerTestPNA builds a minimal PNAP container with totalLayers layers where
// only bgLayer carries a fullscreen PNG (w x h) and all other layers are empty sentinels.
func buildMultiLayerTestPNA(w, h, totalLayers, bgLayer int, bgPNG []byte) []byte {
	var pna bytes.Buffer
	pna.WriteString("PNAP")
	_ = binary.Write(&pna, binary.LittleEndian, uint32(0))
	_ = binary.Write(&pna, binary.LittleEndian, uint32(w))
	_ = binary.Write(&pna, binary.LittleEndian, uint32(h))
	_ = binary.Write(&pna, binary.LittleEndian, uint32(totalLayers))
	for i := 0; i < totalLayers; i++ {
		_ = binary.Write(&pna, binary.LittleEndian, int32(0))
		_ = binary.Write(&pna, binary.LittleEndian, int32(i))
		_ = binary.Write(&pna, binary.LittleEndian, int32(0))
		_ = binary.Write(&pna, binary.LittleEndian, int32(0))
		if i == bgLayer {
			_ = binary.Write(&pna, binary.LittleEndian, int32(w))
			_ = binary.Write(&pna, binary.LittleEndian, int32(h))
			_ = binary.Write(&pna, binary.LittleEndian, uint32(0))
			_ = binary.Write(&pna, binary.LittleEndian, float64(1.0))
			_ = binary.Write(&pna, binary.LittleEndian, uint32(len(bgPNG)))
		} else {
			_ = binary.Write(&pna, binary.LittleEndian, int32(0))
			_ = binary.Write(&pna, binary.LittleEndian, int32(0))
			_ = binary.Write(&pna, binary.LittleEndian, uint32(0))
			_ = binary.Write(&pna, binary.LittleEndian, float64(0.0))
			_ = binary.Write(&pna, binary.LittleEndian, uint32(0))
		}
	}
	pna.Write(bgPNG)
	return pna.Bytes()
}

// TestUIProfileIsolationAcrossAdvHDTitles verifies that:
// 1. 1280x720 Toriko no Kizuna (even with CastOffCall.ws2, sys_config_P2.pna, sys_config_P6.pna,
//    and SYS_GalleryTHCG1.pna present) is strictly routed to uiProfileKizuna1280 and renders
//    SYS_Title.pna Layer 85 (never misrouted to Shirabe's Layer 66 -> black screen!).
// 2. Unported future AdvHD titles with different SYS_Title.pna layer numbering fall back safely
//    to uiProfileGeneric and auto-render their fullscreen title layer without black-screening.
func TestUIProfileIsolationAcrossAdvHDTitles(t *testing.T) {
	// Case 1: 1280x720 Kizuna with real-world overlapping assets (CastOffCall + sys_config_P2/P6).
	kizunaDir := t.TempDir()
	kizunaBG := encodeTestPNG(1280, 720, color.RGBA{0xF8, 0xC8, 0xA8, 0xFF})
	kizunaTitle := buildMultiLayerTestPNA(1280, 720, 86, 85, kizunaBG)
	dummyPNA := buildMultiLayerTestPNA(1280, 720, 1, 0, encodeTestPNG(8, 8, color.RGBA{1, 2, 3, 255}))
	emptyWS2 := rol2Bytes(append([]byte{0xFF}, make([]byte, 8)...))

	if err := os.WriteFile(filepath.Join(kizunaDir, "Rio.arc"), buildTestArc(map[string][]byte{
		"S00_001.ws2":     emptyWS2,
		"CastOffCall.ws2": emptyWS2,
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kizunaDir, "Script.arc"), buildTestArc(map[string][]byte{
		"GameInfo.lua": []byte("TorikoNoKizuna\x00"),
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kizunaDir, "SysGraphic.arc"), buildTestArc(map[string][]byte{
		"SYS_Title.pna":        kizunaTitle,
		"sys_config_P2.pna":    dummyPNA,
		"sys_config_P6.pna":    dummyPNA,
		"SYS_GalleryTHCG1.pna": dummyPNA,
	}), 0o644); err != nil {
		t.Fatal(err)
	}

	s := New()
	defer s.Close()
	info, err := s.Open(kizunaDir)
	if err != nil {
		t.Fatalf("Open Kizuna failed: %v", err)
	}
	if info.Width != 1280 || info.Height != 720 {
		t.Fatalf("Kizuna size = %dx%d, want 1280x720", info.Width, info.Height)
	}
	if s.uiProfile != uiProfileKizuna1280 || s.shirabe1024 || s.classic1024 {
		t.Fatalf("Kizuna misclassified: uiProfile=%d shirabe1024=%v classic1024=%v", s.uiProfile, s.shirabe1024, s.classic1024)
	}
	if len(s.TitleMenu()) != 6 {
		t.Fatalf("Kizuna TitleMenu len = %d, want 6", len(s.TitleMenu()))
	}
	buf := make([]byte, 1280*720*4)
	if dirty, err := s.Compose(unsafe.Pointer(&buf[0]), len(buf)); err != nil || !dirty {
		t.Fatalf("Compose Kizuna title failed: dirty=%v err=%v", dirty, err)
	}
	if buf[0] != 0xF8 || buf[1] != 0xC8 || buf[2] != 0xA8 || buf[3] != 0xFF {
		t.Fatalf("Kizuna title BG pixel = #%02X%02X%02X%02X, want #F8C8A8FF (Layer 85)", buf[0], buf[1], buf[2], buf[3])
	}

	// Case 2: Unported future 1280x720 AdvHD title whose SYS_Title.pna BG is on Layer 10 (not 85).
	futureDir := t.TempDir()
	futureTitle := buildMultiLayerTestPNA(1280, 720, 20, 10, kizunaBG)
	if err := os.WriteFile(filepath.Join(futureDir, "Rio.arc"), buildTestArc(map[string][]byte{
		"start.ws2": emptyWS2,
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(futureDir, "Script.arc"), buildTestArc(map[string][]byte{
		"GameInfo.lua": []byte("TorikoNoFutureUnported\x00"),
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(futureDir, "SysGraphic.arc"), buildTestArc(map[string][]byte{
		"SYS_Title.pna": futureTitle,
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	s2 := New()
	defer s2.Close()
	if _, err := s2.Open(futureDir); err != nil {
		t.Fatalf("Open future AdvHD failed: %v", err)
	}
	if s2.uiProfile != uiProfileGeneric {
		t.Fatalf("unported future AdvHD uiProfile = %d, want uiProfileGeneric (%d)", s2.uiProfile, uiProfileGeneric)
	}
	clear(buf)
	if dirty, err := s2.Compose(unsafe.Pointer(&buf[0]), len(buf)); err != nil || !dirty {
		t.Fatalf("Compose future AdvHD title failed: dirty=%v err=%v", dirty, err)
	}
	if buf[0] != 0xF8 || buf[1] != 0xC8 || buf[2] != 0xA8 || buf[3] != 0xFF {
		t.Fatalf("future AdvHD fallback title pixel = #%02X%02X%02X%02X, want #F8C8A8FF (auto-found Layer 10)", buf[0], buf[1], buf[2], buf[3])
	}
}

func TestGalleryCGViewSyncsBgMovieBeforeCompose(t *testing.T) {
	dir := t.TempDir()
	mp4A := filepath.Join(dir, "MEVA001_A.mp4")
	mp4B := filepath.Join(dir, "MEVA001_B.mp4")
	if err := os.WriteFile(mp4A, []byte("fake-mp4-a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mp4B, []byte("fake-mp4-b"), 0o644); err != nil {
		t.Fatal(err)
	}

	s := New()
	s.shirabe1024 = true
	s.uiProfile = uiProfileShirabe1024
	s.assets = &assetStore{
		dir: dir,
		videos: map[string]string{
			"meva001_a": mp4A,
			"meva001_b": mp4B,
		},
	}
	s.cgMetas = []cgGroupMeta{
		{
			groupID: 1,
			name:    "CG 01",
			variants: []cgVariantMeta{
				{pna: "EVA001AM.PNG"},
				{movie: "MEVA001_A.DAT"},
				{movie: "MEVA001_B.DAT"},
				{pna: "EVA001BM.PNG"},
			},
		},
	}
	s.inTitle = false
	s.uiMode = uiGalleryCG

	// Click slot 0 thumbnail -> enters uiGalleryCGView on static variant 0.
	tx, ty := s.shirabeCGSlotXY(0)
	if _, err := s.Pointer(ptrTap, int32(tx+20), int32(ty+20)); err != nil {
		t.Fatal(err)
	}
	if s.uiMode != uiGalleryCGView || s.galleryVarIdx != 0 {
		t.Fatalf("after entering gallery CG: mode=%d varIdx=%d, want %d/0", s.uiMode, s.galleryVarIdx, uiGalleryCGView)
	}
	if got := s.State().BgMovie; got != "" {
		t.Fatalf("static variant 0 BgMovie = %q, want empty before Compose", got)
	}

	// Tap -> dynamic variant 1 (MEVA001_A): BgMovie must be synced IMMEDIATELY before Compose!
	if _, err := s.Pointer(ptrTap, 500, 380); err != nil {
		t.Fatal(err)
	}
	if got := s.State().BgMovie; got != mp4A {
		t.Fatalf("dynamic variant 1 BgMovie = %q, want %q before Compose", got, mp4A)
	}

	// Tap -> dynamic variant 2 (MEVA001_B): BgMovie must switch immediately before Compose!
	if _, err := s.Pointer(ptrTap, 500, 380); err != nil {
		t.Fatal(err)
	}
	if got := s.State().BgMovie; got != mp4B {
		t.Fatalf("dynamic variant 2 BgMovie = %q, want %q before Compose", got, mp4B)
	}

	// Tap -> static variant 3: BgMovie must clear immediately before Compose!
	if _, err := s.Pointer(ptrTap, 500, 380); err != nil {
		t.Fatal(err)
	}
	if got := s.State().BgMovie; got != "" {
		t.Fatalf("static variant 3 BgMovie = %q, want empty before Compose", got)
	}

	// Tap -> exits back to uiGalleryCG cleanly.
	if _, err := s.Pointer(ptrTap, 500, 380); err != nil {
		t.Fatal(err)
	}
	if s.uiMode != uiGalleryCG || s.State().BgMovie != "" {
		t.Fatalf("after exiting CG view: mode=%d BgMovie=%q, want %d/empty", s.uiMode, s.State().BgMovie, uiGalleryCG)
	}
}

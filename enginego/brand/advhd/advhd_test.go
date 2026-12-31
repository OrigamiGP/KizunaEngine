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

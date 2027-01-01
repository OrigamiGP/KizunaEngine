package flyingshine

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

func buildLegacyPd(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	capSlots := 32
	const slotSize = 0x11c
	hdrEnd := 0x18 + capSlots*slotSize
	var payload bytes.Buffer
	table := make([]byte, capSlots*slotSize)

	i := 0
	for name, data := range entries {
		off := payload.Len()
		payload.Write(data)
		slot := table[i*slotSize : (i+1)*slotSize]
		copy(slot[:0x100], name)
		binary.LittleEndian.PutUint32(slot[0x108:0x10c], uint32(len(data)))
		binary.LittleEndian.PutUint32(slot[0x10c:0x110], uint32(off))
		binary.LittleEndian.PutUint32(slot[0x114:0x118], 1)
		i++
	}

	out := make([]byte, hdrEnd+payload.Len())
	binary.LittleEndian.PutUint32(out[0:4], uint32(capSlots))
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(entries)))
	binary.LittleEndian.PutUint32(out[12:16], uint32(payload.Len()))
	binary.LittleEndian.PutUint32(out[16:20], 1)
	copy(out[0x18:hdrEnd], table)
	copy(out[hdrEnd:], payload.Bytes())
	return out
}

func makeTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLegacyPdAndNativeUIFlow(t *testing.T) {
	dir := t.TempDir()

	omakeDef := swapNibbles([]byte("NUM $CGcy0001 0\r\nNUM $CGcy0001a 0\r\nNUM $SNs01 0\r\n"))
	if err := os.WriteFile(filepath.Join(dir, "def.pd"), buildLegacyPd(t, map[string][]byte{
		"omake.def": omakeDef,
	}), 0o644); err != nil {
		t.Fatal(err)
	}

	adstart := []byte("WOPEN 0 NOVEL 0 0 640 480\nJF scr\n")
	scr := []byte(
		"GL 0 cy0001\nGI 0 0\n$CGcy0001 = 1\n" +
			"你好，世界。\nTP\n" +
			"『请选择』\n１・选项A\n２・选项B\nCSQ 1 1 1\n" +
			"IF $B = 1 JMP B_PATH\n选择了A。\nTP\nJMP DONE\n" +
			":B_PATH\n选择了B。\nTP\n:DONE\n",
	)
	zkaisou := swapNibbles([]byte("IF $B = 0 JMP LSNS01\r\n:LSNS01\r\nCALL scr\r\nJMP END\r\n:END\r\nWOPEN 0 KAISOU 0 0 640 480\r\n"))
	if err := os.WriteFile(filepath.Join(dir, "script.pd"), buildLegacyPd(t, map[string][]byte{
		"adstart.dsf": adstart,
		"scr.dsf":     scr,
		"zkaisou.dsf": zkaisou,
	}), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "cg.pd"), buildLegacyPd(t, map[string][]byte{
		"x0000.png":   makeTestPNG(t, 640, 480, color.RGBA{10, 20, 30, 255}),
		"x0001.png":   makeTestPNG(t, 160, 96, color.RGBA{40, 60, 120, 255}),
		"x0200.png":   makeTestPNG(t, 640, 480, color.RGBA{90, 70, 110, 255}),
		"x0300.png":   makeTestPNG(t, 640, 480, color.RGBA{80, 60, 100, 255}),
		"x0500.png":   makeTestPNG(t, 640, 480, color.RGBA{70, 60, 90, 255}),
		"x0700.png":   makeTestPNG(t, 640, 480, color.RGBA{110, 80, 90, 255}),
		"x0800.png":   makeTestPNG(t, 640, 480, color.RGBA{100, 80, 95, 255}),
		"x0900.png":   makeTestPNG(t, 640, 480, color.RGBA{120, 80, 95, 255}),
		"scy0001.png": makeTestPNG(t, 96, 288, color.RGBA{180, 120, 80, 255}),
		"cy0001.png":  makeTestPNG(t, 640, 480, color.RGBA{200, 100, 50, 255}),
		"cy0001a.png": makeTestPNG(t, 640, 480, color.RGBA{210, 110, 60, 255}),
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "omake.dat"), []byte{1}, 0o644); err != nil {
		t.Fatal(err)
	}

	sess := New()
	defer sess.Close()
	info, err := sess.Open(dir)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if info.Width != 640 || info.Height != 480 || info.SceneCount != 1 {
		t.Fatalf("Unexpected info: %+v", info)
	}
	if len(sess.cgGroups) != 1 || len(sess.cgGroups[0].variants) != 2 {
		t.Fatalf("Expected 1 CG group with 2 variants, got %+v", sess.cgGroups)
	}

	// Start -> Native Title screen
	step, err := sess.Start(0)
	if err != nil || step != core.StepAwaitTitle {
		t.Fatalf("Expected StepAwaitTitle, got %v, %v", step, err)
	}

	// Title -> Native Omake -> Native CG Grid -> Full CG View -> Back
	_, _ = sess.SelectTitleItem("omake")
	if sess.ui != uiOmake || !sess.State().EngineMessageWindow {
		t.Fatalf("Expected uiOmake with EngineMessageWindow=true")
	}
	_, _ = sess.Pointer(3, 250, 200) // tap x0701 CG鑑賞
	if sess.ui != uiCGGrid {
		t.Fatalf("Expected uiCGGrid, got %v", sess.ui)
	}
	buf := make([]byte, 640*480*4)
	if dirty, err := sess.Compose(unsafe.Pointer(&buf[0]), len(buf)); err != nil || !dirty {
		t.Fatalf("CG grid compose failed: dirty=%v err=%v", dirty, err)
	}
	_, _ = sess.Pointer(3, 80, 90) // tap first 96x72 native thumbnail
	if sess.ui != uiCGView {
		t.Fatalf("Expected uiCGView, got %v", sess.ui)
	}

	// Back to title and start game
	sess.enterTitle()
	step, err = sess.SelectTitleItem("start")
	if err != nil || step != core.StepAwaitInput || sess.Text().Text != "你好，世界。" {
		t.Fatalf("Start failed: step=%v text=%q err=%v", step, sess.Text().Text, err)
	}

	// Open native System -> native Save screen -> tap slot 0 on page 0 -> verify saved
	_, _ = sess.PressKey(27)
	if sess.ui != uiSystem {
		t.Fatalf("Expected uiSystem, got %v", sess.ui)
	}
	_, _ = sess.Pointer(3, 250, 115) // tap Save button on system screen
	if sess.ui != uiSave {
		t.Fatalf("Expected uiSave, got %v", sess.ui)
	}
	_, _ = sess.Pointer(3, 200, 108) // tap slot 0 bar (x=45, y=96, 550x32)
	if !sess.Slots()[0].Exists {
		t.Fatalf("Expected native Save slot 0 to exist")
	}

	// Advance past choice then load slot 0 via native Load screen
	sess.ui = uiNone
	_, _ = sess.Advance()
	_, _ = sess.Choose(1)
	if sess.Text().Text != "选择了B。" {
		t.Fatalf("Expected B_PATH, got %q", sess.Text().Text)
	}
	_, _ = sess.PressKey(27)         // uiSystem
	_, _ = sess.Pointer(3, 250, 155) // tap Load
	if sess.ui != uiLoad {
		t.Fatalf("Expected uiLoad, got %v", sess.ui)
	}
	_, _ = sess.Pointer(3, 200, 108) // tap slot 0 bar
	if sess.ui != uiNone || sess.Text().Text != "你好，世界。" {
		t.Fatalf("Native Load failed: ui=%v text=%q", sess.ui, sess.Text().Text)
	}

	// Verify RGBA color order (ComposeWritesBGRA=true keeps R/G/B intact for Flutter rgba8888)
	if !sess.ComposeWritesBGRA() {
		t.Fatalf("Expected ComposeWritesBGRA() == true so capi.go does not swap R/B on RGBA buffer")
	}
	sess.SetOption(0, false)
	sess.dirty = true
	if dirty, err := sess.Compose(unsafe.Pointer(&buf[0]), len(buf)); err != nil || !dirty {
		t.Fatalf("Stage compose failed: dirty=%v err=%v", dirty, err)
	}
	// cy0001.png was created with RGBA(200, 100, 50, 255)
	if buf[0] != 200 || buf[1] != 100 || buf[2] != 50 || buf[3] != 255 {
		t.Fatalf("Expected true RGBA(200,100,50,255), got (%d,%d,%d,%d)", buf[0], buf[1], buf[2], buf[3])
	}
	// Verify ComposeImages pre-swaps to BGRA for capi.go's swapRB
	galFrame, ok := sess.ComposeImages([]string{"cy0001"})
	if !ok || galFrame.Pixels[0] != 50 || galFrame.Pixels[1] != 100 || galFrame.Pixels[2] != 200 {
		t.Fatalf("Expected ComposeImages pre-swapped BGRA(50,100,200), got ok=%v (%d,%d,%d)", ok, galFrame.Pixels[0], galFrame.Pixels[1], galFrame.Pixels[2])
	}

	// Verify native NVL mode via SetOption(0, true)
	sess.SetOption(0, true)
	if !sess.State().EngineMessageWindow {
		t.Fatalf("Expected EngineMessageWindow=true when showMessageFrame=true")
	}
	if dirty, err := sess.Compose(unsafe.Pointer(&buf[0]), len(buf)); err != nil || !dirty {
		t.Fatalf("NVL compose failed: dirty=%v err=%v", dirty, err)
	}
	if len(sess.TextRuns()) == 0 {
		t.Fatalf("Expected native NVL TextRuns when showMessageFrame=true")
	}
}

func TestUIProfileIsolation(t *testing.T) {
	s := New()
	s.dir = "/games/yumi"
	if got := s.detectUIProfile(); got != uiProfileYumi640 {
		t.Fatalf("yumi detectUIProfile() = %d, want uiProfileYumi640", got)
	}
	s.dir = "/games/other_dsf_title"
	s.scripts = map[string]*scriptFile{}
	s.cgArc = nil
	if got := s.detectUIProfile(); got != uiProfileGeneric {
		t.Fatalf("unknown DSF title detectUIProfile() = %d, want uiProfileGeneric", got)
	}
}

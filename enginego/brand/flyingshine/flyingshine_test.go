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
	capSlots := 16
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

func TestLegacyPdAndSessionFlow(t *testing.T) {
	dir := t.TempDir()

	// Build minimal def.pd (nibble-swapped)
	omakeDef := swapNibbles([]byte("NUM $CGcy0001 0\r\nNUM $SNs01 0\r\n"))
	if err := os.WriteFile(filepath.Join(dir, "def.pd"), buildLegacyPd(t, map[string][]byte{
		"omake.def": omakeDef,
	}), 0o644); err != nil {
		t.Fatal(err)
	}

	// Build script.pd with UTF-8 plain & nibble-swapped scripts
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

	// Build cg.pd
	if err := os.WriteFile(filepath.Join(dir, "cg.pd"), buildLegacyPd(t, map[string][]byte{
		"x0000.png":  makeTestPNG(t, 640, 480, color.RGBA{10, 20, 30, 255}),
		"cy0001.png": makeTestPNG(t, 640, 480, color.RGBA{200, 100, 50, 255}),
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

	// Start -> Title screen
	step, err := sess.Start(0)
	if err != nil || step != core.StepAwaitTitle {
		t.Fatalf("Expected StepAwaitTitle, got %v, %v", step, err)
	}
	if len(sess.TitleMenu()) != 5 {
		t.Fatalf("Expected 5 title buttons, got %d", len(sess.TitleMenu()))
	}

	// Select "start" -> first dialogue beat
	step, err = sess.SelectTitleItem("start")
	if err != nil || step != core.StepAwaitInput {
		t.Fatalf("Expected StepAwaitInput, got %v, %v", step, err)
	}
	if got := sess.Text().Text; got != "你好，世界。" {
		t.Fatalf("Unexpected text: %q", got)
	}

	// Compose frame & verify cy0001 pixel
	buf := make([]byte, 640*480*4)
	dirty, err := sess.Compose(unsafe.Pointer(&buf[0]), len(buf))
	if err != nil || !dirty {
		t.Fatalf("Compose failed: dirty=%v err=%v", dirty, err)
	}
	if buf[0] != 200 || buf[1] != 100 || buf[2] != 50 {
		t.Fatalf("Unexpected pixel RGB: %d,%d,%d", buf[0], buf[1], buf[2])
	}

	// Save & Load round-trip
	if err := sess.Save(0, "test"); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	// Advance -> CSQ choice
	step, err = sess.Advance()
	if err != nil || step != core.StepAwaitChoice {
		t.Fatalf("Expected StepAwaitChoice, got %v, %v", step, err)
	}
	if len(sess.Choices()) != 2 || sess.Choices()[1].Name != "选项B" {
		t.Fatalf("Unexpected choices: %+v", sess.Choices())
	}

	// Choose option 1 (index 1 -> $B = 1 -> B_PATH)
	step, err = sess.Choose(1)
	if err != nil || step != core.StepAwaitInput {
		t.Fatalf("Expected StepAwaitInput after choice, got %v, %v", step, err)
	}
	if got := sess.Text().Text; got != "选择了B。" {
		t.Fatalf("Expected B_PATH text, got %q", got)
	}

	// Reload slot 0 -> restores first beat
	step, err = sess.Load(0)
	if err != nil || step != core.StepAwaitInput || sess.Text().Text != "你好，世界。" {
		t.Fatalf("Load mismatch: step=%v text=%q err=%v", step, sess.Text().Text, err)
	}
}

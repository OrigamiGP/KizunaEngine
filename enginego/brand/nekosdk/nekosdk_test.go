package nekosdk

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"image"
	"os"
	"path/filepath"
	"testing"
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

func buildTestPak4A(t *testing.T, items []struct {
	name []byte
	data []byte
}) string {
	t.Helper()
	var idx bytes.Buffer
	var payloads [][]byte
	for _, it := range items {
		var zb bytes.Buffer
		zw := zlib.NewWriter(&zb)
		_, _ = zw.Write(it.data)
		_ = zw.Close()
		enc := zb.Bytes()
		key := byte((len(enc) >> 3) + 0x22)
		for i := 0; i < 4 && i < len(enc); i++ {
			enc[i] ^= key
			key <<= 3
		}
		payloads = append(payloads, enc)
	}

	// Calculate index size
	idxLen := 4 // trailing zero nlen
	for _, it := range items {
		idxLen += 4 + len(it.name) + 1 + 8
	}
	dataOff := uint32(14 + idxLen)
	for i, it := range items {
		nlen := uint32(len(it.name) + 1)
		_ = binary.Write(&idx, binary.LittleEndian, nlen)
		idx.Write(it.name)
		idx.WriteByte(0)
		h := nekoNameHash(it.name)
		_ = binary.Write(&idx, binary.LittleEndian, dataOff^h)
		_ = binary.Write(&idx, binary.LittleEndian, uint32(len(payloads[i]))^h)
		dataOff += uint32(len(payloads[i]))
	}
	_ = binary.Write(&idx, binary.LittleEndian, uint32(0))

	var file bytes.Buffer
	file.WriteString("NEKOPACK4A")
	_ = binary.Write(&file, binary.LittleEndian, uint32(idx.Len()))
	file.Write(idx.Bytes())
	for _, p := range payloads {
		file.Write(p)
	}
	p := filepath.Join(t.TempDir(), "test.pak")
	if err := os.WriteFile(p, file.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestNekoPack4ASignedHashAndDecode(t *testing.T) {
	// Include a non-ASCII Shift-JIS byte (0x83, 0x5E) to verify signed int8 sum hash!
	sjisName := []byte{'a', 0x83, 0x5E, '.', 't', 'x', 't'}
	p := buildTestPak4A(t, []struct {
		name []byte
		data []byte
	}{
		{name: []byte("hello.txt"), data: []byte("NEKOSDK_OK")},
		{name: sjisName, data: []byte("SJIS_HASH_OK")},
	})
	arc, err := OpenNekoArchive(p)
	if err != nil {
		t.Fatalf("OpenNekoArchive failed: %v", err)
	}
	defer arc.Close()

	got1, err := arc.Read("hello.txt")
	if err != nil || string(got1) != "NEKOSDK_OK" {
		t.Fatalf("got %q err=%v", string(got1), err)
	}
	got2, err := arc.Read(decodeSJISBytes(sjisName))
	if err != nil || string(got2) != "SJIS_HASH_OK" {
		t.Fatalf("signed-char SJIS hash failed: got %q err=%v", string(got2), err)
	}
}

func TestDecodeBMP24WithAlphaSkinTone(t *testing.T) {
	// 1x1 24-bit BMP with skin tone RGB=(0xF8, 0xC8, 0xA8) -> stored in BMP as BGR=(0xA8, 0xC8, 0xF8) + 1 pad byte
	raw := make([]byte, 54+4)
	raw[0], raw[1] = 'B', 'M'
	binary.LittleEndian.PutUint32(raw[10:14], 54)
	binary.LittleEndian.PutUint32(raw[14:18], 40)
	binary.LittleEndian.PutUint32(raw[18:22], 1)
	binary.LittleEndian.PutUint32(raw[22:26], 1)
	binary.LittleEndian.PutUint16(raw[26:28], 1)
	binary.LittleEndian.PutUint16(raw[28:30], 24)
	raw[54], raw[55], raw[56] = 0xA8, 0xC8, 0xF8

	img, err := decodeBMP(raw)
	if err != nil {
		t.Fatalf("decodeBMP failed: %v", err)
	}
	applyAlphaMask(img, []byte{0x80})
	if img.Pix[0] != 0xF8 || img.Pix[1] != 0xC8 || img.Pix[2] != 0xA8 || img.Pix[3] != 0x80 {
		t.Fatalf("unexpected RGBA pixel: %x %x %x %x", img.Pix[0], img.Pix[1], img.Pix[2], img.Pix[3])
	}
}

func TestComposeWritesBGRAAndSkinTonePreserved(t *testing.T) {
	s := New()
	if !s.ComposeWritesBGRA() {
		t.Fatal("ComposeWritesBGRA must return true so capi does not swap RGBA into cyan")
	}
	skin := image.NewRGBA(image.Rect(0, 0, s.width, s.height))
	for i := 0; i < len(skin.Pix); i += 4 {
		skin.Pix[i+0] = 0xF8
		skin.Pix[i+1] = 0xC8
		skin.Pix[i+2] = 0xA8
		skin.Pix[i+3] = 0xFF
	}
	s.imgCache["cg/skin.bmp"] = skin
	s.ui = uiNone
	s.activeSprites[100] = spriteObj{Path: "cg/skin.bmp", ScaleX: 1000, ScaleY: 1000, Alpha: 256, Visible: true}
	s.dirty = true

	buf := make([]byte, s.width*s.height*4)
	dirty, err := s.Compose(unsafe.Pointer(&buf[0]), len(buf))
	if err != nil || !dirty {
		t.Fatalf("Compose failed: dirty=%v err=%v", dirty, err)
	}
	if buf[0] != 0xF8 || buf[1] != 0xC8 || buf[2] != 0xA8 || buf[3] != 0xFF {
		t.Fatalf("Compose color channel corrupted: got %x %x %x %x", buf[0], buf[1], buf[2], buf[3])
	}

	// ComposeImages must pre-swap R/B to compensate for capi.go unconditional swapRB
	frame, ok := s.ComposeImages([]string{"cg/skin.bmp"})
	if !ok || len(frame.Pixels) < 4 {
		t.Fatal("ComposeImages failed")
	}
	if frame.Pixels[0] != 0xA8 || frame.Pixels[1] != 0xC8 || frame.Pixels[2] != 0xF8 || frame.Pixels[3] != 0xFF {
		t.Fatalf("ComposeImages must pre-swap R/B, got %x %x %x %x", frame.Pixels[0], frame.Pixels[1], frame.Pixels[2], frame.Pixels[3])
	}
}

func TestParseAdvScript2Minimal(t *testing.T) {
	var b bytes.Buffer
	b.WriteString(advScriptMagic)
	_ = binary.Write(&b, binary.LittleEndian, uint32(1))
	var ints [53]int32
	ints[0] = 7  // ID
	ints[3] = 5  // Text op
	ints[36] = 8 // Next ID
	for _, v := range ints {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	lbl := []byte("label\x00")
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(lbl)))
	b.Write(lbl)
	for i := 0; i < 32; i++ {
		var s []byte
		if i == 0 {
			s = []byte("桃华\x00")
		} else if i == 1 {
			s = []byte("你好\x00")
		} else {
			s = []byte{0}
		}
		_ = binary.Write(&b, binary.LittleEndian, uint32(len(s)))
		b.Write(s)
	}

	sc, err := ParseAdvScript2(b.Bytes())
	if err != nil {
		t.Fatalf("ParseAdvScript2 failed: %v", err)
	}
	n := sc.Node(7)
	if n == nil || n.Op != 5 || n.Ints[36] != 8 {
		t.Fatalf("unexpected node: %+v", n)
	}
	if decodeText(n.Strs[0]) != "桃华" || decodeText(n.Strs[1]) != "你好" {
		t.Fatalf("unexpected text: %q / %q", decodeText(n.Strs[0]), decodeText(n.Strs[1]))
	}
}

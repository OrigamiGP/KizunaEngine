package tactics

import (
	"encoding/binary"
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

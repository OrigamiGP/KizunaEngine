package session

import (
	"encoding/binary"
	"testing"
	"unsafe"

	"kizuna/enginego/brand/kaguya/classic"
	"kizuna/enginego/brand/kaguya/format"
	"kizuna/enginego/brand/kaguya/gamesys"
	"kizuna/enginego/brand/kaguya/gfx"
	"kizuna/enginego/core"
)

// Compile-time assertions for all core interfaces implemented by kaguya Session.
var (
	_ core.Engine              = (*Session)(nil)
	_ core.OpenerExtras        = (*Session)(nil)
	_ core.Closer              = (*Session)(nil)
	_ core.StepReporter        = (*Session)(nil)
	_ core.TextRunReporter     = (*Session)(nil)
	_ core.KeyReceiver         = (*Session)(nil)
	_ core.WheelReceiver       = (*Session)(nil)
	_ core.SlotPreviewer       = (*Session)(nil)
	_ core.AudioNotifier       = (*Session)(nil)
	_ core.SerialAudioNotifier = (*Session)(nil)
)

// TestComposeWritesBGRAAndSkinToneContract verifies that all three kaguya
// session types report ComposeWritesBGRA() == false so capi.go's swapRB turns
// kaguya's internal BGRA8888 surfaces into Flutter's RGBA8888 without cyan skin.
func TestComposeWritesBGRAAndSkinToneContract(t *testing.T) {
	s := New()
	if s.ComposeWritesBGRA() {
		t.Fatal("session.Session.ComposeWritesBGRA must return false so capi.go swaps BGRA -> RGBA")
	}
	if (&classic.Session{}).ComposeWritesBGRA() {
		t.Fatal("classic.Session.ComposeWritesBGRA must return false so capi.go swaps BGRA -> RGBA")
	}
	if (&gamesys.Session{}).ComposeWritesBGRA() {
		t.Fatal("gamesys.Session.ComposeWritesBGRA must return false so capi.go swaps BGRA -> RGBA")
	}

	// Render a skin-tone #F8C8A8 (0xFFF8C8A8) frame through Session.Compose
	// and verify that applying capi.go's swapRB produces exact RGBA #F8C8A8.
	s.opened = true
	s.frame = gfx.New(2, 2)
	skinSurf := gfx.New(2, 2)
	skinSurf.Clear(0xFFF8C8A8)
	s.preview = core.Frame{Width: 2, Height: 2, Pixels: skinSurf.Pix}

	buf := make([]byte, 2*2*4)
	dirty, err := s.Compose(unsafe.Pointer(&buf[0]), len(buf))
	if err != nil {
		t.Fatalf("Compose failed: %v", err)
	}
	if !dirty {
		t.Fatal("Compose expected dirty=true on first frame")
	}
	// Raw Compose output must be BGRA: B=0xA8, G=0xC8, R=0xF8, A=0xFF.
	if buf[0] != 0xA8 || buf[1] != 0xC8 || buf[2] != 0xF8 || buf[3] != 0xFF {
		t.Fatalf("raw Compose pixel = [%02X %02X %02X %02X], want BGRA [A8 C8 F8 FF]", buf[0], buf[1], buf[2], buf[3])
	}
	// Simulate capi.go swapRB when !ComposeWritesBGRA(): must yield RGBA #F8C8A8.
	for i := 0; i < len(buf); i += 4 {
		buf[i], buf[i+2] = buf[i+2], buf[i]
	}
	if buf[0] != 0xF8 || buf[1] != 0xC8 || buf[2] != 0xA8 || buf[3] != 0xFF {
		t.Fatalf("swapped pixel = [%02X %02X %02X %02X], want RGBA [F8 C8 A8 FF]", buf[0], buf[1], buf[2], buf[3])
	}
}

func buildMessageDatV4(names, choices, texts [][]byte) []byte {
	var out []byte
	out = append(out, "[SCR-MESSAGE]ver4.0"...)
	out = append(out, 0, 0) // unencrypted
	out = binary.LittleEndian.AppendUint32(out, uint32(len(names)))
	for _, b := range names {
		out = binary.LittleEndian.AppendUint16(out, uint16(len(b)))
		out = append(out, b...)
	}
	out = binary.LittleEndian.AppendUint32(out, uint32(len(choices)))
	for _, b := range choices {
		out = binary.LittleEndian.AppendUint16(out, uint16(len(b)))
		out = append(out, b...)
	}
	out = binary.LittleEndian.AppendUint32(out, uint32(len(texts)))
	for _, b := range texts {
		blk := make([]byte, 0, 4+len(b)+1)
		blk = binary.LittleEndian.AppendUint32(blk, uint32(len(b)))
		blk = append(blk, b...)
		blk = append(blk, 0) // 0 voices
		out = binary.LittleEndian.AppendUint32(out, uint32(len(blk)))
		out = append(out, blk...)
	}
	out = binary.LittleEndian.AppendUint32(out, 0) // 0 commands
	return out
}

func TestParseMessageUTF8AndTunnel(t *testing.T) {
	// 1. Pure Simplified UTF-8 message.dat with U+E000 protagonist placeholder.
	rawUTF8 := buildMessageDatV4(
		[][]byte{[]byte("瑠璃香"), []byte("\ue000")},
		[][]byte{[]byte("查看序章")},
		[][]byte{[]byte("「刚好，现在我住的公寓没有管理员呢～」"), []byte("我——\ue000在生粹庄开始了新生活。")},
	)
	msg, err := format.ParseMessage(rawUTF8)
	if err != nil {
		t.Fatalf("ParseMessage UTF-8 failed: %v", err)
	}
	if msg.Names[0] != "瑠璃香" || msg.Names[1] != "\ue000" {
		t.Fatalf("unexpected names: %q", msg.Names)
	}
	if msg.Choices[0] != "查看序章" {
		t.Fatalf("unexpected choice: %q", msg.Choices[0])
	}
	if msg.Texts[0] != "「刚好，现在我住的公寓没有管理员呢～」" || msg.Texts[1] != "我——\ue000在生粹庄开始了新生活。" {
		t.Fatalf("unexpected texts: %q", msg.Texts)
	}

	// 2. SJIS-tunnel message.dat with sjis_ext.bin (0x81 0x01 -> '说', 0x81 0x02 -> '你', 0xF0 0x40 -> U+E000).
	tunnel := make([]byte, 4)
	binary.LittleEndian.PutUint16(tunnel[0:], uint16('说'))
	binary.LittleEndian.PutUint16(tunnel[2:], uint16('你'))
	rawTunnel := buildMessageDatV4(
		[][]byte{{0xF0, 0x40}},
		nil,
		[][]byte{{0x81, 0x01, 0x81, 0x02, 0xF0, 0x40}},
	)
	msgT, err := format.ParseMessageWithTunnel(rawTunnel, tunnel)
	if err != nil {
		t.Fatalf("ParseMessageWithTunnel failed: %v", err)
	}
	if msgT.Names[0] != "\ue000" || msgT.Texts[0] != "说你\ue000" {
		t.Fatalf("unexpected tunnel decode: names=%q texts=%q", msgT.Names, msgT.Texts)
	}
}

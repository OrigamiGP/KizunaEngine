package format

import (
	"encoding/binary"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// NativeSlots reports the LINK editions with the same SCR [SAVE] table.
// The read-history section count remains specific to the UI generation.
func (p *Params) NativeSlots() bool {
	if p == nil {
		return false
	}
	switch p.Version {
	case "[SCR-PARAMS]v04", "[SCR-PARAMS]v05", "[SCR-PARAMS]v05.1",
		"[SCR-PARAMS]v05.2", "[SCR-PARAMS]v05.3", "[SCR-PARAMS]v05.4",
		"[SCR-PARAMS]v05.5", "[SCR-PARAMS]v05.6", "[SCR-PARAMS]v05.7", "[SCR-PARAMS]v05.8":
		return true
	}
	return false
}

// Some fan editions replace message.dat in place. The version and flags
// still describe the Japanese container, so sample dialogue once per table.
// The reader is copied and voice references remain UTF-16 in both editions.
func messageDecoder(r kaguyaReader, encrypted bool, key byte) func([]byte) string {
	return messageDecoderWithTunnel(r, encrypted, key, nil)
}

func messageDecoderWithTunnel(r kaguyaReader, encrypted bool, key byte, tunnel []byte) func([]byte) string {
	for range 2 {
		for range r.count(2) {
			r.take(int(r.u16()))
			if r.err != nil {
				return decodeCP932
			}
		}
	}
	var sample []byte
	for range min(96, r.count(4)) {
		block := r.take(int(r.i32()))
		if len(block) < 5 || len(block) > 1<<20 {
			break
		}
		if encrypted {
			block = xorCopy(block, key)
		}
		row := kaguyaReader{data: block}
		sample = append(sample, row.take(int(row.i32()))...)
		if len(sample) >= 8192 {
			break
		}
	}
	return sampleDecoderWithTunnel(sample, tunnel)
}

func sampleDecoder(sample []byte) func([]byte) string {
	return sampleDecoderWithTunnel(sample, nil)
}

func sampleDecoderWithTunnel(sample, tunnel []byte) func([]byte) string {
	if isUTF8CJK(sample) {
		return decodeUTF8
	}
	if len(tunnel) >= 2 && len(tunnel)%2 == 0 && hasTunnelPairs(sample) {
		return makeTunnelDecoder(tunnel)
	}
	kana, narrow := 0, 0
	for _, c := range decodeCP932(sample) {
		if c >= 0x3041 && c <= 0x30ff {
			kana++
		}
		if c >= 0xff61 && c <= 0xff9f {
			narrow++
		}
	}
	if narrow > 20 && narrow > 3*kana && narrow*6 > len(sample) {
		chinese := decodeGBK(sample)
		if strings.Count(chinese, "\ufffd")*40 < narrow && strings.Count(chinese, "的")+strings.Count(chinese, "了")+strings.Count(chinese, "，") >= 3 {
			return decodeGBK
		}
	}
	return decodeCP932
}

// isUTF8CJK strictly requires valid UTF-8 with 3-byte CJK/kana/fullwidth runes
// and rejects accidental 2-byte Latin/Cyrillic collisions from CP932/GBK.
func isUTF8CJK(sample []byte) bool {
	if len(sample) == 0 || !utf8.Valid(sample) {
		return false
	}
	cjk, bogus := 0, 0
	for _, r := range string(sample) {
		switch {
		case r >= 0x3000 && r <= 0x9fff, r >= 0xff00 && r <= 0xffef:
			cjk++
		case r >= 0x00c0 && r <= 0x04ff:
			bogus++
		}
	}
	return cjk >= 3 && bogus == 0
}

func decodeUTF8(b []byte) string {
	return string(b)
}

var tunnelTrailIndex = func() [256]int {
	var idx [256]int
	for i := range idx {
		idx[i] = -1
	}
	pos := 0
	for b := 1; b < 0x40; b++ {
		if b == 0x09 || b == 0x0a || b == 0x0d || b == 0x20 || b == 0x2c {
			continue
		}
		idx[b] = pos
		pos++
	}
	return idx
}()

func hasTunnelPairs(sample []byte) bool {
	hits := 0
	for i := 0; i < len(sample); {
		c := sample[i]
		if (c >= 0x81 && c <= 0x9f) || (c >= 0xe0 && c <= 0xfc) {
			if i+1 < len(sample) {
				if tunnelTrailIndex[sample[i+1]] >= 0 {
					hits++
				}
				i += 2
				continue
			}
		}
		i++
	}
	return hits > 0
}

func makeTunnelDecoder(raw []byte) func([]byte) string {
	table := make([]rune, len(raw)/2)
	for i := range table {
		table[i] = rune(binary.LittleEndian.Uint16(raw[i*2:]))
	}
	return func(b []byte) string {
		var out strings.Builder
		out.Grow(len(b))
		start := 0
		flushCP932 := func(end int) {
			if end > start {
				out.WriteString(decodeCP932(b[start:end]))
			}
		}
		for i := 0; i < len(b); {
			c := b[i]
			if (c >= 0x81 && c <= 0x9f) || (c >= 0xe0 && c <= 0xfc) {
				if i+1 < len(b) {
					t := b[i+1]
					if ti := tunnelTrailIndex[t]; ti >= 0 {
						flushCP932(i)
						lead := int(c - 0x81)
						if c >= 0xe0 {
							lead = int(c-0xe0) + 31
						}
						idx := lead*58 + ti
						if idx >= 0 && idx < len(table) {
							out.WriteRune(table[idx])
						} else {
							out.WriteRune('\ufffd')
						}
						i += 2
						start = i
						continue
					}
					if c == 0xf0 && (t == 0x40 || t == 0x41) {
						flushCP932(i)
						out.WriteRune(0xe000 + rune(t-0x40))
						i += 2
						start = i
						continue
					}
					i += 2
					continue
				}
			}
			i++
		}
		flushCP932(len(b))
		return out.String()
	}
}

func decodeGBK(b []byte) string {
	var text strings.Builder
	start := 0
	// A trail byte can itself be F0. Only inspect complete glyph boundaries.
	for pos := 0; pos+1 < len(b); {
		if b[pos] == 0xf0 && (b[pos+1] == 0x40 || b[pos+1] == 0x41) {
			part, _ := simplifiedchinese.GBK.NewDecoder().Bytes(b[start:pos])
			text.Write(part)
			text.WriteRune(0xe000 + rune(b[pos+1]-0x40))
			start = pos + 2
		}
		if b[pos] >= 0x81 && b[pos] <= 0xfe {
			pos++
		}
		pos++
	}
	part, _ := simplifiedchinese.GBK.NewDecoder().Bytes(b[start:])
	if start == 0 {
		return string(part)
	}
	text.Write(part)
	return text.String()
}

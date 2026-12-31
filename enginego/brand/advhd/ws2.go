package advhd

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
)

type ws2Choice struct {
	ID         uint16
	Text       string
	Tag        uint16
	JumpInside bool
	JumpOff    uint32
	TargetFile string
}

type ws2Instr struct {
	Off     uint32
	Op      byte
	Mode    byte
	B       [4]byte
	U16     [3]uint16
	U32     [3]uint32
	F       [6]float32
	S       [3]string
	Frames  []uint16
	Names   []string
	Choices []ws2Choice
}

type ws2Script struct {
	Name       string
	Code       []ws2Instr
	OffsetToPC map[uint32]int
}

func (sc *ws2Script) indexOf(off uint32) int {
	if idx, ok := sc.OffsetToPC[off]; ok {
		return idx
	}
	// Fallback: first instruction at or after off.
	for i := range sc.Code {
		if sc.Code[i].Off >= off {
			return i
		}
	}
	return len(sc.Code)
}

// Complete AdvHD v2 narrow-string WS2 operand signature table
// (verified 209/209 zero-error against all Toriko no Kizuna scripts).
var ws2Sigs = map[byte]string{
	0x00: "",
	0x01: "01544",
	0x02: "4",
	0x04: "A8",
	0x05: "",
	0x06: "4",
	0x07: "A8",
	0x08: "0",
	0x09: "015",
	0x0a: "15",
	0x0b: "10",
	0x0c: "1071",
	0x0d: "115",
	0x0e: "110",
	0x11: "6805",
	0x12: "680A8",
	0x13: "",
	0x14: "468680",
	0x15: "680",
	0x16: "00",
	0x17: "",
	0x18: "068",
	0x19: "",
	0x1a: "68",
	0x1b: "0",
	0x1c: "686810",
	0x1d: "1",
	0x1e: "68A8551105",
	0x1f: "685",
	0x20: "6851",
	0x21: "68111",
	0x22: "680",
	0x28: "68A8551101105",
	0x29: "685",
	0x2a: "6851",
	0x2b: "68",
	0x2c: "68",
	0x2d: "680",
	0x2e: "",
	0x2f: "6815",
	0x30: "685",
	0x32: "A8",
	0x33: "68A800",
	0x34: "68A800",
	0x35: "68A8000",
	0x36: "68555555500",
	0x37: "68",
	0x38: "680",
	0x39: "680071",
	0x3a: "6800",
	0x3b: "686811155555555",
	0x3c: "68",
	0x3d: "1",
	0x3e: "",
	0x3f: "76",
	0x40: "68A80",
	0x41: "680",
	0x42: "681",
	0x43: "68",
	0x44: "68680",
	0x45: "6815555",
	0x46: "68105555",
	0x47: "68681005555515",
	0x48: "6868100A8",
	0x49: "6868A8",
	0x4a: "6868",
	0x4b: "68115555",
	0x4c: "681105555",
	0x4d: "686811005555515",
	0x4e: "68681100A8",
	0x4f: "68681A8",
	0x50: "68681",
	0x51: "6868150",
	0x52: "68685150A8",
	0x53: "6868",
	0x54: "6868A8",
	0x55: "6868",
	0x56: "680155555555555055550168168A85",
	0x57: "681",
	0x58: "6868",
	0x59: "68681",
	0x5a: "6871",
	0x5b: "6810",
	0x5c: "68",
	0x5d: "68680",
	0x5e: "6855",
	0x5f: "A8",
	0x60: "1111",
	0x61: "05555",
	0x62: "68",
	0x63: "680",
	0x64: "0",
	0x65: "10550A8",
	0x66: "A8",
	0x67: "001555550",
	0x68: "0",
	0x69: "68005555515",
	0x6a: "68100A8",
	0x6b: "6868",
	0x6c: "6855",
	0x6d: "6855000",
	0x6e: "9868",
	0x6f: "98",
	0x70: "981",
	0x71: "",
	0x72: "981198",
	0x73: "98981",
	0x74: "9898",
	0x75: "9868",
	0x78: "68A8000",
	0x79: "68685",
	0x7a: "68A8500A8",
	0x7b: "68A8",
	0x7c: "68685",
	0x7d: "685",
	0x7e: "68",
	0x7f: "6855555",
	0x80: "68",
	0x81: "680A8550",
	0x82: "68A85",
	0x83: "686855",
	0x84: "686868515",
	0x85: "686805",
	0x86: "68555",
	0x87: "685",
	0x88: "686868515",
	0x89: "6855",
	0x8a: "6868000",
	0x8c: "68A8680068A8",
	0x8d: "46868001A8",
	0x8e: "46868001A8",
	0x8f: "68A8",
	0x90: "68",
	0x91: "",
	0x96: "15555",
	0x97: "105555",
	0x98: "681005555515",
	0x99: "68100A8",
	0x9a: "",
	0x9b: "68100A8",
	0x9c: "6868100A8",
	0x9d: "68",
	0x9e: "681",
	0x9f: "680",
	0xa0: "6815",
	0xa1: "681",
	0xa2: "681",
	0xa3: "680",
	0xa4: "68",
	0xa5: "6810",
	0xa6: "68",
	0xa7: "68",
	0xa8: "6868",
	0xaf: "0",
	0xb0: "0",
	0xb4: "6868105555",
	0xb5: "68681005555515",
	0xb6: "6868100A8",
	0xb7: "6868",
	0xc8: "68",
	0xc9: "68A8",
	0xca: "68A8",
	0xcb: "6868",
	0xcc: "68",
	0xcd: "68",
	0xce: "681",
	0xcf: "68",
	0xd0: "680",
	0xd1: "680",
	0xd2: "680",
	0xd3: "685",
	0xd4: "685",
	0xd5: "685",
	0xd6: "6868",
	0xd7: "68",
	0xd8: "68",
	0xd9: "6855",
	0xda: "685",
	0xdb: "685",
	0xdc: "680",
	0xdd: "685",
	0xde: "685",
	0xdf: "685",
	0xe0: "68",
	0xe1: "68",
	0xe2: "68",
	0xe3: "68",
	0xe4: "68",
	0xe5: "68",
	0xe6: "",
	0xf0: "0",
	0xf8: "0",
	0xf9: "68",
	0xfa: "",
	0xfb: "0",
	0xfc: "1",
	0xfd: "",
	0xfe: "",
}

var ws2SigsV13 map[byte]string

func init() {
	ws2SigsV13 = make(map[byte]string, len(ws2Sigs))
	for k, v := range ws2Sigs {
		ws2SigsV13[k] = v
	}
	// AdvHD v1.3 (e.g. Toriko no Chigiri The Motion) omits the trailing u8 byte on 0x11, 0x14, 0x15.
	ws2SigsV13[0x11] = "685"
	ws2SigsV13[0x14] = "46868"
	ws2SigsV13[0x15] = "68"
}

func ror2Bytes(src []byte) []byte {
	out := make([]byte, len(src))
	for i, b := range src {
		out[i] = (b >> 2) | (b << 6)
	}
	return out
}

func parseWS2(name string, raw []byte) (*ws2Script, error) {
	return parseWS2Version(name, raw, false)
}

func parseWS2Version(name string, raw []byte, preferV13 bool) (*ws2Script, error) {
	primary, fallback := ws2Sigs, ws2SigsV13
	if preferV13 {
		primary, fallback = ws2SigsV13, ws2Sigs
	}
	sc, err := parseWS2WithSigs(name, raw, primary)
	if err == nil {
		return sc, nil
	}
	if sc2, err2 := parseWS2WithSigs(name, raw, fallback); err2 == nil {
		return sc2, nil
	}
	return nil, err
}

func parseWS2WithSigs(name string, raw []byte, sigTable map[byte]string) (*ws2Script, error) {
	dec := ror2Bytes(raw)
	n := len(dec)
	endLimit := n
	if n >= 8 {
		endLimit = n - 8
	}
	p := 0
	readCstr := func() (string, error) {
		start := p
		for p < n && dec[p] != 0 {
			p++
		}
		if p >= n {
			return "", fmt.Errorf("advhd: unterminated string in %s at 0x%x", name, start)
		}
		s := decodeAdvString(dec[start:p])
		p++
		return s, nil
	}

	sc := &ws2Script{
		Name:       name,
		OffsetToPC: make(map[uint32]int, 128),
	}

	for p < endLimit {
		off := uint32(p)
		op := dec[p]
		p++
		sc.OffsetToPC[off] = len(sc.Code)

		if op == 0xFF {
			sc.Code = append(sc.Code, ws2Instr{Off: off, Op: 0xFF})
			break
		}
		if op == 0x0F {
			if p >= n {
				return nil, fmt.Errorf("advhd: eof in 0x0f in %s", name)
			}
			cnt := int(dec[p])
			p++
			ins := ws2Instr{Off: off, Op: 0x0F, Choices: make([]ws2Choice, 0, cnt)}
			for c := 0; c < cnt; c++ {
				if p+2 > n {
					return nil, fmt.Errorf("advhd: eof in choice id in %s", name)
				}
				cid := binary.LittleEndian.Uint16(dec[p : p+2])
				p += 2
				txt, err := readCstr()
				if err != nil {
					return nil, err
				}
				if p+4 > n {
					return nil, fmt.Errorf("advhd: eof in choice tail in %s", name)
				}
				_ = dec[p] // pad
				p++
				tag := binary.LittleEndian.Uint16(dec[p : p+2])
				p += 2
				sub := dec[p]
				p++
				ch := ws2Choice{ID: cid, Text: txt, Tag: tag}
				switch sub {
				case 0x06:
					if p+4 > n {
						return nil, fmt.Errorf("advhd: eof in choice jump in %s", name)
					}
					ch.JumpInside = true
					ch.JumpOff = binary.LittleEndian.Uint32(dec[p : p+4])
					p += 4
				case 0x07:
					tgt, err := readCstr()
					if err != nil {
						return nil, err
					}
					ch.TargetFile = tgt
				default:
					return nil, fmt.Errorf("advhd: unknown 0x0f subop 0x%02x in %s at 0x%x", sub, name, p-1)
				}
				ins.Choices = append(ins.Choices, ch)
			}
			sc.Code = append(sc.Code, ins)
			continue
		}

		sig, ok := sigTable[op]
		if !ok {
			return nil, fmt.Errorf("advhd: unknown opcode 0x%02x in %s at 0x%x", op, name, off)
		}
		ins := ws2Instr{Off: off, Op: op}
		var bIdx, u16Idx, u32Idx, fIdx, sIdx int
		for i := 0; i < len(sig); {
			c := sig[i]
			i++
			switch c {
			case '0':
				if p+1 > n {
					return nil, fmt.Errorf("advhd: eof u8 in %s op 0x%02x", name, op)
				}
				v := dec[p]
				p++
				if bIdx == 0 {
					ins.Mode = v
				}
				if bIdx < len(ins.B) {
					ins.B[bIdx] = v
				}
				bIdx++
			case '1', '2':
				if p+2 > n {
					return nil, fmt.Errorf("advhd: eof u16 in %s op 0x%02x", name, op)
				}
				v := binary.LittleEndian.Uint16(dec[p : p+2])
				p += 2
				if u16Idx < len(ins.U16) {
					ins.U16[u16Idx] = v
				}
				u16Idx++
			case '3', '4':
				if p+4 > n {
					return nil, fmt.Errorf("advhd: eof u32 in %s op 0x%02x", name, op)
				}
				v := binary.LittleEndian.Uint32(dec[p : p+4])
				p += 4
				if u32Idx < len(ins.U32) {
					ins.U32[u32Idx] = v
				}
				u32Idx++
			case '5':
				if p+4 > n {
					return nil, fmt.Errorf("advhd: eof f32 in %s op 0x%02x", name, op)
				}
				v := math.Float32frombits(binary.LittleEndian.Uint32(dec[p : p+4]))
				p += 4
				if fIdx < len(ins.F) {
					ins.F[fIdx] = v
				}
				fIdx++
			case '6', '9', 'A':
				if i < len(sig) && sig[i] == '8' {
					i++
				}
				s, err := readCstr()
				if err != nil {
					return nil, err
				}
				if sIdx < len(ins.S) {
					ins.S[sIdx] = s
				}
				sIdx++
			case '7':
				if i >= len(sig) || p >= n {
					return nil, fmt.Errorf("advhd: bad repeat in %s op 0x%02x", name, op)
				}
				subc := sig[i]
				i++
				cnt := int(dec[p])
				p++
				for k := 0; k < cnt; k++ {
					switch subc {
					case '1', '2':
						if p+2 > n {
							return nil, fmt.Errorf("advhd: eof repeat u16 in %s", name)
						}
						ins.Frames = append(ins.Frames, binary.LittleEndian.Uint16(dec[p:p+2]))
						p += 2
					case '6':
						s, err := readCstr()
						if err != nil {
							return nil, err
						}
						ins.Names = append(ins.Names, s)
					}
				}
			}
		}
		sc.Code = append(sc.Code, ins)
	}
	return sc, nil
}

// cleanWS2Message strips AdvHD inline control markers (%K, %P, %N, \d, ruby {kanji:kana}).
func cleanWS2Message(raw string) string {
	if raw == "" {
		return ""
	}
	s := strings.ReplaceAll(raw, "\\n", "\n")
	var out strings.Builder
	out.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '%' && i+1 < len(s) {
			next := s[i+1]
			switch next {
			case 'K', 'P', 'p', 'k':
				i += 2
				continue
			case 'N', 'n':
				out.WriteByte('\n')
				i += 2
				continue
			case 'L', 'l':
				// %LC (center) / %LF (left/name) or %L<char>
				if i+2 < len(s) && (s[i+2] == 'C' || s[i+2] == 'c' || s[i+2] == 'F' || s[i+2] == 'f') {
					i += 3
					continue
				}
				i += 2
				continue
			}
		}
		if s[i] == '\\' && i+1 < len(s) {
			next := s[i+1]
			if next == 'd' || next == 'w' || next == 'k' {
				i += 2
				for i < len(s) && s[i] >= '0' && s[i] <= '9' {
					i++
				}
				continue
			}
		}
		if s[i] == '{' {
			// Ruby syntax: {base:reading} -> base
			if end := strings.IndexByte(s[i:], '}'); end > 0 {
				inner := s[i+1 : i+end]
				if colon := strings.IndexByte(inner, ':'); colon >= 0 {
					out.WriteString(inner[:colon])
					i += end + 1
					continue
				}
			}
		}
		out.WriteByte(s[i])
		i++
	}
	res := strings.TrimRight(out.String(), " \t\r\n")
	res = strings.TrimLeft(res, "\r\n")
	return res
}

func cleanWS2Speaker(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 3 && (strings.HasPrefix(s, "%LC") || strings.HasPrefix(s, "%lc") ||
		strings.HasPrefix(s, "%LF") || strings.HasPrefix(s, "%lf")) {
		s = s[3:]
	}
	s = cleanWS2Message(s)
	return strings.TrimSpace(s)
}

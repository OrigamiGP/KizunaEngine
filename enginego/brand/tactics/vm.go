package tactics

import (
	"bytes"
	"encoding/binary"
	"math"
	"strings"
)

type spriteReg struct {
	Path   string
	PivotX float32
	PivotY float32
}

// parseInitSystem extracts sprite ID -> (dds path, pivotX, pivotY) and SE ID -> (audio path)
// directly from InitSystem.bin (CVCPUSystem opcode 62 & 86).
func parseInitSystem(data []byte) ([]spriteReg, []string) {
	var sprites []spriteReg
	var ses []string
	if len(data) < 0x180 {
		return sprites, ses
	}
	readCStr := func(off uint32) string {
		if int(off) < 0x100 || int(off) >= len(data) {
			return ""
		}
		end := bytes.IndexByte(data[off:], 0)
		if end <= 0 {
			return ""
		}
		return string(data[off : int(off)+end])
	}
	// Find first opcode 62 registering a .dds sprite (at ~0x17c).
	p := 0
	for p+16 <= len(data) {
		op := binary.LittleEndian.Uint32(data[p : p+4])
		if op == 62 {
			soff := binary.LittleEndian.Uint32(data[p+12 : p+16])
			s := readCStr(soff)
			if strings.HasSuffix(strings.ToLower(s), ".dds") || strings.HasSuffix(strings.ToLower(s), ".png") {
				break
			}
		}
		p += 4
	}
	for p+16 <= len(data) {
		op := binary.LittleEndian.Uint32(data[p : p+4])
		if op != 62 {
			break
		}
		px := math.Float32frombits(binary.LittleEndian.Uint32(data[p+4 : p+8]))
		py := math.Float32frombits(binary.LittleEndian.Uint32(data[p+8 : p+12]))
		soff := binary.LittleEndian.Uint32(data[p+12 : p+16])
		sprites = append(sprites, spriteReg{
			Path:   readCStr(soff),
			PivotX: px,
			PivotY: py,
		})
		p += 16
	}
	// Scan forward for opcode 86 registering SE audio files (.ogg / .wav).
	for p+8 <= len(data) {
		op := binary.LittleEndian.Uint32(data[p : p+4])
		if op == 86 {
			soff := binary.LittleEndian.Uint32(data[p+4 : p+8])
			s := readCStr(soff)
			low := strings.ToLower(s)
			if strings.HasSuffix(low, ".ogg") || strings.HasSuffix(low, ".wav") {
				ses = append(ses, s)
				p += 8
				continue
			}
		}
		p += 4
	}
	return sprites, ses
}

// extractOrderedMenuScripts extracts ordered OP 10 (LOAD_SCRIPT) targets matching prefix
// (e.g. "Rec_" from RecollectionMenu.bin or "CG_" from CGModeMenu.bin) so menu thumbnails
// in RecThum_000_00*.dds and CGThum_000_00*.dds match their exact native script entries 1-to-1.
func extractOrderedMenuScripts(data []byte, prefix string) []string {
	var out []string
	seen := make(map[string]bool)
	for p := 0xb00; p+8 <= len(data); p += 4 {
		if binary.LittleEndian.Uint32(data[p:p+4]) != 10 {
			continue
		}
		soff := binary.LittleEndian.Uint32(data[p+4 : p+8])
		if int(soff) < p+8 || int(soff) >= len(data) {
			continue
		}
		end := bytes.IndexByte(data[soff:], 0)
		if end <= len(prefix) || end > 64 {
			continue
		}
		s := string(data[soff : int(soff)+end])
		if strings.HasPrefix(s, prefix) && strings.HasSuffix(s, ".bin") && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// extractScriptPNGs scans a CG_*.bin script for referenced png\*.png assets (excluding bg_black/bg_white).
func extractScriptPNGs(data []byte) []string {
	var out []string
	seen := make(map[string]bool)
	for i := 0; i+8 < len(data); i++ {
		if data[i] == 'p' && data[i+1] == 'n' && data[i+2] == 'g' && (data[i+3] == '\\' || data[i+3] == '/') {
			end := bytes.IndexByte(data[i:], 0)
			if end <= 4 || end > 80 {
				continue
			}
			s := string(data[i : i+end])
			low := strings.ToLower(strings.ReplaceAll(s, "\\", "/"))
			if strings.HasSuffix(low, ".png") && !strings.Contains(low, "bg_black") && !strings.Contains(low, "bg_white") && !seen[low] {
				seen[low] = true
				out = append(out, s)
			}
		}
	}
	return out
}

type scriptFrame struct {
	Script string `json:"script"`
	PC     int    `json:"pc"`
	CallSt []int  `json:"call_st,omitempty"`
}

type vmChoice struct {
	Text   string `json:"text"`
	Target int    `json:"target"`
}

type layerObj struct {
	Visible   bool    `json:"visible"`
	Image     string  `json:"image"`
	SpriteID  int     `json:"sprite_id"` // -1 = none
	ZOrder    float32 `json:"z"`
	X         float32 `json:"x"`
	Y         float32 `json:"y"`
	ScaleX    float32 `json:"sx"`
	ScaleY    float32 `json:"sy"`
	R         uint8   `json:"r"`
	G         uint8   `json:"g"`
	B         uint8   `json:"b"`
	A         uint8   `json:"a"`
	SolidFill bool    `json:"solid"`
}

func defaultLayers() [20]layerObj {
	var ls [20]layerObj
	for i := range ls {
		ls[i] = layerObj{
			SpriteID: -1,
			ScaleX:   1,
			ScaleY:   1,
			R:        255,
			G:        255,
			B:        255,
			A:        0,
		}
	}
	// Layer 0 & 1: BG/CG centered at (400, 300)
	ls[0].X, ls[0].Y, ls[0].ZOrder = 400, 300, 10
	ls[1].X, ls[1].Y, ls[1].ZOrder = 400, 300, 20
	// Overlay fade curtains (layers 2, 12, 19)
	ls[2].SolidFill, ls[2].ZOrder = true, 200
	ls[12].SolidFill, ls[12].ZOrder = true, 210
	ls[19].SolidFill, ls[19].ZOrder = true, 250
	// Character sprite layers 13..18
	for i := 13; i <= 18; i++ {
		ls[i].ZOrder = float32(140 + (18 - i))
		ls[i].Y = 600
	}
	ls[13].X, ls[14].X = 400, 400
	ls[15].X, ls[16].X = 210, 210
	ls[17].X, ls[18].X = 590, 590
	return ls
}

package nekosdk

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

const advScriptMagic = "NEKOSDK_ADVSCRIPT2\x00"

type AdvNode struct {
	ID    int32
	Op    int32
	Ints  [53]int32
	Label string
	Strs  [32][]byte
}

type AdvScript struct {
	Nodes   []AdvNode
	ByID    map[int32]int
	StartID int32
}

func ParseAdvScript2(data []byte) (*AdvScript, error) {
	if len(data) < len(advScriptMagic)+4 || string(data[:len(advScriptMagic)]) != advScriptMagic {
		return nil, errors.New("nekosdk: invalid NEKOSDK_ADVSCRIPT2 header")
	}
	pos := len(advScriptMagic)
	nodeCount := int(binary.LittleEndian.Uint32(data[pos : pos+4]))
	pos += 4

	sc := &AdvScript{
		Nodes:   make([]AdvNode, 0, nodeCount),
		ByID:    make(map[int32]int, nodeCount),
		StartID: -1,
	}
	for i := 0; i < nodeCount; i++ {
		if pos+53*4+4 > len(data) {
			return nil, fmt.Errorf("nekosdk: truncated node %d", i)
		}
		var n AdvNode
		for k := 0; k < 53; k++ {
			n.Ints[k] = int32(binary.LittleEndian.Uint32(data[pos : pos+4]))
			pos += 4
		}
		n.ID = n.Ints[0]
		n.Op = n.Ints[3]

		llen := int(binary.LittleEndian.Uint32(data[pos : pos+4]))
		pos += 4
		if pos+llen > len(data) {
			return nil, fmt.Errorf("nekosdk: truncated label at node %d", i)
		}
		n.Label = decodeSJISBytes(bytes.TrimRight(data[pos:pos+llen], "\x00"))
		pos += llen

		for s := 0; s < 32; s++ {
			if pos+4 > len(data) {
				return nil, fmt.Errorf("nekosdk: truncated str len at node %d[%d]", i, s)
			}
			slen := int(binary.LittleEndian.Uint32(data[pos : pos+4]))
			pos += 4
			if pos+slen > len(data) {
				return nil, fmt.Errorf("nekosdk: truncated str data at node %d[%d]", i, s)
			}
			raw := bytes.TrimRight(data[pos:pos+slen], "\x00")
			if len(raw) > 0 {
				cp := make([]byte, len(raw))
				copy(cp, raw)
				n.Strs[s] = cp
			}
			pos += slen
		}
		sc.ByID[n.ID] = len(sc.Nodes)
		if sc.StartID < 0 && n.Op == 0 {
			sc.StartID = n.ID
		}
		sc.Nodes = append(sc.Nodes, n)
	}
	if sc.StartID < 0 && len(sc.Nodes) > 0 {
		sc.StartID = sc.Nodes[0].ID
	}
	return sc, nil
}

func (sc *AdvScript) Node(id int32) *AdvNode {
	if sc == nil {
		return nil
	}
	idx, ok := sc.ByID[id]
	if !ok || idx < 0 || idx >= len(sc.Nodes) {
		return nil
	}
	return &sc.Nodes[idx]
}

// isGenuineUTF8Text returns true only when raw is valid UTF-8 whose non-ASCII runes
// are real 3-byte CJK/punctuation (>= 0x2000), preventing 2-byte GBK characters
// like 女 (0xC5 0xAE) from being misread as Latin-Extended UTF-8 (Ů).
func isGenuineUTF8Text(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	hasCJK := false
	for len(raw) > 0 {
		r, sz := utf8.DecodeRune(raw)
		if r == utf8.RuneError && sz == 1 {
			return false
		}
		if r >= 0x80 {
			if r < 0x2000 {
				return false // reject 2-byte Latin/Cyrillic collisions with GBK (e.g. C5 AE -> Ů)
			}
			hasCJK = true
		}
		raw = raw[sz:]
	}
	return hasCJK
}

// decodeText decodes UTF-8 or GBK/GB18030 script dialogue strings cleanly.
func decodeText(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	hasHigh := false
	for _, b := range raw {
		if b >= 0x80 {
			hasHigh = true
			break
		}
	}
	if !hasHigh {
		return string(raw)
	}
	if isGenuineUTF8Text(raw) {
		return string(raw)
	}
	if out, err := simplifiedchinese.GBK.NewDecoder().Bytes(raw); err == nil {
		return string(out)
	}
	if out, err := simplifiedchinese.GB18030.NewDecoder().Bytes(raw); err == nil {
		return string(out)
	}
	return decodeSJISBytes(raw)
}

// Known untranslated or mixed-Shift-JIS speaker byte sequences in the GPT4 patch.
var legacySpeakerFixes = map[string]string{
	"\x88\xe3\x8e\xd2":                               "医生",
	"\xc4\xd0\x82\x53":                               "男4",
	"\xc4\xd0\x82\xcc\x90\xba":                       "男声",
	"\x90\xa7\x95\x9e\x82\xf0\x92\x85\x82\xbd\xc4\xd0": "穿制服的男人",
	"\xcc\xd2\xbb\xaa\xd3\xeb\x8e\xfb\x98\x5e\x8d\xcf\x82\xdd": "桃华与和树",
}

func decodeSpeaker(raw []byte) string {
	trimmed := bytes.TrimRight(raw, "\r\n \t\x00")
	if len(trimmed) == 0 {
		return ""
	}
	if fixed, ok := legacySpeakerFixes[string(trimmed)]; ok {
		return fixed
	}
	return strings.TrimSpace(decodeText(trimmed))
}

func cleanDialogue(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimRight(s, "\n ")
	return s
}

type gameConfig struct {
	AppName        string
	Width          int
	Height         int
	TitleBGM       string
	ClickSE        string
	SysSelectSE    string
	SysCancelSE    string
	SysIntersectSE string
	TestBGM        string
	TestSE         string
	TestSEH        string
	TestVoice      string
	TestBack       string
	FirstFlow      string
	MainFlow       string
	SubFlow        string
	ExFlow         string
	ExFlow2        string
}

func parseInitINI(data []byte) gameConfig {
	cfg := gameConfig{
		AppName:        "隣人に壊されていく俺の妻",
		Width:          1280,
		Height:         720,
		TitleBGM:       "bgm\\bgm08.ogg",
		ClickSE:        "sys\\se00_0046_click.ogg",
		SysSelectSE:    "sys\\sys_select.ogg",
		SysCancelSE:    "sys\\sys_cancel.ogg",
		SysIntersectSE: "sys\\sys_intersect.ogg",
		TestBGM:        "bgm\\bgm05.ogg",
		TestSE:         "se\\se_11.ogg",
		TestSEH:        "se\\hse_002_004.ogg",
		TestVoice:      "voice\\tou0_0055.ogg",
		TestBack:       "voice\\tou9_0003.ogg",
		FirstFlow:      "flow\\flow00_000.txt",
		MainFlow:       "flow\\flow01_000.txt",
		SubFlow:        "flow\\flow02_000.txt",
		ExFlow:         "sys_1\\flow\\flow_ex_000.txt",
		ExFlow2:        "sys_3\\flow\\flow_ex2_000.txt",
	}
	text := decodeSJISBytes(data)
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := sc.Text()
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		k, v := fields[0], fields[1]
		switch k {
		case "AppName", "WindowTitle":
			cfg.AppName = v
		case "WindowWidth":
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				cfg.Width = n
			}
		case "WindowHeight":
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				cfg.Height = n
			}
		case "TitleBGM":
			cfg.TitleBGM = v
		case "ClickSE":
			cfg.ClickSE = v
		case "SYSTEM_SELECT":
			cfg.SysSelectSE = v
		case "SYSTEM_CANCEL":
			cfg.SysCancelSE = v
		case "SYSTEM_INTERSECT":
			cfg.SysIntersectSE = v
		case "Test_BGM":
			cfg.TestBGM = v
		case "Test_SE":
			cfg.TestSE = v
		case "Test_SE_H":
			cfg.TestSEH = v
		case "Test_VOICE":
			cfg.TestVoice = v
		case "Test_BACK":
			cfg.TestBack = v
		case "FirstFlow":
			cfg.FirstFlow = v
		case "MainFlow1":
			cfg.MainFlow = v
		case "SubFlow1":
			cfg.SubFlow = v
		case "ExFlow":
			cfg.ExFlow = v
		case "ExFlow2":
			cfg.ExFlow2 = v
		}
	}
	return cfg
}

type cgGroupEntry struct {
	Category int // 0=和樹とのエッチ, 1=金森とのエッチ
	Name     string
	Thumb    string
	BGM      string
	Flow     string
	Variants []string
}

func parseCGViewINI(data []byte) []cgGroupEntry {
	var out []cgGroupEntry
	var cur *cgGroupEntry
	text := decodeSJISBytes(data)
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := sc.Text()
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#p ") {
			fields := strings.Fields(line)
			if len(fields) >= 3 {
				cat, _ := strconv.Atoi(fields[1])
				g := cgGroupEntry{Category: cat, Thumb: fields[2]}
				if len(fields) >= 5 {
					g.BGM = fields[4]
				}
				if len(fields) >= 6 {
					g.Flow = fields[5]
				}
				out = append(out, g)
				cur = &out[len(out)-1]
			}
			continue
		}
		if line == "##" {
			if cur != nil && len(cur.Variants) > 0 && cur.Name == "" {
				cur.Name = cur.Variants[0]
			}
			cur = nil
			continue
		}
		if cur != nil {
			parts := strings.Split(line, ",")
			if len(parts) >= 3 {
				p := strings.TrimSpace(parts[2])
				if p != "" {
					cur.Variants = append(cur.Variants, p)
				}
			}
		}
	}
	// Filter empty groups
	filtered := out[:0]
	for _, g := range out {
		if len(g.Variants) > 0 {
			if g.Name == "" {
				g.Name = g.Variants[0]
			}
			filtered = append(filtered, g)
		}
	}
	return filtered
}

// parseChangeTextureListINI parses cfg/change_texture_list.ini (col0=通常表現, col1=こだわり表現)
// bidirectionally into kodawari->normal and normal->kodawari maps (matching rinjin.exe 0x4727ed).
func parseChangeTextureListINI(data []byte, kodToNorm, normToKod map[string]string) {
	text := decodeSJISBytes(data)
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := sc.Text()
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			normal := normalizeNekoPath(fields[0])
			kodawari := normalizeNekoPath(fields[1])
			if normal != "" && kodawari != "" {
				if kodToNorm != nil {
					kodToNorm[kodawari] = normal
				}
				if normToKod != nil {
					normToKod[normal] = kodawari
				}
			}
		}
	}
}

type replayEntry struct {
	Page  int
	Thumb string
	Flow  string
	Title string
}

func parsePlayViewINI(data []byte, category string) []replayEntry {
	var out []replayEntry
	text := decodeSJISBytes(data)
	sc := bufio.NewScanner(strings.NewReader(text))
	idx := 0
	for sc.Scan() {
		line := sc.Text()
		if idxC := strings.Index(line, "//"); idxC >= 0 {
			line = line[:idxC]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		page, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		idx++
		out = append(out, replayEntry{
			Page:  page,
			Thumb: fields[1],
			Flow:  fields[4],
			Title: fmt.Sprintf("%s #%02d", category, idx),
		})
	}
	return out
}

func parseSoundViewINI(data []byte) []string {
	var out []string
	text := decodeSJISBytes(data)
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := sc.Text()
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) > 0 && strings.HasSuffix(strings.ToLower(fields[0]), ".ogg") {
			out = append(out, fields[0])
		}
	}
	return out
}

package ail

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"kizuna/enginego/core/textcodec"
)

type textDecoder struct {
	sub map[rune]rune
}

type uifConfigPartial struct {
	CharacterSubstitution struct {
		Enable           bool   `json:"enable"`
		SourceCharacters string `json:"source_characters"`
		TargetCharacters string `json:"target_characters"`
	} `json:"character_substitution"`
}

func loadTextDecoder(dir string) *textDecoder {
	td := &textDecoder{sub: make(map[rune]rune)}
	p := filepath.Join(dir, "uif_config.json")
	raw, err := os.ReadFile(p)
	if err != nil {
		return td
	}
	var cfg uifConfigPartial
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return td
	}
	if !cfg.CharacterSubstitution.Enable {
		return td
	}
	src := []rune(cfg.CharacterSubstitution.SourceCharacters)
	dst := []rune(cfg.CharacterSubstitution.TargetCharacters)
	n := len(src)
	if len(dst) < n {
		n = len(dst)
	}
	for i := 0; i < n; i++ {
		td.sub[src[i]] = dst[i]
	}
	return td
}

func (d *textDecoder) Decode(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	s := textcodec.DecodeCP932(raw)
	if d == nil || len(d.sub) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if rep, ok := d.sub[r]; ok {
			b.WriteRune(rep)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

type parsedLine struct {
	text     string
	centered bool
	scale    int // 0=normal, 1=1.5x (#1/#3), 2=2x (#2/#4)
}

// parseInlineTags strips AIL #0..#5 formatting markers and returns layout metadata.
// From Majutai.exe (0x4325e0..0x432870):
//
//	#0: reset size/alignment
//	#1: 1.5x + centered
//	#2: 2.0x + centered
//	#3: 1.5x inline
//	#4: 2.0x inline
//	#5: reset / normal emphasis
func parseInlineTags(s string) parsedLine {
	pl := parsedLine{}
	if !strings.ContainsRune(s, '#') {
		pl.text = s
		return pl
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '5' {
			code := s[i+1] - '0'
			switch code {
			case 1:
				pl.centered = true
				if pl.scale < 1 {
					pl.scale = 1
				}
			case 2:
				pl.centered = true
				pl.scale = 2
			case 3:
				if pl.scale < 1 {
					pl.scale = 1
				}
			case 4:
				pl.scale = 2
			}
			i++
			continue
		}
		b.WriteByte(s[i])
	}
	pl.text = b.String()
	return pl
}

// extractSpeaker detects AIL's speaker name format "【Name】".
func extractSpeaker(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "【") && strings.HasSuffix(trimmed, "】") {
		inner := strings.TrimPrefix(trimmed, "【")
		inner = strings.TrimSuffix(inner, "】")
		return inner, true
	}
	return "", false
}

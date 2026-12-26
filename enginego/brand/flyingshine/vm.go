package flyingshine

import (
	"bytes"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/transform"
)

type scriptFile struct {
	name   string
	lines  []string
	labels map[string]int
}

type callFrame struct {
	script string
	pc     int
}

type replayScene struct {
	index int
	label string
	title string
	thumb string
}

func decodeTextBytes(raw []byte) string {
	if utf8.Valid(raw) {
		return string(raw)
	}
	out, err := io.ReadAll(transform.NewReader(bytes.NewReader(raw), japanese.ShiftJIS.NewDecoder()))
	if err != nil {
		return string(raw)
	}
	return string(out)
}

func parseScript(name string, text string) *scriptFile {
	rawLines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	sf := &scriptFile{
		name:   strings.ToLower(strings.TrimSuffix(name, ".dsf")),
		lines:  make([]string, len(rawLines)),
		labels: make(map[string]int),
	}
	for i, l := range rawLines {
		sf.lines[i] = strings.TrimRight(l, " \t\r")
		trimmed := strings.TrimSpace(l)
		if strings.HasPrefix(trimmed, ":") && len(trimmed) > 1 {
			lbl := strings.ToUpper(strings.TrimSpace(trimmed[1:]))
			sf.labels[lbl] = i
		}
	}
	return sf
}

func parseDefVars(text string, vars map[string]int32) (cgList []string, snList []string) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for _, l := range lines {
		fields := strings.Fields(strings.TrimSpace(l))
		if len(fields) < 3 {
			continue
		}
		kind := strings.ToUpper(fields[0])
		if kind != "NUM" {
			continue
		}
		vname := strings.ToUpper(fields[1])
		val, _ := strconv.Atoi(fields[2])
		if _, exists := vars[vname]; !exists {
			vars[vname] = int32(val)
		}
		if strings.HasPrefix(fields[1], "$CG") && len(fields[1]) > 3 {
			cgList = append(cgList, fields[1][3:])
		} else if strings.HasPrefix(fields[1], "$SN") && len(fields[1]) > 3 {
			snList = append(snList, fields[1][3:])
		}
	}
	return cgList, snList
}

// parseReplayScenes inspects zkaisou.dsf to extract the ordered list of replay
// scenarios mapped by `IF $B = <idx> JMP <label>`.
func parseReplayScenes(zk *scriptFile, snNames []string) []replayScene {
	if zk == nil {
		return nil
	}
	var out []replayScene
	for _, l := range zk.lines {
		fields := strings.Fields(strings.TrimSpace(l))
		if len(fields) >= 6 &&
			strings.EqualFold(fields[0], "IF") &&
			strings.EqualFold(fields[1], "$B") &&
			fields[2] == "=" &&
			strings.EqualFold(fields[4], "JMP") {
			idx, err := strconv.Atoi(fields[3])
			if err != nil {
				continue
			}
			lbl := strings.ToUpper(fields[5])
			short := strings.TrimPrefix(lbl, "LSN")
			title := "回想 " + formatTwoDigit(idx+1) + " (" + strings.ToLower(short) + ")"
			out = append(out, replayScene{
				index: idx,
				label: lbl,
				title: title,
			})
		}
	}
	return out
}

func formatTwoDigit(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

func isCommandLine(trimmed string) bool {
	if trimmed == "" {
		return true
	}
	if strings.HasPrefix(trimmed, ":") || strings.HasPrefix(trimmed, ";") || strings.HasPrefix(trimmed, "#") {
		return true
	}
	if strings.HasPrefix(trimmed, "$") || strings.HasPrefix(trimmed, "%") {
		return true
	}
	first := trimmed[0]
	if (first >= 'A' && first <= 'Z') || (first >= 'a' && first <= 'z') {
		tok := strings.ToUpper(strings.Fields(trimmed)[0])
		switch tok {
		case "TL", "TH", "TP", "TS", "TWS", "TC",
			"GL", "GS", "GI", "GO", "GP", "GD", "BC", "AL", "SEF",
			"WVP", "WVS", "RWVP", "WT",
			"IF", "JMP", "CALL", "RET", "JF", "INIT",
			"WOPEN", "WCLOSE", "CSQ", "MVP", "MVS":
			return true
		}
	}
	return false
}

// extractChoiceOptions extracts choice labels and optional prompt from buffered
// lines immediately preceding a CSQ command (e.g., "『...』", "１・...", "２・...").
func extractChoiceOptions(buf []string) (prompt string, options []string) {
	for _, raw := range buf {
		s := strings.TrimSpace(strings.Trim(raw, "\u3000"))
		if s == "" {
			continue
		}
		if opt, ok := stripChoicePrefix(s); ok {
			options = append(options, opt)
		} else if len(options) == 0 {
			if prompt == "" {
				prompt = s
			} else {
				prompt += "\n" + s
			}
		} else {
			options[len(options)-1] += " " + s
		}
	}
	if len(options) == 0 {
		options = []string{"选项 1", "选项 2"}
	}
	return prompt, options
}

func stripChoicePrefix(s string) (string, bool) {
	runes := []rune(s)
	if len(runes) < 2 {
		return "", false
	}
	isDigit := (runes[0] >= '1' && runes[0] <= '9') || (runes[0] >= '１' && runes[0] <= '９')
	if !isDigit {
		return "", false
	}
	if runes[1] == '・' || runes[1] == '.' || runes[1] == '、' || runes[1] == '．' || runes[1] == ' ' || runes[1] == '\u3000' {
		rest := strings.TrimSpace(strings.Trim(string(runes[2:]), "\u3000"))
		if rest != "" {
			return rest, true
		}
	}
	return "", false
}

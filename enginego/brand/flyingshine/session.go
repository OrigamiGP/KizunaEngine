package flyingshine

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"kizuna/enginego/core"
)

const (
	screenWidth  = 640
	screenHeight = 480
	slotCount    = 20
)

type uiMode int

const (
	uiNone uiMode = iota
	uiTitle
	uiCGGrid
	uiCGView
	uiReplay
	uiPause
)

type layerState struct {
	Name    string `json:"name"`
	Visible bool   `json:"visible"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
}

type rect struct {
	x, y, w, h int
}

func (r rect) contains(px, py int) bool {
	return px >= r.x && py >= r.y && px < r.x+r.w && py < r.y+r.h
}

type uiButton struct {
	key   string
	label string
	r     rect
}

type saveData struct {
	SavedAt   string           `json:"saved_at"`
	Summary   string           `json:"summary"`
	Script    string           `json:"script"`
	PC        int              `json:"pc"`
	Stack     []callFrameState `json:"stack"`
	Vars      map[string]int32 `json:"vars"`
	Layers    [3]layerState    `json:"layers"`
	ScreenOn  bool             `json:"screen_on"`
	Bgm       string           `json:"bgm"`
	LastVoice string           `json:"last_voice"`
	Text      string           `json:"text"`
	Speaker   string           `json:"speaker"`
}

type callFrameState struct {
	Script string `json:"script"`
	PC     int    `json:"pc"`
}

type Session struct {
	dir      string
	cacheDir string

	scriptArc *PdArchive
	defArc    *PdArchive
	cgArc     *PdArchive
	bgmArc    *PdArchive
	seArc     *PdArchive
	voiceArc  *PdArchive

	scripts     map[string]*scriptFile
	vars        map[string]int32
	cgList      []string
	replays     []replayScene
	allUnlocked bool
	unlockedCG  map[string]bool

	// VM state
	curScript string
	pc        int
	stack     []callFrame
	step      core.Step
	waitMs    uint32
	inReplay  bool

	// Graphics state
	layers     [3]layerState
	screenOn   bool
	imgCache   map[string]*image.RGBA
	thumbCache map[string]*image.RGBA
	frame      *image.RGBA
	dirty      bool
	textRuns   []core.TextRun

	// Dialogue & choice state
	textBuf      []string
	curText      string
	curSpeaker   string
	msgVisible   bool
	choices      []core.Choice
	choicePrompt string

	// Audio state
	bgm          string
	lastVoice    string
	audioQueue   []core.AudioEvent
	audioMatPath map[string]string

	// UI state
	ui            uiMode
	uiReturn      uiMode
	cgPage        int
	cgIndex       int
	replayPage    int
	titleButtons  []uiButton
	pauseButtons  []uiButton
	hostReq       string
	hostReqSerial uint32

	lastErr string
}

func New() *Session {
	return &Session{
		scripts:      make(map[string]*scriptFile),
		vars:         make(map[string]int32),
		unlockedCG:   make(map[string]bool),
		imgCache:     make(map[string]*image.RGBA),
		thumbCache:   make(map[string]*image.RGBA),
		audioMatPath: make(map[string]string),
		frame:        image.NewRGBA(image.Rect(0, 0, screenWidth, screenHeight)),
		dirty:        true,
	}
}

func (s *Session) Open(dir string) (core.Info, error) {
	return s.OpenExtras(dir, nil, "")
}

func (s *Session) OpenExtras(dir string, extraDirs []string, cacheDir string) (core.Info, error) {
	s.Close()
	s.dir = dir
	if cacheDir == "" {
		cacheDir = filepath.Join(os.TempDir(), "kizuna_flyingshine")
	}
	s.cacheDir = core.GameCacheDir(cacheDir, dir)
	_ = os.MkdirAll(s.cacheDir, 0o755)

	var err error
	s.scriptArc, err = OpenPdArchive(filepath.Join(dir, "script.pd"))
	if err != nil {
		s.lastErr = err.Error()
		return core.Info{}, err
	}
	s.cgArc, err = OpenPdArchive(filepath.Join(dir, "cg.pd"))
	if err != nil {
		s.Close()
		s.lastErr = err.Error()
		return core.Info{}, err
	}
	s.defArc, _ = OpenPdArchive(filepath.Join(dir, "def.pd"))
	s.bgmArc, _ = OpenPdArchive(filepath.Join(dir, "bgm.pd"))
	s.seArc, _ = OpenPdArchive(filepath.Join(dir, "se.pd"))
	s.voiceArc, _ = OpenPdArchive(filepath.Join(dir, "voice.pd"))

	// Parse def.pd
	var snNames []string
	if s.defArc != nil {
		for _, nm := range s.defArc.Names() {
			if raw, _, ok := s.defArc.Read(nm); ok {
				decoded := decodeTextBytes(maybeDecodeScriptBytes(raw, s.defArc.legacy))
				cgs, sns := parseDefVars(decoded, s.vars)
				s.cgList = append(s.cgList, cgs...)
				snNames = append(snNames, sns...)
			}
		}
	}
	// Reverse or sort cgList so cy0001 appears first
	sort.Strings(s.cgList)
	// Filter to CGs actually present in cg.pd
	filtered := make([]string, 0, len(s.cgList))
	seenCG := make(map[string]bool)
	for _, nm := range s.cgList {
		low := strings.ToLower(nm)
		if seenCG[low] {
			continue
		}
		if _, _, ok := s.cgArc.Read(nm); ok {
			seenCG[low] = true
			filtered = append(filtered, nm)
		}
	}
	s.cgList = filtered

	// Parse all scripts in script.pd
	for _, nm := range s.scriptArc.Names() {
		if !strings.HasSuffix(strings.ToLower(nm), ".dsf") {
			continue
		}
		if raw, _, ok := s.scriptArc.Read(nm); ok {
			decoded := decodeTextBytes(maybeDecodeScriptBytes(raw, s.scriptArc.legacy))
			sf := parseScript(nm, decoded)
			s.scripts[sf.name] = sf
		}
	}

	// Build replay list from zkaisou.dsf
	if zk, ok := s.scripts["zkaisou"]; ok {
		s.replays = parseReplayScenes(zk, snNames)
	}

	// If omake.dat exists, treat full CG & replay gallery as unlocked.
	if core.FileExists(filepath.Join(dir, "omake.dat")) {
		s.allUnlocked = true
	}

	s.initButtons()
	return s.Info(), nil
}

func (s *Session) initButtons() {
	s.titleButtons = []uiButton{
		{key: "start", label: "开始游戏", r: rect{430, 195, 180, 40}},
		{key: "load", label: "读取存档", r: rect{430, 245, 180, 40}},
		{key: "cg", label: fmt.Sprintf("CG 鉴赏 (%d)", len(s.cgList)), r: rect{430, 295, 180, 40}},
		{key: "replay", label: fmt.Sprintf("场景回想 (%d)", len(s.replays)), r: rect{430, 345, 180, 40}},
		{key: "quit", label: "退出游戏", r: rect{430, 395, 180, 40}},
	}
	s.pauseButtons = []uiButton{
		{key: "save", label: "保存存档", r: rect{210, 95, 220, 42}},
		{key: "load", label: "读取存档", r: rect{210, 147, 220, 42}},
		{key: "cg", label: "CG 鉴赏", r: rect{210, 199, 220, 42}},
		{key: "replay", label: "场景回想", r: rect{210, 251, 220, 42}},
		{key: "title", label: "返回标题", r: rect{210, 303, 220, 42}},
		{key: "resume", label: "继续游戏", r: rect{210, 355, 220, 42}},
	}
}

func (s *Session) Close() error {
	for _, a := range []*PdArchive{s.scriptArc, s.defArc, s.cgArc, s.bgmArc, s.seArc, s.voiceArc} {
		if a != nil {
			_ = a.Close()
		}
	}
	s.scriptArc, s.defArc, s.cgArc, s.bgmArc, s.seArc, s.voiceArc = nil, nil, nil, nil, nil, nil
	return nil
}

func (s *Session) Info() core.Info {
	title := filepath.Base(s.dir)
	if title == "" {
		title = "FlyingShine"
	}
	return core.Info{
		Width:      screenWidth,
		Height:     screenHeight,
		Title:      title,
		Version:    "FlyingShine DSF",
		SceneCount: len(s.replays),
		EntryCount: 1 + len(s.replays),
	}
}

func (s *Session) Start(entry uint32) (core.Step, error) {
	if entry >= 1 && int(entry-1) < len(s.replays) {
		return s.startReplay(int(entry - 1))
	}
	s.enterTitle()
	return s.step, nil
}

func (s *Session) enterTitle() {
	s.ui = uiTitle
	s.inReplay = false
	s.curText = ""
	s.curSpeaker = ""
	s.msgVisible = false
	s.choices = nil
	s.textBuf = nil
	s.stack = nil
	s.step = core.StepAwaitTitle
	s.screenOn = true
	s.layers[0] = layerState{Name: "x0000", Visible: true}
	s.layers[1] = layerState{}
	s.layers[2] = layerState{}
	s.playBgm("bgm06", true)
	s.dirty = true
}

func (s *Session) startNewGame() (core.Step, error) {
	s.ui = uiNone
	s.inReplay = false
	s.curText = ""
	s.curSpeaker = ""
	s.msgVisible = false
	s.choices = nil
	s.textBuf = nil
	s.stack = nil
	s.vars["$KAISOU"] = 0
	s.vars["$B"] = 0
	s.vars["$SCR"] = 0
	s.vars["$REV01"] = 0
	s.layers = [3]layerState{}
	s.screenOn = true
	s.stopAudio(3) // stop title BGM
	entry := "scr"
	if _, ok := s.scripts["adstart"]; ok {
		entry = "adstart"
	} else if _, ok := s.scripts["start"]; ok {
		entry = "start"
	}
	s.curScript = entry
	s.pc = 0
	s.dirty = true
	return s.Run(4096)
}

func (s *Session) startReplay(idx int) (core.Step, error) {
	if idx < 0 || idx >= len(s.replays) {
		return s.step, nil
	}
	s.ui = uiNone
	s.inReplay = true
	s.curText = ""
	s.curSpeaker = ""
	s.msgVisible = false
	s.choices = nil
	s.textBuf = nil
	s.stack = nil
	s.layers = [3]layerState{}
	s.screenOn = true
	s.stopAudio(3)
	s.vars["$KAISOU"] = 1
	s.vars["$B"] = int32(s.replays[idx].index)
	s.curScript = "zkaisou"
	s.pc = 0
	s.dirty = true
	return s.Run(4096)
}

func (s *Session) Run(budget uint32) (core.Step, error) {
	if s.ui != uiNone {
		return s.step, nil
	}
	if budget == 0 {
		budget = 4096
	}
	for steps := uint32(0); steps < budget; steps++ {
		sf, ok := s.scripts[s.curScript]
		if !ok {
			s.enterTitle()
			return s.step, nil
		}
		if s.pc >= len(sf.lines) {
			if len(s.stack) > 0 {
				top := s.stack[len(s.stack)-1]
				s.stack = s.stack[:len(s.stack)-1]
				s.curScript = top.script
				s.pc = top.pc
				continue
			}
			if s.inReplay {
				s.ui = uiReplay
				s.step = core.StepAwaitInput
				s.msgVisible = false
				s.dirty = true
				return s.step, nil
			}
			s.enterTitle()
			return s.step, nil
		}

		rawLine := sf.lines[s.pc]
		s.pc++
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, ":") || strings.HasPrefix(trimmed, ";") || strings.HasPrefix(trimmed, "#") {
			continue
		}

		// Variable assignment: $VAR = val
		if strings.HasPrefix(trimmed, "$") || strings.HasPrefix(trimmed, "%") {
			s.execAssign(trimmed)
			continue
		}

		if !isCommandLine(trimmed) {
			s.textBuf = append(s.textBuf, rawLine)
			continue
		}

		fields := strings.Fields(trimmed)
		op := strings.ToUpper(fields[0])
		switch op {
		case "TL", "TH", "TP":
			text := joinTextLines(s.textBuf)
			s.textBuf = nil
			if text != "" {
				s.curSpeaker, s.curText = splitSpeakerText(text)
				s.msgVisible = true
				s.step = core.StepAwaitInput
				s.dirty = true
				return s.step, nil
			}
		case "TS", "TWS", "TC", "INIT", "WCLOSE", "MVP", "MVS":
			// Handled transparently / skipped cleanly on mobile.
		case "GL":
			if len(fields) >= 3 {
				lid, _ := strconv.Atoi(fields[1])
				if lid >= 0 && lid < 3 {
					s.layers[lid].Name = fields[2]
					if lid == 0 {
						s.layers[0].Visible = true
						s.layers[1] = layerState{}
						s.layers[2] = layerState{}
					}
					s.dirty = true
				}
			}
		case "GS":
			if len(fields) >= 3 {
				lid, _ := strconv.Atoi(fields[1])
				vis, _ := strconv.Atoi(fields[2])
				if lid >= 0 && lid < 3 {
					s.layers[lid].Visible = vis != 0
					s.dirty = true
				}
			}
		case "GP":
			if len(fields) >= 4 {
				lid, _ := strconv.Atoi(fields[1])
				x, _ := strconv.Atoi(fields[2])
				y, _ := strconv.Atoi(fields[3])
				if lid >= 0 && lid < 3 {
					s.layers[lid].X = x
					s.layers[lid].Y = y
					s.dirty = true
				}
			}
		case "GI":
			s.screenOn = true
			s.dirty = true
		case "GO":
			s.screenOn = false
			s.dirty = true
		case "GD":
			if len(fields) >= 2 {
				lid, _ := strconv.Atoi(fields[1])
				if lid >= 0 && lid < 3 {
					s.layers[lid] = layerState{}
				}
			} else {
				s.layers[1] = layerState{}
				s.layers[2] = layerState{}
			}
			s.dirty = true
		case "WVP":
			if len(fields) >= 3 {
				ch, _ := strconv.Atoi(fields[1])
				name := fields[2]
				switch ch {
				case 0:
					s.lastVoice = name
					s.playVoice(name)
				case 1:
					loop := true
					if len(fields) >= 6 && fields[5] == "0" {
						loop = false
					}
					s.playBgm(name, loop)
				default:
					s.playSE(name)
				}
			}
		case "WVS":
			if len(fields) >= 2 {
				ch, _ := strconv.Atoi(fields[1])
				switch ch {
				case 0:
					s.stopAudio(4) // stopVoice
				case 1:
					s.bgm = ""
					s.stopAudio(3) // stopBgm
				default:
					s.stopAudio(5) // stopSe
				}
			}
		case "RWVP":
			if s.lastVoice != "" {
				s.playVoice(s.lastVoice)
			}
		case "WT":
			// Brief wait capped for mobile responsiveness.
			if len(fields) >= 2 {
				ms, _ := strconv.Atoi(fields[1])
				if ms > 600 {
					ms = 600
				}
				if ms > 0 {
					s.waitMs = uint32(ms)
				}
			}
		case "JMP":
			if len(fields) >= 2 {
				lbl := strings.ToUpper(fields[1])
				if target, ok := sf.labels[lbl]; ok {
					s.pc = target
				}
			}
		case "CALL":
			if len(fields) >= 2 {
				target := strings.ToLower(strings.TrimSuffix(fields[1], ".dsf"))
				if _, ok := s.scripts[target]; ok {
					s.stack = append(s.stack, callFrame{script: s.curScript, pc: s.pc})
					s.curScript = target
					s.pc = 0
				}
			}
		case "RET":
			if len(s.stack) > 0 {
				top := s.stack[len(s.stack)-1]
				s.stack = s.stack[:len(s.stack)-1]
				s.curScript = top.script
				s.pc = top.pc
			} else {
				if s.inReplay {
					s.ui = uiReplay
					s.step = core.StepAwaitInput
					s.msgVisible = false
					s.dirty = true
					return s.step, nil
				}
				s.enterTitle()
				return s.step, nil
			}
		case "JF":
			if len(fields) >= 2 {
				target := strings.ToLower(strings.TrimSuffix(fields[1], ".dsf"))
				if _, ok := s.scripts[target]; ok {
					s.curScript = target
					s.pc = 0
				}
			}
		case "IF":
			if len(fields) >= 6 {
				lhs := s.evalVal(fields[1])
				cmp := fields[2]
				rhs := s.evalVal(fields[3])
				cond := false
				switch cmp {
				case "=", "==":
					cond = lhs == rhs
				case "!=", "<>":
					cond = lhs != rhs
				case "<":
					cond = lhs < rhs
				case ">":
					cond = lhs > rhs
				case "<=":
					cond = lhs <= rhs
				case ">=":
					cond = lhs >= rhs
				}
				if cond {
					act := strings.ToUpper(fields[4])
					arg := fields[5]
					if act == "JMP" {
						if target, ok := sf.labels[strings.ToUpper(arg)]; ok {
							s.pc = target
						}
					} else if act == "JF" {
						target := strings.ToLower(strings.TrimSuffix(arg, ".dsf"))
						if _, ok := s.scripts[target]; ok {
							s.curScript = target
							s.pc = 0
						}
					}
				}
			}
		case "CSQ":
			prompt, opts := extractChoiceOptions(s.textBuf)
			s.textBuf = nil
			s.choicePrompt = prompt
			if prompt != "" {
				s.curSpeaker = ""
				s.curText = prompt
				s.msgVisible = true
			}
			s.choices = make([]core.Choice, len(opts))
			for i, o := range opts {
				s.choices[i] = core.Choice{Name: o, Value: int32(i)}
			}
			s.step = core.StepAwaitChoice
			s.dirty = true
			return s.step, nil
		case "WOPEN":
			if len(fields) >= 3 {
				kind := strings.ToUpper(fields[2])
				switch kind {
				case "TITLE":
					s.enterTitle()
					return s.step, nil
				case "KAISOU":
					s.ui = uiReplay
					s.uiReturn = uiTitle
					s.msgVisible = false
					s.curText = ""
					s.step = core.StepAwaitInput
					s.dirty = true
					return s.step, nil
				case "SINARIO":
					// Seamless linear progression through scr.dsf on mobile.
				}
			}
		}
	}
	s.step = core.StepContinue
	return s.step, nil
}

func (s *Session) execAssign(line string) {
	parts := strings.SplitN(line, "=", 2)
	if len(parts) != 2 {
		return
	}
	lhs := strings.ToUpper(strings.TrimSpace(parts[0]))
	rhs := strings.TrimSpace(parts[1])
	val := s.evalVal(rhs)
	s.vars[lhs] = val
	if strings.HasPrefix(lhs, "$CG") && val != 0 && len(lhs) > 3 {
		s.unlockedCG[strings.ToLower(lhs[3:])] = true
	}
}

func (s *Session) evalVal(tok string) int32 {
	tok = strings.TrimSpace(tok)
	if strings.HasPrefix(tok, "$") || strings.HasPrefix(tok, "%") {
		return s.vars[strings.ToUpper(tok)]
	}
	n, _ := strconv.Atoi(tok)
	return int32(n)
}

func (s *Session) Advance() (core.Step, error) {
	if s.ui != uiNone {
		return s.step, nil
	}
	s.waitMs = 0
	return s.Run(4096)
}

func (s *Session) Choose(index uint32) (core.Step, error) {
	if s.step != core.StepAwaitChoice || int(index) >= len(s.choices) {
		return s.step, nil
	}
	s.vars["$B"] = s.choices[index].Value
	s.choices = nil
	s.choicePrompt = ""
	return s.Run(4096)
}

func (s *Session) Pointer(op uint32, x int32, y int32) (core.Step, error) {
	// op: 3=tap, 4=rightClick
	if op == 4 {
		return s.handleBackOrMenu()
	}
	if op != 3 {
		return s.step, nil
	}
	px, py := int(x), int(y)
	switch s.ui {
	case uiNone:
		if s.step == core.StepAwaitInput {
			return s.Advance()
		}
	case uiPause:
		for _, b := range s.pauseButtons {
			if b.r.contains(px, py) {
				return s.handlePauseAction(b.key)
			}
		}
		// Tapping outside pause panel resumes
		s.ui = uiNone
		s.dirty = true
		return s.step, nil
	case uiCGGrid:
		return s.handleCGGridTap(px, py)
	case uiCGView:
		return s.handleCGViewTap(px, py)
	case uiReplay:
		return s.handleReplayTap(px, py)
	}
	return s.step, nil
}

func (s *Session) PressKey(code uint32) (core.Step, error) {
	// ESC (27) / menu button from Flutter PlayerControls
	if code == 27 || code == 0x1B || code == 1 {
		return s.handleBackOrMenu()
	}
	return s.step, nil
}

func (s *Session) Wheel(delta int32) (core.Step, error) {
	if s.ui == uiCGGrid {
		if delta > 0 {
			s.cgPageNext()
		} else if delta < 0 {
			s.cgPagePrev()
		}
	} else if s.ui == uiCGView && len(s.cgList) > 0 {
		if delta > 0 {
			s.cgIndex = (s.cgIndex + 1) % len(s.cgList)
		} else if delta < 0 {
			s.cgIndex = (s.cgIndex - 1 + len(s.cgList)) % len(s.cgList)
		}
		s.dirty = true
	} else if s.ui == uiReplay {
		if delta > 0 {
			s.replayPageNext()
		} else if delta < 0 {
			s.replayPagePrev()
		}
	}
	return s.step, nil
}

func (s *Session) handleBackOrMenu() (core.Step, error) {
	switch s.ui {
	case uiNone:
		s.ui = uiPause
		s.dirty = true
	case uiPause:
		s.ui = uiNone
		s.dirty = true
	case uiCGView:
		s.ui = uiCGGrid
		s.dirty = true
	case uiCGGrid, uiReplay:
		if s.uiReturn == uiTitle {
			s.enterTitle()
		} else {
			s.ui = uiNone
			s.dirty = true
		}
	}
	return s.step, nil
}

func (s *Session) handlePauseAction(key string) (core.Step, error) {
	switch key {
	case "save":
		s.ui = uiNone
		s.dirty = true
		s.emitHostRequest("save")
	case "load":
		s.ui = uiNone
		s.dirty = true
		s.emitHostRequest("load")
	case "cg":
		s.uiReturn = uiNone
		s.ui = uiCGGrid
		s.dirty = true
	case "replay":
		s.uiReturn = uiNone
		s.ui = uiReplay
		s.dirty = true
	case "title":
		s.enterTitle()
	case "resume":
		s.ui = uiNone
		s.dirty = true
	}
	return s.step, nil
}

func (s *Session) emitHostRequest(req string) {
	s.hostReq = req
	s.hostReqSerial++
}

// TitleMenuExposer
func (s *Session) TitleMenu() []core.TitleMenuItem {
	if s.ui != uiTitle {
		return nil
	}
	out := make([]core.TitleMenuItem, len(s.titleButtons))
	for i, b := range s.titleButtons {
		out[i] = core.TitleMenuItem{
			Key:     b.key,
			Label:   b.label,
			X:       int32(b.r.x),
			Y:       int32(b.r.y),
			Width:   uint32(b.r.w),
			Height:  uint32(b.r.h),
			Enabled: true,
		}
	}
	return out
}

func (s *Session) SelectTitleItem(key string) (core.Step, error) {
	switch key {
	case "start":
		return s.startNewGame()
	case "load":
		s.emitHostRequest("load")
		return s.step, nil
	case "cg":
		s.uiReturn = uiTitle
		s.ui = uiCGGrid
		s.step = core.StepAwaitInput
		s.dirty = true
		return s.step, nil
	case "replay":
		s.uiReturn = uiTitle
		s.ui = uiReplay
		s.step = core.StepAwaitInput
		s.dirty = true
		return s.step, nil
	case "quit":
		s.emitHostRequest("exit")
		return s.step, nil
	}
	return s.step, nil
}

// CG Gallery & Replay navigation helpers
const (
	cgCols    = 4
	cgRows    = 3
	cgPerPage = cgCols * cgRows
	rpPerPage = 12
)

func (s *Session) cgTotalPages() int {
	if len(s.cgList) == 0 {
		return 1
	}
	return (len(s.cgList) + cgPerPage - 1) / cgPerPage
}

func (s *Session) cgPagePrev() {
	if s.cgPage > 0 {
		s.cgPage--
		s.dirty = true
	}
}

func (s *Session) cgPageNext() {
	if s.cgPage+1 < s.cgTotalPages() {
		s.cgPage++
		s.dirty = true
	}
}

func (s *Session) handleCGGridTap(px, py int) (core.Step, error) {
	// Bottom nav buttons
	if (rect{20, 434, 120, 36}).contains(px, py) {
		s.cgPagePrev()
		return s.step, nil
	}
	if (rect{160, 434, 120, 36}).contains(px, py) {
		s.cgPageNext()
		return s.step, nil
	}
	if (rect{500, 434, 120, 36}).contains(px, py) {
		return s.handleBackOrMenu()
	}
	// Thumbnail grid: 4x3 cells of 142x108 with 12px gaps starting at (18, 48)
	start := s.cgPage * cgPerPage
	for i := 0; i < cgPerPage; i++ {
		idx := start + i
		if idx >= len(s.cgList) {
			break
		}
		col := i % cgCols
		row := i / cgCols
		r := rect{18 + col*154, 48 + row*122, 142, 108}
		if r.contains(px, py) {
			s.cgIndex = idx
			s.ui = uiCGView
			s.dirty = true
			return s.step, nil
		}
	}
	return s.step, nil
}

func (s *Session) handleCGViewTap(px, py int) (core.Step, error) {
	if len(s.cgList) == 0 {
		s.ui = uiCGGrid
		s.dirty = true
		return s.step, nil
	}
	if (rect{12, 10, 96, 34}).contains(px, py) {
		s.ui = uiCGGrid
		s.dirty = true
		return s.step, nil
	}
	if px < screenWidth/4 {
		s.cgIndex = (s.cgIndex - 1 + len(s.cgList)) % len(s.cgList)
		s.dirty = true
		return s.step, nil
	}
	if px > screenWidth*3/4 {
		s.cgIndex = (s.cgIndex + 1) % len(s.cgList)
		s.dirty = true
		return s.step, nil
	}
	s.ui = uiCGGrid
	s.dirty = true
	return s.step, nil
}

func (s *Session) replayTotalPages() int {
	if len(s.replays) == 0 {
		return 1
	}
	return (len(s.replays) + rpPerPage - 1) / rpPerPage
}

func (s *Session) replayPagePrev() {
	if s.replayPage > 0 {
		s.replayPage--
		s.dirty = true
	}
}

func (s *Session) replayPageNext() {
	if s.replayPage+1 < s.replayTotalPages() {
		s.replayPage++
		s.dirty = true
	}
}

func (s *Session) handleReplayTap(px, py int) (core.Step, error) {
	if (rect{20, 434, 120, 36}).contains(px, py) {
		s.replayPagePrev()
		return s.step, nil
	}
	if (rect{160, 434, 120, 36}).contains(px, py) {
		s.replayPageNext()
		return s.step, nil
	}
	if (rect{500, 434, 120, 36}).contains(px, py) {
		return s.handleBackOrMenu()
	}
	start := s.replayPage * rpPerPage
	for i := 0; i < rpPerPage; i++ {
		idx := start + i
		if idx >= len(s.replays) {
			break
		}
		col := i % 2
		row := i / 2
		r := rect{24 + col*304, 52 + row*60, 288, 50}
		if r.contains(px, py) {
			return s.startReplay(idx)
		}
	}
	return s.step, nil
}

// Rendering
func (s *Session) Compose(dst unsafe.Pointer, n int) (bool, error) {
	need := screenWidth * screenHeight * 4
	if dst == nil || n < need {
		return false, errors.New("flyingshine: compose buffer too small")
	}
	if !s.dirty {
		return false, nil
	}
	s.dirty = false
	s.textRuns = s.textRuns[:0]

	// Clear black
	draw.Draw(s.frame, s.frame.Bounds(), image.NewUniform(color.RGBA{0, 0, 0, 255}), image.Point{}, draw.Src)

	switch s.ui {
	case uiNone, uiPause:
		s.drawStage()
		if s.ui == uiPause {
			s.drawDimOverlay(170)
			s.drawPanel(rect{180, 45, 280, 380}, color.RGBA{22, 24, 34, 235})
			s.addCenteredText("游戏菜单", rect{180, 52, 280, 36}, 20, 0xFFFFFFFF, true)
			for _, b := range s.pauseButtons {
				s.drawButton(b)
			}
		}
	case uiTitle:
		s.drawStage()
		for _, b := range s.titleButtons {
			s.drawButton(b)
		}
	case uiCGGrid:
		s.drawCGGrid()
	case uiCGView:
		s.drawCGView()
	case uiReplay:
		s.drawReplayGrid()
	}

	out := unsafe.Slice((*byte)(dst), need)
	copy(out, s.frame.Pix)
	return true, nil
}

func (s *Session) drawStage() {
	if !s.screenOn {
		return
	}
	for i := 0; i < 3; i++ {
		l := s.layers[i]
		if !l.Visible || l.Name == "" {
			continue
		}
		img := s.loadImage(l.Name)
		if img == nil {
			continue
		}
		b := img.Bounds()
		dstRect := image.Rect(l.X, l.Y, l.X+b.Dx(), l.Y+b.Dy())
		op := draw.Over
		if i == 0 {
			op = draw.Src
		}
		draw.Draw(s.frame, dstRect, img, b.Min, op)
	}
}

func (s *Session) drawCGGrid() {
	s.drawPanel(rect{0, 0, screenWidth, 40}, color.RGBA{20, 22, 30, 255})
	s.addText(fmt.Sprintf("CG 鉴赏  (%d 张)  第 %d/%d 页", len(s.cgList), s.cgPage+1, s.cgTotalPages()), 18, 28, 18, 0xFFFFFFFF, true)

	start := s.cgPage * cgPerPage
	for i := 0; i < cgPerPage; i++ {
		idx := start + i
		if idx >= len(s.cgList) {
			break
		}
		col := i % cgCols
		row := i / cgCols
		r := rect{18 + col*154, 48 + row*122, 142, 108}
		s.drawPanel(r, color.RGBA{40, 44, 56, 255})
		if th := s.loadThumb(s.cgList[idx], 138, 104); th != nil {
			draw.Draw(s.frame, image.Rect(r.x+2, r.y+2, r.x+140, r.y+106), th, image.Point{}, draw.Src)
		}
	}

	s.drawButton(uiButton{label: "上一页", r: rect{20, 434, 120, 36}})
	s.drawButton(uiButton{label: "下一页", r: rect{160, 434, 120, 36}})
	s.drawButton(uiButton{label: "返回", r: rect{500, 434, 120, 36}})
}

func (s *Session) drawCGView() {
	if s.cgIndex >= 0 && s.cgIndex < len(s.cgList) {
		if img := s.loadImage(s.cgList[s.cgIndex]); img != nil {
			draw.Draw(s.frame, image.Rect(0, 0, screenWidth, screenHeight), img, image.Point{}, draw.Src)
		}
		s.drawPanel(rect{12, 10, 96, 34}, color.RGBA{0, 0, 0, 175})
		s.addCenteredText("返回", rect{12, 10, 96, 34}, 16, 0xFFFFFFFF, true)
		s.drawPanel(rect{120, 10, 260, 34}, color.RGBA{0, 0, 0, 150})
		s.addText(fmt.Sprintf("%d / %d  %s", s.cgIndex+1, len(s.cgList), s.cgList[s.cgIndex]), 132, 32, 15, 0xFFEFEFEF, false)
	}
}

func (s *Session) drawReplayGrid() {
	s.drawPanel(rect{0, 0, screenWidth, 40}, color.RGBA{20, 22, 30, 255})
	s.addText(fmt.Sprintf("场景回想  (%d 个场景)  第 %d/%d 页", len(s.replays), s.replayPage+1, s.replayTotalPages()), 18, 28, 18, 0xFFFFFFFF, true)

	start := s.replayPage * rpPerPage
	for i := 0; i < rpPerPage; i++ {
		idx := start + i
		if idx >= len(s.replays) {
			break
		}
		col := i % 2
		row := i / 2
		r := rect{24 + col*304, 52 + row*60, 288, 50}
		s.drawButton(uiButton{label: s.replays[idx].title, r: r})
	}

	s.drawButton(uiButton{label: "上一页", r: rect{20, 434, 120, 36}})
	s.drawButton(uiButton{label: "下一页", r: rect{160, 434, 120, 36}})
	s.drawButton(uiButton{label: "返回", r: rect{500, 434, 120, 36}})
}

func (s *Session) drawDimOverlay(alpha uint8) {
	draw.Draw(s.frame, s.frame.Bounds(), image.NewUniform(color.RGBA{0, 0, 0, alpha}), image.Point{}, draw.Over)
}

func (s *Session) drawPanel(r rect, c color.RGBA) {
	draw.Draw(s.frame, image.Rect(r.x, r.y, r.x+r.w, r.y+r.h), image.NewUniform(c), image.Point{}, draw.Over)
}

func (s *Session) drawButton(b uiButton) {
	r := b.r
	// Border + fill
	s.drawPanel(r, color.RGBA{255, 255, 255, 95})
	s.drawPanel(rect{r.x + 1, r.y + 1, r.w - 2, r.h - 2}, color.RGBA{18, 22, 32, 210})
	s.addCenteredText(b.label, r, 17, 0xFFFFFFFF, true)
}

func (s *Session) addText(text string, x, y int, size int32, clr uint32, bold bool) {
	s.textRuns = append(s.textRuns, core.TextRun{
		Text:    text,
		X:       int32(x),
		Y:       int32(y),
		Size:    size,
		Color:   clr,
		Outline: 0xCC000000,
		Shadow:  1,
		Bold:    bold,
	})
}

func (s *Session) addCenteredText(text string, r rect, size int32, clr uint32, bold bool) {
	// Estimate visual width (CJK ~ 1.0*size, ASCII ~ 0.55*size) to center cleanly inside rect
	est := 0.0
	for _, ch := range text {
		if ch < 128 {
			est += float64(size) * 0.55
		} else {
			est += float64(size) * 1.0
		}
	}
	tx := r.x + int((float64(r.w)-est)/2)
	if tx < r.x+6 {
		tx = r.x + 6
	}
	ty := r.y + r.h/2 + int(size)/3
	s.addText(text, tx, ty, size, clr, bold)
}

func (s *Session) loadImage(name string) *image.RGBA {
	low := strings.ToLower(name)
	if img, ok := s.imgCache[low]; ok {
		return img
	}
	raw, _, ok := s.cgArc.Read(name)
	if !ok {
		return nil
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	b := decoded.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), decoded, b.Min, draw.Src)
	if len(s.imgCache) > 24 {
		clear(s.imgCache)
	}
	s.imgCache[low] = rgba
	return rgba
}

func (s *Session) loadThumb(name string, tw, th int) *image.RGBA {
	low := strings.ToLower(name)
	if img, ok := s.thumbCache[low]; ok {
		return img
	}
	raw, _, ok := s.cgArc.Read(name)
	if !ok {
		return nil
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	b := decoded.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, tw, th))
	for y := 0; y < th; y++ {
		sy := b.Min.Y + y*sh/th
		for x := 0; x < tw; x++ {
			sx := b.Min.X + x*sw/tw
			dst.Set(x, y, decoded.At(sx, sy))
		}
	}
	if len(s.thumbCache) > 48 {
		clear(s.thumbCache)
	}
	s.thumbCache[low] = dst
	return dst
}

// Audio helpers
func (s *Session) materializeAudio(arc *PdArchive, name string) string {
	if arc == nil || name == "" {
		return ""
	}
	key := arc.path + "|" + strings.ToLower(name)
	if p, ok := s.audioMatPath[key]; ok && core.FileExists(p) {
		return p
	}
	raw, realName, ok := arc.Read(name)
	if !ok || len(raw) == 0 {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(realName))
	if ext == "" {
		if len(raw) >= 4 && string(raw[:4]) == "OggS" {
			ext = ".ogg"
		} else if len(raw) >= 4 && string(raw[:4]) == "RIFF" {
			ext = ".wav"
		} else {
			ext = ".mp3"
		}
	}
	sum := md5.Sum([]byte(key))
	outPath := filepath.Join(s.cacheDir, hex.EncodeToString(sum[:8])+ext)
	if !core.FileExists(outPath) {
		if err := os.WriteFile(outPath, raw, 0o644); err != nil {
			return ""
		}
	}
	s.audioMatPath[key] = outPath
	return outPath
}

func (s *Session) playBgm(name string, loop bool) {
	p := s.materializeAudio(s.bgmArc, name)
	if p == "" {
		return
	}
	s.bgm = name
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:   0, // bgm
		Path:   p,
		Volume: 0.75,
		Loop:   loop,
	})
}

func (s *Session) playSE(name string) {
	p := s.materializeAudio(s.seArc, name)
	if p == "" {
		return
	}
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:   1, // se
		Path:   p,
		Volume: 0.85,
	})
}

func (s *Session) playVoice(name string) {
	p := s.materializeAudio(s.voiceArc, name)
	if p == "" {
		return
	}
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:   2, // voice
		Path:   p,
		Volume: 1.0,
	})
}

func (s *Session) stopAudio(kind uint32) {
	s.audioQueue = append(s.audioQueue, core.AudioEvent{Kind: kind})
}

// Engine interface methods
func (s *Session) Scenes() []core.Scene {
	out := make([]core.Scene, 0, 1+len(s.replays))
	out = append(out, core.Scene{ID: 0, Name: "title", Title: "开始游戏", Unlocked: true})
	for i, rp := range s.replays {
		out = append(out, core.Scene{
			ID:       uint32(i + 1),
			Name:     rp.label,
			Title:    rp.title,
			Index:    uint32(i),
			Unlocked: s.allUnlocked,
		})
	}
	return out
}

func (s *Session) slotPath(slot uint32) string {
	return filepath.Join(s.dir, "save", fmt.Sprintf("slot_%02d.json", slot))
}

func (s *Session) Slots() []core.Slot {
	out := make([]core.Slot, slotCount)
	for i := uint32(0); i < slotCount; i++ {
		out[i] = core.Slot{Index: i, Title: fmt.Sprintf("存档 %02d", i+1)}
		raw, err := os.ReadFile(s.slotPath(i))
		if err != nil {
			continue
		}
		var sd saveData
		if json.Unmarshal(raw, &sd) == nil {
			out[i].Exists = true
			out[i].SavedAt = sd.SavedAt
			out[i].Summary = sd.Summary
		}
	}
	return out
}

func (s *Session) Save(slot uint32, title string) error {
	if slot >= slotCount {
		return errors.New("flyingshine: invalid slot")
	}
	saveDir := filepath.Join(s.dir, "save")
	if err := os.MkdirAll(saveDir, 0o755); err != nil {
		return err
	}
	st := make([]callFrameState, len(s.stack))
	for i, f := range s.stack {
		st[i] = callFrameState{Script: f.script, PC: f.pc}
	}
	varsCopy := make(map[string]int32, len(s.vars))
	for k, v := range s.vars {
		varsCopy[k] = v
	}
	summary := s.curText
	if r := []rune(summary); len(r) > 36 {
		summary = string(r[:36]) + "…"
	}
	if summary == "" {
		summary = title
	}
	sd := saveData{
		SavedAt:   time.Now().Format("2006-01-02 15:04"),
		Summary:   summary,
		Script:    s.curScript,
		PC:        s.pc,
		Stack:     st,
		Vars:      varsCopy,
		Layers:    s.layers,
		ScreenOn:  s.screenOn,
		Bgm:       s.bgm,
		LastVoice: s.lastVoice,
		Text:      s.curText,
		Speaker:   s.curSpeaker,
	}
	raw, err := json.MarshalIndent(sd, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.slotPath(slot), raw, 0o644)
}

func (s *Session) Load(slot uint32) (core.Step, error) {
	raw, err := os.ReadFile(s.slotPath(slot))
	if err != nil {
		return s.step, err
	}
	var sd saveData
	if err := json.Unmarshal(raw, &sd); err != nil {
		return s.step, err
	}
	s.ui = uiNone
	s.inReplay = false
	s.curScript = sd.Script
	s.pc = sd.PC
	s.stack = make([]callFrame, len(sd.Stack))
	for i, f := range sd.Stack {
		s.stack[i] = callFrame{script: f.Script, pc: f.PC}
	}
	s.vars = make(map[string]int32, len(sd.Vars))
	for k, v := range sd.Vars {
		s.vars[k] = v
	}
	s.layers = sd.Layers
	s.screenOn = sd.ScreenOn
	s.curText = sd.Text
	s.curSpeaker = sd.Speaker
	s.msgVisible = sd.Text != ""
	s.choices = nil
	s.textBuf = nil
	s.lastVoice = sd.LastVoice
	s.stopAudio(9) // stopAll
	if sd.Bgm != "" {
		s.playBgm(sd.Bgm, true)
	}
	s.step = core.StepAwaitInput
	s.dirty = true
	return s.step, nil
}

func (s *Session) AssetSize(path string) int {
	if raw, _, ok := s.cgArc.Read(path); ok {
		return len(raw)
	}
	return 0
}

func (s *Session) ReadAsset(path string, dst unsafe.Pointer, n int) int {
	raw, _, ok := s.cgArc.Read(path)
	if !ok || dst == nil || n < len(raw) {
		return 0
	}
	copy(unsafe.Slice((*byte)(dst), len(raw)), raw)
	return len(raw)
}

func (s *Session) Audio() []core.AudioEvent {
	if len(s.audioQueue) == 0 {
		return nil
	}
	out := s.audioQueue
	s.audioQueue = nil
	return out
}

func (s *Session) Text() core.TextState {
	aw := uint32(0)
	if s.step == core.StepAwaitInput && s.ui == uiNone {
		aw = 1
	}
	return core.TextState{
		Speaker:  s.curSpeaker,
		Text:     s.curText,
		Awaiting: aw,
	}
}

func (s *Session) Choices() []core.Choice {
	return s.choices
}

func (s *Session) State() core.State {
	// EngineMessageWindow=false during story playback so Flutter's big-font
	// MessageBox renders dialogue cleanly; true during built-in modal UIs so
	// taps go straight to our CG Gallery / Replay / Pause menus.
	inBuiltInModal := s.ui == uiCGGrid || s.ui == uiCGView || s.ui == uiReplay || s.ui == uiPause
	return core.State{
		Bgm:                  s.bgm,
		PC:                   uint32(s.pc),
		WaitMs:               s.waitMs,
		MessageWindowVisible: s.msgVisible && s.ui == uiNone,
		EngineMessageWindow:  inBuiltInModal,
		ReplayActive:         s.inReplay,
		HostRequest:          s.hostReq,
		HostRequestSerial:    s.hostReqSerial,
	}
}

func (s *Session) CurrentStep() core.Step {
	return s.step
}

func (s *Session) TextRuns() []core.TextRun {
	return s.textRuns
}

func (s *Session) SetOption(key uint32, value bool) {
	// MessageBox is always used for story dialogue; no canvas frame toggle needed.
}

func (s *Session) TextList() []core.TextUnit {
	return nil
}

func (s *Session) LastError() string {
	return s.lastErr
}

// GalleryComposer & GalleryUnlocker
func (s *Session) CgGroups() []core.CgGroup {
	out := make([]core.CgGroup, len(s.cgList))
	for i, nm := range s.cgList {
		out[i] = core.CgGroup{Name: nm, Variants: [][]string{{nm}}}
	}
	return out
}

func (s *Session) ComposeImages(names []string) (core.Frame, bool) {
	if len(names) == 0 {
		return core.Frame{}, false
	}
	img := s.loadImage(names[0])
	if img == nil {
		return core.Frame{}, false
	}
	b := img.Bounds()
	return core.Frame{Width: b.Dx(), Height: b.Dy(), Pixels: append([]byte(nil), img.Pix...)}, true
}

func (s *Session) SetPreview(f core.Frame) {}

func (s *Session) SelectFrame(name string) (core.Frame, bool) {
	return s.ComposeImages([]string{name})
}

func (s *Session) CgUnlockedByName(name string) bool {
	if s.allUnlocked {
		return true
	}
	return s.unlockedCG[strings.ToLower(name)]
}

func (s *Session) SceneUnlocked(index int) bool {
	return s.allUnlocked
}

func joinTextLines(lines []string) string {
	var cleaned []string
	for _, l := range lines {
		t := strings.TrimSpace(strings.Trim(l, "\u3000"))
		if t == "" {
			continue
		}
		cleaned = append(cleaned, t)
	}
	return strings.Join(cleaned, "\n")
}

func splitSpeakerText(text string) (string, string) {
	// FlyingShine NVL scripts put narration & dialogue inline without a separate
	// speaker tag; keep speaker empty and show clean full text.
	return "", text
}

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
	slotPages    = 10
	slotsPerPage = 10
	slotCount    = slotPages * slotsPerPage // 100 native slots (10 pages x 10 rows)
)

type uiMode int

const (
	uiNone uiMode = iota
	uiTitle
	uiSave
	uiLoad
	uiSystem
	uiOmake
	uiCGGrid
	uiCGView
	uiReplay
	uiMusic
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

type nativeButton struct {
	key      string
	img      string
	frames   int
	fallback string
	r        rect
}

type cgGroupEntry struct {
	base     string
	thumbImg string
	variants []string
}

type nvlParagraph struct {
	Text string `json:"text"`
}

type saveData struct {
	SavedAt         string           `json:"saved_at"`
	Summary         string           `json:"summary"`
	Script          string           `json:"script"`
	PC              int              `json:"pc"`
	Stack           []callFrameState `json:"stack"`
	Vars            map[string]int32 `json:"vars"`
	Layers          [3]layerState    `json:"layers"`
	ScreenOn        bool             `json:"screen_on"`
	Bgm             string           `json:"bgm"`
	LastVoice       string           `json:"last_voice"`
	Text            string           `json:"text"`
	Speaker         string           `json:"speaker"`
	NVLParas        []nvlParagraph   `json:"nvl_paras,omitempty"`
	ClearPageOnNext bool             `json:"clear_page_on_next,omitempty"`
	NextParaBreak   bool             `json:"next_para_break,omitempty"`
}

type callFrameState struct {
	Script string `json:"script"`
	PC     int    `json:"pc"`
}

// flyingshineUIProfile explicitly isolates each 1:1 ported FlyingShine DSF title's UI
// from day one so future DSF titles never misroute into Yumi's hardcoded x0001..x0704 layout.
type flyingshineUIProfile int

const (
	uiProfileGeneric flyingshineUIProfile = iota
	uiProfileYumi640
)

type Session struct {
	dir       string
	cacheDir  string
	uiProfile flyingshineUIProfile

	scriptArc *PdArchive
	defArc    *PdArchive
	cgArc     *PdArchive
	bgmArc    *PdArchive
	seArc     *PdArchive
	voiceArc  *PdArchive

	scripts     map[string]*scriptFile
	vars        map[string]int32
	cgList      []string
	cgGroups    []cgGroupEntry
	replays     []replayScene
	bgmNames    []string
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
	textBuf          []string
	curText          string
	curSpeaker       string
	msgVisible       bool
	choices          []core.Choice
	choicePrompt     string
	showMessageFrame bool
	nvlParas         []nvlParagraph
	clearPageOnNext  bool
	nextParaBreak    bool

	// Audio state
	bgm          string
	lastVoice    string
	audioQueue   []core.AudioEvent
	audioMatPath map[string]string

	// Native UI state
	ui            uiMode
	uiReturn      uiMode
	savePage      int
	cgPage        int
	cgGroupIdx    int
	cgVarIdx      int
	replayPage    int
	musicPlaying  int // -1 = stopped, 0..10 = bgm index
	hoverX        int
	hoverY        int
	titleButtons  []nativeButton
	omakeButtons  []nativeButton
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
		musicPlaying: -1,
		hoverX:       -1,
		hoverY:       -1,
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
	sort.Strings(s.cgList)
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
	s.buildCGGroups()

	// Discover BGM tracks in sorted order (bgm01 .. bgm11)
	if s.bgmArc != nil {
		var stems []string
		for _, nm := range s.bgmArc.Names() {
			stems = append(stems, strings.TrimSuffix(nm, filepath.Ext(nm)))
		}
		sort.Strings(stems)
		s.bgmNames = stems
	}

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

	if core.FileExists(filepath.Join(dir, "omake.dat")) {
		s.allUnlocked = true
	}

	s.uiProfile = s.detectUIProfile()
	s.initNativeButtons()
	return s.Info(), nil
}

func (s *Session) detectUIProfile() flyingshineUIProfile {
	if screenWidth != 640 || screenHeight != 480 {
		return uiProfileGeneric
	}
	if s.cgArc != nil {
		if _, _, ok := s.cgArc.Read("x0001"); ok {
			return uiProfileYumi640
		}
	}
	if _, ok := s.scripts["zkaisou"]; ok {
		return uiProfileYumi640
	}
	if strings.EqualFold(filepath.Base(s.dir), "yumi") {
		return uiProfileYumi640
	}
	return uiProfileGeneric
}

// buildCGGroups groups CG variants (e.g. cy0001 + cy0001a) under their base
// native thumbnail `s<base>.png` (64 groups = 4 pages x 16 thumbnails).
func (s *Session) buildCGGroups() {
	groupsByBase := make(map[string]*cgGroupEntry)
	var order []string
	for _, nm := range s.cgList {
		base := cgBaseStem(nm)
		g, ok := groupsByBase[base]
		if !ok {
			thumb := ""
			if _, _, hasThumb := s.cgArc.Read("s" + base); hasThumb {
				thumb = "s" + base
			}
			g = &cgGroupEntry{base: base, thumbImg: thumb}
			groupsByBase[base] = g
			order = append(order, base)
		}
		g.variants = append(g.variants, nm)
	}
	sort.Strings(order)
	s.cgGroups = make([]cgGroupEntry, 0, len(order))
	for _, b := range order {
		s.cgGroups = append(s.cgGroups, *groupsByBase[b])
	}
}

func cgBaseStem(name string) string {
	// e.g. cy0053a -> cy0053, ck0012b -> ck0012, ce0002a -> ce0002
	low := strings.ToLower(name)
	if len(low) > 1 {
		last := low[len(low)-1]
		prev := low[len(low)-2]
		if last >= 'a' && last <= 'z' && prev >= '0' && prev <= '9' {
			return low[:len(low)-1]
		}
	}
	return low
}

func (s *Session) initNativeButtons() {
	// Native title buttons from yumi.exe (x=430, y=240+i*32, 160x32, 3-frame strips x0001..x0006)
	s.titleButtons = []nativeButton{
		{key: "start", img: "x0001", frames: 3, fallback: "开始游戏", r: rect{430, 240, 160, 32}},
		{key: "load", img: "x0002", frames: 3, fallback: "读取存档", r: rect{430, 272, 160, 32}},
		{key: "config", img: "x0004", frames: 3, fallback: "环境设置", r: rect{430, 304, 160, 32}},
		{key: "omake", img: "x0005", frames: 3, fallback: "特典鉴赏", r: rect{430, 336, 160, 32}},
		{key: "quit", img: "x0006", frames: 3, fallback: "退出游戏", r: rect{430, 368, 160, 32}},
	}
	// Native Omake screen buttons from yumi.exe (x0701..x0704)
	s.omakeButtons = []nativeButton{
		{key: "cg", img: "x0701", frames: 3, fallback: "CG 鉴赏", r: rect{192, 192, 256, 32}},
		{key: "music", img: "x0702", frames: 3, fallback: "音乐鉴赏", r: rect{192, 224, 256, 32}},
		{key: "replay", img: "x0703", frames: 3, fallback: "场景回想", r: rect{192, 256, 256, 32}},
		{key: "back", img: "x0704", frames: 3, fallback: "返回", r: rect{520, 428, 64, 32}},
	}
}

func (s *Session) systemButtons() []nativeButton {
	retKey, retImg, retFallback := "title", "x0503", "返回标题"
	if s.inReplay {
		retKey, retImg, retFallback = "replay_back", "x0505", "返回场景回想"
	}
	return []nativeButton{
		{key: "save", img: "", frames: 0, fallback: "セーブ  (保存存档)", r: rect{191, 100, 259, 35}},
		{key: "load", img: "", frames: 0, fallback: "ロード  (读取存档)", r: rect{191, 140, 259, 35}},
		{key: "resume", img: "x0502", frames: 3, fallback: "返回游戏", r: rect{191, 186, 259, 35}},
		{key: "omake", img: "", frames: 0, fallback: "特典  (CG / 回想 / 音乐)", r: rect{191, 226, 259, 35}},
		{key: retKey, img: retImg, frames: 3, fallback: retFallback, r: rect{191, 272, 259, 35}},
		{key: "quit", img: "x0504", frames: 3, fallback: "退出游戏", r: rect{191, 312, 259, 35}},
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
	s.uiReturn = uiTitle
	s.inReplay = false
	s.curText = ""
	s.curSpeaker = ""
	s.msgVisible = false
	s.choices = nil
	s.textBuf = nil
	s.clearNVLPage()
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
	s.clearNVLPage()
	s.stack = nil
	s.vars["$KAISOU"] = 0
	s.vars["$B"] = 0
	s.vars["$SCR"] = 0
	s.vars["$REV01"] = 0
	s.layers = [3]layerState{}
	s.screenOn = true
	s.stopAudio(3)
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
	s.clearNVLPage()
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
				s.uiReturn = uiOmake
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
				s.appendNVLText(text, op)
				s.curSpeaker, s.curText = splitSpeakerText(text)
				s.msgVisible = true
				s.step = core.StepAwaitInput
				s.dirty = true
				return s.step, nil
			}
			if op == "TP" {
				s.clearPageOnNext = true
			}
		case "TC":
			s.clearNVLPage()
			s.msgVisible = false
			s.dirty = true
		case "TS":
			if len(fields) >= 2 && fields[1] == "0" {
				s.clearNVLPage()
				s.msgVisible = false
				s.dirty = true
			}
		case "TWS", "INIT", "WCLOSE", "MVP", "MVS":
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
			s.clearNVLPage()
			s.msgVisible = false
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
					s.stopAudio(4)
				case 1:
					s.bgm = ""
					s.stopAudio(3)
				default:
					s.stopAudio(5)
				}
			}
		case "RWVP":
			if s.lastVoice != "" {
				s.playVoice(s.lastVoice)
			}
		case "WT":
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
					s.uiReturn = uiOmake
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
			s.clearNVLPage()
			s.choicePrompt = prompt
			if prompt != "" {
				s.appendNVLText(prompt, "TP")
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
					s.uiReturn = uiOmake
					s.msgVisible = false
					s.curText = ""
					s.step = core.StepAwaitInput
					s.dirty = true
					return s.step, nil
				case "SINARIO":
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
	px, py := int(x), int(y)
	if op == 0 { // hover
		if s.ui != uiNone && (s.hoverX != px || s.hoverY != py) {
			s.hoverX, s.hoverY = px, py
			s.dirty = true
		}
		return s.step, nil
	}
	if op == 4 { // rightClick
		return s.handleBackOrMenu()
	}
	if op != 3 { // tap
		return s.step, nil
	}

	switch s.ui {
	case uiNone:
		if s.showMessageFrame && s.msgVisible {
			// Native NVL edge bar taps: top-left x0100 = backlog, bottom x0106 = system menu
			if py < 32 && px < 310 {
				s.emitHostRequest("backlog")
				return s.step, nil
			}
			if py >= 450 {
				s.ui = uiSystem
				s.dirty = true
				return s.step, nil
			}
		}
		if s.step == core.StepAwaitInput {
			return s.Advance()
		}
	case uiSystem:
		return s.handleSystemTap(px, py)
	case uiSave:
		return s.handleSaveLoadTap(px, py, true)
	case uiLoad:
		return s.handleSaveLoadTap(px, py, false)
	case uiOmake:
		return s.handleOmakeTap(px, py)
	case uiCGGrid:
		return s.handleCGGridTap(px, py)
	case uiCGView:
		return s.handleCGViewTap(px, py)
	case uiReplay:
		return s.handleReplayTap(px, py)
	case uiMusic:
		return s.handleMusicTap(px, py)
	}
	return s.step, nil
}

func (s *Session) PressKey(code uint32) (core.Step, error) {
	if code == 27 || code == 0x1B || code == 1 {
		return s.handleBackOrMenu()
	}
	return s.step, nil
}

func (s *Session) Wheel(delta int32) (core.Step, error) {
	switch s.ui {
	case uiSave, uiLoad:
		if delta > 0 && s.savePage+1 < slotPages {
			s.savePage++
			s.dirty = true
		} else if delta < 0 && s.savePage > 0 {
			s.savePage--
			s.dirty = true
		}
	case uiCGGrid:
		if delta > 0 && s.cgPage+1 < s.cgTotalPages() {
			s.cgPage++
			s.dirty = true
		} else if delta < 0 && s.cgPage > 0 {
			s.cgPage--
			s.dirty = true
		}
	case uiCGView:
		if delta > 0 {
			s.cgViewStep(1)
		} else if delta < 0 {
			s.cgViewStep(-1)
		}
	case uiReplay:
		if delta > 0 && s.replayPage+1 < s.replayTotalPages() {
			s.replayPage++
			s.dirty = true
		} else if delta < 0 && s.replayPage > 0 {
			s.replayPage--
			s.dirty = true
		}
	}
	return s.step, nil
}

func (s *Session) handleBackOrMenu() (core.Step, error) {
	switch s.ui {
	case uiNone:
		s.ui = uiSystem
		s.dirty = true
	case uiSystem:
		s.ui = uiNone
		s.dirty = true
	case uiSave, uiLoad:
		if s.uiReturn == uiTitle {
			s.enterTitle()
		} else {
			s.ui = uiSystem
			s.dirty = true
		}
	case uiOmake:
		if s.uiReturn == uiTitle {
			s.enterTitle()
		} else {
			s.ui = uiSystem
			s.dirty = true
		}
	case uiCGView:
		s.ui = uiCGGrid
		s.dirty = true
	case uiCGGrid, uiReplay, uiMusic:
		if s.ui == uiMusic && s.musicPlaying >= 0 {
			s.musicPlaying = -1
			s.stopAudio(3)
		}
		s.ui = uiOmake
		s.dirty = true
	}
	return s.step, nil
}

func (s *Session) emitHostRequest(req string) {
	s.hostReq = req
	s.hostReqSerial++
}

// TitleMenuExposer (native title screen x0000 + x0001..x0006)
func (s *Session) TitleMenu() []core.TitleMenuItem {
	if s.ui != uiTitle {
		return nil
	}
	out := make([]core.TitleMenuItem, len(s.titleButtons))
	for i, b := range s.titleButtons {
		out[i] = core.TitleMenuItem{
			Key:     b.key,
			Label:   b.fallback,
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
		// Open NATIVE Load screen (x0300.png) instead of Flutter modal!
		s.uiReturn = uiTitle
		s.ui = uiLoad
		s.step = core.StepAwaitInput
		s.dirty = true
		return s.step, nil
	case "config":
		s.emitHostRequest("settings")
		return s.step, nil
	case "omake":
		s.uiReturn = uiTitle
		s.ui = uiOmake
		s.step = core.StepAwaitInput
		s.dirty = true
		return s.step, nil
	case "quit":
		s.emitHostRequest("exit")
		return s.step, nil
	}
	return s.step, nil
}

func (s *Session) handleSystemTap(px, py int) (core.Step, error) {
	for _, b := range s.systemButtons() {
		if b.r.contains(px, py) {
			switch b.key {
			case "save":
				s.uiReturn = uiSystem
				s.ui = uiSave
				s.dirty = true
			case "load":
				s.uiReturn = uiSystem
				s.ui = uiLoad
				s.dirty = true
			case "resume":
				s.ui = uiNone
				s.dirty = true
			case "omake":
				s.uiReturn = uiSystem
				s.ui = uiOmake
				s.dirty = true
			case "title":
				s.enterTitle()
			case "replay_back":
				s.ui = uiReplay
				s.uiReturn = uiOmake
				s.dirty = true
			case "quit":
				s.emitHostRequest("exit")
			}
			return s.step, nil
		}
	}
	return s.step, nil
}

func (s *Session) handleOmakeTap(px, py int) (core.Step, error) {
	for _, b := range s.omakeButtons {
		if b.r.contains(px, py) {
			switch b.key {
			case "cg":
				s.ui = uiCGGrid
				s.dirty = true
			case "music":
				s.ui = uiMusic
				s.dirty = true
			case "replay":
				s.ui = uiReplay
				s.dirty = true
			case "back":
				return s.handleBackOrMenu()
			}
			return s.step, nil
		}
	}
	return s.step, nil
}

// Native Save (x0200) & Load (x0300) screen hit testing:
// 10 page tabs x0201..x0210 at x=275+p*32, y=23, 32x32
// 10 slot bars x02130..x02139 at x=45, y=96+row*32, 550x32
// Back button x0216 at x=520, y=428, 64x32
func (s *Session) handleSaveLoadTap(px, py int, isSave bool) (core.Step, error) {
	// Page tabs 1..10
	for p := 0; p < slotPages; p++ {
		if (rect{275 + p*32, 23, 32, 32}).contains(px, py) {
			s.savePage = p
			s.dirty = true
			return s.step, nil
		}
	}
	// Back button (x0216)
	if (rect{520, 428, 64, 32}).contains(px, py) {
		return s.handleBackOrMenu()
	}
	// 10 slot rows
	for row := 0; row < slotsPerPage; row++ {
		if (rect{45, 96 + row*32, 550, 32}).contains(px, py) {
			slotIdx := uint32(s.savePage*slotsPerPage + row)
			if isSave {
				_ = s.Save(slotIdx, fmt.Sprintf("存档 %02d", slotIdx+1))
				s.dirty = true
				return s.step, nil
			}
			if core.FileExists(s.slotPath(slotIdx)) {
				return s.Load(slotIdx)
			}
			return s.step, nil
		}
	}
	return s.step, nil
}

// Native CG Gallery (x0900): 4 pages x 16 native 96x72 thumbnails (64 groups)
const (
	cgCols    = 4
	cgRows    = 4
	cgPerPage = cgCols * cgRows
	rpPerPage = 12
)

func (s *Session) cgTotalPages() int {
	if len(s.cgGroups) == 0 {
		return 1
	}
	return (len(s.cgGroups) + cgPerPage - 1) / cgPerPage
}

func (s *Session) handleCGGridTap(px, py int) (core.Step, error) {
	// Native page tabs x0902..x0905 (1..4) at x=468+p*32, y=23, 32x32
	pages := s.cgTotalPages()
	if pages > 4 {
		pages = 4
	}
	for p := 0; p < pages; p++ {
		if (rect{468 + p*32, 23, 32, 32}).contains(px, py) {
			s.cgPage = p
			s.dirty = true
			return s.step, nil
		}
	}
	// Back button x0901 at x=520, y=428, 64x32
	if (rect{520, 428, 64, 32}).contains(px, py) {
		return s.handleBackOrMenu()
	}
	// 4x4 grid of 96x72 native thumbnails
	start := s.cgPage * cgPerPage
	for i := 0; i < cgPerPage; i++ {
		idx := start + i
		if idx >= len(s.cgGroups) {
			break
		}
		col := i % cgCols
		row := i / cgCols
		r := rect{56 + col*144, 72 + row*86, 96, 72}
		if r.contains(px, py) {
			s.cgGroupIdx = idx
			s.cgVarIdx = 0
			s.ui = uiCGView
			s.dirty = true
			return s.step, nil
		}
	}
	return s.step, nil
}

func (s *Session) cgViewStep(dir int) {
	if len(s.cgGroups) == 0 {
		return
	}
	g := s.cgGroups[s.cgGroupIdx]
	if dir > 0 {
		if s.cgVarIdx+1 < len(g.variants) {
			s.cgVarIdx++
		} else {
			s.cgGroupIdx = (s.cgGroupIdx + 1) % len(s.cgGroups)
			s.cgVarIdx = 0
		}
	} else {
		if s.cgVarIdx > 0 {
			s.cgVarIdx--
		} else {
			s.cgGroupIdx = (s.cgGroupIdx - 1 + len(s.cgGroups)) % len(s.cgGroups)
			s.cgVarIdx = len(s.cgGroups[s.cgGroupIdx].variants) - 1
		}
	}
	s.dirty = true
}

func (s *Session) handleCGViewTap(px, py int) (core.Step, error) {
	if len(s.cgGroups) == 0 {
		s.ui = uiCGGrid
		s.dirty = true
		return s.step, nil
	}
	if (rect{12, 10, 80, 32}).contains(px, py) {
		s.ui = uiCGGrid
		s.dirty = true
		return s.step, nil
	}
	if px < screenWidth/4 {
		s.cgViewStep(-1)
		return s.step, nil
	}
	if px > screenWidth*3/4 {
		s.cgViewStep(1)
		return s.step, nil
	}
	// Center tap: cycle variant within group, or exit back to grid on last variant
	g := s.cgGroups[s.cgGroupIdx]
	if s.cgVarIdx+1 < len(g.variants) {
		s.cgVarIdx++
		s.dirty = true
		return s.step, nil
	}
	s.ui = uiCGGrid
	s.dirty = true
	return s.step, nil
}

// Native Scene Replay (x0800): 2 pages x0827/x0828, 23 native title buttons x0801..x0823, back x0829
func (s *Session) replayTotalPages() int {
	if len(s.replays) == 0 {
		return 1
	}
	return (len(s.replays) + rpPerPage - 1) / rpPerPage
}

func (s *Session) handleReplayTap(px, py int) (core.Step, error) {
	// Page tabs x0827 (1) & x0828 (2) at x=520 / 552, y=23, 32x32
	for p := 0; p < s.replayTotalPages() && p < 2; p++ {
		if (rect{520 + p*32, 23, 32, 32}).contains(px, py) {
			s.replayPage = p
			s.dirty = true
			return s.step, nil
		}
	}
	// Back button x0829 at x=520, y=428, 64x32
	if (rect{520, 428, 64, 32}).contains(px, py) {
		return s.handleBackOrMenu()
	}
	// 2 columns x 6 rows of 280x32 native buttons
	start := s.replayPage * rpPerPage
	for i := 0; i < rpPerPage; i++ {
		idx := start + i
		if idx >= len(s.replays) {
			break
		}
		col := i % 2
		row := i / 2
		r := rect{34 + col*292, 78 + row*54, 280, 32}
		if r.contains(px, py) {
			return s.startReplay(idx)
		}
	}
	return s.step, nil
}

// Native Music Mode (x1000): 11 BGM buttons x1001..x1011, controls x1012..x1015, back x1016
func (s *Session) handleMusicTap(px, py int) (core.Step, error) {
	// Back button x1016 at x=520, y=428, 64x32
	if (rect{520, 428, 64, 32}).contains(px, py) {
		return s.handleBackOrMenu()
	}
	// 11 BGM tracks at x=47, y=64+i*32, 280x32
	for i := 0; i < len(s.bgmNames) && i < 11; i++ {
		if (rect{47, 64 + i*32, 280, 32}).contains(px, py) {
			s.musicPlaying = i
			s.playBgm(s.bgmNames[i], true)
			s.dirty = true
			return s.step, nil
		}
	}
	// Transport buttons inside the blue box on x1000 (x=407, y=347): Play, Stop, Prev, Next
	if (rect{407, 347, 64, 32}).contains(px, py) && len(s.bgmNames) > 0 { // Play
		if s.musicPlaying < 0 {
			s.musicPlaying = 0
		}
		s.playBgm(s.bgmNames[s.musicPlaying], true)
		s.dirty = true
	} else if (rect{475, 347, 64, 32}).contains(px, py) { // Stop
		s.musicPlaying = -1
		s.bgm = ""
		s.stopAudio(3)
		s.dirty = true
	} else if (rect{407, 383, 64, 32}).contains(px, py) && len(s.bgmNames) > 0 { // Prev
		if s.musicPlaying <= 0 {
			s.musicPlaying = len(s.bgmNames) - 1
		} else {
			s.musicPlaying--
		}
		s.playBgm(s.bgmNames[s.musicPlaying], true)
		s.dirty = true
	} else if (rect{475, 383, 64, 32}).contains(px, py) && len(s.bgmNames) > 0 { // Next
		s.musicPlaying = (s.musicPlaying + 1) % len(s.bgmNames)
		s.playBgm(s.bgmNames[s.musicPlaying], true)
		s.dirty = true
	}
	return s.step, nil
}

// ComposeWritesBGRA skips capi.go's swapRB pass because s.frame.Pix is already
// in the RGBA byte order expected by Flutter's ui.PixelFormat.rgba8888.
func (s *Session) ComposeWritesBGRA() bool {
	return true
}

func (s *Session) clearNVLPage() {
	s.nvlParas = nil
	s.clearPageOnNext = false
	s.nextParaBreak = true
}

func (s *Session) appendNVLText(text string, op string) {
	if s.clearPageOnNext {
		s.nvlParas = nil
		s.clearPageOnNext = false
		s.nextParaBreak = true
	}
	if len(s.nvlParas) == 0 || s.nextParaBreak {
		s.nvlParas = append(s.nvlParas, nvlParagraph{Text: text})
	} else {
		s.nvlParas[len(s.nvlParas)-1].Text += text
	}
	switch op {
	case "TH":
		s.nextParaBreak = false
	case "TP":
		s.clearPageOnNext = true
		s.nextParaBreak = true
	default: // "TL"
		s.nextParaBreak = true
	}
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

	draw.Draw(s.frame, s.frame.Bounds(), image.NewUniform(color.RGBA{0, 0, 0, 255}), image.Point{}, draw.Src)

	switch s.ui {
	case uiNone:
		s.drawStage()
		if s.showMessageFrame && s.msgVisible && len(s.nvlParas) > 0 {
			s.drawNativeNovelBox()
		}
	case uiTitle:
		s.drawStage()
		if s.uiProfile == uiProfileYumi640 {
			for _, b := range s.titleButtons {
				s.drawNativeButton(b, b.r.contains(s.hoverX, s.hoverY))
			}
		} else {
			for _, b := range s.titleButtons {
				hov := b.r.contains(s.hoverX, s.hoverY)
				bg := color.RGBA{22, 24, 40, 215}
				if hov {
					bg = color.RGBA{64, 72, 118, 240}
				}
				s.drawPanel(b.r, bg)
				s.addText(b.fallback, b.r.x+16, b.r.y+22, 16, 0xFFFFFFFF, hov)
			}
		}
	case uiSystem:
		s.drawFullBG("x0500")
		for _, b := range s.systemButtons() {
			s.drawNativeButton(b, b.r.contains(s.hoverX, s.hoverY))
		}
	case uiSave:
		s.drawSaveLoadScreen(true)
	case uiLoad:
		s.drawSaveLoadScreen(false)
	case uiOmake:
		s.drawFullBG("x0700")
		for _, b := range s.omakeButtons {
			s.drawNativeButton(b, b.r.contains(s.hoverX, s.hoverY))
		}
	case uiCGGrid:
		s.drawCGGrid()
	case uiCGView:
		s.drawCGView()
	case uiReplay:
		s.drawReplayGrid()
	case uiMusic:
		s.drawMusicScreen()
	}

	out := unsafe.Slice((*byte)(dst), need)
	copy(out, s.frame.Pix)
	return true, nil
}

func (s *Session) drawFullBG(name string) {
	if img := s.loadImage(name); img != nil {
		draw.Draw(s.frame, image.Rect(0, 0, screenWidth, screenHeight), img, image.Point{}, draw.Src)
		return
	}
	draw.Draw(s.frame, s.frame.Bounds(), image.NewUniform(color.RGBA{24, 24, 34, 255}), image.Point{}, draw.Src)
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

// drawColorKey draws an image onto s.frame treating pure green (#00FF00) as transparent,
// matching yumi.exe's sub_401960(..., 0xFF00) chroma-key blitter for native UI frame bars.
func (s *Session) drawColorKey(name string, dx, dy int) {
	img := s.loadImage(name)
	if img == nil {
		return
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	for y := 0; y < h; y++ {
		ty := dy + y
		if ty < 0 || ty >= screenHeight {
			continue
		}
		srcRow := (y + b.Min.Y - img.Rect.Min.Y) * img.Stride
		dstRow := ty * s.frame.Stride
		for x := 0; x < w; x++ {
			tx := dx + x
			if tx < 0 || tx >= screenWidth {
				continue
			}
			si := srcRow + (x+b.Min.X-img.Rect.Min.X)*4
			r, g, bl, a := img.Pix[si], img.Pix[si+1], img.Pix[si+2], img.Pix[si+3]
			if a == 0 || (r <= 24 && g >= 235 && bl <= 24) {
				continue
			}
			di := dstRow + tx*4
			s.frame.Pix[di] = r
			s.frame.Pix[di+1] = g
			s.frame.Pix[di+2] = bl
			s.frame.Pix[di+3] = 255
		}
	}
}

type nvlLine struct {
	text   string
	active bool
	gapTop int
}

// drawNativeNovelBox renders yumi's native full-screen NOVEL (NVL) display mode
// when KzOption.showMessageFrame is enabled, tuned for phone screen readability.
func (s *Session) drawNativeNovelBox() {
	// Full-screen translucent dark shade inside the native 20px border frame.
	s.drawPanel(rect{18, 18, 604, 444}, color.RGBA{8, 10, 18, 152})

	// Native metallic-blue edge frame bars from yumi.exe (sub_421870)
	s.drawColorKey("x0102", 0, 0)
	s.drawColorKey("x0103", 0, 240)
	s.drawColorKey("x0104", 620, 0)
	s.drawColorKey("x0105", 620, 240)
	s.drawColorKey("x0100", 0, 0)
	s.drawColorKey("x0101", 320, 0)
	s.drawColorKey("x0106", 0, 460)

	// Phone-adapted typography: 25px on 640x480 canvas (slightly larger than PC's 24px),
	// generous padding inside x=34..606, y=38..446 (~22 CJK chars/line, up to 11 lines).
	const (
		fontSize = 25
		textX    = 34
		maxW     = 572
		topY     = 40
		bottomY  = 444
		lineStep = 34
		paraGap  = 8
	)

	var visual []nvlLine
	lastPara := len(s.nvlParas) - 1
	for pi, para := range s.nvlParas {
		wrapped := wrapNVLText(para.Text, fontSize, maxW)
		for li, line := range wrapped {
			gap := 0
			if pi > 0 && li == 0 {
				gap = paraGap
			}
			visual = append(visual, nvlLine{
				text:   line,
				active: pi == lastPara,
				gapTop: gap,
			})
		}
	}
	if len(visual) == 0 {
		return
	}
	// Append subtle click/page indicator to the final active line.
	if s.step == core.StepAwaitInput {
		marker := " ▾"
		if s.clearPageOnNext {
			marker = " ▼"
		}
		visual[len(visual)-1].text += marker
	}

	// Keep the latest lines that fit comfortably within [topY, bottomY].
	startIdx := len(visual)
	usedH := 0
	for i := len(visual) - 1; i >= 0; i-- {
		add := lineStep
		if i > 0 {
			add += visual[i].gapTop
		}
		if usedH+add > bottomY-topY && startIdx < len(visual) {
			break
		}
		usedH += add
		startIdx = i
	}
	visible := visual[startIdx:]

	y := topY + fontSize
	for i, ln := range visible {
		if i > 0 {
			y += ln.gapTop
		}
		clr := uint32(0xFFD6DEE8)
		outline := uint32(0xC0000000)
		if ln.active {
			clr = 0xFFFFFFFF
			outline = 0xDC000000
		}
		s.textRuns = append(s.textRuns, core.TextRun{
			Text:    ln.text,
			X:       textX,
			Y:       int32(y),
			Size:    fontSize,
			Color:   clr,
			Outline: outline,
			Shadow:  1,
			Bold:    false,
		})
		y += lineStep
	}
}

func wrapNVLText(text string, fontSize int, maxWidth int) []string {
	var out []string
	for _, rawLine := range strings.Split(text, "\n") {
		runes := []rune(rawLine)
		if len(runes) == 0 {
			continue
		}
		var cur []rune
		curW := 0
		for _, r := range runes {
			rw := fontSize
			if r < 128 {
				rw = (fontSize*56 + 50) / 100
			}
			// Avoid breaking right before a closing punctuation mark when close to edge.
			if curW+rw > maxWidth && len(cur) > 0 && !isClosingPunct(r) {
				out = append(out, string(cur))
				cur = cur[:0]
				curW = 0
			}
			cur = append(cur, r)
			curW += rw
		}
		if len(cur) > 0 {
			out = append(out, string(cur))
		}
	}
	return out
}

func isClosingPunct(r rune) bool {
	switch r {
	case '。', '，', '、', '！', '？', '」', '』', '）', '”', '’', '…', '—', '.', ',', '!', '?', ')':
		return true
	}
	return false
}

func (s *Session) drawSaveLoadScreen(isSave bool) {
	if isSave {
		s.drawFullBG("x0200")
	} else {
		s.drawFullBG("x0300")
	}
	// 10 native page tabs x0201..x0210
	for p := 0; p < slotPages; p++ {
		r := rect{275 + p*32, 23, 32, 32}
		state := 0
		if p == s.savePage {
			state = 2 // active page highlighted
		} else if r.contains(s.hoverX, s.hoverY) {
			state = 1
		}
		s.drawStrip(fmt.Sprintf("x02%02d", p+1), 3, state, r, strconv.Itoa(p+1))
	}

	// 10 native slot bars x02130..x02139 (550x32 at x=45, y=96+row*32)
	for row := 0; row < slotsPerPage; row++ {
		slotIdx := uint32(s.savePage*slotsPerPage + row)
		r := rect{45, 96 + row*32, 550, 32}
		state := 0
		if r.contains(s.hoverX, s.hoverY) {
			state = 1
		}
		s.drawStrip(fmt.Sprintf("x0213%d", row), 3, state, r, "")

		numStr := fmt.Sprintf("%03d", slotIdx+1)
		s.addText(numStr, r.x+10, r.y+23, 16, 0xFFFFFFFF, true)

		raw, err := os.ReadFile(s.slotPath(slotIdx))
		if err != nil {
			s.addText("保存していません", r.x+64, r.y+23, 15, 0xFFD8D8E8, false)
			continue
		}
		var sd saveData
		if json.Unmarshal(raw, &sd) != nil {
			s.addText("保存していません", r.x+64, r.y+23, 15, 0xFFD8D8E8, false)
			continue
		}
		summary := sd.Summary
		if rs := []rune(summary); len(rs) > 18 {
			summary = string(rs[:18]) + "…"
		}
		if summary == "" {
			summary = sd.Script
		}
		s.addText(summary, r.x+60, r.y+23, 15, 0xFFFFFFFF, false)
		if sd.SavedAt != "" {
			s.addText(sd.SavedAt, r.x+388, r.y+23, 14, 0xFFFFEEAA, false)
		}
	}

	// Native Back button x0216 at (520, 428)
	backR := rect{520, 428, 64, 32}
	st := 0
	if backR.contains(s.hoverX, s.hoverY) {
		st = 1
	}
	s.drawStrip("x0216", 3, st, backR, "返回")
}

func (s *Session) drawCGGrid() {
	s.drawFullBG("x0900")
	// Native page tabs x0902..x0905 (1..4)
	pages := s.cgTotalPages()
	if pages > 4 {
		pages = 4
	}
	for p := 0; p < pages; p++ {
		r := rect{468 + p*32, 23, 32, 32}
		st := 0
		if p == s.cgPage {
			st = 2
		} else if r.contains(s.hoverX, s.hoverY) {
			st = 1
		}
		s.drawStrip(fmt.Sprintf("x09%02d", p+2), 3, st, r, strconv.Itoa(p+1))
	}

	// 4x4 grid of native 96x72 thumbnails (4-frame vertical strip 96x288)
	start := s.cgPage * cgPerPage
	for i := 0; i < cgPerPage; i++ {
		idx := start + i
		if idx >= len(s.cgGroups) {
			break
		}
		col := i % cgCols
		row := i / cgCols
		r := rect{56 + col*144, 72 + row*86, 96, 72}
		g := s.cgGroups[idx]
		st := 0
		if r.contains(s.hoverX, s.hoverY) {
			st = 1
		}
		if g.thumbImg != "" {
			s.drawStrip(g.thumbImg, 4, st, r, "")
		} else if len(g.variants) > 0 {
			if th := s.loadThumb(g.variants[0], 96, 72); th != nil {
				draw.Draw(s.frame, image.Rect(r.x, r.y, r.x+96, r.y+72), th, image.Point{}, draw.Src)
			}
		}
		// Subtle variant badge if multiple variants exist
		if len(g.variants) > 1 {
			s.drawPanel(rect{r.x + 70, r.y + 54, 24, 16}, color.RGBA{0, 0, 0, 170})
			s.addText(fmt.Sprintf("x%d", len(g.variants)), r.x+73, r.y+66, 11, 0xFFFFEE88, true)
		}
	}

	// Fill CG achievement percentage into x0900 bottom bar ("CG達成率   %")
	pct := 100
	if !s.allUnlocked && len(s.cgList) > 0 {
		pct = len(s.unlockedCG) * 100 / len(s.cgList)
	}
	s.addText(fmt.Sprintf("%3d", pct), 418, 456, 18, 0xFFFFFFFF, true)

	// Native Back button x0901 at (520, 428)
	backR := rect{520, 428, 64, 32}
	bst := 0
	if backR.contains(s.hoverX, s.hoverY) {
		bst = 1
	}
	s.drawStrip("x0901", 3, bst, backR, "返回")
}

func (s *Session) drawCGView() {
	if s.cgGroupIdx >= 0 && s.cgGroupIdx < len(s.cgGroups) {
		g := s.cgGroups[s.cgGroupIdx]
		if s.cgVarIdx >= 0 && s.cgVarIdx < len(g.variants) {
			nm := g.variants[s.cgVarIdx]
			if img := s.loadImage(nm); img != nil {
				draw.Draw(s.frame, image.Rect(0, 0, screenWidth, screenHeight), img, image.Point{}, draw.Src)
			}
			s.drawPanel(rect{12, 10, 80, 32}, color.RGBA{0, 0, 0, 165})
			s.addCenteredText("返回", rect{12, 10, 80, 32}, 15, 0xFFFFFFFF, true)
			s.drawPanel(rect{100, 10, 210, 32}, color.RGBA{0, 0, 0, 140})
			s.addText(fmt.Sprintf("CG %d/%d (%d/%d) %s", s.cgGroupIdx+1, len(s.cgGroups), s.cgVarIdx+1, len(g.variants), nm), 108, 31, 13, 0xFFEFEFEF, false)
		}
	}
}

func (s *Session) drawReplayGrid() {
	s.drawFullBG("x0800")
	// Native page tabs x0827 (1) & x0828 (2)
	for p := 0; p < s.replayTotalPages() && p < 2; p++ {
		r := rect{520 + p*32, 23, 32, 32}
		st := 0
		if p == s.replayPage {
			st = 2
		} else if r.contains(s.hoverX, s.hoverY) {
			st = 1
		}
		s.drawStrip(fmt.Sprintf("x08%02d", 27+p), 3, st, r, strconv.Itoa(p+1))
	}

	// Native 23 scene title buttons x0801..x0823 (280x32 each)
	start := s.replayPage * rpPerPage
	for i := 0; i < rpPerPage; i++ {
		idx := start + i
		if idx >= len(s.replays) {
			break
		}
		col := i % 2
		row := i / 2
		r := rect{34 + col*292, 78 + row*54, 280, 32}
		st := 0
		if r.contains(s.hoverX, s.hoverY) {
			st = 1
		}
		s.drawStrip(fmt.Sprintf("x08%02d", idx+1), 3, st, r, s.replays[idx].title)
	}

	// Native Back button x0829 at (520, 428)
	backR := rect{520, 428, 64, 32}
	bst := 0
	if backR.contains(s.hoverX, s.hoverY) {
		bst = 1
	}
	s.drawStrip("x0829", 3, bst, backR, "返回")
}

func (s *Session) drawMusicScreen() {
	s.drawFullBG("x1000")
	// 11 native BGM buttons x1001..x1011 (280x32 at x=47, y=64+i*32)
	for i := 0; i < len(s.bgmNames) && i < 11; i++ {
		r := rect{47, 64 + i*32, 280, 32}
		st := 0
		if i == s.musicPlaying {
			st = 2
		} else if r.contains(s.hoverX, s.hoverY) {
			st = 1
		}
		s.drawStrip(fmt.Sprintf("x10%02d", i+1), 3, st, r, s.bgmNames[i])
	}
	// Transport controls: x1012 Play, x1013 Stop, x1015 Prev, x1014 Next
	controls := []struct {
		img string
		r   rect
		fb  string
	}{
		{"x1012", rect{407, 347, 64, 32}, "播放"},
		{"x1013", rect{475, 347, 64, 32}, "停止"},
		{"x1015", rect{407, 383, 64, 32}, "上一首"},
		{"x1014", rect{475, 383, 64, 32}, "下一首"},
	}
	for _, c := range controls {
		st := 0
		if c.r.contains(s.hoverX, s.hoverY) {
			st = 1
		}
		s.drawStrip(c.img, 3, st, c.r, c.fb)
	}
	// Native Back button x1016 at (520, 428)
	backR := rect{520, 428, 64, 32}
	bst := 0
	if backR.contains(s.hoverX, s.hoverY) {
		bst = 1
	}
	s.drawStrip("x1016", 3, bst, backR, "返回")
}

func (s *Session) drawNativeButton(b nativeButton, hovered bool) {
	st := 0
	if hovered {
		st = 1
	}
	if b.img != "" && b.frames > 0 {
		s.drawStrip(b.img, b.frames, st, b.r, b.fallback)
		return
	}
	// Native-styled metallic blue button matching x0501..x0505 palette
	border := color.RGBA{185, 200, 235, 235}
	fill := color.RGBA{65, 92, 152, 235}
	if hovered {
		fill = color.RGBA{96, 128, 198, 245}
	}
	s.drawPanel(b.r, border)
	s.drawPanel(rect{b.r.x + 1, b.r.y + 1, b.r.w - 2, b.r.h - 2}, fill)
	s.addCenteredText(b.fallback, b.r, 16, 0xFFFFFFFF, true)
}

func (s *Session) drawStrip(imgName string, frames int, state int, r rect, fallback string) {
	if img := s.loadImage(imgName); img != nil && frames > 0 {
		b := img.Bounds()
		fh := b.Dy() / frames
		if fh > 0 {
			if state < 0 {
				state = 0
			}
			if state >= frames {
				state = frames - 1
			}
			srcPt := image.Pt(b.Min.X, b.Min.Y+state*fh)
			w := b.Dx()
			h := fh
			if r.w > 0 && r.w < w {
				w = r.w
			}
			if r.h > 0 && r.h < h {
				h = r.h
			}
			draw.Draw(s.frame, image.Rect(r.x, r.y, r.x+w, r.y+h), img, srcPt, draw.Over)
			return
		}
	}
	// Fallback styled button
	s.drawPanel(r, color.RGBA{255, 255, 255, 110})
	fill := color.RGBA{22, 28, 46, 215}
	if state > 0 {
		fill = color.RGBA{56, 76, 126, 230}
	}
	s.drawPanel(rect{r.x + 1, r.y + 1, r.w - 2, r.h - 2}, fill)
	if fallback != "" {
		s.addCenteredText(fallback, r, 15, 0xFFFFFFFF, true)
	}
}

func (s *Session) drawPanel(r rect, c color.RGBA) {
	draw.Draw(s.frame, image.Rect(r.x, r.y, r.x+r.w, r.y+r.h), image.NewUniform(c), image.Point{}, draw.Over)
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
	if len(s.imgCache) > 64 {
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
	if len(s.thumbCache) > 64 {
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
		Kind:   0,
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
		Kind:   1,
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
		Kind:   2,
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
		out[i] = core.Slot{Index: i, Title: fmt.Sprintf("存档 %03d", i+1)}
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
		SavedAt:         time.Now().Format("2006.01.02 15:04"),
		Summary:         summary,
		Script:          s.curScript,
		PC:              s.pc,
		Stack:           st,
		Vars:            varsCopy,
		Layers:          s.layers,
		ScreenOn:        s.screenOn,
		Bgm:             s.bgm,
		LastVoice:       s.lastVoice,
		Text:            s.curText,
		Speaker:         s.curSpeaker,
		NVLParas:        append([]nvlParagraph(nil), s.nvlParas...),
		ClearPageOnNext: s.clearPageOnNext,
		NextParaBreak:   s.nextParaBreak,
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
	if len(sd.NVLParas) > 0 {
		s.nvlParas = append([]nvlParagraph(nil), sd.NVLParas...)
		s.clearPageOnNext = sd.ClearPageOnNext
		s.nextParaBreak = sd.NextParaBreak
	} else if sd.Text != "" {
		s.nvlParas = []nvlParagraph{{Text: sd.Text}}
		s.clearPageOnNext = true
		s.nextParaBreak = true
	} else {
		s.clearNVLPage()
	}
	s.choices = nil
	s.textBuf = nil
	s.lastVoice = sd.LastVoice
	s.stopAudio(9)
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
	// Native modal screens (Save/Load/System/Omake/CG/Replay/Music) AND gameplay
	// when showMessageFrame is ON set EngineMessageWindow=true so Flutter hides
	// its own MessageBox and forwards taps directly to our native UI / NVL view.
	inNativeUI := (s.ui != uiNone && s.ui != uiTitle) || (s.ui == uiNone && s.showMessageFrame)
	return core.State{
		Bgm:                  s.bgm,
		PC:                   uint32(s.pc),
		WaitMs:               s.waitMs,
		MessageWindowVisible: s.msgVisible && s.ui == uiNone,
		EngineMessageWindow:  inNativeUI,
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
	if key == 0 {
		if s.showMessageFrame != value {
			s.showMessageFrame = value
			s.dirty = true
		}
	}
}

func (s *Session) TextList() []core.TextUnit {
	return nil
}

func (s *Session) LastError() string {
	return s.lastErr
}

// GalleryComposer & GalleryUnlocker
func (s *Session) CgGroups() []core.CgGroup {
	out := make([]core.CgGroup, len(s.cgGroups))
	for i, g := range s.cgGroups {
		vars := make([][]string, len(g.variants))
		for j, v := range g.variants {
			vars[j] = []string{v}
		}
		out[i] = core.CgGroup{Name: g.base, Variants: vars}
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
	// capi.go unconditionally calls swapRB() on ComposeImages pixels (converting
	// BGRA -> RGBA for Flutter), so pre-swap our RGBA pixels to BGRA here.
	pix := append([]byte(nil), img.Pix...)
	for i := 0; i+3 < len(pix); i += 4 {
		pix[i], pix[i+2] = pix[i+2], pix[i]
	}
	return core.Frame{Width: b.Dx(), Height: b.Dy(), Pixels: pix}, true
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
	var out strings.Builder
	for _, raw := range lines {
		t := strings.TrimRight(raw, " \t\r")
		if strings.TrimSpace(strings.Trim(t, "\u3000")) == "" {
			continue
		}
		if out.Len() == 0 {
			out.WriteString(strings.TrimLeft(t, " \t"))
			continue
		}
		// Preserve explicit new paragraph if line starts with full-width indent or quote;
		// otherwise unwrap mid-word hard line breaks from original fixed-column .dsf lines.
		trimmedLead := strings.TrimLeft(t, " \t")
		if strings.HasPrefix(trimmedLead, "\u3000") || strings.HasPrefix(trimmedLead, "「") || strings.HasPrefix(trimmedLead, "『") {
			out.WriteByte('\n')
			out.WriteString(trimmedLead)
		} else {
			out.WriteString(strings.TrimSpace(t))
		}
	}
	return out.String()
}

func splitSpeakerText(text string) (string, string) {
	return "", text
}

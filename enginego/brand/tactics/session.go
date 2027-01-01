package tactics

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unsafe"

	"kizuna/enginego/core"
)

const (
	screenWidth       = 800
	screenHeight      = 600
	slotPages         = 5
	slotsPerPage      = 20
	slotCount         = slotPages * slotsPerPage // 100 native slots (5 pages x 20 rows, SaveDialog.bin)
	maxBacklogEntries = 500

	// Protocol constants aligned verbatim with app/lib/core/bridge/protocol_consts.dart.
	audioKindBGM       = uint32(0)
	audioKindSE        = uint32(1)
	audioKindVoice     = uint32(2)
	audioKindStopBGM   = uint32(3)
	audioKindStopVoice = uint32(4)
	audioKindStopSE    = uint32(5)
	audioKindVolume    = uint32(7)
	audioKindStopAll   = uint32(9)

	ptrMove       = uint32(0)
	ptrPress      = uint32(1)
	ptrRelease    = uint32(2)
	ptrTap        = uint32(3)
	ptrRightClick = uint32(4)

	optShowMessageFrame = uint32(0)
	optSkipOverlay      = uint32(1)
	optAutoMode         = uint32(2)

	audioNoTarget = uint32(0xFFFFFFFF)
	audioChBGM    = uint32(1)
	audioChVoice  = uint32(2)
	audioChSEBase = uint32(100)
)

type uiMode int

const (
	uiNone uiMode = iota
	uiTitle
	uiSave
	uiLoad
	uiSystem
	uiCGGrid
	uiCGView
	uiReplay
	uiMusic
)

type rect struct {
	x, y, w, h int
}

func (r rect) contains(px, py int) bool {
	return px >= r.x && py >= r.y && px < r.x+r.w && py < r.y+r.h
}

type cgGroupEntry struct {
	name     string
	variants []string
}

type replayEntry struct {
	script string
	title  string
	thumb  string
}

type savedSE struct {
	Name string  `json:"name"`
	Vol  float64 `json:"vol"`
	Loop bool    `json:"loop"`
}

type saveData struct {
	SavedAt      string             `json:"saved_at"`
	Chapter      string             `json:"chapter,omitempty"`
	Summary      string             `json:"summary"`
	Frames       []scriptFrame      `json:"frames"`
	LocalFlags   map[int]bool       `json:"local_flags,omitempty"`
	LocalVars    map[int]int32      `json:"local_vars,omitempty"`
	GlobalFlags  map[int]bool       `json:"global_flags,omitempty"`
	GlobalVars   map[int]int32      `json:"global_vars,omitempty"`
	CGFlags      map[int]bool       `json:"cg_flags,omitempty"`
	Layers       [20]layerObj       `json:"layers"`
	VoicePrefix  string             `json:"voice_prefix"`
	VoiceExt     string             `json:"voice_ext"`
	Bgm          string             `json:"bgm"`
	BgmVol       float64            `json:"bgm_vol,omitempty"`
	LastVoice    string             `json:"last_voice"`
	LastVoiceRel string             `json:"last_voice_rel,omitempty"`
	ActiveSE     map[uint32]savedSE `json:"active_se,omitempty"`
	Speaker      string             `json:"speaker"`
	Text         string             `json:"text"`
	MsgVisible   bool               `json:"msg_visible"`
	Choices      []vmChoice         `json:"choices,omitempty"`
}

type globalPersist struct {
	GlobalFlags map[int]bool  `json:"global_flags,omitempty"`
	GlobalVars  map[int]int32 `json:"global_vars,omitempty"`
	CGFlags     map[int]bool  `json:"cg_flags,omitempty"`
}

// tacticsUIProfile explicitly isolates each 1:1 ported Tactics title's native UI
// (from the very first title) so future titles never misroute into Inraku's layout.
type tacticsUIProfile int

const (
	uiProfileGeneric tacticsUIProfile = iota
	uiProfileInraku800
)

type Session struct {
	dir       string
	cacheDir  string
	uiProfile tacticsUIProfile

	binArc  *TacticsArchive
	resArc  *TacticsArchive
	vArc    *TacticsArchive
	comnArc *TacticsArchive

	scripts     map[string][]byte
	spriteTable []spriteReg
	seTable     []string
	cgGroups    []cgGroupEntry
	replays     []replayEntry
	bgmNames    []string

	// VM state
	frames       []scriptFrame
	exprStack    []int32
	localFlags   map[int]bool
	globalFlags  map[int]bool
	cgFlags      map[int]bool
	localVars    map[int]int32
	globalVars   map[int]int32
	globalDirty  bool
	step         core.Step
	waitMs       uint32
	retCode      uint32
	inReplay     bool

	// Graphics state
	layers          [20]layerObj
	tweens          [20]layerTweens
	camOffsetX      float32
	camOffsetY      float32
	waitMode        uint32
	waitFrames      uint32
	waitRemainingMs float64
	lastEffectAt    time.Time
	imgCache        map[string]*image.RGBA
	thumbCache map[string]*image.RGBA
	frame      *image.RGBA
	dirty      bool
	textRuns   []core.TextRun

	// Dialogue, backlog, read-tracking & choice state
	curSpeaker       string
	curText          string
	msgVisible       bool
	hideMsgBox       bool
	showMessageFrame bool
	skipMode         bool
	autoMode         bool
	choices          []vmChoice
	selectedChoice   int
	backlog          []core.TextUnit
	readSet          map[string]bool
	readDirty        bool
	messageUnread    bool

	// Audio state
	voicePrefix  string
	voiceExt     string
	bgm          string
	bgmVol       float64
	lastVoice    string
	lastVoiceRel string
	seVols       map[uint32]float64
	activeSE     map[uint32]savedSE
	audioQueue   []core.AudioEvent
	audioMatPath map[string]string

	// Native UI & persistent config state
	ui              uiMode
	uiPrev          uiMode
	userCfg         userConfig
	slotPage        int
	slotHover       int
	cgPage          int
	cgGroupIdx      int
	cgVarIdx        int
	replayPage      int
	musicPlayingIdx int
	hoverIdx        int
	hoverX          int
	hoverY          int
	hoverValid      bool
	hostReq         string
	hostReqSerial   uint32
	lastErr         string
}

func New() *Session {
	return &Session{
		uiProfile:        uiProfileInraku800,
		scripts:          make(map[string][]byte),
		localFlags:       make(map[int]bool),
		globalFlags:      make(map[int]bool),
		cgFlags:          make(map[int]bool),
		localVars:        make(map[int]int32),
		globalVars:       make(map[int]int32),
		imgCache:         make(map[string]*image.RGBA),
		thumbCache:       make(map[string]*image.RGBA),
		audioMatPath:     make(map[string]string),
		readSet:          make(map[string]bool),
		seVols:           make(map[uint32]float64),
		activeSE:         make(map[uint32]savedSE),
		userCfg:          defaultUserConfig(),
		layers:           defaultLayers(),
		frame:            image.NewRGBA(image.Rect(0, 0, screenWidth, screenHeight)),
		dirty:            true,
		showMessageFrame: true,
		bgmVol:           0.75,
		slotHover:        -1,
		musicPlayingIdx:  -1,
		hoverIdx:         -1,
	}
}

func (s *Session) Open(dir string) (core.Info, error) {
	return s.OpenExtras(dir, nil, "")
}

func (s *Session) OpenExtras(dir string, _ []string, cacheDir string) (core.Info, error) {
	s.dir = dir
	if cacheDir != "" {
		s.cacheDir = filepath.Join(core.GameCacheDir(cacheDir, dir), "audio")
	} else {
		s.cacheDir = filepath.Join(dir, ".kizuna_cache", "audio")
	}
	s.loadUserConfig()
	s.loadReadSet()
	s.loadGlobalState()

	var err error
	s.binArc, err = OpenTacticsArchive(filepath.Join(dir, "bin.arc"))
	if err != nil {
		s.lastErr = err.Error()
		return core.Info{}, err
	}
	s.resArc, err = OpenTacticsArchive(filepath.Join(dir, "res.arc"))
	if err != nil {
		s.lastErr = err.Error()
		return core.Info{}, err
	}
	s.vArc, _ = OpenTacticsArchive(filepath.Join(dir, "v.arc"))
	s.comnArc, _ = OpenTacticsArchive(filepath.Join(dir, "comnArc.arc"))

	// Parse InitSystem.bin for sprite and SE ID tables
	if initData, err := s.loadScriptBytes("InitSystem.bin"); err == nil {
		s.spriteTable, s.seTable = parseInitSystem(initData)
	}

	// Identify explicit UI profile by resolution + title-specific archives/assets.
	s.uiProfile = s.detectUIProfile()

	// Build CG groups from CG_*.bin, replays from Rec_*.bin, and BGM list
	s.buildCatalogs()

	s.enterTitle()
	return s.Info(), nil
}

func (s *Session) detectUIProfile() tacticsUIProfile {
	if screenWidth != 800 || screenHeight != 600 {
		return uiProfileGeneric
	}
	if (s.resArc != nil && s.resArc.Has("png\\title_back.png") && s.resArc.Has("dds\\title_chip.dds")) ||
		(s.binArc != nil && s.binArc.Has("CGModeMenu.bin") && s.binArc.Has("RecollectionMenu.bin")) ||
		strings.EqualFold(filepath.Base(s.dir), "inraku") {
		return uiProfileInraku800
	}
	return uiProfileGeneric
}

func (s *Session) Close() error {
	s.flushReadSet()
	s.flushGlobalState()
	s.saveUserConfig()
	if s.binArc != nil {
		_ = s.binArc.Close()
		s.binArc = nil
	}
	if s.resArc != nil {
		_ = s.resArc.Close()
		s.resArc = nil
	}
	if s.vArc != nil {
		_ = s.vArc.Close()
		s.vArc = nil
	}
	if s.comnArc != nil {
		_ = s.comnArc.Close()
		s.comnArc = nil
	}
	return nil
}

func (s *Session) Info() core.Info {
	title := filepath.Base(s.dir)
	if s.uiProfile == uiProfileInraku800 && (title == "" || title == "." || strings.EqualFold(title, "inraku")) {
		title = "淫烙の巫女"
	}
	return core.Info{
		Width:      screenWidth,
		Height:     screenHeight,
		Title:      title,
		Version:    "Tactics ARC",
		SceneCount: len(s.replays),
		EntryCount: 1 + len(s.replays),
	}
}

func (s *Session) buildCatalogs() {
	var cgFiles []string
	if menuData, err := s.loadScriptBytes("CGModeMenu.bin"); err == nil {
		cgFiles = extractOrderedMenuScripts(menuData, "CG_")
	}
	var recFiles []string
	if menuData, err := s.loadScriptBytes("RecollectionMenu.bin"); err == nil {
		recFiles = extractOrderedMenuScripts(menuData, "Rec_")
	}
	if len(cgFiles) == 0 || len(recFiles) == 0 {
		names := s.binArc.Names()
		sort.Strings(names)
		for _, nm := range names {
			if len(cgFiles) == 0 && strings.HasPrefix(nm, "CG_") && strings.HasSuffix(nm, ".bin") {
				cgFiles = append(cgFiles, nm)
			} else if len(recFiles) == 0 && strings.HasPrefix(nm, "Rec_") && strings.HasSuffix(nm, ".bin") {
				recFiles = append(recFiles, nm)
			}
		}
	}
	s.cgGroups = nil
	for _, cf := range cgFiles {
		data, err := s.loadScriptBytes(cf)
		if err != nil {
			continue
		}
		pngs := extractScriptPNGs(data)
		if len(pngs) == 0 {
			continue
		}
		base := strings.TrimSuffix(strings.TrimPrefix(cf, "CG_"), ".bin")
		s.cgGroups = append(s.cgGroups, cgGroupEntry{
			name:     base,
			variants: pngs,
		})
	}
	s.replays = nil
	for i, rf := range recFiles {
		stem := strings.TrimSuffix(strings.TrimPrefix(rf, "Rec_"), ".bin")
		thumb := ""
		if data, err := s.loadScriptBytes(rf); err == nil {
			if pngs := extractScriptPNGs(data); len(pngs) > 0 {
				thumb = pngs[0]
			}
		}
		s.replays = append(s.replays, replayEntry{
			script: rf,
			title:  fmt.Sprintf("#%02d %s", i+1, stem),
			thumb:  thumb,
		})
	}

	// BGM tracks 01..12
	s.bgmNames = nil
	for i := 1; i <= 12; i++ {
		rel := fmt.Sprintf("ogg\\bgm_%02d.ogg", i)
		if core.FileExists(filepath.Join(s.dir, "ogg", fmt.Sprintf("bgm_%02d.ogg", i))) || s.resArc.Has(rel) {
			s.bgmNames = append(s.bgmNames, rel)
		}
	}
}

// loadScriptBytes prefers loose Chinese scripts under <gameDir>/bin/<name>, falling back to bin.arc.
func (s *Session) loadScriptBytes(name string) ([]byte, error) {
	key := strings.ToLower(strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, "\\", "/"))))
	if key == "" {
		return nil, os.ErrNotExist
	}
	if cached, ok := s.scripts[key]; ok {
		return cached, nil
	}
	// 1. Check loose <dir>/bin/<name> (case-insensitive)
	loose := filepath.Join(s.dir, "bin", filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	if b, err := os.ReadFile(loose); err == nil && len(b) > 0 {
		s.scripts[key] = b
		return b, nil
	}
	// Case-insensitive lookup inside <dir>/bin/
	if entries, err := os.ReadDir(filepath.Join(s.dir, "bin")); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.EqualFold(e.Name(), key) {
				if b, err := os.ReadFile(filepath.Join(s.dir, "bin", e.Name())); err == nil && len(b) > 0 {
					s.scripts[key] = b
					return b, nil
				}
			}
		}
	}
	// 2. Fallback to bin.arc
	b, err := s.binArc.Read(name)
	if err != nil {
		return nil, err
	}
	s.scripts[key] = b
	return b, nil
}

func (s *Session) Start(entry uint32) (core.Step, error) {
	if entry >= 1 && int(entry-1) < len(s.replays) {
		s.startReplay(int(entry - 1))
		return s.Run(4096)
	}
	if s.ui == uiTitle && s.step == core.StepAwaitTitle && (s.bgm != "" || len(s.bgmNames) == 0) {
		return s.step, nil
	}
	s.enterTitle()
	return s.step, nil
}

func (s *Session) enterTitle() {
	s.ui = uiTitle
	s.uiPrev = uiNone
	s.inReplay = false
	s.frames = nil
	s.choices = nil
	s.curSpeaker = ""
	s.curText = ""
	s.lastVoice = ""
	s.lastVoiceRel = ""
	s.msgVisible = false
	s.hideMsgBox = false
	s.musicPlayingIdx = -1
	s.layers = defaultLayers()
	s.clearAllEffects()
	s.stopAudioAll()
	// Exact match with title.bin pc=504 (op 42: ogg\bgm_12.ogg).
	if len(s.bgmNames) > 0 {
		titleBGM := "ogg\\bgm_12.ogg"
		found := false
		for _, b := range s.bgmNames {
			if strings.EqualFold(b, titleBGM) {
				found = true
				break
			}
		}
		if !found {
			titleBGM = s.bgmNames[0]
		}
		s.playBGM(titleBGM)
	}
	s.step = core.StepAwaitTitle
	s.dirty = true
}

func (s *Session) startNewGame() {
	s.ui = uiNone
	s.uiPrev = uiNone
	s.inReplay = false
	s.localFlags = make(map[int]bool)
	s.localVars = make(map[int]int32)
	s.exprStack = nil
	s.choices = nil
	s.curSpeaker = ""
	s.curText = ""
	s.lastVoice = ""
	s.lastVoiceRel = ""
	s.backlog = s.backlog[:0]
	s.messageUnread = false
	s.msgVisible = false
	s.hideMsgBox = false
	s.layers = defaultLayers()
	s.clearAllEffects()
	s.stopAudioAll()

	// Start from NovelFlow.bin (which loads a_001.bin -> a_002.bin -> ...), fallback to a_001.bin
	startScript := "NovelFlow.bin"
	if _, err := s.loadScriptBytes(startScript); err != nil {
		startScript = "a_001.bin"
	}
	s.frames = []scriptFrame{{Script: startScript, PC: 0}}
	s.step = core.StepContinue
	s.dirty = true
}

func (s *Session) startReplay(idx int) {
	if idx < 0 || idx >= len(s.replays) {
		return
	}
	s.ui = uiNone
	s.uiPrev = uiReplay
	s.inReplay = true
	s.localFlags = make(map[int]bool)
	s.localVars = make(map[int]int32)
	s.exprStack = nil
	s.choices = nil
	s.curSpeaker = ""
	s.curText = ""
	s.lastVoice = ""
	s.lastVoiceRel = ""
	s.backlog = s.backlog[:0]
	s.messageUnread = false
	s.msgVisible = false
	s.hideMsgBox = false
	s.layers = defaultLayers()
	s.clearAllEffects()
	s.stopAudioAll()
	s.frames = []scriptFrame{{Script: s.replays[idx].script, PC: 0}}
	s.step = core.StepContinue
	s.dirty = true
}

func (s *Session) Run(budget uint32) (core.Step, error) {
	if s.ui == uiTitle {
		s.step = core.StepAwaitTitle
		return s.step, nil
	}
	if s.ui != uiNone {
		s.step = core.StepAwaitInput
		return s.step, nil
	}
	if s.step == core.StepAwaitInput || s.step == core.StepAwaitChoice || s.step == core.StepWait || s.step == core.StepFinished {
		return s.step, nil
	}
	if budget == 0 {
		budget = 4096
	}
	for i := uint32(0); i < budget; i++ {
		if len(s.frames) == 0 {
			if s.inReplay {
				s.inReplay = false
				s.stopAudioAll()
				s.ui = uiReplay
				s.step = core.StepAwaitInput
				s.dirty = true
				return s.step, nil
			}
			s.enterTitle()
			return s.step, nil
		}
		top := &s.frames[len(s.frames)-1]
		buf, err := s.loadScriptBytes(top.Script)
		if err != nil || top.PC < 0 || top.PC+4 > len(buf) {
			s.frames = s.frames[:len(s.frames)-1]
			continue
		}
		if stop := s.execOne(top, buf); stop {
			return s.step, nil
		}
	}
	s.step = core.StepContinue
	return s.step, nil
}

func readU32(buf []byte, pc *int) uint32 {
	if *pc+4 > len(buf) {
		*pc = len(buf)
		return 0
	}
	v := binary.LittleEndian.Uint32(buf[*pc : *pc+4])
	*pc += 4
	return v
}

func readF32(buf []byte, pc *int) float32 {
	return math.Float32frombits(readU32(buf, pc))
}

func readStrAt(buf []byte, off uint32) string {
	if int(off) >= len(buf) {
		return ""
	}
	end := bytes.IndexByte(buf[off:], 0)
	if end < 0 {
		end = len(buf) - int(off)
	}
	raw := buf[off : int(off)+end]
	return decodeGBK(raw)
}

func readASCIIStrAt(buf []byte, off uint32) string {
	if int(off) >= len(buf) {
		return ""
	}
	end := bytes.IndexByte(buf[off:], 0)
	if end < 0 {
		end = len(buf) - int(off)
	}
	return string(buf[off : int(off)+end])
}

func (s *Session) evalExpr(buf []byte, pc *int) int32 {
	mode := readU32(buf, pc)
	val := readU32(buf, pc)
	switch mode {
	case 0:
		return int32(val)
	case 1:
		if int(val)+4 <= len(buf) {
			return int32(binary.LittleEndian.Uint32(buf[val : val+4]))
		}
		return 0
	case 2:
		return s.localVars[int(val)]
	case 3:
		return s.globalVars[int(val)]
	default:
		return 0
	}
}

func (s *Session) storeVar(buf []byte, pc *int, v int32) {
	mode := readU32(buf, pc)
	idx := readU32(buf, pc)
	switch mode {
	case 2:
		s.localVars[int(idx)] = v
	case 3:
		s.globalVars[int(idx)] = v
		s.globalDirty = true
	}
}

func (s *Session) pushExpr(v int32) {
	s.exprStack = append(s.exprStack, v)
}

func (s *Session) popExpr() int32 {
	n := len(s.exprStack)
	if n == 0 {
		return 0
	}
	v := s.exprStack[n-1]
	s.exprStack = s.exprStack[:n-1]
	return v
}

func (s *Session) execOne(f *scriptFrame, buf []byte) bool {
	op := readU32(buf, &f.PC)
	switch op {
	case 0: // YIELD
		switch s.retCode {
		case 1: // Wait for player click after text
			s.retCode = 0
			s.recordDialogueWait(f.Script, f.PC)
			s.step = core.StepAwaitInput
			s.dirty = true
			return true
		case 3: // Wait for text typing complete -> auto-advance to click wait
			s.retCode = 0
			s.dirty = true
			return false
		case 2: // Wait for transition/shake/fade frames (op=62)
			s.retCode = 0
			frames := s.waitFrames
			s.waitFrames = 0
			if !s.skipMode && frames > 0 && (frames >= 2 || s.camOffsetX != 0 || s.camOffsetY != 0 || s.hasActiveEffects()) {
				ms := uint32(math.Round(float64(frames) * 1000.0 / tacticsEffectFPS))
				if ms < 16 {
					ms = 16
				}
				if ms > 4000 {
					ms = 4000
				}
				s.waitMs = ms
				s.waitRemainingMs = float64(ms)
				s.step = core.StepWait
				s.dirty = true
				return true
			}
			if s.skipMode {
				s.finishAllTweens()
			}
			s.waitMs = 0
			s.waitRemainingMs = 0
			s.dirty = true
			return false
		case 9, 10: // System menu modal return
			s.retCode = 0
			return false
		default:
			s.retCode = 0
			return false
		}
	case 1: // SET_RET
		s.retCode = readU32(buf, &f.PC)
	case 2: // WAIT_FRAMES
		_ = readU32(buf, &f.PC)
	case 3: // JMP
		f.PC = int(readU32(buf, &f.PC))
	case 4: // CALL
		target := int(readU32(buf, &f.PC))
		f.CallSt = append(f.CallSt, f.PC)
		f.PC = target
	case 5: // RET
		if len(f.CallSt) > 0 {
			f.PC = f.CallSt[len(f.CallSt)-1]
			f.CallSt = f.CallSt[:len(f.CallSt)-1]
		} else {
			s.frames = s.frames[:len(s.frames)-1]
		}
	case 6: // DEBUG_LINE
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 7: // SPAWN_THREAD
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 8: // SPAWN_THREAD_EX
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 9: // POP_CALL
		if len(f.CallSt) > 0 {
			f.CallSt = f.CallSt[:len(f.CallSt)-1]
		}
	case 10: // LOAD_SCRIPT (push child script onto stack)
		soff := readU32(buf, &f.PC)
		name := readASCIIStrAt(buf, soff)
		if name != "" {
			if _, err := s.loadScriptBytes(name); err == nil {
				s.frames = append(s.frames, scriptFrame{Script: name, PC: 0})
			}
		}
	case 11: // UNLOAD_SUB (pop current child script)
		s.frames = s.frames[:len(s.frames)-1]
	case 12: // CLEAR_STACK
		s.exprStack = s.exprStack[:0]
	case 13: // PUSH
		s.pushExpr(s.evalExpr(buf, &f.PC))
	case 14: // POP
		v := s.popExpr()
		s.storeVar(buf, &f.PC, v)
	case 15: // ADD
		right, left := s.popExpr(), s.popExpr()
		s.pushExpr(left + right)
	case 16: // SUB (push left, push right -> left - right)
		right, left := s.popExpr(), s.popExpr()
		s.pushExpr(left - right)
	case 17: // MUL
		right, left := s.popExpr(), s.popExpr()
		s.pushExpr(left * right)
	case 18: // DIV
		right, left := s.popExpr(), s.popExpr()
		if right != 0 {
			s.pushExpr(left / right)
		} else {
			s.pushExpr(0)
		}
	case 19: // MOD
		right, left := s.popExpr(), s.popExpr()
		if right != 0 {
			s.pushExpr(left % right)
		} else {
			s.pushExpr(0)
		}
	case 20: // AND
		right, left := s.popExpr(), s.popExpr()
		s.pushExpr(left & right)
	case 21: // OR
		right, left := s.popExpr(), s.popExpr()
		s.pushExpr(left | right)
	case 22: // XOR
		right, left := s.popExpr(), s.popExpr()
		s.pushExpr(left ^ right)
	case 23: // NEG
		s.pushExpr(-s.popExpr())
	case 24: // NOT
		a := s.popExpr()
		s.pushExpr(^a)
	case 25: // LNOT
		if s.popExpr() == 0 {
			s.pushExpr(1)
		} else {
			s.pushExpr(0)
		}
	case 26: // LT (left < right)
		right, left := s.popExpr(), s.popExpr()
		s.pushExpr(boolInt(left < right))
	case 27: // LE (left <= right)
		right, left := s.popExpr(), s.popExpr()
		s.pushExpr(boolInt(left <= right))
	case 28: // GT (left > right)
		right, left := s.popExpr(), s.popExpr()
		s.pushExpr(boolInt(left > right))
	case 29: // GE (left >= right)
		right, left := s.popExpr(), s.popExpr()
		s.pushExpr(boolInt(left >= right))
	case 30: // JNZ
		target := int(readU32(buf, &f.PC))
		if s.popExpr() != 0 {
			f.PC = target
		}
	case 31: // JZ
		target := int(readU32(buf, &f.PC))
		if s.popExpr() == 0 {
			f.PC = target
		}
	case 32: // OP32_U
		_ = readU32(buf, &f.PC)
	case 33: // OP33_U
		_ = readU32(buf, &f.PC)
	case 34: // SET_LFLAG
		s.localFlags[int(readU32(buf, &f.PC))] = true
	case 35: // CLR_LFLAG
		delete(s.localFlags, int(readU32(buf, &f.PC)))
	case 36: // JMP_LFLAG
		id := int(readU32(buf, &f.PC))
		target := int(readU32(buf, &f.PC))
		if s.localFlags[id] {
			f.PC = target
		}
	case 37: // JMP_NLFLAG
		id := int(readU32(buf, &f.PC))
		target := int(readU32(buf, &f.PC))
		if !s.localFlags[id] {
			f.PC = target
		}
	case 38: // SET_GFLAG
		s.globalFlags[int(readU32(buf, &f.PC))] = true
		s.globalDirty = true
	case 39: // CLR_GFLAG
		delete(s.globalFlags, int(readU32(buf, &f.PC)))
		s.globalDirty = true
	case 40: // JMP_GFLAG
		id := int(readU32(buf, &f.PC))
		target := int(readU32(buf, &f.PC))
		if s.globalFlags[id] {
			f.PC = target
		}
	case 41: // JMP_NGFLAG
		id := int(readU32(buf, &f.PC))
		target := int(readU32(buf, &f.PC))
		if !s.globalFlags[id] {
			f.PC = target
		}
	case 42: // BGM_PLAY
		soff := readU32(buf, &f.PC)
		s.playBGM(readASCIIStrAt(buf, soff))
	case 43: // BGM_VOL(slot, fixedVol 0..65536)
		_ = readU32(buf, &f.PC)
		rawV := readU32(buf, &f.PC)
		s.setBGMVolume(rawV)
	case 44: // BGM_STOP
		_ = readU32(buf, &f.PC)
		s.stopBGM()
	case 45: // BGM_STOPALL
		// Called right after BGM_PLAY to stop previous slot; no-op since playBGM replaces active track
	case 46: // BGM_FADEOUT(slot, frames)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
		s.stopBGM()
	case 47: // BGM_FADEIN(slot, frames)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 48: // SE_PLAY_ID(ch, id)
		ch := readU32(buf, &f.PC)
		id := int(readU32(buf, &f.PC))
		s.playSEByID(ch, id)
	case 49: // SE_VOL(ch, fixedVol 0..65536)
		ch := readU32(buf, &f.PC)
		rawV := readU32(buf, &f.PC)
		s.setSEVolume(ch, rawV)
	case 50: // SE_STOP(ch)
		ch := readU32(buf, &f.PC)
		s.stopSE(ch)
	case 51: // SE_FADEOUT(ch, frames)
		ch := readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
		s.stopSE(ch)
	case 52: // SE_FADEIN(ch, frames)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 53: // CAM_MOVE
		_ = readU32(buf, &f.PC)
		_ = readF32(buf, &f.PC)
		_ = readF32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 54, 56:
		_ = readU32(buf, &f.PC)
	case 55, 57:
		// no args
	case 58: // CAM_OFFSET / SCREEN_SHAKE(dx, dy)
		s.camOffsetX = readF32(buf, &f.PC)
		s.camOffsetY = readF32(buf, &f.PC)
		s.dirty = true
	case 59, 60:
		_ = readF32(buf, &f.PC)
		_ = readF32(buf, &f.PC)
	case 61: // WAIT_MODE(mode)
		s.waitMode = readU32(buf, &f.PC)
	case 62: // WAIT_FRAMES(frames at 60fps)
		s.waitFrames = readU32(buf, &f.PC)
	case 64, 68, 69, 74, 75:
		_ = readU32(buf, &f.PC)
	case 63: // SET_VOICE_PREFIX(prefix, ext)
		pOff := readU32(buf, &f.PC)
		eOff := readU32(buf, &f.PC)
		s.voicePrefix = readASCIIStrAt(buf, pOff)
		s.voiceExt = readASCIIStrAt(buf, eOff)
	case 65, 66: // CALL_IF_NOT_SKIP / CALL_IF_SKIP
		_ = readU32(buf, &f.PC)
	case 67: // MENU_BIND(slot, binName)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 70, 71, 72, 73, 76, 83:
		// no args
	case 77, 78: // JMP_READ / JMP_NREAD
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 79: // SET_CG_FLAG
		s.cgFlags[int(readU32(buf, &f.PC))] = true
		s.globalDirty = true
	case 80: // CLR_CG_FLAG
		delete(s.cgFlags, int(readU32(buf, &f.PC)))
		s.globalDirty = true
	case 81: // JMP_CG_FLAG
		id := int(readU32(buf, &f.PC))
		target := int(readU32(buf, &f.PC))
		if s.cgFlags[id] {
			f.PC = target
		}
	case 82: // JMP_NCG_FLAG
		id := int(readU32(buf, &f.PC))
		target := int(readU32(buf, &f.PC))
		if !s.cgFlags[id] {
			f.PC = target
		}
	case 84: // LAYER_CLEAR
		id := int(readU32(buf, &f.PC))
		if id >= 0 && id < len(s.layers) {
			s.layers[id].Visible = false
			s.layers[id].Image = ""
			s.layers[id].SpriteID = -1
			s.layers[id].A = 0
			s.tweens[id] = layerTweens{}
			s.dirty = true
		}
	case 85, 86, 87: // LAYER_MODE0/2/1
		id := int(readU32(buf, &f.PC))
		if id >= 0 && id < len(s.layers) {
			s.layers[id].SolidFill = (op == 87)
		}
	case 88, 90: // LAYER_MODE3 / MODE5
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 89: // LAYER_MODE4
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 91: // LAYER_ZORDER(id, z)
		id := int(readU32(buf, &f.PC))
		z := readU32(buf, &f.PC)
		if id >= 0 && id < len(s.layers) {
			s.layers[id].ZOrder = float32(z)
		}
	case 92: // LAYER_COLOR(id, r, g, b, a)
		id := int(readU32(buf, &f.PC))
		r := readU32(buf, &f.PC)
		g := readU32(buf, &f.PC)
		b := readU32(buf, &f.PC)
		a := readU32(buf, &f.PC)
		if id >= 0 && id < len(s.layers) {
			s.layers[id].R = clampByte(r)
			s.layers[id].G = clampByte(g)
			s.layers[id].B = clampByte(b)
			s.layers[id].A = clampByte(a)
			s.layers[id].Visible = s.layers[id].A > 0
			s.tweens[id].color = layerColorTween{}
			s.dirty = true
		}
	case 93: // LAYER_COLOR_ANIM(id, frames, r, g, b, a)
		id := int(readU32(buf, &f.PC))
		frames := readU32(buf, &f.PC)
		r := readU32(buf, &f.PC)
		g := readU32(buf, &f.PC)
		b := readU32(buf, &f.PC)
		a := readU32(buf, &f.PC)
		if id >= 0 && id < len(s.layers) {
			cur, _ := s.effectiveLayer(id)
			nr, ng, nb, na := clampByte(r), clampByte(g), clampByte(b), clampByte(a)
			s.layers[id].R = nr
			s.layers[id].G = ng
			s.layers[id].B = nb
			s.layers[id].A = na
			s.layers[id].Visible = na > 0
			if frames > 1 && !s.skipMode && (cur.R != nr || cur.G != ng || cur.B != nb || cur.A != na) {
				s.tweens[id].color = layerColorTween{
					active:    true,
					fromR:     float64(cur.R),
					fromG:     float64(cur.G),
					fromB:     float64(cur.B),
					fromA:     float64(cur.A),
					toR:       float64(nr),
					toG:       float64(ng),
					toB:       float64(nb),
					toA:       float64(na),
					durFrames: float64(frames),
				}
			} else {
				s.tweens[id].color = layerColorTween{}
			}
			s.dirty = true
		}
	case 94: // LAYER_POS(id, x, y)
		id := int(readU32(buf, &f.PC))
		x := readF32(buf, &f.PC)
		y := readF32(buf, &f.PC)
		if id >= 0 && id < len(s.layers) {
			s.layers[id].X = x
			s.layers[id].Y = y
			s.tweens[id].pos = layerPosTween{}
			s.dirty = true
		}
	case 95: // LAYER_POS_ANIM(id, frames, x, y)
		id := int(readU32(buf, &f.PC))
		frames := readU32(buf, &f.PC)
		x := readF32(buf, &f.PC)
		y := readF32(buf, &f.PC)
		if id >= 0 && id < len(s.layers) {
			cur, _ := s.effectiveLayer(id)
			s.layers[id].X = x
			s.layers[id].Y = y
			if frames > 1 && !s.skipMode && (cur.X != x || cur.Y != y) {
				s.tweens[id].pos = layerPosTween{
					active:    true,
					fromX:     float64(cur.X),
					fromY:     float64(cur.Y),
					toX:       float64(x),
					toY:       float64(y),
					durFrames: float64(frames),
				}
			} else {
				s.tweens[id].pos = layerPosTween{}
			}
			s.dirty = true
		}
	case 96: // LAYER_SCALE(id, sx, sy)
		id := int(readU32(buf, &f.PC))
		sx := readF32(buf, &f.PC)
		sy := readF32(buf, &f.PC)
		if id >= 0 && id < len(s.layers) {
			s.layers[id].ScaleX = sx
			s.layers[id].ScaleY = sy
			s.tweens[id].scale = layerScaleTween{}
			s.dirty = true
		}
	case 97: // LAYER_SCALE_ANIM(id, frames, sx, sy)
		id := int(readU32(buf, &f.PC))
		frames := readU32(buf, &f.PC)
		sx := readF32(buf, &f.PC)
		sy := readF32(buf, &f.PC)
		if id >= 0 && id < len(s.layers) {
			cur, _ := s.effectiveLayer(id)
			s.layers[id].ScaleX = sx
			s.layers[id].ScaleY = sy
			if frames > 1 && !s.skipMode && (cur.ScaleX != sx || cur.ScaleY != sy) {
				s.tweens[id].scale = layerScaleTween{
					active:    true,
					fromSX:    float64(cur.ScaleX),
					fromSY:    float64(cur.ScaleY),
					toSX:      float64(sx),
					toSY:      float64(sy),
					durFrames: float64(frames),
				}
			} else {
				s.tweens[id].scale = layerScaleTween{}
			}
			s.dirty = true
		}
	case 98: // LAYER_ROT(id, deg)
		_ = readU32(buf, &f.PC)
		_ = readF32(buf, &f.PC)
	case 99: // LAYER_ROT_ANIM(id, frames, a, b)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
		_ = readF32(buf, &f.PC)
		_ = readF32(buf, &f.PC)
	case 100: // 6 u32
		for k := 0; k < 6; k++ {
			_ = readU32(buf, &f.PC)
		}
	case 101: // 7 u32
		for k := 0; k < 7; k++ {
			_ = readU32(buf, &f.PC)
		}
	case 102: // TEX_LOAD(bg_png_path) -> loads main background/CG onto layer 0
		soff := readU32(buf, &f.PC)
		path := readASCIIStrAt(buf, soff)
		if path != "" {
			s.layers[0].Image = path
			s.layers[0].SpriteID = -1
			s.layers[0].SolidFill = false
			s.layers[0].Visible = true
			if s.layers[0].A == 0 {
				s.layers[0].A = 255
			}
			s.dirty = true
		}
	case 103: // TEX_CLEAR (clear previous crossfade buffer layer 1)
		s.layers[1].Image = ""
		s.layers[1].Visible = false
		s.dirty = true
	case 104: // LAYER_SET_SPRITE(layer, spriteID)
		id := int(readU32(buf, &f.PC))
		sprID := int(readU32(buf, &f.PC))
		if id >= 0 && id < len(s.layers) {
			s.layers[id].SpriteID = sprID
			s.layers[id].SolidFill = false
			s.layers[id].Visible = true
			if s.layers[id].A == 0 {
				s.layers[id].A = 255
			}
			s.dirty = true
		}
	case 105: // TEX_BIND(id, s1, s2)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 106: // TEX_SET(id, s)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 107: // TEX_COMMIT
	case 108: // MSG_SET(text)
		soff := readU32(buf, &f.PC)
		s.curSpeaker = ""
		s.curText = cleanScriptText(readStrAt(buf, soff))
		s.lastVoice = ""
		s.lastVoiceRel = ""
		s.msgVisible = true
		s.hideMsgBox = false
		s.dirty = true
	case 109: // MSG_SET_NAME(text, speaker)
		tOff := readU32(buf, &f.PC)
		nOff := readU32(buf, &f.PC)
		s.curText = cleanScriptText(readStrAt(buf, tOff))
		s.curSpeaker = strings.TrimSpace(readStrAt(buf, nOff))
		s.lastVoice = ""
		s.lastVoiceRel = ""
		s.msgVisible = true
		s.hideMsgBox = false
		s.dirty = true
	case 110: // MSG_ADD(text)
		soff := readU32(buf, &f.PC)
		add := cleanScriptText(readStrAt(buf, soff))
		if s.curText == "" {
			s.curText = add
		} else {
			s.curText += add
		}
		s.msgVisible = true
		s.hideMsgBox = false
		s.dirty = true
	case 111: // VOICE_PLAY_CH(ch, path)
		_ = readU32(buf, &f.PC)
		soff := readU32(buf, &f.PC)
		s.playVoicePath(readASCIIStrAt(buf, soff))
	case 112: // VOICE_STOP_CH
		_ = readU32(buf, &f.PC)
		s.stopVoice()
	case 113: // VOICE_PLAY_INDEX(idx)
		idx := readU32(buf, &f.PC)
		s.playVoiceIndex(idx)
	case 114, 115, 116:
		// system flags/reset
	case 117: // SELECT_CLEAR
		s.choices = nil
		s.selectedChoice = -1
	case 118: // SELECT_SHOW -> wait for player choice!
		if len(s.choices) > 0 {
			s.step = core.StepAwaitChoice
			s.dirty = true
			return true
		}
	case 119: // SELECT_WAIT
		if len(s.choices) > 0 {
			s.step = core.StepAwaitChoice
			s.dirty = true
			return true
		}
	case 120, 121: // SELECT_POS / SELECT_SIZE
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 122: // SELECT_ADD_OPT(text_off, jump_target)
		tOff := readU32(buf, &f.PC)
		target := int(readU32(buf, &f.PC))
		s.choices = append(s.choices, vmChoice{
			Text:   cleanScriptText(readStrAt(buf, tOff)),
			Target: target,
		})
	case 123: // SELECT_ADD_BTN (12 words)
		for k := 0; k < 12; k++ {
			_ = readU32(buf, &f.PC)
		}
	case 124: // SELECT_ADD_BTN2 (9 words)
		for k := 0; k < 9; k++ {
			_ = readU32(buf, &f.PC)
		}
	case 125: // SELECT_END
		s.choices = nil
	case 126: // UI_LOAD(id, name, flag)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 127: // UI_LOAD_POS(id, name, flag, x, y)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
		_ = readF32(buf, &f.PC)
		_ = readF32(buf, &f.PC)
	case 128: // UI_VISIBLE(id, vis)
		id := readU32(buf, &f.PC)
		vis := readU32(buf, &f.PC)
		if id == 0 {
			s.msgVisible = vis != 0
			s.dirty = true
		}
	case 129: // UI_ENABLE
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 130: // UI_POS
		_ = readU32(buf, &f.PC)
		_ = readF32(buf, &f.PC)
		_ = readF32(buf, &f.PC)
	case 131: // UI_MOVE
		_ = readU32(buf, &f.PC)
		_ = readF32(buf, &f.PC)
		_ = readF32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 132, 133, 134, 138, 140:
		_ = readU32(buf, &f.PC)
	case 135, 136:
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 137:
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	case 139: // FADE_START(type, slot, param2, dir, [type-specific params per Inraku.exe 0x44d2b0])
		effType := readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
		switch effType {
		case 0:
			for k := 0; k < 4; k++ {
				_ = readU32(buf, &f.PC)
			}
		case 4:
			for k := 0; k < 2; k++ {
				_ = readU32(buf, &f.PC)
			}
		}
	case 141: // FADE_WAIT(id, mode)
		_ = readU32(buf, &f.PC)
		_ = readU32(buf, &f.PC)
	default:
		// Unknown opcode: pop frame safely to prevent infinite loop
		s.frames = s.frames[:len(s.frames)-1]
	}
	return false
}

func boolInt(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

func clampByte(v uint32) uint8 {
	if v > 255 {
		return 255
	}
	return uint8(v)
}

func cleanScriptText(raw string) string {
	// Join hard-wrapped lines inside GBK script strings so mobile wrapping looks natural.
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	var out strings.Builder
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		out.WriteString(t)
	}
	return out.String()
}

// =========================================================================
// Audio helpers
// =========================================================================

func (s *Session) materializeAudio(arc *TacticsArchive, name string) string {
	if name == "" {
		return ""
	}
	// Check loose file under game directory first (e.g. ogg/bgm_07.ogg)
	rel := strings.ReplaceAll(strings.TrimLeft(name, "\\/"), "\\", string(filepath.Separator))
	disk := filepath.Join(s.dir, rel)
	if core.FileExists(disk) {
		return disk
	}
	key := normalizeArcName(name)
	if p, ok := s.audioMatPath[key]; ok && core.FileExists(p) {
		return p
	}
	if arc == nil || !arc.Has(name) {
		return ""
	}
	raw, err := arc.Read(name)
	if err != nil || len(raw) == 0 {
		return ""
	}
	dir := s.cacheDir
	if dir == "" {
		dir = filepath.Join(s.dir, ".kizuna_cache", "audio")
	}
	_ = os.MkdirAll(dir, 0o755)
	sum := md5.Sum([]byte(key))
	ext := strings.ToLower(filepath.Ext(key))
	if ext == "" {
		ext = ".ogg"
	}
	outPath := filepath.Join(dir, hex.EncodeToString(sum[:8])+ext)
	if err := os.WriteFile(outPath, raw, 0o644); err != nil {
		return ""
	}
	s.audioMatPath[key] = outPath
	return outPath
}

func fixedVolToFloat(raw uint32) float64 {
	v := float64(raw) / 65536.0
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func (s *Session) playBGM(name string) {
	if name == "" {
		return
	}
	if strings.EqualFold(s.bgm, name) {
		return
	}
	p := s.materializeAudio(s.resArc, name)
	if p == "" {
		return
	}
	s.bgm = name
	if s.bgmVol <= 0 || s.bgmVol > 1.0 {
		s.bgmVol = 0.75
	}
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindBGM,
		Path:    p,
		Volume:  s.effectiveBGMVol(s.bgmVol),
		Loop:    true,
		Channel: audioChBGM,
		Group:   audioNoTarget,
	})
}

func (s *Session) setBGMVolume(raw uint32) {
	s.bgmVol = fixedVolToFloat(raw)
	if s.bgm == "" {
		return
	}
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindVolume,
		Volume:  s.effectiveBGMVol(s.bgmVol),
		Channel: audioChBGM,
		Group:   audioNoTarget,
	})
}

func (s *Session) stopBGM() {
	s.bgm = ""
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindStopBGM,
		Channel: audioChBGM,
		Group:   audioNoTarget,
	})
}

func (s *Session) playSEByID(ch uint32, id int) {
	if id < 0 || id >= len(s.seTable) {
		return
	}
	s.playSEName(ch, s.seTable[id], -1, false, false)
}

func (s *Session) playSEName(ch uint32, name string, overrideVol float64, hasLoopOverride bool, loopOverride bool) {
	if name == "" {
		return
	}
	p := s.materializeAudio(s.resArc, name)
	if p == "" {
		return
	}
	baseVol := 0.85
	if overrideVol >= 0 {
		baseVol = overrideVol
	} else if v, ok := s.seVols[ch]; ok {
		baseVol = v
	}
	loop := strings.Contains(strings.ToLower(name), "_loop_")
	if hasLoopOverride {
		loop = loopOverride
	}
	if loop {
		s.activeSE[ch] = savedSE{Name: name, Vol: baseVol, Loop: true}
	} else {
		delete(s.activeSE, ch)
	}
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindSE,
		Path:    p,
		Volume:  s.effectiveSEVol(baseVol),
		Loop:    loop,
		Channel: audioChSEBase + ch,
		Group:   audioNoTarget,
	})
}

func (s *Session) setSEVolume(ch uint32, raw uint32) {
	v := fixedVolToFloat(raw)
	s.seVols[ch] = v
	if se, ok := s.activeSE[ch]; ok {
		se.Vol = v
		s.activeSE[ch] = se
	}
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindVolume,
		Volume:  s.effectiveSEVol(v),
		Channel: audioChSEBase + ch,
		Group:   audioNoTarget,
	})
}

func (s *Session) stopSE(ch uint32) {
	delete(s.activeSE, ch)
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindStopSE,
		Channel: audioChSEBase + ch,
		Group:   audioNoTarget,
	})
}

func (s *Session) stopVoice() {
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindStopVoice,
		Channel: audioChVoice,
		Group:   audioNoTarget,
	})
}

func (s *Session) playVoiceIndex(idx uint32) {
	if s.voicePrefix == "" || strings.EqualFold(s.voicePrefix, "dummy") {
		return
	}
	base := filepath.Base(strings.ReplaceAll(s.voicePrefix, "\\", "/"))
	ext := s.voiceExt
	if ext == "" {
		ext = "ogg"
	}
	fname := fmt.Sprintf("%s_%06d.%s", base, idx, ext)
	s.playVoicePath(fname)
}

func (s *Session) playVoicePath(name string) {
	p := s.materializeAudio(s.vArc, name)
	if p == "" {
		p = s.materializeAudio(s.resArc, name)
	}
	if p == "" {
		return
	}
	s.lastVoiceRel = name
	s.lastVoice = p
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindVoice,
		Path:    p,
		Volume:  s.effectiveVoiceVol(1.0),
		Channel: audioChVoice,
		Group:   audioNoTarget,
	})
}

func (s *Session) stopAudioAll() {
	s.bgm = ""
	for k := range s.activeSE {
		delete(s.activeSE, k)
	}
	for k := range s.seVols {
		delete(s.seVols, k)
	}
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindStopAll,
		Channel: audioNoTarget,
		Group:   audioNoTarget,
	})
}

func (s *Session) emitHostRequest(req string) {
	if req == "exit" {
		s.stopAudioAll()
	}
	s.hostReq = req
	s.hostReqSerial++
}

func (s *Session) recordDialogueWait(script string, pc int) {
	if s.curText == "" && s.curSpeaker == "" {
		s.messageUnread = false
		return
	}
	key := fmt.Sprintf("%s:%d", strings.ToLower(script), pc)
	s.messageUnread = !s.readSet[key]
	if !s.readSet[key] {
		s.readSet[key] = true
		s.readDirty = true
	}
	entryText := s.curText
	if s.curSpeaker != "" {
		entryText = "【" + s.curSpeaker + "】" + s.curText
	}
	if n := len(s.backlog); n == 0 || s.backlog[n-1].ID != key || s.backlog[n-1].Text != entryText {
		s.backlog = append(s.backlog, core.TextUnit{
			ID:   key,
			File: s.lastVoice,
			Text: entryText,
		})
		if len(s.backlog) > maxBacklogEntries {
			s.backlog = s.backlog[len(s.backlog)-maxBacklogEntries:]
		}
	}
}

// =========================================================================
// Input & Navigation (Native UI + Gameplay)
// =========================================================================

func (s *Session) Advance() (core.Step, error) {
	if s.ui != uiNone {
		if s.ui == uiCGView {
			s.advanceCGVariant()
		}
		return s.step, nil
	}
	if s.hideMsgBox {
		s.hideMsgBox = false
		s.dirty = true
		return s.step, nil
	}
	if s.step == core.StepAwaitChoice {
		return s.step, nil
	}
	if s.step == core.StepWait {
		if s.waitRemainingMs > 0 {
			s.advanceEffectsBy(time.Duration(s.waitRemainingMs * float64(time.Millisecond)))
		}
		s.waitMs = 0
		s.waitRemainingMs = 0
		s.step = core.StepContinue
		s.dirty = true
		return s.Run(4096)
	}
	s.stopVoice()
	s.step = core.StepContinue
	return s.Run(4096)
}

func (s *Session) Choose(index uint32) (core.Step, error) {
	if s.ui != uiNone || int(index) >= len(s.choices) || len(s.frames) == 0 {
		return s.step, nil
	}
	target := s.choices[index].Target
	s.choices = nil
	top := &s.frames[len(s.frames)-1]
	top.PC = target
	s.step = core.StepContinue
	s.dirty = true
	return s.Run(4096)
}

func (s *Session) Pointer(op uint32, x int32, y int32) (core.Step, error) {
	px, py := int(x), int(y)
	// Hover / press tracking (op == ptrMove(0) or ptrPress(1))
	if op == ptrMove || op == ptrPress {
		s.hoverX, s.hoverY, s.hoverValid = px, py, true
		s.updateHover(px, py)
		return s.step, nil
	}
	// Right-click / cancel (op == ptrRightClick(4))
	if op == ptrRightClick {
		return s.handleCancel()
	}
	// Tap / left click (KizunaEngine sends op == ptrTap(3))
	if op != ptrTap {
		return s.step, nil
	}
	s.hoverX, s.hoverY, s.hoverValid = px, py, true

	switch s.ui {
	case uiTitle:
		return s.handleTitleClick(px, py)
	case uiSave, uiLoad:
		return s.handleSlotClick(px, py)
	case uiSystem:
		return s.handleSystemClick(px, py)
	case uiCGGrid:
		return s.handleCGGridClick(px, py)
	case uiCGView:
		if px < 80 && py < 60 {
			s.ui = uiCGGrid
			s.dirty = true
			return s.step, nil
		}
		s.advanceCGVariant()
		return s.step, nil
	case uiReplay:
		return s.handleReplayClick(px, py)
	case uiMusic:
		return s.handleMusicClick(px, py)
	case uiNone:
		return s.handleGameplayClick(px, py)
	}
	return s.step, nil
}

func (s *Session) handleCancel() (core.Step, error) {
	switch s.ui {
	case uiCGView:
		s.ui = uiCGGrid
		s.dirty = true
	case uiCGGrid, uiReplay, uiMusic:
		s.enterTitle()
	case uiSave, uiLoad:
		if s.uiPrev != uiNone {
			s.ui = s.uiPrev
		} else {
			s.ui = uiNone
		}
		if s.ui == uiTitle {
			if s.bgm == "" {
				s.enterTitle()
			} else {
				s.step = core.StepAwaitTitle
			}
		}
		s.dirty = true
	case uiSystem:
		s.ui = uiNone
		s.dirty = true
	case uiNone:
		if s.hideMsgBox {
			s.hideMsgBox = false
		} else {
			s.uiPrev = uiNone
			s.ui = uiSystem
		}
		s.dirty = true
	}
	return s.step, nil
}

func (s *Session) updateHover(px, py int) {
	switch s.ui {
	case uiTitle:
		prev := s.hoverIdx
		s.hoverIdx = -1
		for i, r := range titleButtonRects() {
			if r.contains(px, py) {
				s.hoverIdx = i
				break
			}
		}
		if s.hoverIdx != prev {
			s.dirty = true
		}
	case uiSave, uiLoad:
		prev := s.slotHover
		s.slotHover = -1
		for i := 0; i < slotsPerPage; i++ {
			if (rect{x: 196, y: 50 + i*25, w: 560, h: 25}).contains(px, py) {
				s.slotHover = s.slotPage*slotsPerPage + i
				break
			}
		}
		if s.slotHover != prev {
			s.dirty = true
		}
	case uiCGGrid, uiReplay:
		prev := s.hoverIdx
		s.hoverIdx = -1
		for i := 0; i < 20; i++ {
			col, row := i%5, i/5
			if (rect{x: 52 + col*143, y: 52 + row*118, w: 124, h: 94}).contains(px, py) {
				s.hoverIdx = i
				break
			}
		}
		if s.hoverIdx != prev {
			s.dirty = true
		}
	case uiSystem:
		s.dirty = true
	case uiNone:
		if s.showMessageFrame && s.msgVisible && !s.hideMsgBox && px >= 748 && py >= 430 {
			s.dirty = true
		}
	}
}

func titleButtonRects() []rect {
	out := make([]rect, 6)
	for i := 0; i < 6; i++ {
		out[i] = rect{x: 34, y: 112 + i*54, w: 228, h: 44}
	}
	return out
}

func (s *Session) handleTitleClick(px, py int) (core.Step, error) {
	rects := titleButtonRects()
	for i, r := range rects {
		if !r.contains(px, py) {
			continue
		}
		switch i {
		case 0: // 初めから
			s.startNewGame()
			return s.Run(4096)
		case 1: // 続きから
			s.uiPrev = uiTitle
			s.ui = uiLoad
			s.step = core.StepAwaitInput
			s.dirty = true
			return s.step, nil
		case 2: // CG観賞
			s.uiPrev = uiTitle
			s.ui = uiCGGrid
			s.step = core.StepAwaitInput
			s.dirty = true
			return s.step, nil
		case 3: // シーン回想
			s.uiPrev = uiTitle
			s.ui = uiReplay
			s.step = core.StepAwaitInput
			s.dirty = true
			return s.step, nil
		case 4: // 音楽鑑賞
			s.uiPrev = uiTitle
			s.ui = uiMusic
			s.step = core.StepAwaitInput
			s.dirty = true
			return s.step, nil
		case 5: // 終了
			s.emitHostRequest("exit")
			return s.step, nil
		}
	}
	return s.step, nil
}

func (s *Session) handleGameplayClick(px, py int) (core.Step, error) {
	if s.hideMsgBox {
		s.hideMsgBox = false
		s.dirty = true
		return s.step, nil
	}
	// Choice buttons when awaiting choice in native mode
	if s.step == core.StepAwaitChoice && len(s.choices) > 0 {
		for i, r := range choiceRects(len(s.choices)) {
			if r.contains(px, py) {
				return s.Choose(uint32(i))
			}
		}
		return s.step, nil
	}
	// Right-side 5 native icons on mes_chip q[4] (UIWindow.bin exact positions relative to y=406)
	if s.showMessageFrame && s.msgVisible {
		// 1. Hide message box (id=0: x=763, y=441, 17x19)
		if (rect{x: 754, y: 438, w: 42, h: 24}).contains(px, py) {
			s.hideMsgBox = true
			s.dirty = true
			return s.step, nil
		}
		// 2. Replay last voice (id=7: x=764, y=464, 28x25)
		if (rect{x: 754, y: 462, w: 42, h: 26}).contains(px, py) {
			if s.lastVoiceRel != "" {
				s.playVoicePath(s.lastVoiceRel)
			} else if s.lastVoice != "" {
				s.audioQueue = append(s.audioQueue, core.AudioEvent{
					Kind:    audioKindVoice,
					Path:    s.lastVoice,
					Volume:  s.effectiveVoiceVol(1.0),
					Channel: audioChVoice,
					Group:   audioNoTarget,
				})
			}
			return s.step, nil
		}
		// 3. Auto Mode toggle (id=2: x=764, y=489, 28x24)
		if (rect{x: 754, y: 488, w: 42, h: 24}).contains(px, py) {
			s.emitHostRequest("auto")
			s.dirty = true
			return s.step, nil
		}
		// 4. Skip Mode toggle (id=1: x=764, y=513, 28x23)
		if (rect{x: 754, y: 512, w: 42, h: 24}).contains(px, py) {
			s.emitHostRequest("skip")
			s.dirty = true
			return s.step, nil
		}
		// 5. System Menu (id=3: x=764, y=536, 28x24)
		if (rect{x: 754, y: 536, w: 42, h: 32}).contains(px, py) {
			s.uiPrev = uiNone
			s.ui = uiSystem
			s.dirty = true
			return s.step, nil
		}
	}
	return s.Advance()
}

func (s *Session) handleSlotClick(px, py int) (core.Step, error) {
	// Native SaveDialog.bin bottom buttons: 前ページ(7,576), 次ページ(129,576), 戻る(317,576)
	// Slightly expanded vertical touch zone (y=564..600) for mobile ergonomics.
	if (rect{x: 0, y: 564, w: 124, h: 36}).contains(px, py) {
		if s.slotPage > 0 {
			s.slotPage--
			s.dirty = true
		}
		return s.step, nil
	}
	if (rect{x: 125, y: 564, w: 124, h: 36}).contains(px, py) {
		if s.slotPage < slotPages-1 {
			s.slotPage++
			s.dirty = true
		}
		return s.step, nil
	}
	if (rect{x: 310, y: 564, w: 160, h: 36}).contains(px, py) {
		return s.handleCancel()
	}
	// 20 native rows inside central dark box (SaveDialog.bin: y = 50 + row*25)
	for i := 0; i < slotsPerPage; i++ {
		r := rect{x: 196, y: 50 + i*25, w: 560, h: 25}
		if r.contains(px, py) {
			slot := uint32(s.slotPage*slotsPerPage + i)
			s.slotHover = int(slot)
			if s.ui == uiSave {
				_ = s.Save(slot, "")
				s.dirty = true
				return s.step, nil
			}
			if s.ui == uiLoad {
				if st, err := s.Load(slot); err == nil {
					return st, nil
				}
			}
			return s.step, nil
		}
	}
	return s.step, nil
}

func (s *Session) handleCGGridClick(px, py int) (core.Step, error) {
	const perPage = 20 // Native CGModeMenu.bin: 5 cols x 4 rows (4 pages = 74 groups)
	maxPage := (len(s.cgGroups) + perPage - 1) / perPage
	if maxPage < 1 {
		maxPage = 1
	}
	// Native CGModeComn_000 bottom buttons: 前ページ(5,575), 次ページ(127,575), 戻る(315,575)
	if (rect{x: 0, y: 564, w: 124, h: 36}).contains(px, py) {
		if s.cgPage > 0 {
			s.cgPage--
		} else {
			s.cgPage = maxPage - 1
		}
		s.dirty = true
		return s.step, nil
	}
	if (rect{x: 125, y: 564, w: 124, h: 36}).contains(px, py) {
		s.cgPage = (s.cgPage + 1) % maxPage
		s.dirty = true
		return s.step, nil
	}
	if (rect{x: 308, y: 564, w: 164, h: 36}).contains(px, py) {
		s.enterTitle()
		return s.step, nil
	}
	for i := 0; i < perPage; i++ {
		idx := s.cgPage*perPage + i
		if idx >= len(s.cgGroups) {
			break
		}
		col := i % 5
		row := i / 5
		r := rect{x: 52 + col*143, y: 52 + row*118, w: 124, h: 94}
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

func (s *Session) advanceCGVariant() {
	if s.cgGroupIdx < 0 || s.cgGroupIdx >= len(s.cgGroups) {
		s.ui = uiCGGrid
		s.dirty = true
		return
	}
	g := s.cgGroups[s.cgGroupIdx]
	s.cgVarIdx++
	if s.cgVarIdx >= len(g.variants) {
		s.ui = uiCGGrid
	}
	s.dirty = true
}

func (s *Session) handleReplayClick(px, py int) (core.Step, error) {
	const perPage = 20 // Native RecollectionMenu.bin: 5 cols x 4 rows (3 pages = 57 replays)
	maxPage := (len(s.replays) + perPage - 1) / perPage
	if maxPage < 1 {
		maxPage = 1
	}
	// Native CGModeComn_000 bottom buttons: 前ページ(5,575), 次ページ(127,575), 戻る(315,575)
	if (rect{x: 0, y: 564, w: 124, h: 36}).contains(px, py) {
		if s.replayPage > 0 {
			s.replayPage--
		} else {
			s.replayPage = maxPage - 1
		}
		s.dirty = true
		return s.step, nil
	}
	if (rect{x: 125, y: 564, w: 124, h: 36}).contains(px, py) {
		s.replayPage = (s.replayPage + 1) % maxPage
		s.dirty = true
		return s.step, nil
	}
	if (rect{x: 308, y: 564, w: 164, h: 36}).contains(px, py) {
		s.enterTitle()
		return s.step, nil
	}
	for i := 0; i < perPage; i++ {
		idx := s.replayPage*perPage + i
		if idx >= len(s.replays) {
			break
		}
		col := i % 5
		row := i / 5
		r := rect{x: 52 + col*143, y: 52 + row*118, w: 124, h: 94}
		if r.contains(px, py) {
			s.startReplay(idx)
			return s.Run(4096)
		}
	}
	return s.step, nil
}

func (s *Session) handleMusicClick(px, py int) (core.Step, error) {
	// Native MusicMenu.bin buttons: 戻る(318,576,143x24), 停止(54,468,107x70), 12 tracks(534,42+i*44,189x41)
	if (rect{x: 310, y: 564, w: 160, h: 36}).contains(px, py) {
		s.enterTitle()
		return s.step, nil
	}
	if (rect{x: 54, y: 468, w: 107, h: 70}).contains(px, py) {
		s.stopBGM()
		s.musicPlayingIdx = -1
		s.dirty = true
		return s.step, nil
	}
	for i, bgm := range s.bgmNames {
		r := rect{x: 522, y: 42 + i*44, w: 200, h: 41}
		if r.contains(px, py) {
			s.musicPlayingIdx = i
			s.playBGM(bgm)
			s.dirty = true
			return s.step, nil
		}
	}
	return s.step, nil
}

func (s *Session) PressKey(code uint32) (core.Step, error) {
	switch code {
	case 27: // Escape
		return s.handleCancel()
	case 13, 32: // Enter / Space
		return s.Advance()
	}
	return s.step, nil
}

func (s *Session) Wheel(delta int32) (core.Step, error) {
	if s.ui == uiNone {
		if delta > 0 {
			s.emitHostRequest("backlog")
			return s.step, nil
		}
		if delta < 0 {
			return s.Advance()
		}
	}
	return s.step, nil
}

func (s *Session) TitleMenu() []core.TitleMenuItem {
	if s.ui != uiTitle {
		return nil
	}
	defs := []struct {
		key   string
		label string
	}{
		{"start", "从头开始"},
		{"load", "读取存档"},
		{"cg", "CG鉴赏"},
		{"replay", "场景回想"},
		{"music", "音乐鉴赏"},
		{"quit", "退出游戏"},
	}
	rects := titleButtonRects()
	out := make([]core.TitleMenuItem, len(defs))
	for i, d := range defs {
		r := rects[i]
		out[i] = core.TitleMenuItem{
			Key:     d.key,
			Label:   d.label,
			X:       int32(r.x),
			Y:       int32(r.y),
			Width:   uint32(r.w),
			Height:  uint32(r.h),
			Enabled: true,
		}
	}
	return out
}

func (s *Session) SelectTitleItem(key string) (core.Step, error) {
	switch key {
	case "start":
		s.startNewGame()
		return s.Run(4096)
	case "load":
		s.uiPrev = uiTitle
		s.ui = uiLoad
		s.step = core.StepAwaitInput
		s.dirty = true
	case "cg":
		s.uiPrev = uiTitle
		s.ui = uiCGGrid
		s.step = core.StepAwaitInput
		s.dirty = true
	case "replay":
		s.uiPrev = uiTitle
		s.ui = uiReplay
		s.step = core.StepAwaitInput
		s.dirty = true
	case "music":
		s.uiPrev = uiTitle
		s.ui = uiMusic
		s.step = core.StepAwaitInput
		s.dirty = true
	case "quit":
		s.emitHostRequest("exit")
	}
	return s.step, nil
}

// =========================================================================
// Rendering & Composition (RGBA with ComposeWritesBGRA=true -> accurate skin tone)
// =========================================================================

func (s *Session) ComposeWritesBGRA() bool { return true }

func (s *Session) loadImage(name string) *image.RGBA {
	if name == "" {
		return nil
	}
	key := normalizeArcName(name)
	if img, ok := s.imgCache[key]; ok {
		return img
	}
	raw, err := s.resArc.Read(name)
	if err != nil {
		return nil
	}
	var out *image.RGBA
	if strings.HasSuffix(key, ".dds") {
		out, err = decodeDDS32(raw)
		if err != nil {
			return nil
		}
	} else {
		decoded, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			return nil
		}
		b := decoded.Bounds()
		out = image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(out, out.Bounds(), decoded, b.Min, draw.Src)
	}
	if len(s.imgCache) > 48 {
		// Simple eviction to keep mobile memory bounded
		for k := range s.imgCache {
			if !strings.Contains(k, "chip") && !strings.Contains(k, "choice") && !strings.Contains(k, "base") && !strings.Contains(k, "title") {
				delete(s.imgCache, k)
				if len(s.imgCache) <= 32 {
					break
				}
			}
		}
	}
	s.imgCache[key] = out
	return out
}

func (s *Session) loadThumb(name string, tw, th int) *image.RGBA {
	if name == "" {
		return nil
	}
	key := fmt.Sprintf("%s@%dx%d", normalizeArcName(name), tw, th)
	if img, ok := s.thumbCache[key]; ok {
		return img
	}
	src := s.loadImage(name)
	if src == nil {
		return nil
	}
	dst := scaleRGBA(src, tw, th)
	s.thumbCache[key] = dst
	return dst
}

func scaleRGBA(src *image.RGBA, tw, th int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, tw, th))
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return dst
	}
	for y := 0; y < th; y++ {
		sy := y * sh / th
		for x := 0; x < tw; x++ {
			sx := x * sw / tw
			si := sy*src.Stride + sx*4
			di := y*dst.Stride + x*4
			copy(dst.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return dst
}

func blitAlpha(dst *image.RGBA, src *image.RGBA, srcRect image.Rectangle, dx, dy int, alpha uint8) {
	if src == nil || alpha == 0 {
		return
	}
	sb := srcRect.Intersect(src.Bounds())
	if sb.Empty() {
		return
	}
	db := dst.Bounds()
	for y := 0; y < sb.Dy(); y++ {
		ty := dy + y
		if ty < db.Min.Y || ty >= db.Max.Y {
			continue
		}
		for x := 0; x < sb.Dx(); x++ {
			tx := dx + x
			if tx < db.Min.X || tx >= db.Max.X {
				continue
			}
			si := (sb.Min.Y+y)*src.Stride + (sb.Min.X+x)*4
			sa := (uint32(src.Pix[si+3]) * uint32(alpha)) / 255
			if sa == 0 {
				continue
			}
			di := ty*dst.Stride + tx*4
			if sa == 255 {
				dst.Pix[di+0] = src.Pix[si+0]
				dst.Pix[di+1] = src.Pix[si+1]
				dst.Pix[di+2] = src.Pix[si+2]
				dst.Pix[di+3] = 255
				continue
			}
			inv := 255 - sa
			dst.Pix[di+0] = uint8((uint32(src.Pix[si+0])*sa + uint32(dst.Pix[di+0])*inv) / 255)
			dst.Pix[di+1] = uint8((uint32(src.Pix[si+1])*sa + uint32(dst.Pix[di+1])*inv) / 255)
			dst.Pix[di+2] = uint8((uint32(src.Pix[si+2])*sa + uint32(dst.Pix[di+2])*inv) / 255)
			dst.Pix[di+3] = 255
		}
	}
}

func fillRectAlpha(dst *image.RGBA, r rect, c color.RGBA) {
	if c.A == 0 {
		return
	}
	db := dst.Bounds()
	x0 := maxInt(r.x, db.Min.X)
	y0 := maxInt(r.y, db.Min.Y)
	x1 := minInt(r.x+r.w, db.Max.X)
	y1 := minInt(r.y+r.h, db.Max.Y)
	sa := uint32(c.A)
	inv := 255 - sa
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			di := y*dst.Stride + x*4
			if sa == 255 {
				dst.Pix[di+0] = c.R
				dst.Pix[di+1] = c.G
				dst.Pix[di+2] = c.B
				dst.Pix[di+3] = 255
			} else {
				dst.Pix[di+0] = uint8((uint32(c.R)*sa + uint32(dst.Pix[di+0])*inv) / 255)
				dst.Pix[di+1] = uint8((uint32(c.G)*sa + uint32(dst.Pix[di+1])*inv) / 255)
				dst.Pix[di+2] = uint8((uint32(c.B)*sa + uint32(dst.Pix[di+2])*inv) / 255)
				dst.Pix[di+3] = 255
			}
		}
	}
}

func drawBorder(dst *image.RGBA, r rect, c color.RGBA) {
	fillRectAlpha(dst, rect{r.x, r.y, r.w, 2}, c)
	fillRectAlpha(dst, rect{r.x, r.y + r.h - 2, r.w, 2}, c)
	fillRectAlpha(dst, rect{r.x, r.y, 2, r.h}, c)
	fillRectAlpha(dst, rect{r.x + r.w - 2, r.y, 2, r.h}, c)
}

func (s *Session) Compose(dst unsafe.Pointer, n int) (bool, error) {
	need := screenWidth * screenHeight * 4
	if n < need {
		return false, errors.New("tactics: buffer too small")
	}
	if s.ui == uiNone && (s.hasActiveEffects() || s.step == core.StepWait) {
		wasAnim := s.hasActiveEffects()
		s.advanceEffects(time.Now())
		if wasAnim {
			s.dirty = true
		}
	} else {
		s.lastEffectAt = time.Time{}
	}
	if !s.dirty {
		return false, nil
	}
	s.render()
	s.dirty = false
	out := unsafe.Slice((*byte)(dst), need)
	copy(out, s.frame.Pix[:need])
	return true, nil
}

func (s *Session) render() {
	s.textRuns = s.textRuns[:0]
	fillRectAlpha(s.frame, rect{0, 0, screenWidth, screenHeight}, color.RGBA{0, 0, 0, 255})

	switch s.ui {
	case uiTitle:
		s.renderTitle()
	case uiSave, uiLoad:
		s.renderSlots()
	case uiSystem:
		s.renderSystem()
	case uiCGGrid:
		s.renderCGGrid()
	case uiCGView:
		s.renderCGView()
	case uiReplay:
		s.renderReplay()
	case uiMusic:
		s.renderMusic()
	case uiNone:
		s.renderGameplay()
	}
}

func (s *Session) renderTitle() {
	if bg := s.loadImage("png\\title_back.png"); bg != nil {
		blitAlpha(s.frame, bg, bg.Bounds(), 0, 0, 255)
	}
	chip := s.loadImage("dds\\title_chip.dds")
	// Native title_chip slices (normal, hover) for the 6 menu items
	// Order: 初めから, 続きから, ＣＧ観賞, シーン回想, 音楽鑑賞, 終了
	type chipPair struct{ norm, hov image.Rectangle }
	pairs := []chipPair{
		{image.Rect(228, 132, 456, 176), image.Rect(0, 176, 228, 220)}, // 初めから
		{image.Rect(0, 352, 228, 396), image.Rect(228, 352, 456, 396)}, // 続きから
		{image.Rect(228, 0, 456, 44), image.Rect(0, 44, 228, 88)},      // ＣＧ観賞
		{image.Rect(0, 220, 228, 264), image.Rect(228, 220, 456, 264)}, // シーン回想
		{image.Rect(228, 264, 456, 308), image.Rect(0, 308, 228, 352)}, // 音楽鑑賞
		{image.Rect(0, 88, 228, 132), image.Rect(228, 88, 456, 132)},   // 終了
	}
	rects := titleButtonRects()
	if s.uiProfile != uiProfileInraku800 || chip == nil {
		labels := [6]string{"开始游戏", "读取存档", "CG 鉴赏", "场景回想", "音乐鉴赏", "退出游戏"}
		for i, r := range rects {
			bgCol := color.RGBA{22, 18, 30, 200}
			if s.hoverIdx == i {
				bgCol = color.RGBA{72, 46, 84, 225}
			}
			fillRectAlpha(s.frame, r, bgCol)
			s.textRuns = append(s.textRuns, core.TextRun{
				Text:    labels[i],
				X:       int32(r.x + 28),
				Y:       int32(r.y + 30),
				Size:    22,
				Color:   0xFFFFFFFF,
				Outline: 0xEB000000,
				Shadow:  1,
				Bold:    s.hoverIdx == i,
			})
		}
		return
	}
	for i, r := range rects {
		src := pairs[i].norm
		if s.hoverIdx == i {
			src = pairs[i].hov
		}
		blitAlpha(s.frame, chip, src, r.x, r.y, 255)
	}
}

func blitScaledAlpha(dst *image.RGBA, src *image.RGBA, dx, dy, dw, dh int, alpha uint8) {
	if src == nil || alpha == 0 || dw <= 0 || dh <= 0 {
		return
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return
	}
	if dw == sw && dh == sh {
		blitAlpha(dst, src, sb, dx, dy, alpha)
		return
	}
	db := dst.Bounds()
	y0 := maxInt(0, db.Min.Y-dy)
	y1 := minInt(dh, db.Max.Y-dy)
	x0 := maxInt(0, db.Min.X-dx)
	x1 := minInt(dw, db.Max.X-dx)
	for y := y0; y < y1; y++ {
		sy := sb.Min.Y + y*sh/dh
		ty := dy + y
		for x := x0; x < x1; x++ {
			sx := sb.Min.X + x*sw/dw
			si := sy*src.Stride + sx*4
			sa := (uint32(src.Pix[si+3]) * uint32(alpha)) / 255
			if sa == 0 {
				continue
			}
			di := ty*dst.Stride + (dx+x)*4
			if sa == 255 {
				dst.Pix[di+0] = src.Pix[si+0]
				dst.Pix[di+1] = src.Pix[si+1]
				dst.Pix[di+2] = src.Pix[si+2]
				dst.Pix[di+3] = 255
				continue
			}
			inv := 255 - sa
			dst.Pix[di+0] = uint8((uint32(src.Pix[si+0])*sa + uint32(dst.Pix[di+0])*inv) / 255)
			dst.Pix[di+1] = uint8((uint32(src.Pix[si+1])*sa + uint32(dst.Pix[di+1])*inv) / 255)
			dst.Pix[di+2] = uint8((uint32(src.Pix[si+2])*sa + uint32(dst.Pix[di+2])*inv) / 255)
			dst.Pix[di+3] = 255
		}
	}
}

func (s *Session) renderGameplay() {
	camX := int(math.Round(float64(s.camOffsetX)))
	camY := int(math.Round(float64(s.camOffsetY)))

	// 1. Background / CG layer 0 (respects layer 0 X/Y pan, ScaleX/ScaleY zoom, and op=58 camera shake)
	l0, hasColor0 := s.effectiveLayer(0)
	if l0.Image != "" {
		if bg := s.loadImage(l0.Image); bg != nil {
			b := bg.Bounds()
			sx := l0.ScaleX
			sy := l0.ScaleY
			if sx <= 0 {
				sx = 1
			}
			if sy <= 0 {
				sy = 1
			}
			dw := int(math.Round(float64(b.Dx()) * float64(sx)))
			dh := int(math.Round(float64(b.Dy()) * float64(sy)))
			cx := l0.X
			cy := l0.Y
			if cx == 0 && cy == 0 {
				cx, cy = float32(screenWidth)/2, float32(screenHeight)/2
			}
			dx := int(math.Round(float64(cx)-float64(dw)/2.0)) + camX
			dy := int(math.Round(float64(cy)-float64(dh)/2.0)) + camY
			alpha := l0.A
			if !hasColor0 && alpha == 0 {
				alpha = 255
			}
			blitScaledAlpha(s.frame, bg, dx, dy, dw, dh, alpha)
		}
	}

	// 2. Character sprite layers 13..18 sorted by ZOrder (descending z = behind in Tactics)
	type drawItem struct {
		idx int
		l   layerObj
	}
	var sprites []drawItem
	for i := 13; i <= 18; i++ {
		l, _ := s.effectiveLayer(i)
		if l.Visible && l.SpriteID >= 0 && l.SpriteID < len(s.spriteTable) && l.A > 0 {
			sprites = append(sprites, drawItem{idx: i, l: l})
		}
	}
	sort.SliceStable(sprites, func(a, b int) bool {
		return sprites[a].l.ZOrder > sprites[b].l.ZOrder
	})
	for _, it := range sprites {
		l := it.l
		reg := s.spriteTable[l.SpriteID]
		img := s.loadImage(reg.Path)
		if img == nil {
			continue
		}
		b := img.Bounds()
		sx := l.ScaleX
		sy := l.ScaleY
		if sx <= 0 {
			sx = 1
		}
		if sy <= 0 {
			sy = 1
		}
		dw := int(math.Round(float64(b.Dx()) * float64(sx)))
		dh := int(math.Round(float64(b.Dy()) * float64(sy)))
		px := int(math.Round(float64(l.X)-float64(reg.PivotX)*float64(sx))) + camX
		py := int(math.Round(float64(l.Y)-float64(reg.PivotY)*float64(sy))) + camY
		blitScaledAlpha(s.frame, img, px, py, dw, dh, l.A)
	}

	// 3. Fullscreen fade/flash overlays (layers 2, 12, 19)
	for _, id := range []int{2, 12, 19} {
		l, _ := s.effectiveLayer(id)
		if l.SolidFill && l.Visible && l.A > 0 {
			fillRectAlpha(s.frame, rect{0, 0, screenWidth, screenHeight}, color.RGBA{l.R, l.G, l.B, l.A})
		}
	}

	// 4. Native choices (dds\mes_choice.dds)
	if s.step == core.StepAwaitChoice && len(s.choices) > 0 && s.showMessageFrame {
		choiceImg := s.loadImage("dds\\mes_choice.dds")
		for i, r := range choiceRects(len(s.choices)) {
			if choiceImg != nil {
				blitAlpha(s.frame, choiceImg, image.Rect(0, 0, 512, 48), r.x, r.y, 240)
			} else {
				fillRectAlpha(s.frame, r, color.RGBA{26, 28, 38, 230})
				drawBorder(s.frame, r, color.RGBA{180, 185, 205, 255})
			}
			s.addCenteredText(s.choices[i].Text, r, 22, 0xFFFFFFFF, false)
		}
	}

	// 5. Native message frame (BeginNovel.bin y=406, UIWindow.bin + mes_chip.mesh q[3] & q[4])
	if s.showMessageFrame && s.msgVisible && !s.hideMsgBox && (s.curText != "" || s.curSpeaker != "") {
		// Translucent dark interior strictly inside the dialogue box border, driven by userCfg.MsgOpacity (0..10).
		boxAlpha := uint8(clampInt(s.userCfg.MsgOpacity*255/10, 0, 255))
		fillRectAlpha(s.frame, rect{40, 445, 712, 128}, color.RGBA{23, 16, 22, boxAlpha})
		if chip := s.loadImage("dds\\mes_chip.dds"); chip != nil {
			// q[3]: 512x184 at (0, 406) -> left frame + ornate speaker nameplate
			blitAlpha(s.frame, chip, image.Rect(0, 24, 512, 208), 0, 406, 255)
			// q[4]: 288x184 at (512, 406) -> right frame + 5 native side icons
			blitAlpha(s.frame, chip, image.Rect(0, 208, 288, 392), 512, 406, 255)

			// Active / hover highlights for the 5 native UIWindow.bin right-side icons
			if s.isHoveredRect(rect{754, 438, 42, 24}) {
				blitAlpha(s.frame, chip, image.Rect(305, 208, 322, 227), 763, 441, 255) // × Hide hover
			}
			if s.isHoveredRect(rect{754, 462, 42, 26}) {
				blitAlpha(s.frame, chip, image.Rect(367, 208, 395, 233), 764, 464, 255) // ♪ Voice hover
			}
			if s.autoMode {
				blitAlpha(s.frame, chip, image.Rect(56, 0, 84, 24), 764, 489, 255) // ▶ Auto active
			} else if s.isHoveredRect(rect{754, 488, 42, 24}) {
				blitAlpha(s.frame, chip, image.Rect(28, 0, 56, 24), 764, 489, 255) // ▶ Auto hover
			}
			if s.skipMode {
				blitAlpha(s.frame, chip, image.Rect(56, 392, 84, 415), 764, 513, 255) // ▶| Skip active
			} else if s.isHoveredRect(rect{754, 512, 42, 24}) {
				blitAlpha(s.frame, chip, image.Rect(28, 392, 56, 415), 764, 513, 255) // ▶| Skip hover
			}
			if s.isHoveredRect(rect{754, 536, 42, 32}) {
				blitAlpha(s.frame, chip, image.Rect(451, 208, 479, 232), 764, 536, 255) // ■ System hover
			}
		}
		if s.curSpeaker != "" {
			// Center speaker cleanly inside the exact native speaker interior (x=40..168, y=410..438)
			s.addCenteredText(s.curSpeaker, rect{x: 40, y: 410, w: 128, h: 28}, 19, 0xFFFFE6A8, true)
		}
		// Wrap dialogue text inside the native dialogue box (UIWindow.bin starts at x=40, y=406+46=452)
		lines := wrapText(s.curText, 28)
		if len(lines) > 4 {
			lines = lines[:4]
		}
		for i, line := range lines {
			s.textRuns = append(s.textRuns, core.TextRun{
				Text:    line,
				X:       52,
				Y:       int32(474 + i*31),
				Size:    22,
				Color:   0xFFF7F7FA,
				Outline: 0xFF121018,
				Width:   692,
			})
		}
	}
}

func (s *Session) renderSlots() {
	bgName := "png\\sav_save_base.png"
	if s.ui == uiLoad {
		bgName = "png\\sav_load_base.png"
	}
	if bg := s.loadImage(bgName); bg != nil {
		blitAlpha(s.frame, bg, bg.Bounds(), 0, 0, 255)
	}

	// Read slot details for preview thumbnail and 20 native rows (SaveDialog.bin: y = 50 + row*25)
	var previewBG string
	if s.ui == uiSave && s.layers[0].Image != "" {
		previewBG = s.layers[0].Image
	}
	for i := 0; i < slotsPerPage; i++ {
		idx := s.slotPage*slotsPerPage + i
		r := rect{x: 198, y: 50 + i*25, w: 556, h: 24}
		if s.slotHover == idx {
			fillRectAlpha(s.frame, r, color.RGBA{72, 66, 108, 130})
		} else if i%2 == 1 {
			fillRectAlpha(s.frame, r, color.RGBA{255, 255, 255, 12})
		}
		var sd saveData
		exists := false
		if b, err := os.ReadFile(s.savePath(uint32(idx))); err == nil && json.Unmarshal(b, &sd) == nil {
			exists = true
			if (s.slotHover == idx || previewBG == "") && sd.Layers[0].Image != "" {
				previewBG = sd.Layers[0].Image
			}
		}
		label := fmt.Sprintf("No:%03d   --/--  --:--", idx+1)
		col := uint32(0xFF9EA6BC)
		if exists {
			sum := sd.Summary
			if len([]rune(sum)) > 20 {
				sum = string([]rune(sum)[:20]) + "…"
			}
			label = fmt.Sprintf("No:%03d   %s   %s", idx+1, sd.SavedAt, sum)
			col = 0xFFFFFFFF
		}
		s.textRuns = append(s.textRuns, core.TextRun{
			Text:    label,
			X:       int32(r.x + 12),
			Y:       int32(r.y + 18),
			Size:    17,
			Color:   col,
			Outline: 0xFF101018,
			Width:   int32(r.w - 20),
		})
	}

	// Top-left native screenshot preview inside sav_save_base ornate frame (x=23..148, y=25..119)
	if previewBG != "" {
		if th := s.loadThumb(previewBG, 126, 95); th != nil {
			blitAlpha(s.frame, th, th.Bounds(), 23, 25, 255)
		}
	}

	// Native sav_chip.dds elements (exact SaveDialog.bin positions + sav_chip.mesh quads)
	if chip := s.loadImage("dds\\sav_chip.dds"); chip != nil {
		// Page badge page-1..page-5 at (673, 25)
		pageRects := [5]image.Rectangle{
			image.Rect(228, 48, 288, 72), // q[9] page-1
			image.Rect(288, 48, 348, 72), // q[10] page-2
			image.Rect(348, 48, 408, 72), // q[11] page-3
			image.Rect(408, 48, 468, 72), // q[12] page-4
			image.Rect(0, 72, 60, 96),    // q[13] page-5
		}
		blitAlpha(s.frame, chip, pageRects[s.slotPage%5], 673, 25, 255)
		// Bottom buttons: 前ページ(7,576), 次ページ(129,576), 戻る(317,576)
		blitAlpha(s.frame, chip, image.Rect(114, 0, 228, 24), 7, 576, 255)     // q[1] 前ページ
		blitAlpha(s.frame, chip, image.Rect(0, 48, 114, 72), 129, 576, 255)    // q[7] 次ページ
		blitAlpha(s.frame, chip, image.Rect(0, 24, 144, 48), 317, 576, 255)    // q[4] 戻る
	}
}

func (s *Session) renderCGGrid() {
	page := s.cgPage % 4
	bgName := fmt.Sprintf("png\\CGModeBG_%03d.png", page)
	if bg := s.loadImage(bgName); bg != nil {
		blitAlpha(s.frame, bg, bg.Bounds(), 0, 0, 255)
	}
	// Native CGThum_000_00<page>.dds (bright) & CGThum_001_00<page>.dds (dim) 4x5 atlas of 124x94 thumbnails
	brightAtlas := s.loadImage(fmt.Sprintf("dds\\CGThum_000_%03d.dds", page))
	dimAtlas := s.loadImage(fmt.Sprintf("dds\\CGThum_001_%03d.dds", page))
	const perPage = 20
	for i := 0; i < perPage; i++ {
		idx := page*perPage + i
		if idx >= len(s.cgGroups) {
			break
		}
		col, row := i%5, i/5
		dx, dy := 52+col*143, 52+row*118
		atlas := brightAtlas
		if s.hoverIdx >= 0 && s.hoverIdx != i && dimAtlas != nil {
			atlas = dimAtlas
		}
		if atlas != nil {
			ac, ar := i%4, i/4
			src := image.Rect(ac*124, ar*94, (ac+1)*124, (ar+1)*94)
			blitAlpha(s.frame, atlas, src, dx, dy, 255)
		} else if th := s.loadThumb(s.cgGroups[idx].variants[0], 124, 94); th != nil {
			blitAlpha(s.frame, th, th.Bounds(), dx, dy, 255)
		}
	}
	// Native CGModeComn_000.dds bottom buttons: 前ページ(5,575), 次ページ(127,575), 戻る(315,575)
	if comn := s.loadImage("dds\\CGModeComn_000.dds"); comn != nil {
		blitAlpha(s.frame, comn, image.Rect(0, 0, 118, 25), 5, 575, 255)
		blitAlpha(s.frame, comn, image.Rect(0, 25, 118, 50), 127, 575, 255)
		blitAlpha(s.frame, comn, image.Rect(0, 50, 148, 75), 315, 575, 255)
	}
}

func (s *Session) renderCGView() {
	if s.cgGroupIdx < 0 || s.cgGroupIdx >= len(s.cgGroups) {
		return
	}
	g := s.cgGroups[s.cgGroupIdx]
	if s.cgVarIdx < 0 || s.cgVarIdx >= len(g.variants) {
		return
	}
	if img := s.loadImage(g.variants[s.cgVarIdx]); img != nil {
		b := img.Bounds()
		blitAlpha(s.frame, img, b, (screenWidth-b.Dx())/2, (screenHeight-b.Dy())/2, 255)
	}
}

func (s *Session) renderReplay() {
	page := s.replayPage % 3
	bgName := fmt.Sprintf("png\\RecModeBG_%03d.png", page)
	if bg := s.loadImage(bgName); bg != nil {
		blitAlpha(s.frame, bg, bg.Bounds(), 0, 0, 255)
	}
	// Native RecThum_000_00<page>.dds (bright) & RecThum_001_00<page>.dds (dim) 4x5 atlas of 124x94 thumbnails
	brightAtlas := s.loadImage(fmt.Sprintf("dds\\RecThum_000_%03d.dds", page))
	dimAtlas := s.loadImage(fmt.Sprintf("dds\\RecThum_001_%03d.dds", page))
	const perPage = 20
	for i := 0; i < perPage; i++ {
		idx := page*perPage + i
		if idx >= len(s.replays) {
			break
		}
		col, row := i%5, i/5
		dx, dy := 52+col*143, 52+row*118
		atlas := brightAtlas
		if s.hoverIdx >= 0 && s.hoverIdx != i && dimAtlas != nil {
			atlas = dimAtlas
		}
		if atlas != nil {
			ac, ar := i%4, i/4
			src := image.Rect(ac*124, ar*94, (ac+1)*124, (ar+1)*94)
			blitAlpha(s.frame, atlas, src, dx, dy, 255)
		} else if s.replays[idx].thumb != "" {
			if th := s.loadThumb(s.replays[idx].thumb, 124, 94); th != nil {
				blitAlpha(s.frame, th, th.Bounds(), dx, dy, 255)
			}
		}
	}
	// Native CGModeComn_000.dds bottom buttons: 前ページ(5,575), 次ページ(127,575), 戻る(315,575)
	if comn := s.loadImage("dds\\CGModeComn_000.dds"); comn != nil {
		blitAlpha(s.frame, comn, image.Rect(0, 0, 118, 25), 5, 575, 255)
		blitAlpha(s.frame, comn, image.Rect(0, 25, 118, 50), 127, 575, 255)
		blitAlpha(s.frame, comn, image.Rect(0, 50, 148, 75), 315, 575, 255)
	}
}

func (s *Session) renderMusic() {
	if bg := s.loadImage("png\\BG_BGM.png"); bg != nil {
		blitAlpha(s.frame, bg, bg.Bounds(), 0, 0, 255)
	}
	// Native MusicMenu.bin layout using dds\BGMParts_000.dds (exact BGMParts_000.mesh quads)
	if parts := s.loadImage("dds\\BGMParts_000.dds"); parts != nil {
		for i := 0; i < len(s.bgmNames) && i < 12; i++ {
			sx := 0
			if s.musicPlayingIdx == i {
				sx = 177 // gold active track graphic
			}
			src := image.Rect(sx, i*41, sx+177, (i+1)*41)
			blitAlpha(s.frame, parts, src, 534, 42+i*44, 255)
		}
		// 停止 button at (54, 468, 107x70)
		stopSrc := image.Rect(354, 0, 461, 70)
		if s.musicPlayingIdx < 0 {
			stopSrc = image.Rect(354, 70, 461, 140)
		}
		blitAlpha(s.frame, parts, stopSrc, 54, 468, 255)
		// 戻る button at (318, 576, 143x24)
		blitAlpha(s.frame, parts, image.Rect(354, 164, 497, 188), 318, 576, 255)
	}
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
	s.textRuns = append(s.textRuns, core.TextRun{
		Text:    text,
		X:       int32(tx),
		Y:       int32(ty),
		Size:    size,
		Color:   clr,
		Outline: 0xCC000000,
		Shadow:  1,
		Width:   int32(r.w - 12),
		Bold:    bold,
	})
}

func choiceRects(count int) []rect {
	out := make([]rect, count)
	totalH := count*58 - 10
	startY := (380 - totalH) / 2
	if startY < 48 {
		startY = 48
	}
	for i := 0; i < count; i++ {
		out[i] = rect{x: 144, y: startY + i*58, w: 512, h: 48}
	}
	return out
}

func wrapText(text string, maxUnits int) []string {
	if text == "" {
		return nil
	}
	var lines []string
	var cur []rune
	units := 0
	for _, r := range text {
		if r == '\n' {
			lines = append(lines, string(cur))
			cur = cur[:0]
			units = 0
			continue
		}
		w := 2
		if r < 128 {
			w = 1
		}
		if units+w > maxUnits*2 && len(cur) > 0 {
			lines = append(lines, string(cur))
			cur = cur[:0]
			units = 0
		}
		cur = append(cur, r)
		units += w
	}
	if len(cur) > 0 {
		lines = append(lines, string(cur))
	}
	return lines
}

// =========================================================================
// Save / Load & Global / Read Persistence (<gameDir>/savedata/)
// =========================================================================

func (s *Session) readSetPath() string {
	if s.dir == "" {
		return ""
	}
	return filepath.Join(s.dir, "savedata", "tactics_read.json")
}

func (s *Session) loadReadSet() {
	s.readSet = make(map[string]bool)
	s.readDirty = false
	p := s.readSetPath()
	if p == "" {
		return
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var keys []string
	if json.Unmarshal(raw, &keys) == nil {
		for _, k := range keys {
			s.readSet[k] = true
		}
	}
}

func (s *Session) flushReadSet() {
	if !s.readDirty {
		return
	}
	p := s.readSetPath()
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	keys := make([]string, 0, len(s.readSet))
	for k := range s.readSet {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if raw, err := json.Marshal(keys); err == nil {
		_ = os.WriteFile(p, raw, 0o644)
		s.readDirty = false
	}
}

func (s *Session) globalStatePath() string {
	if s.dir == "" {
		return ""
	}
	return filepath.Join(s.dir, "savedata", "tactics_global.json")
}

func (s *Session) loadGlobalState() {
	p := s.globalStatePath()
	if p == "" {
		return
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var gp globalPersist
	if json.Unmarshal(raw, &gp) != nil {
		return
	}
	if gp.GlobalFlags != nil {
		s.globalFlags = gp.GlobalFlags
	}
	if gp.GlobalVars != nil {
		s.globalVars = gp.GlobalVars
	}
	if gp.CGFlags != nil {
		s.cgFlags = gp.CGFlags
	}
	s.globalDirty = false
}

func (s *Session) flushGlobalState() {
	if !s.globalDirty {
		return
	}
	p := s.globalStatePath()
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	gp := globalPersist{
		GlobalFlags: s.globalFlags,
		GlobalVars:  s.globalVars,
		CGFlags:     s.cgFlags,
	}
	if raw, err := json.MarshalIndent(gp, "", "  "); err == nil {
		_ = os.WriteFile(p, raw, 0o644)
		s.globalDirty = false
	}
}

func (s *Session) savePath(slot uint32) string {
	return filepath.Join(s.dir, "savedata", fmt.Sprintf("tactics_slot_%02d.json", slot))
}

func formatChapterTitle(frames []scriptFrame) string {
	if len(frames) == 0 {
		return ""
	}
	script := filepath.Base(strings.ReplaceAll(frames[len(frames)-1].Script, "\\", "/"))
	stem := strings.TrimSuffix(script, filepath.Ext(script))
	if strings.HasPrefix(stem, "Rec_") {
		return "回想 " + strings.TrimPrefix(stem, "Rec_")
	}
	if stem != "" {
		return "本篇 " + stem
	}
	return script
}

func (s *Session) Slots() []core.Slot {
	out := make([]core.Slot, slotCount)
	for i := 0; i < slotCount; i++ {
		out[i] = core.Slot{Index: uint32(i)}
		b, err := os.ReadFile(s.savePath(uint32(i)))
		if err != nil {
			continue
		}
		var sd saveData
		if json.Unmarshal(b, &sd) == nil {
			out[i].Exists = true
			out[i].SavedAt = sd.SavedAt
			out[i].Summary = sd.Summary
			title := strings.TrimSpace(sd.Chapter)
			if title == "" {
				title = formatChapterTitle(sd.Frames)
			}
			out[i].Title = title
		}
	}
	return out
}

func (s *Session) Save(slot uint32, title string) error {
	if len(s.frames) == 0 {
		return errors.New("tactics: no active game session to save")
	}
	dir := filepath.Join(s.dir, "savedata")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	chapter := formatChapterTitle(s.frames)
	// Ignore Flutter's generic default placeholder "存档" so real dialogue summary is preserved.
	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "存档" {
		cleanTitle = ""
	}
	summary := cleanTitle
	if summary == "" {
		if s.curSpeaker != "" && s.curText != "" {
			summary = s.curSpeaker + "：" + s.curText
		} else if s.curText != "" {
			summary = s.curText
		} else {
			summary = chapter
		}
	}
	activeSECopy := make(map[uint32]savedSE, len(s.activeSE))
	for k, v := range s.activeSE {
		activeSECopy[k] = v
	}
	framesCopy := make([]scriptFrame, len(s.frames))
	for i, fr := range s.frames {
		cp := scriptFrame{Script: fr.Script, PC: fr.PC}
		if len(fr.CallSt) > 0 {
			cp.CallSt = append([]int(nil), fr.CallSt...)
		}
		framesCopy[i] = cp
	}
	sd := saveData{
		SavedAt:      time.Now().Format("01/02 15:04"),
		Chapter:      chapter,
		Summary:      summary,
		Frames:       framesCopy,
		LocalFlags:   s.localFlags,
		LocalVars:    s.localVars,
		GlobalFlags:  s.globalFlags,
		GlobalVars:   s.globalVars,
		CGFlags:      s.cgFlags,
		Layers:       s.layers,
		VoicePrefix:  s.voicePrefix,
		VoiceExt:     s.voiceExt,
		Bgm:          s.bgm,
		BgmVol:       s.bgmVol,
		LastVoice:    s.lastVoice,
		LastVoiceRel: s.lastVoiceRel,
		ActiveSE:     activeSECopy,
		Speaker:      s.curSpeaker,
		Text:         s.curText,
		MsgVisible:   s.msgVisible,
		Choices:      s.choices,
	}
	raw, err := json.MarshalIndent(sd, "", "  ")
	if err != nil {
		return err
	}
	s.flushReadSet()
	s.flushGlobalState()
	return os.WriteFile(s.savePath(slot), raw, 0o644)
}

func (s *Session) Load(slot uint32) (core.Step, error) {
	raw, err := os.ReadFile(s.savePath(slot))
	if err != nil {
		return s.step, err
	}
	var sd saveData
	if err := json.Unmarshal(raw, &sd); err != nil {
		return s.step, err
	}
	s.ui = uiNone
	s.uiPrev = uiNone
	s.inReplay = false
	s.frames = sd.Frames
	if sd.LocalFlags != nil {
		s.localFlags = sd.LocalFlags
	} else {
		s.localFlags = make(map[int]bool)
	}
	if sd.LocalVars != nil {
		s.localVars = sd.LocalVars
	} else {
		s.localVars = make(map[int]int32)
	}
	for k, v := range sd.GlobalFlags {
		s.globalFlags[k] = v
	}
	for k, v := range sd.GlobalVars {
		s.globalVars[k] = v
	}
	for k, v := range sd.CGFlags {
		s.cgFlags[k] = v
	}
	s.layers = sd.Layers
	s.clearAllEffects()
	s.voicePrefix = sd.VoicePrefix
	s.voiceExt = sd.VoiceExt
	s.lastVoice = sd.LastVoice
	s.lastVoiceRel = sd.LastVoiceRel
	s.curSpeaker = sd.Speaker
	s.curText = sd.Text
	s.msgVisible = sd.MsgVisible
	s.hideMsgBox = false
	s.choices = sd.Choices
	s.stopAudioAll()
	if sd.BgmVol > 0 && sd.BgmVol <= 1.0 {
		s.bgmVol = sd.BgmVol
	} else {
		s.bgmVol = 0.75
	}
	if sd.Bgm != "" {
		s.playBGM(sd.Bgm)
	}
	if len(sd.ActiveSE) > 0 {
		chs := make([]uint32, 0, len(sd.ActiveSE))
		for ch := range sd.ActiveSE {
			chs = append(chs, ch)
		}
		sort.Slice(chs, func(i, j int) bool { return chs[i] < chs[j] })
		for _, ch := range chs {
			se := sd.ActiveSE[ch]
			s.playSEName(ch, se.Name, se.Vol, true, se.Loop)
		}
	}
	if sd.LastVoiceRel != "" {
		s.playVoicePath(sd.LastVoiceRel)
	} else if sd.LastVoice != "" && core.FileExists(sd.LastVoice) {
		s.audioQueue = append(s.audioQueue, core.AudioEvent{
			Kind:    audioKindVoice,
			Path:    sd.LastVoice,
			Volume:  s.effectiveVoiceVol(1.0),
			Channel: audioChVoice,
			Group:   audioNoTarget,
		})
	}
	if len(s.choices) > 0 {
		s.step = core.StepAwaitChoice
	} else {
		s.step = core.StepAwaitInput
	}
	s.dirty = true
	return s.step, nil
}

// =========================================================================
// core.Engine metadata, state, audio, CG gallery hooks
// =========================================================================

func (s *Session) Scenes() []core.Scene {
	out := make([]core.Scene, 0, 1+len(s.replays))
	out = append(out, core.Scene{ID: 0, Name: "title", Title: "开始游戏", Unlocked: true})
	for i, r := range s.replays {
		out = append(out, core.Scene{
			ID:       uint32(i + 1),
			Name:     r.script,
			Title:    r.title,
			Index:    uint32(i),
			Unlocked: true,
		})
	}
	return out
}

func (s *Session) AssetSize(path string) int {
	if s.resArc != nil && s.resArc.Has(path) {
		if b, err := s.resArc.Read(path); err == nil {
			return len(b)
		}
	}
	return 0
}

func (s *Session) ReadAsset(path string, dst unsafe.Pointer, n int) int {
	if s.resArc == nil {
		return 0
	}
	b, err := s.resArc.Read(path)
	if err != nil || len(b) == 0 {
		return 0
	}
	if n < len(b) {
		b = b[:n]
	}
	out := unsafe.Slice((*byte)(dst), len(b))
	copy(out, b)
	return len(b)
}

func (s *Session) Audio() []core.AudioEvent {
	out := s.audioQueue
	s.audioQueue = nil
	return out
}

func (s *Session) Text() core.TextState {
	if s.ui != uiNone || s.hideMsgBox {
		return core.TextState{}
	}
	var awaiting uint32
	if s.step == core.StepAwaitInput {
		awaiting = 1
	}
	return core.TextState{
		Speaker:  s.curSpeaker,
		Text:     s.curText,
		Awaiting: awaiting,
	}
}

func (s *Session) Choices() []core.Choice {
	if s.ui != uiNone || s.showMessageFrame {
		return nil
	}
	out := make([]core.Choice, len(s.choices))
	for i, c := range s.choices {
		out[i] = core.Choice{Name: c.Text, Value: int32(i)}
	}
	return out
}

func (s *Session) State() core.State {
	engineWin := s.ui != uiNone || s.showMessageFrame
	var pc uint32
	if len(s.frames) > 0 {
		pc = uint32(s.frames[len(s.frames)-1].PC)
	}
	return core.State{
		Bgm:                  s.bgm,
		PC:                   pc,
		WaitMs:               s.waitMs,
		Animating:            s.ui == uiNone && s.hasActiveEffects(),
		MessageWindowVisible: s.ui == uiNone && s.msgVisible && !s.hideMsgBox,
		EngineMessageWindow:  engineWin,
		ReplayActive:         s.inReplay,
		HostRequest:          s.hostReq,
		HostRequestSerial:    s.hostReqSerial,
		MessageUnread:        s.messageUnread,
		CeaseSkip:            true,
		SkipUnread:           s.userCfg.SkipAll,
		AutoWait:             s.autoWaitValue(),
	}
}

func (s *Session) CurrentStep() core.Step   { return s.step }
func (s *Session) TextRuns() []core.TextRun { return s.textRuns }
func (s *Session) SetOption(key uint32, value bool) {
	switch key {
	case optShowMessageFrame:
		s.showMessageFrame = value
		s.dirty = true
	case optSkipOverlay:
		s.skipMode = value
		s.dirty = true
	case optAutoMode:
		s.autoMode = value
		s.dirty = true
	}
}
func (s *Session) TextList() []core.TextUnit {
	if len(s.backlog) == 0 {
		return nil
	}
	out := make([]core.TextUnit, len(s.backlog))
	copy(out, s.backlog)
	return out
}
func (s *Session) LastError() string { return s.lastErr }

func (s *Session) CgGroups() []core.CgGroup {
	out := make([]core.CgGroup, len(s.cgGroups))
	for i, g := range s.cgGroups {
		vars := make([][]string, len(g.variants))
		for j, v := range g.variants {
			vars[j] = []string{v}
		}
		out[i] = core.CgGroup{Name: g.name, Variants: vars}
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
	w, h := b.Dx(), b.Dy()
	// Pre-swap R/B to compensate for capi.go:892 unconditional swapRB on ComposeImages.
	pix := make([]byte, w*h*4)
	for i := 0; i < len(pix); i += 4 {
		pix[i+0] = img.Pix[i+2]
		pix[i+1] = img.Pix[i+1]
		pix[i+2] = img.Pix[i+0]
		pix[i+3] = img.Pix[i+3]
	}
	return core.Frame{Width: w, Height: h, Pixels: pix}, true
}

func (s *Session) SetPreview(_ core.Frame) {}
func (s *Session) SelectFrame(name string) (core.Frame, bool) {
	return s.ComposeImages([]string{name})
}
func (s *Session) CgUnlockedByName(_ string) bool        { return true }
func (s *Session) SceneUnlocked(_ int) bool              { return true }

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

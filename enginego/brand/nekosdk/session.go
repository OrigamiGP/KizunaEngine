package nekosdk

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unsafe"

	"kizuna/enginego/core"
)

const (
	defaultWidth  = 1280
	defaultHeight = 720
	slotPages     = 5
	slotsPerPage  = 20
	slotCount     = slotPages * slotsPerPage
)

type uiMode int

const (
	uiNone uiMode = iota
	uiTitle
	uiStartMenu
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

type spriteObj struct {
	Path    string `json:"path"`
	Anchor  int    `json:"anchor"` // 0=center, 1=center char, 2=left char, 3=right char
	X       int    `json:"x"`
	Y       int    `json:"y"`
	ScaleX  int    `json:"sx"` // permille (1000 = 1.0)
	ScaleY  int    `json:"sy"`
	Alpha   int    `json:"alpha"` // 0..256
	Visible bool   `json:"visible"`
}

type saveData struct {
	SavedAt    string            `json:"saved_at"`
	Summary    string            `json:"summary"`
	FlowScript string            `json:"flow_script"`
	FlowNodeID int32             `json:"flow_node_id"`
	ScrScript  string            `json:"scr_script"`
	ScrNodeID  int32             `json:"scr_node_id"`
	LastChoice int               `json:"last_choice"`
	LocalVars  map[string]int32  `json:"local_vars,omitempty"`
	Sprites    map[int]spriteObj `json:"sprites"`
	BgmRel     string            `json:"bgm_rel"`
	LastVoice  string            `json:"last_voice"`
	Speaker    string            `json:"speaker"`
	Text       string            `json:"text"`
	MsgVisible bool              `json:"msg_visible"`
	Choices    []string          `json:"choices,omitempty"`
	ChoiceImg  string            `json:"choice_img,omitempty"`
}

// Chinese labels for the 13 choice graphics in 隣人に壊されていく俺の妻.
var choiceTranslations = map[string][2]string{
	"obj/n001_000.bmp": {"喝", "不喝"},
	"obj/n001_001.bmp": {"让我抱你", "帮我口交"},
	"obj/n001_002.bmp": {"难得的机会", "太麻烦了"},
	"obj/n001_003.bmp": {"为什么会变成这样", "到底是怎么做的"},
	"obj/n001_004.bmp": {"买点甜点带回去", "放心不下早点回去"},
	"obj/n001_005.bmp": {"先打个电话", "直接回家"},
	"obj/n001_006.bmp": {"算了放弃吧", "强硬一点"},
	"obj/n001_007.bmp": {"直接冲进去", "先打个电话"},
	"obj/n001_008.bmp": {"选择相信她", "还是无法消除不安"},
	"obj/n001_009.bmp": {"让她去", "不让她去"},
	"obj/n001_010.bmp": {"现在立刻去救她", "先冷静下来"},
	"obj/n001_011.bmp": {"射在口中", "射在脸上"},
	"obj/n001_012.bmp": {"射在里面", "射在外面"},
}

type Session struct {
	dir      string
	cacheDir string
	store    *AssetStore
	cfg      gameConfig

	width  int
	height int

	scriptCache map[string]*AdvScript
	cgGroups    []cgGroupEntry
	replays     []replayEntry
	bgmList     []string
	hasExFlow   bool
	hasExFlow2  bool

	// VM state
	flowScript string
	flowNodeID int32
	scrScript  string
	scrNodeID  int32
	lastChoice int
	localVars  map[string]int32
	globalVars map[string]int32
	inReplay   bool
	step       core.Step

	// Stage state
	pendingSprites map[int]spriteObj
	activeSprites  map[int]spriteObj
	pendingDirty   bool

	// Rendering caches
	imgCache   map[string]*image.RGBA
	thumbCache map[string]*image.RGBA
	frame      *image.RGBA
	dirty      bool
	textRuns   []core.TextRun

	// Dialogue & choice state
	curSpeaker       string
	curText          string
	msgVisible       bool
	hideMsgBox       bool
	showMessageFrame bool
	choices          []string
	choiceImg        string

	// Audio state
	bgm          string
	bgmRel       string
	lastVoice    string
	audioQueue   []core.AudioEvent
	audioMatPath map[string]string

	// Native UI state
	ui              uiMode
	uiPrev          uiMode
	slotPage        int
	slotHover       int
	cgPage          int
	cgGroupIdx      int
	cgVarIdx        int
	replayPage      int
	musicPlayingIdx int
	hoverIdx        int
	hostReq         string
	hostReqSerial   uint32
	lastErr         string
}

func New() *Session {
	return &Session{
		width:            defaultWidth,
		height:           defaultHeight,
		scriptCache:      make(map[string]*AdvScript),
		localVars:        make(map[string]int32),
		globalVars:       make(map[string]int32),
		pendingSprites:   make(map[int]spriteObj),
		activeSprites:    make(map[int]spriteObj),
		imgCache:         make(map[string]*image.RGBA),
		thumbCache:       make(map[string]*image.RGBA),
		audioMatPath:     make(map[string]string),
		frame:            image.NewRGBA(image.Rect(0, 0, defaultWidth, defaultHeight)),
		dirty:            true,
		showMessageFrame: true,
		slotHover:        -1,
		musicPlayingIdx:  -1,
		hoverIdx:         -1,
	}
}

// ComposeWritesBGRA tells capi.go that our Compose writes RGBA directly so capi does NOT swap R/B.
func (s *Session) ComposeWritesBGRA() bool { return true }

func (s *Session) Open(dir string) (core.Info, error) {
	return s.OpenExtras(dir, nil, "")
}

func (s *Session) OpenExtras(dir string, _ []string, cacheDir string) (core.Info, error) {
	s.dir = dir
	if cacheDir == "" {
		cacheDir = filepath.Join(dir, ".kizuna_cache")
	}
	s.cacheDir = cacheDir

	st, err := OpenAssetStore(dir)
	if err != nil {
		s.lastErr = err.Error()
		return core.Info{}, err
	}
	s.store = st

	if raw, err := st.Read("cfg/init.ini"); err == nil {
		s.cfg = parseInitINI(raw)
	} else {
		s.cfg = parseInitINI(nil)
	}
	if s.cfg.Width > 0 && s.cfg.Height > 0 {
		s.width = s.cfg.Width
		s.height = s.cfg.Height
		s.frame = image.NewRGBA(image.Rect(0, 0, s.width, s.height))
	}

	s.hasExFlow = s.cfg.ExFlow != "" && st.Has(s.cfg.ExFlow)
	s.hasExFlow2 = s.cfg.ExFlow2 != "" && st.Has(s.cfg.ExFlow2)

	// Load CG gallery (base + DLC1 + DLC3)
	s.cgGroups = nil
	for _, p := range []string{"cfg/cg_view.ini", "sys_1/cfg/cg_view.ini", "sys_3/cfg/cg_view.ini"} {
		if raw, err := st.Read(p); err == nil {
			s.cgGroups = append(s.cgGroups, parseCGViewINI(raw)...)
		}
	}

	// Load Recollection scenes (base + DLC1 + DLC3)
	s.replays = nil
	replaySources := []struct{ path, cat string }{
		{"cfg/play_view.ini", "本篇回想"},
		{"sys_1/cfg/play_view.ini", "金森特典"},
		{"sys_3/cfg/play_view.ini", "夫妻后日谈"},
	}
	for _, rs := range replaySources {
		if raw, err := st.Read(rs.path); err == nil {
			s.replays = append(s.replays, parsePlayViewINI(raw, rs.cat)...)
		}
	}

	// Load BGM list
	if raw, err := st.Read("cfg/sound_view.ini"); err == nil {
		s.bgmList = parseSoundViewINI(raw)
	}

	s.enterTitle()
	return s.Info(), nil
}

func (s *Session) Close() error {
	if s.store != nil {
		_ = s.store.Close()
		s.store = nil
	}
	return nil
}

func (s *Session) Info() core.Info {
	title := s.cfg.AppName
	if title == "" {
		title = filepath.Base(s.dir)
	}
	return core.Info{
		Width:      s.width,
		Height:     s.height,
		Title:      title,
		Version:    "NekoSDK",
		SceneCount: len(s.replays),
		EntryCount: 1 + len(s.replays),
	}
}

func (s *Session) enterTitle() {
	s.ui = uiTitle
	s.uiPrev = uiTitle
	s.inReplay = false
	s.flowScript = ""
	s.scrScript = ""
	s.choices = nil
	s.curSpeaker = ""
	s.curText = ""
	s.msgVisible = false
	s.hideMsgBox = false
	s.step = core.StepAwaitTitle
	s.stopAudioAll()
	if s.cfg.TitleBGM != "" {
		s.playBGM(s.cfg.TitleBGM, 0.85)
	}
	s.dirty = true
}

func (s *Session) startFlow(flowPath string, replay bool) {
	s.ui = uiNone
	s.uiPrev = uiNone
	s.inReplay = replay
	s.localVars = make(map[string]int32)
	s.pendingSprites = make(map[int]spriteObj)
	s.activeSprites = make(map[int]spriteObj)
	s.pendingDirty = false
	s.choices = nil
	s.choiceImg = ""
	s.curSpeaker = ""
	s.curText = ""
	s.msgVisible = false
	s.hideMsgBox = false
	s.scrScript = ""
	s.scrNodeID = 0
	s.flowScript = flowPath
	s.stopAudioAll()

	if sc, err := s.loadScript(flowPath); err == nil {
		s.flowNodeID = sc.StartID
	} else {
		s.lastErr = err.Error()
		s.flowNodeID = -1
	}
	s.step = core.StepContinue
	s.dirty = true
}

func (s *Session) Start(entry uint32) (core.Step, error) {
	if entry == 0 {
		s.enterTitle()
		return s.step, nil
	}
	idx := int(entry) - 1
	if idx >= 0 && idx < len(s.replays) {
		s.startFlow(s.replays[idx].Flow, true)
		return s.Run(4096)
	}
	s.startFlow(s.cfg.FirstFlow, false)
	return s.Run(4096)
}

func (s *Session) loadScript(relPath string) (*AdvScript, error) {
	key := normalizeNekoPath(relPath)
	if sc, ok := s.scriptCache[key]; ok {
		return sc, nil
	}
	if s.store == nil {
		return nil, errors.New("nekosdk: store closed")
	}
	raw, err := s.store.Read(key)
	if err != nil {
		return nil, err
	}
	sc, err := ParseAdvScript2(raw)
	if err != nil {
		return nil, err
	}
	if len(s.scriptCache) > 64 {
		s.scriptCache = make(map[string]*AdvScript)
	}
	s.scriptCache[key] = sc
	return sc, nil
}

// =========================================================================
// VM Execution (Flow + Episode)
// =========================================================================

func varKey(scope, page, idx int32) string {
	return fmt.Sprintf("%d:%d:%d", scope, page, idx)
}

func (s *Session) getVar(scope, page, idx int32) int32 {
	k := varKey(scope, page, idx)
	if scope == 0 {
		return s.globalVars[k]
	}
	return s.localVars[k]
}

func (s *Session) setVar(scope, page, idx, op, val int32) {
	k := varKey(scope, page, idx)
	m := s.localVars
	if scope == 0 {
		m = s.globalVars
	}
	switch op {
	case 0:
		m[k] += val
	case 1:
		m[k] -= val
	default:
		m[k] = val
	}
}

func (s *Session) commitPendingSprites() {
	if !s.pendingDirty {
		return
	}
	cp := make(map[int]spriteObj, len(s.pendingSprites))
	for k, v := range s.pendingSprites {
		cp[k] = v
	}
	s.activeSprites = cp
	s.pendingDirty = false
	s.dirty = true
}

func (s *Session) Run(budget uint32) (core.Step, error) {
	if s.ui != uiNone {
		return s.step, nil
	}
	if budget == 0 {
		budget = 4096
	}
	for i := uint32(0); i < budget; i++ {
		if s.scrScript != "" {
			stop := s.stepScr()
			if stop {
				return s.step, nil
			}
			continue
		}
		if s.flowScript != "" {
			stop := s.stepFlow()
			if stop {
				return s.step, nil
			}
			continue
		}
		if s.inReplay {
			s.ui = uiReplay
			s.inReplay = false
			s.step = core.StepAwaitInput
			s.dirty = true
			return s.step, nil
		}
		s.enterTitle()
		return s.step, nil
	}
	s.step = core.StepContinue
	return s.step, nil
}

func (s *Session) stepFlow() bool {
	sc, err := s.loadScript(s.flowScript)
	if err != nil {
		s.lastErr = err.Error()
		s.flowScript = ""
		return false
	}
	n := sc.Node(s.flowNodeID)
	if n == nil {
		s.flowScript = ""
		return false
	}
	switch n.Op {
	case 0, 43: // Start / DebugOut
		s.flowNodeID = n.Ints[36]
	case 1: // Call episode script
		target := strings.TrimSpace(decodeSJISBytes(n.Strs[0]))
		s.flowNodeID = n.Ints[36]
		if target != "" {
			if sub, err := s.loadScript(target); err == nil {
				s.scrScript = target
				s.scrNodeID = sub.StartID
			}
		}
	case 2: // Conversation scene end / staffroll
		if n.Ints[36] > 0 {
			s.flowNodeID = n.Ints[36]
		} else {
			s.flowScript = ""
		}
	case 3: // Choice
		img := strings.TrimSpace(decodeSJISBytes(n.Strs[0]))
		cmt := strings.TrimSpace(decodeSJISBytes(n.Strs[31]))
		s.choiceImg = img
		s.choices = resolveChoiceLabels(img, cmt)
		s.flowNodeID = n.Ints[36]
		s.step = core.StepAwaitChoice
		s.dirty = true
		return true
	case 4: // Choice branch
		if s.lastChoice == int(n.Ints[4]) {
			s.flowNodeID = n.Ints[36]
		} else {
			s.flowNodeID = n.Ints[37]
		}
	case 5: // Condition branch
		v := s.getVar(n.Ints[4], n.Ints[5], n.Ints[6])
		target := n.Ints[7]
		matched := false
		switch n.Ints[8] {
		case 2:
			matched = v == target
		case 3:
			matched = v != target
		case 4:
			matched = v > target
		case 5:
			matched = v >= target
		case 6:
			matched = v < target
		case 7:
			matched = v <= target
		default:
			matched = v == target
		}
		if matched {
			s.flowNodeID = n.Ints[36]
		} else {
			s.flowNodeID = n.Ints[37]
		}
	case 6: // Variable assign / modify
		s.setVar(n.Ints[4], n.Ints[5], n.Ints[6], n.Ints[8], n.Ints[9])
		s.flowNodeID = n.Ints[36]
	case 22: // Recollection end
		s.flowScript = ""
	case 31: // Jump to another flowchart
		nextFlow := strings.TrimSpace(decodeSJISBytes(n.Strs[0]))
		if nextFlow != "" {
			if sub, err := s.loadScript(nextFlow); err == nil {
				s.flowScript = nextFlow
				s.flowNodeID = sub.StartID
				return false
			}
		}
		s.flowScript = ""
	default:
		s.flowNodeID = n.Ints[36]
	}
	return false
}

func resolveChoiceLabels(img, cmt string) []string {
	key := normalizeNekoPath(img)
	if pair, ok := choiceTranslations[key]; ok {
		return []string{pair[0], pair[1]}
	}
	if strings.Contains(cmt, "/") {
		parts := strings.SplitN(cmt, "/", 2)
		a, b := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		if a != "" && b != "" {
			return []string{a, b}
		}
	}
	return []string{"选项 1", "选项 2"}
}

func (s *Session) stepScr() bool {
	sc, err := s.loadScript(s.scrScript)
	if err != nil {
		s.lastErr = err.Error()
		s.scrScript = ""
		return false
	}
	n := sc.Node(s.scrNodeID)
	if n == nil {
		s.scrScript = ""
		return false
	}
	switch n.Op {
	case 0, 1, 2: // Start / Comment / Wait
		if n.Op == 2 && s.pendingDirty {
			s.commitPendingSprites()
		}
		s.scrNodeID = n.Ints[36]
	case 4: // Hide text window
		s.msgVisible = false
		s.dirty = true
		s.scrNodeID = n.Ints[36]
	case 5: // Display text
		if s.pendingDirty {
			s.commitPendingSprites()
		}
		s.curSpeaker = strings.TrimSpace(decodeText(n.Strs[0]))
		s.curText = cleanDialogue(decodeText(n.Strs[1]))
		s.msgVisible = true
		s.hideMsgBox = false
		if len(n.Strs[2]) > 0 {
			v := strings.TrimSpace(decodeSJISBytes(n.Strs[2]))
			if v != "" {
				s.playVoice(v, 1.0)
			}
		}
		s.scrNodeID = n.Ints[36]
		s.step = core.StepAwaitInput
		s.dirty = true
		return true
	case 9: // Screen update / commit
		s.commitPendingSprites()
		s.scrNodeID = n.Ints[36]
	case 15: // Image load
		slot := int(n.Ints[7])
		path := strings.TrimSpace(decodeSJISBytes(n.Strs[0]))
		if path != "" {
			s.pendingSprites[slot] = spriteObj{
				Path:    path,
				Anchor:  int(n.Ints[4]),
				X:       int(n.Ints[5]),
				Y:       int(n.Ints[6]),
				ScaleX:  1000,
				ScaleY:  1000,
				Alpha:   256,
				Visible: true,
			}
			s.pendingDirty = true
		}
		s.scrNodeID = n.Ints[36]
	case 17: // Image delete
		delete(s.pendingSprites, int(n.Ints[4]))
		s.pendingDirty = true
		s.scrNodeID = n.Ints[36]
	case 18, 25: // Image transform / Image transform EX
		slot := int(n.Ints[7])
		if sp, ok := s.pendingSprites[slot]; ok {
			if n.Ints[20] != 0 { // move
				sp.X = int(n.Ints[5])
				sp.Y = int(n.Ints[6])
			}
			if n.Ints[21] != 0 { // scale
				if n.Ints[8] > 0 {
					sp.ScaleX = int(n.Ints[8])
				}
				if n.Ints[9] > 0 {
					sp.ScaleY = int(n.Ints[9])
				}
			}
			if n.Ints[23] != 0 { // alpha
				a := int(n.Ints[19])
				if a < 0 {
					a = 0
				}
				if a > 256 {
					a = 256
				}
				sp.Alpha = a
			}
			s.pendingSprites[slot] = sp
			s.pendingDirty = true
		}
		s.scrNodeID = n.Ints[36]
	case 22: // Delete all images
		s.pendingSprites = make(map[int]spriteObj)
		s.pendingDirty = true
		s.scrNodeID = n.Ints[36]
	case 23: // Diff image load (preserve transform on slot)
		slot := int(n.Ints[7])
		path := strings.TrimSpace(decodeSJISBytes(n.Strs[0]))
		if path != "" {
			sp, ok := s.pendingSprites[slot]
			if !ok {
				sp = spriteObj{ScaleX: 1000, ScaleY: 1000, Alpha: 256, Visible: true}
			}
			sp.Path = path
			sp.Visible = true
			s.pendingSprites[slot] = sp
			s.pendingDirty = true
		}
		s.scrNodeID = n.Ints[36]
	case 30: // BGM play
		p := strings.TrimSpace(decodeSJISBytes(n.Strs[0]))
		vol := float64(n.Ints[5]) / 100.0
		if vol <= 0 || vol > 1.0 {
			vol = 0.8
		}
		if p != "" {
			s.playBGM(p, vol)
		}
		s.scrNodeID = n.Ints[36]
	case 31, 32: // BGM stop
		s.stopBGM()
		s.scrNodeID = n.Ints[36]
	case 35: // SE play
		p := strings.TrimSpace(decodeSJISBytes(n.Strs[0]))
		vol := float64(n.Ints[5]) / 100.0
		if vol <= 0 || vol > 1.0 {
			vol = 0.8
		}
		if p != "" {
			s.playSE(p, vol, n.Ints[8] != 0, uint32(n.Ints[4]))
		}
		s.scrNodeID = n.Ints[36]
	case 36, 37: // SE stop
		s.audioQueue = append(s.audioQueue, core.AudioEvent{Kind: 4})
		s.scrNodeID = n.Ints[36]
	case 40: // Stop all sound
		s.stopAudioAll()
		s.scrNodeID = n.Ints[36]
	case 41: // Background / loop voice play
		p := strings.TrimSpace(decodeSJISBytes(n.Strs[0]))
		vol := float64(n.Ints[5]) / 100.0
		if vol <= 0 || vol > 1.0 {
			vol = 0.8
		}
		if p != "" {
			s.playVoice(p, vol)
		}
		s.scrNodeID = n.Ints[36]
	case 42, 43: // Voice stop
		s.audioQueue = append(s.audioQueue, core.AudioEvent{Kind: 5})
		s.scrNodeID = n.Ints[36]
	case 60: // Is recollection replay?
		if s.inReplay {
			s.scrNodeID = n.Ints[36]
		} else {
			s.scrNodeID = n.Ints[37]
		}
	default:
		s.scrNodeID = n.Ints[36]
	}
	return false
}

// =========================================================================
// Audio Helpers
// =========================================================================

func (s *Session) resolveAudioPath(rel, defaultSubdir string) string {
	norm := normalizeNekoPath(rel)
	if norm == "" {
		return ""
	}
	if !strings.Contains(norm, ".") {
		norm += ".ogg"
	}
	if !strings.Contains(norm, "/") && defaultSubdir != "" {
		norm = defaultSubdir + "/" + norm
	}
	return norm
}

func (s *Session) materializeAudio(rel, defaultSubdir string) string {
	if s.store == nil {
		return ""
	}
	norm := s.resolveAudioPath(rel, defaultSubdir)
	if norm == "" {
		return ""
	}
	if cached, ok := s.audioMatPath[norm]; ok {
		if _, err := os.Stat(cached); err == nil {
			return cached
		}
	}
	raw, err := s.store.Read(norm)
	if err != nil || len(raw) == 0 {
		return ""
	}
	if err := os.MkdirAll(s.cacheDir, 0o755); err != nil {
		return ""
	}
	sum := md5.Sum([]byte(norm))
	ext := filepath.Ext(norm)
	if ext == "" {
		ext = ".ogg"
	}
	out := filepath.Join(s.cacheDir, hex.EncodeToString(sum[:])+ext)
	if _, err := os.Stat(out); err != nil {
		if err := os.WriteFile(out, raw, 0o644); err != nil {
			return ""
		}
	}
	s.audioMatPath[norm] = out
	return out
}

func (s *Session) playBGM(rel string, vol float64) {
	p := s.materializeAudio(rel, "bgm")
	if p == "" {
		return
	}
	s.bgm = p
	s.bgmRel = rel
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    0,
		Path:    p,
		Volume:  vol,
		Loop:    true,
		Channel: 0,
	})
}

func (s *Session) stopBGM() {
	s.bgm = ""
	s.bgmRel = ""
	s.audioQueue = append(s.audioQueue, core.AudioEvent{Kind: 3})
}

func (s *Session) playSE(rel string, vol float64, loop bool, ch uint32) {
	p := s.materializeAudio(rel, "se")
	if p == "" {
		return
	}
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    1,
		Path:    p,
		Volume:  vol,
		Loop:    loop,
		Channel: ch,
	})
}

func (s *Session) playVoice(rel string, vol float64) {
	p := s.materializeAudio(rel, "voice")
	if p == "" {
		return
	}
	s.lastVoice = p
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    2,
		Path:    p,
		Volume:  vol,
		Channel: 1,
	})
}

func (s *Session) stopAudioAll() {
	s.bgm = ""
	s.bgmRel = ""
	s.audioQueue = append(s.audioQueue, core.AudioEvent{Kind: 9})
}

// =========================================================================
// Image Caching & Blitting
// =========================================================================

func (s *Session) loadImage(rel string) *image.RGBA {
	if rel == "" {
		return nil
	}
	key := normalizeNekoPath(rel)
	if img, ok := s.imgCache[key]; ok {
		return img
	}
	if s.store == nil {
		return nil
	}
	img, err := s.store.DecodeImage(key)
	if err != nil {
		return nil
	}
	if len(s.imgCache) >= 36 {
		for k := range s.imgCache {
			if !strings.HasPrefix(k, "obj/") {
				delete(s.imgCache, k)
				if len(s.imgCache) <= 24 {
					break
				}
			}
		}
	}
	s.imgCache[key] = img
	return img
}

func (s *Session) loadThumb(rel string, tw, th int) *image.RGBA {
	if rel == "" {
		return nil
	}
	key := fmt.Sprintf("%s@%dx%d", normalizeNekoPath(rel), tw, th)
	if img, ok := s.thumbCache[key]; ok {
		return img
	}
	src := s.loadImage(rel)
	if src == nil {
		return nil
	}
	dst := scaleRGBA(src, tw, th)
	if len(s.thumbCache) >= 96 {
		s.thumbCache = make(map[string]*image.RGBA)
	}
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
	x0 := maxInt(dx, db.Min.X)
	y0 := maxInt(dy, db.Min.Y)
	x1 := minInt(dx+dw, db.Max.X)
	y1 := minInt(dy+dh, db.Max.Y)
	for ty := y0; ty < y1; ty++ {
		sy := ((ty - dy) * sh) / dh
		if sy < 0 || sy >= sh {
			continue
		}
		sRow := sy * src.Stride
		dRow := ty * dst.Stride
		for tx := x0; tx < x1; tx++ {
			sx := ((tx - dx) * sw) / dw
			if sx < 0 || sx >= sw {
				continue
			}
			si := sRow + sx*4
			sa := (uint32(src.Pix[si+3]) * uint32(alpha)) / 255
			if sa == 0 {
				continue
			}
			di := dRow + tx*4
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
		dRow := y * dst.Stride
		for x := x0; x < x1; x++ {
			di := dRow + x*4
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

// =========================================================================
// Frame Composition & Native 1280x720 UI
// =========================================================================

func (s *Session) Compose(dst unsafe.Pointer, n int) (bool, error) {
	need := s.width * s.height * 4
	if n < need {
		return false, errors.New("nekosdk: compose buffer too small")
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
	fillRectAlpha(s.frame, rect{0, 0, s.width, s.height}, color.RGBA{0, 0, 0, 255})

	switch s.ui {
	case uiTitle:
		s.renderTitle()
	case uiStartMenu:
		s.renderStartMenu()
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

func titleBtnRects() []rect {
	out := make([]rect, 6)
	for i := 0; i < 6; i++ {
		out[i] = rect{x: 64, y: 290 + i*64, w: 300, h: 52}
	}
	return out
}

func (s *Session) renderTitle() {
	if bg := s.loadImage("obj/d000_000.bmp"); bg != nil {
		blitScaledAlpha(s.frame, bg, 0, 0, s.width, s.height, 255)
	}
	if logo := s.loadImage("obj/d002_000.bmp"); logo != nil {
		b := logo.Bounds()
		// Scale logo cleanly to fit top-left over the dark band
		lw := b.Dx() * 72 / 100
		lh := b.Dy() * 72 / 100
		blitScaledAlpha(s.frame, logo, 28, 28, lw, lh, 255)
	}
	labels := []string{"开始游戏", "读取存档", "CG 鉴赏", "回想鉴赏", "音乐鉴赏", "退出游戏"}
	for i, r := range titleBtnRects() {
		s.drawMenuButton(r, labels[i], s.hoverIdx == i)
	}
}

type startMenuItem struct {
	label string
	flow  string
}

func (s *Session) startMenuItems() []startMenuItem {
	items := []startMenuItem{
		{"从序章开始", s.cfg.FirstFlow},
		{"从本篇开始", s.cfg.MainFlow},
		{"桃华视角剧情", s.cfg.SubFlow},
	}
	if s.hasExFlow {
		items = append(items, startMenuItem{"金森视角 (特典1)", s.cfg.ExFlow})
	}
	if s.hasExFlow2 {
		items = append(items, startMenuItem{"高宫夫妻的之后 (特典2)", s.cfg.ExFlow2})
	}
	items = append(items, startMenuItem{"返回标题", ""})
	return items
}

func (s *Session) startMenuRects() []rect {
	items := s.startMenuItems()
	out := make([]rect, len(items))
	for i := range items {
		out[i] = rect{x: 64, y: 260 + i*66, w: 340, h: 54}
	}
	return out
}

func (s *Session) renderStartMenu() {
	if bg := s.loadImage("obj/d000_000.bmp"); bg != nil {
		blitScaledAlpha(s.frame, bg, 0, 0, s.width, s.height, 255)
	}
	if logo := s.loadImage("obj/d002_000.bmp"); logo != nil {
		b := logo.Bounds()
		blitScaledAlpha(s.frame, logo, 28, 28, b.Dx()*72/100, b.Dy()*72/100, 255)
	}
	items := s.startMenuItems()
	rects := s.startMenuRects()
	for i, it := range items {
		s.drawMenuButton(rects[i], it.label, s.hoverIdx == i)
	}
}

func (s *Session) renderGameplay() {
	// Draw active sprites sorted by ascending slot ID (100=BG, 102=CG, 110/120=overlay, 200/300=char, 1000+=FX)
	slots := make([]int, 0, len(s.activeSprites))
	for k := range s.activeSprites {
		slots = append(slots, k)
	}
	sort.Ints(slots)

	for _, slot := range slots {
		sp := s.activeSprites[slot]
		if !sp.Visible || sp.Alpha <= 0 || sp.Path == "" {
			continue
		}
		img := s.loadImage(sp.Path)
		if img == nil {
			continue
		}
		b := img.Bounds()
		sx := sp.ScaleX
		sy := sp.ScaleY
		if sx <= 0 {
			sx = 1000
		}
		if sy <= 0 {
			sy = 1000
		}
		dw := b.Dx() * sx / 1000
		dh := b.Dy() * sy / 1000
		cx := s.width / 2
		cy := s.height / 2
		switch sp.Anchor {
		case 2:
			cx = s.width * 28 / 100
		case 3:
			cx = s.width * 72 / 100
		}
		dx := cx + sp.X - dw/2
		dy := cy + sp.Y - dh/2
		a := sp.Alpha
		if a > 255 {
			a = 255
		}
		blitScaledAlpha(s.frame, img, dx, dy, dw, dh, uint8(a))
	}

	// Native choice overlay
	if s.step == core.StepAwaitChoice && len(s.choices) > 0 && s.showMessageFrame {
		for i, r := range choiceRects(len(s.choices)) {
			s.drawMenuButton(r, s.choices[i], s.hoverIdx == i)
		}
	}

	// Native message window (obj/l000_000.bmp at y=479, 1280x241)
	if s.showMessageFrame && s.msgVisible && !s.hideMsgBox && (s.curText != "" || s.curSpeaker != "") {
		if win := s.loadImage("obj/l000_000.bmp"); win != nil {
			blitAlpha(s.frame, win, win.Bounds(), 0, 479, 255)
		} else {
			fillRectAlpha(s.frame, rect{0, 495, s.width, 225}, color.RGBA{12, 14, 24, 210})
		}
		if s.curSpeaker != "" {
			s.textRuns = append(s.textRuns, core.TextRun{
				Text:    s.curSpeaker,
				X:       132,
				Y:       548,
				Size:    30,
				Color:   0xFFFFE6A8,
				Outline: 0xEE100D18,
				Shadow:  2,
				Width:   420,
				Bold:    true,
			})
		}
		lines := wrapText(s.curText, 30)
		if len(lines) > 3 {
			lines = lines[:3]
		}
		for i, line := range lines {
			s.textRuns = append(s.textRuns, core.TextRun{
				Text:    line,
				X:       132,
				Y:       int32(592 + i*40),
				Size:    31,
				Color:   0xFFF8F8FC,
				Outline: 0xEE10101A,
				Shadow:  2,
				Width:   1010,
			})
		}
		// Compact bottom-right quick buttons
		for _, qb := range gameplayQuickButtons() {
			fillRectAlpha(s.frame, qb.r, color.RGBA{24, 26, 40, 185})
			drawBorder(s.frame, qb.r, color.RGBA{165, 170, 200, 190})
			s.addCenteredText(qb.label, qb.r, 18, 0xFFE6EAF5, false)
		}
	}
}

type quickBtn struct {
	key   string
	label string
	r     rect
}

func gameplayQuickButtons() []quickBtn {
	return []quickBtn{
		{"save", "存档", rect{936, 682, 62, 30}},
		{"load", "读档", rect{1004, 682, 62, 30}},
		{"voice", "重听", rect{1072, 682, 62, 30}},
		{"hide", "隐藏", rect{1140, 682, 62, 30}},
		{"menu", "菜单", rect{1208, 682, 62, 30}},
	}
}

func (s *Session) renderSlots() {
	if bg := s.loadImage("obj/e000_000.bmp"); bg != nil {
		blitScaledAlpha(s.frame, bg, 0, 0, s.width, s.height, 255)
	}
	fillRectAlpha(s.frame, rect{0, 0, s.width, s.height}, color.RGBA{10, 12, 20, 165})

	header := "读取存档 (LOAD)"
	if s.ui == uiSave {
		header = "保存进度 (SAVE)"
	}
	s.textRuns = append(s.textRuns, core.TextRun{
		Text:    fmt.Sprintf("%s   第 %d / %d 页", header, s.slotPage+1, slotPages),
		X:       48,
		Y:       54,
		Size:    30,
		Color:   0xFFFFE6A8,
		Outline: 0xFF0E0E16,
		Bold:    true,
	})

	// 2 columns x 10 rows per page = 20 slots/page
	var previewBG string
	if s.ui == uiSave {
		previewBG = s.currentPrimaryImage()
	}
	for i := 0; i < slotsPerPage; i++ {
		idx := s.slotPage*slotsPerPage + i
		col := i / 10
		row := i % 10
		r := rect{x: 340 + col*460, y: 80 + row*55, w: 444, h: 48}
		bgCol := color.RGBA{22, 24, 38, 215}
		if s.slotHover == idx {
			bgCol = color.RGBA{64, 58, 102, 235}
		}
		fillRectAlpha(s.frame, r, bgCol)
		drawBorder(s.frame, r, color.RGBA{140, 145, 175, 200})

		var sd saveData
		exists := false
		if b, err := os.ReadFile(s.savePath(uint32(idx))); err == nil && json.Unmarshal(b, &sd) == nil {
			exists = true
			if s.slotHover == idx || previewBG == "" {
				for _, slotKey := range []int{102, 100} {
					if sp, ok := sd.Sprites[slotKey]; ok && sp.Path != "" {
						previewBG = sp.Path
						break
					}
				}
			}
		}
		label := fmt.Sprintf("No.%03d  --/-- --:--", idx+1)
		clr := uint32(0xFF9EA6BC)
		if exists {
			sum := sd.Summary
			if len([]rune(sum)) > 16 {
				sum = string([]rune(sum)[:16]) + "…"
			}
			label = fmt.Sprintf("No.%03d  %s  %s", idx+1, sd.SavedAt, sum)
			clr = 0xFFFFFFFF
		}
		s.textRuns = append(s.textRuns, core.TextRun{
			Text:    label,
			X:       int32(r.x + 14),
			Y:       int32(r.y + 32),
			Size:    21,
			Color:   clr,
			Outline: 0xFF101018,
			Width:   int32(r.w - 24),
		})
	}

	// Left-side 240x135 preview box
	pr := rect{x: 48, y: 96, w: 240, h: 135}
	fillRectAlpha(s.frame, pr, color.RGBA{18, 20, 30, 230})
	if previewBG != "" {
		if th := s.loadThumb(previewBG, pr.w, pr.h); th != nil {
			blitAlpha(s.frame, th, th.Bounds(), pr.x, pr.y, 255)
		}
	}
	drawBorder(s.frame, pr, color.RGBA{200, 195, 220, 240})

	// Bottom navigation buttons
	s.drawMenuButton(rect{48, 646, 170, 50}, "上一页", false)
	s.drawMenuButton(rect{236, 646, 170, 50}, "下一页", false)
	s.drawMenuButton(rect{1060, 646, 170, 50}, "返回", false)
}

func (s *Session) renderSystem() {
	if bg := s.loadImage("obj/e000_000.bmp"); bg != nil {
		blitScaledAlpha(s.frame, bg, 0, 0, s.width, s.height, 255)
	}
	fillRectAlpha(s.frame, rect{0, 0, s.width, s.height}, color.RGBA{8, 10, 18, 170})
	box := rect{430, 150, 420, 410}
	fillRectAlpha(s.frame, box, color.RGBA{18, 20, 32, 230})
	drawBorder(s.frame, box, color.RGBA{175, 180, 210, 230})
	s.addCenteredText("系统菜单", rect{430, 166, 420, 44}, 30, 0xFFFFE6A8, true)
	s.drawMenuButton(rect{490, 234, 300, 56}, "保存进度 (SAVE)", false)
	s.drawMenuButton(rect{490, 306, 300, 56}, "读取进度 (LOAD)", false)
	s.drawMenuButton(rect{490, 378, 300, 56}, "返回标题画面", false)
	s.drawMenuButton(rect{490, 450, 300, 56}, "继续游戏", false)
}

func (s *Session) renderCGGrid() {
	if bg := s.loadImage("obj/f000_000.bmp"); bg != nil {
		blitScaledAlpha(s.frame, bg, 0, 0, s.width, s.height, 255)
	}
	fillRectAlpha(s.frame, rect{0, 0, s.width, s.height}, color.RGBA{10, 12, 20, 160})

	const perPage = 12 // 4 cols x 3 rows
	maxPage := (len(s.cgGroups) + perPage - 1) / perPage
	if maxPage < 1 {
		maxPage = 1
	}
	page := s.cgPage % maxPage
	s.textRuns = append(s.textRuns, core.TextRun{
		Text:    fmt.Sprintf("CG 鉴赏 (全 %d 组解锁)   第 %d / %d 页", len(s.cgGroups), page+1, maxPage),
		X:       54,
		Y:       50,
		Size:    28,
		Color:   0xFFFFE6A8,
		Outline: 0xFF0E0E16,
		Bold:    true,
	})

	for i := 0; i < perPage; i++ {
		idx := page*perPage + i
		if idx >= len(s.cgGroups) {
			break
		}
		col, row := i%4, i/4
		r := rect{x: 68 + col*292, y: 80 + row*182, w: 268, h: 151}
		g := s.cgGroups[idx]
		srcName := g.Thumb
		if srcName == "" && len(g.Variants) > 0 {
			srcName = g.Variants[0]
		}
		if th := s.loadThumb(srcName, r.w, r.h); th != nil {
			blitAlpha(s.frame, th, th.Bounds(), r.x, r.y, 255)
		} else if len(g.Variants) > 0 {
			if th := s.loadThumb(g.Variants[0], r.w, r.h); th != nil {
				blitAlpha(s.frame, th, th.Bounds(), r.x, r.y, 255)
			}
		} else {
			fillRectAlpha(s.frame, r, color.RGBA{30, 32, 46, 230})
		}
		bc := color.RGBA{175, 180, 210, 220}
		if s.hoverIdx == i {
			bc = color.RGBA{255, 220, 130, 255}
		}
		drawBorder(s.frame, r, bc)
		// Variant count badge
		badge := rect{r.x + r.w - 64, r.y + r.h - 28, 60, 24}
		fillRectAlpha(s.frame, badge, color.RGBA{12, 14, 22, 195})
		s.addCenteredText(fmt.Sprintf("%d张", len(g.Variants)), badge, 16, 0xFFFFFFFF, false)
	}

	s.drawMenuButton(rect{68, 646, 170, 50}, "上一页", false)
	s.drawMenuButton(rect{256, 646, 170, 50}, "下一页", false)
	s.drawMenuButton(rect{1042, 646, 170, 50}, "返回标题", false)
}

func (s *Session) renderCGView() {
	if s.cgGroupIdx < 0 || s.cgGroupIdx >= len(s.cgGroups) {
		return
	}
	g := s.cgGroups[s.cgGroupIdx]
	if s.cgVarIdx < 0 || s.cgVarIdx >= len(g.Variants) {
		return
	}
	if img := s.loadImage(g.Variants[s.cgVarIdx]); img != nil {
		blitScaledAlpha(s.frame, img, 0, 0, s.width, s.height, 255)
	}
	// Subtle top-left back hint + counter
	back := rect{18, 16, 152, 40}
	fillRectAlpha(s.frame, back, color.RGBA{14, 16, 26, 165})
	drawBorder(s.frame, back, color.RGBA{190, 195, 220, 180})
	s.addCenteredText(fmt.Sprintf("返回 (%d/%d)", s.cgVarIdx+1, len(g.Variants)), back, 18, 0xFFFFFFFF, false)
}

func (s *Session) renderReplay() {
	if bg := s.loadImage("obj/g000_000.bmp"); bg != nil {
		blitScaledAlpha(s.frame, bg, 0, 0, s.width, s.height, 255)
	}
	fillRectAlpha(s.frame, rect{0, 0, s.width, s.height}, color.RGBA{10, 12, 20, 160})

	const perPage = 12
	maxPage := (len(s.replays) + perPage - 1) / perPage
	if maxPage < 1 {
		maxPage = 1
	}
	page := s.replayPage % maxPage
	s.textRuns = append(s.textRuns, core.TextRun{
		Text:    fmt.Sprintf("回想鉴赏 (全 %d 场景解锁)   第 %d / %d 页", len(s.replays), page+1, maxPage),
		X:       54,
		Y:       50,
		Size:    28,
		Color:   0xFFFFE6A8,
		Outline: 0xFF0E0E16,
		Bold:    true,
	})

	for i := 0; i < perPage; i++ {
		idx := page*perPage + i
		if idx >= len(s.replays) {
			break
		}
		col, row := i%4, i/4
		r := rect{x: 68 + col*292, y: 80 + row*182, w: 268, h: 151}
		rep := s.replays[idx]
		if th := s.loadThumb(rep.Thumb, r.w, r.h); th != nil {
			blitAlpha(s.frame, th, th.Bounds(), r.x, r.y, 255)
		} else {
			fillRectAlpha(s.frame, r, color.RGBA{30, 32, 46, 230})
		}
		bc := color.RGBA{175, 180, 210, 220}
		if s.hoverIdx == i {
			bc = color.RGBA{255, 220, 130, 255}
		}
		drawBorder(s.frame, r, bc)
		bar := rect{r.x, r.y + r.h - 30, r.w, 30}
		fillRectAlpha(s.frame, bar, color.RGBA{12, 14, 22, 195})
		s.addCenteredText(rep.Title, bar, 18, 0xFFFFFFFF, false)
	}

	s.drawMenuButton(rect{68, 646, 170, 50}, "上一页", false)
	s.drawMenuButton(rect{256, 646, 170, 50}, "下一页", false)
	s.drawMenuButton(rect{1042, 646, 170, 50}, "返回标题", false)
}

func (s *Session) renderMusic() {
	if bg := s.loadImage("obj/h000_000.bmp"); bg != nil {
		blitScaledAlpha(s.frame, bg, 0, 0, s.width, s.height, 255)
	}
	fillRectAlpha(s.frame, rect{0, 0, s.width, s.height}, color.RGBA{10, 12, 20, 165})
	s.textRuns = append(s.textRuns, core.TextRun{
		Text:    "音乐鉴赏 (BGM)",
		X:       68,
		Y:       56,
		Size:    32,
		Color:   0xFFFFE6A8,
		Outline: 0xFF0E0E16,
		Bold:    true,
	})
	for i, bgm := range s.bgmList {
		col, row := i/5, i%5
		r := rect{x: 120 + col*520, y: 120 + row*88, w: 460, h: 66}
		active := s.musicPlayingIdx == i
		label := fmt.Sprintf("BGM %02d  —  %s", i+1, filepath.Base(bgm))
		if active {
			label = "▶  " + label
		}
		s.drawMenuButton(r, label, active || s.hoverIdx == i)
	}
	s.drawMenuButton(rect{120, 620, 200, 52}, "停止播放", false)
	s.drawMenuButton(rect{960, 620, 200, 52}, "返回标题", false)
}

func (s *Session) drawMenuButton(r rect, label string, highlight bool) {
	bg := color.RGBA{24, 26, 42, 218}
	bd := color.RGBA{170, 176, 208, 225}
	tc := uint32(0xFFFFFFFF)
	if highlight {
		bg = color.RGBA{72, 58, 112, 240}
		bd = color.RGBA{255, 224, 140, 255}
		tc = 0xFFFFEAAC
	}
	fillRectAlpha(s.frame, r, bg)
	drawBorder(s.frame, r, bd)
	s.addCenteredText(label, r, 24, tc, highlight)
}

func (s *Session) addCenteredText(text string, r rect, size int32, clr uint32, bold bool) {
	est := 0.0
	for _, ch := range text {
		if ch < 128 {
			est += float64(size) * 0.54
		} else {
			est += float64(size) * 1.0
		}
	}
	tx := r.x + int((float64(r.w)-est)/2)
	if tx < r.x+8 {
		tx = r.x + 8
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
		Width:   int32(r.w - 16),
		Bold:    bold,
	})
}

func choiceRects(count int) []rect {
	out := make([]rect, count)
	totalH := count*76 - 16
	startY := (440 - totalH) / 2
	if startY < 80 {
		startY = 80
	}
	for i := 0; i < count; i++ {
		out[i] = rect{x: 340, y: startY + i*76, w: 600, h: 60}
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
// Input Handling (Advance / Choose / Pointer / Key / Wheel / TitleMenu)
// =========================================================================

func (s *Session) Advance() (core.Step, error) {
	if s.ui != uiNone {
		if s.ui == uiCGView {
			s.advanceCGVariant(1)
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
	s.step = core.StepContinue
	return s.Run(4096)
}

func (s *Session) Choose(index uint32) (core.Step, error) {
	if s.ui != uiNone || int(index) >= len(s.choices) {
		return s.step, nil
	}
	s.lastChoice = int(index)
	s.choices = nil
	s.choiceImg = ""
	s.step = core.StepContinue
	s.dirty = true
	return s.Run(4096)
}

func (s *Session) Pointer(op uint32, x int32, y int32) (core.Step, error) {
	px, py := int(x), int(y)
	if op == 1 {
		s.updateHover(px, py)
		return s.step, nil
	}
	if op == 4 {
		return s.handleCancel()
	}
	if op != 3 {
		return s.step, nil
	}
	switch s.ui {
	case uiTitle:
		return s.handleTitleClick(px, py)
	case uiStartMenu:
		return s.handleStartMenuClick(px, py)
	case uiSave, uiLoad:
		return s.handleSlotClick(px, py)
	case uiSystem:
		return s.handleSystemClick(px, py)
	case uiCGGrid:
		return s.handleCGGridClick(px, py)
	case uiCGView:
		if (rect{0, 0, 180, 68}).contains(px, py) {
			s.ui = uiCGGrid
			s.dirty = true
			return s.step, nil
		}
		if px < s.width/4 {
			s.advanceCGVariant(-1)
		} else {
			s.advanceCGVariant(1)
		}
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
	case uiStartMenu, uiCGGrid, uiReplay, uiMusic:
		s.ui = uiTitle
		s.step = core.StepAwaitTitle
		s.dirty = true
	case uiSave, uiLoad:
		if s.uiPrev != uiNone {
			s.ui = s.uiPrev
		} else {
			s.ui = uiNone
		}
		if s.ui == uiTitle {
			s.step = core.StepAwaitTitle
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
	prev := s.hoverIdx
	s.hoverIdx = -1
	switch s.ui {
	case uiTitle:
		for i, r := range titleBtnRects() {
			if r.contains(px, py) {
				s.hoverIdx = i
				break
			}
		}
	case uiStartMenu:
		for i, r := range s.startMenuRects() {
			if r.contains(px, py) {
				s.hoverIdx = i
				break
			}
		}
	case uiSave, uiLoad:
		prevSlot := s.slotHover
		s.slotHover = -1
		for i := 0; i < slotsPerPage; i++ {
			col, row := i/10, i%10
			if (rect{340 + col*460, 80 + row*55, 444, 48}).contains(px, py) {
				s.slotHover = s.slotPage*slotsPerPage + i
				break
			}
		}
		if s.slotHover != prevSlot {
			s.dirty = true
		}
		return
	case uiCGGrid, uiReplay:
		for i := 0; i < 12; i++ {
			col, row := i%4, i/4
			if (rect{68 + col*292, 80 + row*182, 268, 151}).contains(px, py) {
				s.hoverIdx = i
				break
			}
		}
	case uiMusic:
		for i := range s.bgmList {
			col, row := i/5, i%5
			if (rect{120 + col*520, 120 + row*88, 460, 66}).contains(px, py) {
				s.hoverIdx = i
				break
			}
		}
	case uiNone:
		if s.step == core.StepAwaitChoice {
			for i, r := range choiceRects(len(s.choices)) {
				if r.contains(px, py) {
					s.hoverIdx = i
					break
				}
			}
		}
	}
	if s.hoverIdx != prev {
		s.dirty = true
	}
}

func (s *Session) handleTitleClick(px, py int) (core.Step, error) {
	for i, r := range titleBtnRects() {
		if !r.contains(px, py) {
			continue
		}
		switch i {
		case 0:
			s.ui = uiStartMenu
			s.hoverIdx = -1
			s.step = core.StepAwaitInput
			s.dirty = true
		case 1:
			s.uiPrev = uiTitle
			s.ui = uiLoad
			s.step = core.StepAwaitInput
			s.dirty = true
		case 2:
			s.uiPrev = uiTitle
			s.ui = uiCGGrid
			s.step = core.StepAwaitInput
			s.dirty = true
		case 3:
			s.uiPrev = uiTitle
			s.ui = uiReplay
			s.step = core.StepAwaitInput
			s.dirty = true
		case 4:
			s.uiPrev = uiTitle
			s.ui = uiMusic
			s.step = core.StepAwaitInput
			s.dirty = true
		case 5:
			s.hostReq = "exit"
			s.hostReqSerial++
		}
		return s.step, nil
	}
	return s.step, nil
}

func (s *Session) handleStartMenuClick(px, py int) (core.Step, error) {
	items := s.startMenuItems()
	for i, r := range s.startMenuRects() {
		if !r.contains(px, py) {
			continue
		}
		if items[i].flow == "" {
			s.ui = uiTitle
			s.step = core.StepAwaitTitle
			s.dirty = true
			return s.step, nil
		}
		s.startFlow(items[i].flow, false)
		return s.Run(4096)
	}
	return s.step, nil
}

func (s *Session) handleGameplayClick(px, py int) (core.Step, error) {
	if s.hideMsgBox {
		s.hideMsgBox = false
		s.dirty = true
		return s.step, nil
	}
	if s.step == core.StepAwaitChoice && len(s.choices) > 0 {
		for i, r := range choiceRects(len(s.choices)) {
			if r.contains(px, py) {
				return s.Choose(uint32(i))
			}
		}
		return s.step, nil
	}
	if s.showMessageFrame && s.msgVisible {
		for _, qb := range gameplayQuickButtons() {
			if !qb.r.contains(px, py) {
				continue
			}
			switch qb.key {
			case "save":
				if !s.inReplay {
					s.uiPrev = uiNone
					s.ui = uiSave
					s.dirty = true
				}
			case "load":
				s.uiPrev = uiNone
				s.ui = uiLoad
				s.dirty = true
			case "voice":
				if s.lastVoice != "" {
					s.audioQueue = append(s.audioQueue, core.AudioEvent{
						Kind:    2,
						Path:    s.lastVoice,
						Volume:  1.0,
						Channel: 1,
					})
				}
			case "hide":
				s.hideMsgBox = true
				s.dirty = true
			case "menu":
				s.uiPrev = uiNone
				s.ui = uiSystem
				s.dirty = true
			}
			return s.step, nil
		}
	}
	return s.Advance()
}

func (s *Session) handleSlotClick(px, py int) (core.Step, error) {
	if (rect{48, 646, 170, 50}).contains(px, py) {
		if s.slotPage > 0 {
			s.slotPage--
			s.dirty = true
		}
		return s.step, nil
	}
	if (rect{236, 646, 170, 50}).contains(px, py) {
		if s.slotPage < slotPages-1 {
			s.slotPage++
			s.dirty = true
		}
		return s.step, nil
	}
	if (rect{1060, 646, 170, 50}).contains(px, py) {
		return s.handleCancel()
	}
	for i := 0; i < slotsPerPage; i++ {
		col, row := i/10, i%10
		if (rect{340 + col*460, 80 + row*55, 444, 48}).contains(px, py) {
			slot := uint32(s.slotPage*slotsPerPage + i)
			s.slotHover = int(slot)
			if s.ui == uiSave {
				_ = s.Save(slot, "")
				s.dirty = true
				return s.step, nil
			}
			if st, err := s.Load(slot); err == nil {
				return st, nil
			}
			return s.step, nil
		}
	}
	return s.step, nil
}

func (s *Session) handleSystemClick(px, py int) (core.Step, error) {
	btns := []struct {
		key string
		r   rect
	}{
		{"save", rect{490, 234, 300, 56}},
		{"load", rect{490, 306, 300, 56}},
		{"title", rect{490, 378, 300, 56}},
		{"resume", rect{490, 450, 300, 56}},
	}
	for _, b := range btns {
		if !b.r.contains(px, py) {
			continue
		}
		switch b.key {
		case "save":
			if !s.inReplay {
				s.uiPrev = uiSystem
				s.ui = uiSave
				s.dirty = true
			}
		case "load":
			s.uiPrev = uiSystem
			s.ui = uiLoad
			s.dirty = true
		case "title":
			s.enterTitle()
		case "resume":
			s.ui = uiNone
			s.dirty = true
		}
		return s.step, nil
	}
	return s.step, nil
}

func (s *Session) handleCGGridClick(px, py int) (core.Step, error) {
	const perPage = 12
	maxPage := (len(s.cgGroups) + perPage - 1) / perPage
	if maxPage < 1 {
		maxPage = 1
	}
	if (rect{68, 646, 170, 50}).contains(px, py) {
		s.cgPage = (s.cgPage + maxPage - 1) % maxPage
		s.dirty = true
		return s.step, nil
	}
	if (rect{256, 646, 170, 50}).contains(px, py) {
		s.cgPage = (s.cgPage + 1) % maxPage
		s.dirty = true
		return s.step, nil
	}
	if (rect{1042, 646, 170, 50}).contains(px, py) {
		s.ui = uiTitle
		s.step = core.StepAwaitTitle
		s.dirty = true
		return s.step, nil
	}
	for i := 0; i < perPage; i++ {
		idx := (s.cgPage%maxPage)*perPage + i
		if idx >= len(s.cgGroups) {
			break
		}
		col, row := i%4, i/4
		if (rect{68 + col*292, 80 + row*182, 268, 151}).contains(px, py) {
			s.cgGroupIdx = idx
			s.cgVarIdx = 0
			s.ui = uiCGView
			s.dirty = true
			return s.step, nil
		}
	}
	return s.step, nil
}

func (s *Session) advanceCGVariant(delta int) {
	if s.cgGroupIdx < 0 || s.cgGroupIdx >= len(s.cgGroups) {
		s.ui = uiCGGrid
		s.dirty = true
		return
	}
	g := s.cgGroups[s.cgGroupIdx]
	next := s.cgVarIdx + delta
	if next < 0 {
		next = len(g.Variants) - 1
	} else if next >= len(g.Variants) {
		s.ui = uiCGGrid
		s.dirty = true
		return
	}
	s.cgVarIdx = next
	s.dirty = true
}

func (s *Session) handleReplayClick(px, py int) (core.Step, error) {
	const perPage = 12
	maxPage := (len(s.replays) + perPage - 1) / perPage
	if maxPage < 1 {
		maxPage = 1
	}
	if (rect{68, 646, 170, 50}).contains(px, py) {
		s.replayPage = (s.replayPage + maxPage - 1) % maxPage
		s.dirty = true
		return s.step, nil
	}
	if (rect{256, 646, 170, 50}).contains(px, py) {
		s.replayPage = (s.replayPage + 1) % maxPage
		s.dirty = true
		return s.step, nil
	}
	if (rect{1042, 646, 170, 50}).contains(px, py) {
		s.ui = uiTitle
		s.step = core.StepAwaitTitle
		s.dirty = true
		return s.step, nil
	}
	for i := 0; i < perPage; i++ {
		idx := (s.replayPage%maxPage)*perPage + i
		if idx >= len(s.replays) {
			break
		}
		col, row := i%4, i/4
		if (rect{68 + col*292, 80 + row*182, 268, 151}).contains(px, py) {
			s.startFlow(s.replays[idx].Flow, true)
			return s.Run(4096)
		}
	}
	return s.step, nil
}

func (s *Session) handleMusicClick(px, py int) (core.Step, error) {
	if (rect{120, 620, 200, 52}).contains(px, py) {
		s.musicPlayingIdx = -1
		s.stopBGM()
		s.dirty = true
		return s.step, nil
	}
	if (rect{960, 620, 200, 52}).contains(px, py) {
		s.musicPlayingIdx = -1
		s.enterTitle()
		return s.step, nil
	}
	for i, bgm := range s.bgmList {
		col, row := i/5, i%5
		if (rect{120 + col*520, 120 + row*88, 460, 66}).contains(px, py) {
			s.musicPlayingIdx = i
			s.playBGM(bgm, 0.9)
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
	if s.ui == uiNone && delta < 0 {
		return s.Advance()
	}
	return s.step, nil
}

func (s *Session) TitleMenu() []core.TitleMenuItem {
	if s.ui != uiTitle {
		return nil
	}
	labels := []string{"开始游戏", "读取存档", "CG 鉴赏", "回想鉴赏", "音乐鉴赏", "退出游戏"}
	keys := []string{"start", "load", "cg", "replay", "music", "exit"}
	rects := titleBtnRects()
	out := make([]core.TitleMenuItem, len(keys))
	for i, r := range rects {
		out[i] = core.TitleMenuItem{
			Key:     keys[i],
			Label:   labels[i],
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
		s.ui = uiStartMenu
		s.step = core.StepAwaitInput
		s.dirty = true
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
	case "exit":
		s.hostReq = "exit"
		s.hostReqSerial++
	}
	return s.step, nil
}

// =========================================================================
// Save / Load (persisted under <gameDir>/savedata/)
// =========================================================================

func (s *Session) savePath(slot uint32) string {
	return filepath.Join(s.dir, "savedata", fmt.Sprintf("nekosdk_slot_%02d.json", slot))
}

func (s *Session) currentPrimaryImage() string {
	for _, slot := range []int{102, 100} {
		if sp, ok := s.activeSprites[slot]; ok && sp.Path != "" {
			return sp.Path
		}
	}
	return ""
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
			out[i].Title = sd.Summary
		}
	}
	return out
}

func (s *Session) Save(slot uint32, title string) error {
	if s.flowScript == "" && s.scrScript == "" {
		return errors.New("nekosdk: no active session to save")
	}
	dir := filepath.Join(s.dir, "savedata")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	summary := title
	if summary == "" {
		summary = s.curText
		if summary == "" {
			summary = filepath.Base(s.scrScript)
		}
	}
	sd := saveData{
		SavedAt:    time.Now().Format("01/02 15:04"),
		Summary:    summary,
		FlowScript: s.flowScript,
		FlowNodeID: s.flowNodeID,
		ScrScript:  s.scrScript,
		ScrNodeID:  s.scrNodeID,
		LastChoice: s.lastChoice,
		LocalVars:  s.localVars,
		Sprites:    s.activeSprites,
		BgmRel:     s.bgmRel,
		LastVoice:  s.lastVoice,
		Speaker:    s.curSpeaker,
		Text:       s.curText,
		MsgVisible: s.msgVisible,
		Choices:    s.choices,
		ChoiceImg:  s.choiceImg,
	}
	raw, err := json.MarshalIndent(sd, "", "  ")
	if err != nil {
		return err
	}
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
	s.flowScript = sd.FlowScript
	s.flowNodeID = sd.FlowNodeID
	s.scrScript = sd.ScrScript
	s.scrNodeID = sd.ScrNodeID
	s.lastChoice = sd.LastChoice
	if sd.LocalVars != nil {
		s.localVars = sd.LocalVars
	} else {
		s.localVars = make(map[string]int32)
	}
	s.activeSprites = make(map[int]spriteObj)
	s.pendingSprites = make(map[int]spriteObj)
	for k, v := range sd.Sprites {
		s.activeSprites[k] = v
		s.pendingSprites[k] = v
	}
	s.pendingDirty = false
	s.curSpeaker = sd.Speaker
	s.curText = sd.Text
	s.msgVisible = sd.MsgVisible
	s.hideMsgBox = false
	s.choices = sd.Choices
	s.choiceImg = sd.ChoiceImg
	s.lastVoice = sd.LastVoice
	s.stopAudioAll()
	if sd.BgmRel != "" {
		s.playBGM(sd.BgmRel, 0.8)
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
// core.Engine Metadata, State, Audio, Gallery Hooks
// =========================================================================

func (s *Session) Scenes() []core.Scene {
	out := make([]core.Scene, 0, 1+len(s.replays))
	out = append(out, core.Scene{ID: 0, Name: "title", Title: "开始游戏", Unlocked: true})
	for i, r := range s.replays {
		out = append(out, core.Scene{
			ID:       uint32(i + 1),
			Name:     r.Flow,
			Title:    r.Title,
			Index:    uint32(i),
			Unlocked: true,
		})
	}
	return out
}

func (s *Session) AssetSize(path string) int {
	if s.store == nil {
		return 0
	}
	b, err := s.store.Read(path)
	if err != nil {
		return 0
	}
	return len(b)
}

func (s *Session) ReadAsset(path string, dst unsafe.Pointer, n int) int {
	if s.store == nil {
		return 0
	}
	b, err := s.store.Read(path)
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
		out[i] = core.Choice{Name: c, Value: int32(i)}
	}
	return out
}

func (s *Session) State() core.State {
	engineWin := s.ui != uiNone || s.showMessageFrame
	return core.State{
		Bgm:                  s.bgm,
		PC:                   uint32(s.scrNodeID),
		MessageWindowVisible: s.ui == uiNone && s.msgVisible && !s.hideMsgBox,
		EngineMessageWindow:  engineWin,
		ReplayActive:         s.inReplay,
		HostRequest:          s.hostReq,
		HostRequestSerial:    s.hostReqSerial,
	}
}

func (s *Session) CurrentStep() core.Step   { return s.step }
func (s *Session) TextRuns() []core.TextRun { return s.textRuns }
func (s *Session) SetOption(key uint32, value bool) {
	if key == 0 {
		s.showMessageFrame = value
		s.dirty = true
	}
}
func (s *Session) TextList() []core.TextUnit { return nil }
func (s *Session) LastError() string         { return s.lastErr }

func (s *Session) CgGroups() []core.CgGroup {
	out := make([]core.CgGroup, len(s.cgGroups))
	for i, g := range s.cgGroups {
		vars := make([][]string, len(g.Variants))
		for j, v := range g.Variants {
			vars[j] = []string{v}
		}
		out[i] = core.CgGroup{Name: g.Name, Variants: vars}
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
	// Pre-swap R/B to compensate for capi.go unconditional swapRB on ComposeImages/SelectFrame.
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
func (s *Session) CgUnlockedByName(_ string) bool { return true }
func (s *Session) SceneUnlocked(_ int) bool       { return true }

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

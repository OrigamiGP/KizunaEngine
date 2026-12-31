package advhd

import (
	"fmt"
	"image"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"kizuna/enginego/core"
)

const (
	// Protocol constants matching app/lib/core/bridge/protocol_consts.dart verbatim.
	audioKindBGM       = uint32(0)
	audioKindSE        = uint32(1)
	audioKindVoice     = uint32(2)
	audioKindStopBGM   = uint32(3)
	audioKindStopVoice = uint32(4)
	audioKindStopSE    = uint32(5)
	audioKindStopAll   = uint32(9)

	ptrMove       = uint32(0)
	ptrPress      = uint32(1)
	ptrRelease    = uint32(2)
	ptrTap        = uint32(3)
	ptrRightClick = uint32(4)

	optShowMessageFrame = uint32(0)
	optSkipOverlay      = uint32(1)
	optAutoMode         = uint32(2)

	audioNoTarget     = uint32(0xFFFFFFFF)
	audioChBGM        = uint32(1)
	audioChVoice      = uint32(2)
	audioChSELoopBase = uint32(50)
	audioChSEBase     = uint32(100)
	audioChSEMax      = uint32(8)

	maxBacklogEntries = 400
)

type Session struct {
	dir      string
	cacheDir string
	assets   *assetStore

	// Script & VM state
	scriptCache map[string]*ws2Script
	stack       []callFrame
	vars        map[int]float32
	flags       map[uint16]bool
	globalFlags map[uint16]bool
	globalDirty bool
	fullUnlock  bool
	tokens      map[string]string
	timers      map[string]float64
	step        core.Step
	inTitle     bool
	inReplay    bool
	lastErr     string

	// Dialogue & choices
	pendingSpeaker   string
	curSpeaker       string
	curText          string
	msgVisible       bool
	hideMsgBox       bool
	showMessageFrame bool
	skipMode         bool
	autoMode         bool
	backlog          []core.TextUnit
	choices          []ws2Choice
	choiceHover      int
	titleHover       int
	toolbarHover     int

	// Native Gallery & Save/Load overlays
	galleryMode     int
	galleryPage     int
	galleryGroupIdx int
	galleryVarIdx   int
	saveOverlay     int
	savePage        int
	saveReturnTitle bool

	// Layers, animations & transitions
	layerOrder     []string
	layers         map[string]*layerState
	frame          *image.RGBA
	sceneBuf       *image.RGBA
	prevScene      *image.RGBA
	frontValid     bool
	captured       bool
	dirty          bool
	textRuns       []core.TextRun
	lastAnimTick   time.Time
	transActive    bool
	transBlocking  bool
	transProg      float64
	transDurMs     float64
	maskImage      string
	maskPending    bool
	shakeActive    bool
	shakeElapsedMs float64
	shakeDurMs     float64
	shakeAmpX      float64
	shakeAmpY      float64
	waitTimerMs    float64
	waitSkippable  bool

	// Audio
	bgmFile     string
	lastVoice   string
	loopSEs     map[string]string
	loopSEChs   map[string]uint32
	nextLoopCh  uint32
	seSlot      uint32
	audioQueue  []core.AudioEvent
	bgmVol      float64
	seVol       float64
	voiceVol    float64

	// Movies: fullscreen cutscene (currentMovie) vs looping background CG (bgMoviePath)
	currentMovie string
	movieSerial  int
	bgMovieSlot  string
	bgMovieName  string
	bgMoviePath  string

	// Catalogs & Host requests
	cgMetas       []cgGroupMeta
	cgGroups      []core.CgGroup
	replays       []replayMeta
	hostReq       string
	hostReqSerial uint32
}

func New() *Session {
	return &Session{
		scriptCache:      make(map[string]*ws2Script),
		vars:             make(map[int]float32),
		flags:            make(map[uint16]bool),
		globalFlags:      make(map[uint16]bool),
		tokens:           make(map[string]string),
		timers:           make(map[string]float64),
		layers:           make(map[string]*layerState),
		loopSEs:          make(map[string]string),
		loopSEChs:        make(map[string]uint32),
		frame:            image.NewRGBA(image.Rect(0, 0, screenWidth, screenHeight)),
		dirty:            true,
		showMessageFrame: true,
		choiceHover:      -1,
		titleHover:       -1,
		toolbarHover:     -1,
		bgmVol:           0.85,
		seVol:            0.90,
		voiceVol:         0.95,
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
	st, err := newAssetStore(dir, s.cacheDir)
	if err != nil {
		s.lastErr = err.Error()
		return core.Info{}, err
	}
	s.assets = st
	s.loadGlobalState()
	s.buildCatalogs()
	s.enterTitle()
	return s.Info(), nil
}

func (s *Session) Close() error {
	s.stopAudioAll()
	s.bgMoviePath = ""
	s.bgMovieName = ""
	s.bgMovieSlot = ""
	s.saveGlobalState()
	return nil
}

func (s *Session) Info() core.Info {
	title := "虜ノ絆 ～奪われた学園に響く処女の喘ぎ～"
	base := filepath.Base(s.dir)
	if base != "" && base != "." && !strings.EqualFold(base, "kizuna") {
		title = base
	}
	return core.Info{
		Width:      screenWidth,
		Height:     screenHeight,
		Title:      title,
		Version:    "WillPlus AdvHD v2",
		SceneCount: len(s.replays),
		EntryCount: 1 + len(s.replays),
	}
}

func (s *Session) Start(entry uint32) (core.Step, error) {
	s.stopAudioAll()
	s.clearAnimations()
	s.clearLayers()
	s.stack = nil
	s.choices = nil
	s.choiceHover = -1
	s.galleryMode = galleryNone
	s.saveOverlay = saveOverlayNone
	s.msgVisible = false
	s.hideMsgBox = false

	if entry == 0 {
		s.inReplay = false
		s.enterTitle()
		return s.step, nil
	}
	idx := int(entry) - 1
	if idx >= 0 && idx < len(s.replays) {
		return s.startReplay(idx)
	}
	s.enterTitle()
	return s.step, nil
}

func (s *Session) enterTitle() {
	s.stopAudioAll()
	s.clearAnimations()
	s.clearLayers()
	s.stack = nil
	s.choices = nil
	s.inTitle = true
	s.inReplay = false
	s.galleryMode = galleryNone
	s.saveOverlay = saveOverlayNone
	s.msgVisible = false
	s.titleHover = -1
	s.step = core.StepAwaitTitle
	s.dirty = true
	s.playBGM("kizuna01.ogg")
}

func (s *Session) returnToTitle() {
	s.enterTitle()
}

func (s *Session) startNewGame() (core.Step, error) {
	s.stopAudioAll()
	s.clearAnimations()
	s.clearLayers()
	clear(s.vars)
	clear(s.flags)
	clear(s.tokens)
	s.inTitle = false
	s.inReplay = false
	s.galleryMode = galleryNone
	s.saveOverlay = saveOverlayNone
	s.msgVisible = false
	s.hideMsgBox = false
	s.stack = nil
	// Set default patch availability flags for P0..P9.
	for i := 0; i <= 9; i++ {
		if s.assets.hasScript(fmt.Sprintf("P%d", i)) {
			s.setFlag(uint16(1020+i), true)
		}
	}
	entry := "S00_001"
	if !s.assets.hasScript(entry) {
		entry = "start"
	}
	if err := s.switchScript(entry); err != nil {
		return s.fault(err)
	}
	s.step = core.StepContinue
	return s.stepVM(4096)
}

func (s *Session) startReplay(idx int) (core.Step, error) {
	if idx < 0 || idx >= len(s.replays) {
		return s.step, nil
	}
	rep := s.replays[idx]
	s.stopAudioAll()
	s.clearAnimations()
	s.clearLayers()
	clear(s.vars)
	clear(s.flags)
	s.inTitle = false
	s.inReplay = true
	s.galleryMode = galleryNone
	s.saveOverlay = saveOverlayNone
	s.msgVisible = false
	s.hideMsgBox = false
	s.stack = nil
	// Replay scripts check flag 127 (replay mode) and var 110 (replay ID).
	s.setFlag(127, true)
	s.vars[110] = float32(rep.id)
	if err := s.switchScript(rep.script); err != nil {
		return s.fault(err)
	}
	s.step = core.StepContinue
	return s.stepVM(4096)
}

func (s *Session) Run(budget uint32) (core.Step, error) {
	if s.animating() {
		s.advanceAnimations()
	}
	if s.step == core.StepContinue {
		return s.stepVM(int(budget))
	}
	return s.step, nil
}

func (s *Session) Advance() (core.Step, error) {
	if s.inTitle || s.galleryMode != galleryNone || s.saveOverlay != saveOverlayNone || s.step == core.StepAwaitMovie {
		return s.step, nil
	}
	if s.hideMsgBox {
		s.hideMsgBox = false
		s.dirty = true
		return s.step, nil
	}
	// Skipping transition or wait timer does NOT stop voice playback.
	if s.transActive && s.waitSkippable {
		s.transActive = false
		s.transBlocking = false
		s.dirty = true
		if s.step == core.StepWait && s.waitTimerMs <= 0 {
			s.step = core.StepContinue
			return s.stepVM(4096)
		}
		return s.step, nil
	}
	if s.waitTimerMs > 0 && s.waitSkippable {
		s.waitTimerMs = 0
		s.step = core.StepContinue
		return s.stepVM(4096)
	}
	if s.step == core.StepAwaitInput {
		s.stopVoice()
		s.step = core.StepContinue
		return s.stepVM(4096)
	}
	return s.step, nil
}

func (s *Session) Choose(index uint32) (core.Step, error) {
	if s.step != core.StepAwaitChoice || len(s.choices) == 0 {
		return s.step, nil
	}
	idx := int(index)
	if idx < 0 || idx >= len(s.choices) {
		idx = 0
	}
	ch := s.choices[idx]
	s.choices = nil
	s.choiceHover = -1
	s.dirty = true
	if ch.JumpInside {
		s.jumpTo(ch.JumpOff)
	} else if ch.TargetFile != "" {
		if err := s.switchScript(ch.TargetFile); err != nil {
			return s.fault(err)
		}
	}
	s.step = core.StepContinue
	return s.stepVM(4096)
}

func (s *Session) TitleMenu() []core.TitleMenuItem {
	// Strictly expose title menu ONLY when parked at StepAwaitTitle.
	if !s.inTitle || s.step != core.StepAwaitTitle || s.galleryMode != galleryNone || s.saveOverlay != saveOverlayNone {
		return nil
	}
	out := make([]core.TitleMenuItem, len(mainTitleButtons))
	for i, b := range mainTitleButtons {
		out[i] = core.TitleMenuItem{
			Key:     b.key,
			Label:   b.label,
			X:       int32(b.x),
			Y:       int32(b.y),
			Width:   uint32(b.w),
			Height:  uint32(b.h),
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
		s.openSaveOverlay(saveOverlayLoad)
		return s.step, nil
	case "continue":
		// Load latest existing slot if any, otherwise start new game.
		slots := s.Slots()
		best := -1
		bestAt := ""
		for _, sl := range slots {
			if sl.Exists && sl.SavedAt >= bestAt {
				bestAt = sl.SavedAt
				best = int(sl.Index)
			}
		}
		if best >= 0 {
			return s.Load(uint32(best))
		}
		return s.startNewGame()
	case "config":
		s.requestHost("settings")
		return s.step, nil
	case "museum":
		s.openGallery(galleryCG)
		return s.step, nil
	case "quit":
		s.stopAudioAll()
		s.requestHost("exit")
		return s.step, nil
	}
	return s.step, nil
}

func (s *Session) openGallery(mode int) {
	s.inTitle = false
	s.galleryMode = mode
	s.galleryPage = 0
	s.bgMoviePath = ""
	s.step = core.StepAwaitInput
	s.dirty = true
}

func (s *Session) openSaveOverlay(mode int) {
	s.saveReturnTitle = s.inTitle
	s.inTitle = false
	s.saveOverlay = mode
	s.step = core.StepAwaitInput
	s.dirty = true
}

func (s *Session) Pointer(op uint32, x, y int32) (core.Step, error) {
	px, py := int(x), int(y)

	if op == ptrRightClick {
		if s.galleryMode == galleryView {
			s.galleryMode = galleryCG
			s.bgMoviePath = ""
			s.dirty = true
			return s.step, nil
		}
		if s.galleryMode != galleryNone {
			s.enterTitle()
			return s.step, nil
		}
		if s.saveOverlay != saveOverlayNone {
			s.saveOverlay = saveOverlayNone
			if s.saveReturnTitle {
				s.inTitle = true
				s.step = core.StepAwaitTitle
			}
			s.dirty = true
			return s.step, nil
		}
		if !s.inTitle && s.msgVisible {
			s.hideMsgBox = !s.hideMsgBox
			s.dirty = true
		}
		return s.step, nil
	}

	// Hover tracking
	if op == ptrMove || op == ptrPress {
		if s.inTitle {
			hov := -1
			for i, b := range mainTitleButtons {
				if px >= b.x && px < b.x+b.w && py >= b.y && py < b.y+b.h {
					hov = i
					break
				}
			}
			if hov != s.titleHover {
				s.titleHover = hov
				s.dirty = true
			}
			return s.step, nil
		}
		if s.step == core.StepAwaitChoice && len(s.choices) > 0 {
			hov := -1
			for i := range s.choices {
				bx, by, bw, bh := s.choiceRect(i, len(s.choices))
				if px >= bx && px < bx+bw && py >= by && py < by+bh {
					hov = i
					break
				}
			}
			if hov != s.choiceHover {
				s.choiceHover = hov
				s.dirty = true
			}
			return s.step, nil
		}
		if s.msgVisible && !s.hideMsgBox && s.galleryMode == galleryNone && s.saveOverlay == saveOverlayNone {
			hov := -1
			for i, tb := range dialogueToolbar {
				if px >= tb.x-4 && px < tb.x+tb.w+4 && py >= tb.y-4 && py < tb.y+tb.h+4 {
					hov = i
					break
				}
			}
			if hov != s.toolbarHover {
				s.toolbarHover = hov
				s.dirty = true
			}
		}
		return s.step, nil
	}

	if op != ptrTap && op != ptrRelease {
		return s.step, nil
	}

	// Gallery clicks
	if s.galleryMode != galleryNone {
		return s.handleGalleryClick(px, py)
	}
	// Save/Load overlay clicks
	if s.saveOverlay != saveOverlayNone {
		return s.handleSaveClick(px, py)
	}
	// Choice clicks
	if s.step == core.StepAwaitChoice && len(s.choices) > 0 {
		for i := range s.choices {
			bx, by, bw, bh := s.choiceRect(i, len(s.choices))
			if px >= bx && px < bx+bw && py >= by && py < by+bh {
				return s.Choose(uint32(i))
			}
		}
		return s.step, nil
	}
	// Dialogue toolbar clicks (with slight invisible touch padding)
	if s.msgVisible && !s.hideMsgBox {
		for _, tb := range dialogueToolbar {
			if px >= tb.x-6 && px < tb.x+tb.w+6 && py >= tb.y-6 && py < tb.y+tb.h+6 {
				return s.handleToolbarAction(tb.action)
			}
		}
	}
	return s.Advance()
}

func (s *Session) handleToolbarAction(act string) (core.Step, error) {
	switch act {
	case "qsave":
		_ = s.Save(0, "快速存档")
	case "qload":
		return s.Load(0)
	case "save":
		s.openSaveOverlay(saveOverlaySave)
	case "load":
		s.openSaveOverlay(saveOverlayLoad)
	case "auto":
		s.requestHost("auto")
	case "skip":
		s.requestHost("skip")
	case "backlog":
		s.requestHost("backlog")
	case "voice":
		if s.lastVoice != "" {
			s.playVoice(s.lastVoice)
		}
	case "hide":
		s.hideMsgBox = true
		s.dirty = true
	case "settings":
		s.requestHost("settings")
	case "title":
		s.enterTitle()
	}
	return s.step, nil
}

func (s *Session) handleGalleryClick(px, py int) (core.Step, error) {
	if s.galleryMode == galleryView {
		if s.galleryGroupIdx >= 0 && s.galleryGroupIdx < len(s.cgMetas) {
			g := s.cgMetas[s.galleryGroupIdx]
			if s.galleryVarIdx+1 < len(g.variants) {
				s.galleryVarIdx++
			} else {
				s.galleryMode = galleryCG
				s.bgMoviePath = ""
			}
			s.dirty = true
		}
		return s.step, nil
	}
	// Top bar tabs
	if py >= 8 && py <= 58 {
		if px >= 40 && px <= 180 {
			s.galleryMode = galleryCG
			s.galleryPage = 0
			s.dirty = true
			return s.step, nil
		}
		if px >= 200 && px <= 340 {
			s.galleryMode = galleryRep
			s.galleryPage = 0
			s.dirty = true
			return s.step, nil
		}
		if px >= 1100 && px <= 1250 {
			s.enterTitle()
			return s.step, nil
		}
	}
	// Page buttons
	if py >= 654 && py <= 710 {
		if px >= 420 && px <= 540 && s.galleryPage > 0 {
			s.galleryPage--
			s.dirty = true
			return s.step, nil
		}
		if px >= 740 && px <= 860 {
			s.galleryPage++
			s.dirty = true
			return s.step, nil
		}
	}
	// Grid items (4x3)
	const cols, rows = 4, 3
	const perPage = cols * rows
	for slot := 0; slot < perPage; slot++ {
		r, c := slot/cols, slot%cols
		x, y, w, h := 60+c*295, 92+r*185, 270, 160
		if px >= x && px < x+w && py >= y && py < y+h {
			idx := s.galleryPage*perPage + slot
			if s.galleryMode == galleryCG && idx < len(s.cgMetas) {
				s.galleryGroupIdx = idx
				s.galleryVarIdx = 0
				s.galleryMode = galleryView
				s.dirty = true
			} else if s.galleryMode == galleryRep && idx < len(s.replays) {
				return s.startReplay(idx)
			}
			return s.step, nil
		}
	}
	return s.step, nil
}

func (s *Session) handleSaveClick(px, py int) (core.Step, error) {
	if py >= 8 && py <= 58 && px >= 1100 && px <= 1250 {
		s.saveOverlay = saveOverlayNone
		if s.saveReturnTitle {
			s.inTitle = true
			s.step = core.StepAwaitTitle
		}
		s.dirty = true
		return s.step, nil
	}
	if py >= 654 && py <= 710 {
		if px >= 420 && px <= 540 && s.savePage > 0 {
			s.savePage--
			s.dirty = true
			return s.step, nil
		}
		if px >= 740 && px <= 860 {
			s.savePage++
			s.dirty = true
			return s.step, nil
		}
	}
	const perPage = 8
	for i := 0; i < perPage; i++ {
		col := i % 2
		row := i / 2
		x, y, w, h := 60+col*590, 88+row*136, 565, 118
		if px >= x && px < x+w && py >= y && py < y+h {
			slot := uint32(s.savePage*perPage + i)
			if s.saveOverlay == saveOverlaySave {
				_ = s.Save(slot, "")
				s.saveOverlay = saveOverlayNone
				s.dirty = true
				return s.step, nil
			}
			// Load mode
			if step, err := s.Load(slot); err == nil {
				return step, nil
			}
			return s.step, nil
		}
	}
	return s.step, nil
}

// --- Audio Helpers (Strictly Isolated Channels, Sentinel 0xFFFFFFFF) ---

func (s *Session) playBGM(name string) {
	p, err := s.assets.materializeAudio(name)
	if err != nil {
		return
	}
	s.bgmFile = name
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindBGM,
		Path:    p,
		Volume:  s.bgmVol,
		Loop:    true,
		Channel: audioChBGM,
		Group:   audioNoTarget,
	})
}

func (s *Session) stopBGM(slot string) {
	if slot == "*" || strings.HasPrefix(strings.ToLower(slot), "bgm") {
		s.bgmFile = ""
		s.audioQueue = append(s.audioQueue, core.AudioEvent{
			Kind:    audioKindStopBGM,
			Channel: audioChBGM,
			Group:   audioNoTarget,
		})
	}
}

func (s *Session) playVoice(name string) {
	p, err := s.assets.materializeAudio(name)
	if err != nil {
		return
	}
	s.lastVoice = name
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindVoice,
		Path:    p,
		Volume:  s.voiceVol,
		Loop:    false,
		Channel: audioChVoice,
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

func (s *Session) playSE(slot, name string, loop bool) {
	p, err := s.assets.materializeAudio(name)
	if err != nil {
		return
	}
	var ch uint32
	if loop {
		if existing, ok := s.loopSEChs[slot]; ok {
			ch = existing
		} else {
			ch = audioChSELoopBase + (s.nextLoopCh % audioChSEMax)
			s.nextLoopCh++
			s.loopSEChs[slot] = ch
		}
		s.loopSEs[slot] = name
	} else {
		ch = audioChSEBase + (s.seSlot % audioChSEMax)
		s.seSlot++
	}
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindSE,
		Path:    p,
		Volume:  s.seVol,
		Loop:    loop,
		Channel: ch,
		Group:   audioNoTarget,
	})
}

func (s *Session) stopSoundSlot(slot string) {
	low := strings.ToLower(slot)
	if low == "*" {
		s.stopVoice()
		clear(s.loopSEs)
		for _, ch := range s.loopSEChs {
			s.audioQueue = append(s.audioQueue, core.AudioEvent{
				Kind:    audioKindStopSE,
				Channel: ch,
				Group:   audioNoTarget,
			})
		}
		clear(s.loopSEChs)
		s.audioQueue = append(s.audioQueue, core.AudioEvent{
			Kind:    audioKindStopSE,
			Channel: audioNoTarget,
			Group:   audioNoTarget,
		})
		return
	}
	if strings.HasPrefix(low, "char") || strings.HasPrefix(low, "bgv") {
		s.stopVoice()
		return
	}
	if ch, ok := s.loopSEChs[low]; ok {
		delete(s.loopSEChs, low)
		delete(s.loopSEs, low)
		s.audioQueue = append(s.audioQueue, core.AudioEvent{
			Kind:    audioKindStopSE,
			Channel: ch,
			Group:   audioNoTarget,
		})
	}
}

func (s *Session) stopAudioAll() {
	s.bgmFile = ""
	clear(s.loopSEs)
	clear(s.loopSEChs)
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindStopAll,
		Channel: audioNoTarget,
		Group:   audioNoTarget,
	})
}

func (s *Session) appendBacklog(speaker, text string) {
	entry := text
	if speaker != "" {
		entry = "【" + speaker + "】" + text
	}
	var file string
	if len(s.stack) > 0 {
		file = s.stack[len(s.stack)-1].script.Name
	}
	s.backlog = append(s.backlog, core.TextUnit{
		ID:   fmt.Sprintf("%d", len(s.backlog)+1),
		File: file,
		Text: entry,
	})
	if len(s.backlog) > maxBacklogEntries {
		s.backlog = s.backlog[len(s.backlog)-maxBacklogEntries:]
	}
}

func (s *Session) requestHost(action string) {
	s.hostReq = action
	s.hostReqSerial++
}

func (s *Session) fault(err error) (core.Step, error) {
	s.lastErr = err.Error()
	s.step = core.StepFaulted
	return s.step, err
}

// --- Remaining KizunaEngine Interface Implementations ---

func (s *Session) Scenes() []core.Scene {
	out := make([]core.Scene, len(s.replays))
	for i, r := range s.replays {
		out[i] = core.Scene{
			ID:       uint32(i + 1),
			Name:     r.script,
			Title:    r.title,
			Group:    0,
			Index:    uint32(i),
			Unlocked: s.SceneUnlocked(i),
		}
	}
	return out
}

func (s *Session) CgGroups() []core.CgGroup { return s.cgGroups }

func (s *Session) CgUnlockedByName(_ string) bool {
	return s.fullUnlock || len(s.globalFlags) > 0
}

func (s *Session) SceneUnlocked(_ int) bool {
	return s.fullUnlock || len(s.globalFlags) > 0
}

func (s *Session) AssetSize(path string) int {
	if raw, err := s.assets.readGraphic(path); err == nil {
		return len(raw)
	}
	return 0
}

func (s *Session) ReadAsset(path string, dst unsafe.Pointer, n int) int {
	raw, err := s.assets.readGraphic(path)
	if err != nil || dst == nil || n <= 0 {
		return 0
	}
	if len(raw) > n {
		raw = raw[:n]
	}
	out := unsafe.Slice((*byte)(dst), len(raw))
	return copy(out, raw)
}

func (s *Session) Audio() []core.AudioEvent {
	if len(s.audioQueue) == 0 {
		return nil
	}
	out := append([]core.AudioEvent(nil), s.audioQueue...)
	s.audioQueue = s.audioQueue[:0]
	return out
}

func (s *Session) Text() core.TextState {
	await := uint32(0)
	if s.step == core.StepAwaitInput {
		await = 1
	}
	return core.TextState{
		Speaker:  s.curSpeaker,
		Text:     s.curText,
		Awaiting: await,
	}
}

func (s *Session) Choices() []core.Choice {
	// Native choices are rendered directly on canvas (EngineMessageWindow = true),
	// so return nil here to prevent Flutter from stacking a duplicate choice overlay.
	return nil
}

func (s *Session) State() core.State {
	var pc uint32
	if len(s.stack) > 0 {
		pc = uint32(s.stack[len(s.stack)-1].pc)
	}
	return core.State{
		Bgm:                  s.bgmFile,
		PC:                   pc,
		Animating:            s.animating(),
		WaitMs:               uint32(s.waitTimerMs),
		MessageWindowVisible: s.msgVisible && !s.hideMsgBox,
		EngineMessageWindow:  true,
		ReplayActive:         s.inReplay,
		HostRequest:          s.hostReq,
		HostRequestSerial:    s.hostReqSerial,
		SkipUnread:           true,
		AutoWait:             50,
		BgMovie:              s.bgMoviePath,
	}
}

func (s *Session) TextList() []core.TextUnit {
	return append([]core.TextUnit(nil), s.backlog...)
}

func (s *Session) LastError() string { return s.lastErr }

func (s *Session) CurrentStep() core.Step { return s.step }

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

func (s *Session) PressKey(code uint32) (core.Step, error) {
	switch code {
	case 27: // Escape
		return s.Pointer(ptrRightClick, 0, 0)
	case 13, 32: // Enter / Space
		return s.Advance()
	}
	return s.step, nil
}

func (s *Session) Wheel(delta int32) (core.Step, error) {
	if s.galleryMode != galleryNone {
		if delta > 0 {
			s.galleryPage++
		} else if delta < 0 && s.galleryPage > 0 {
			s.galleryPage--
		}
		s.dirty = true
		return s.step, nil
	}
	if delta < 0 && !s.inTitle && s.saveOverlay == saveOverlayNone {
		s.requestHost("backlog")
	}
	return s.step, nil
}

func (s *Session) CurrentMovie() string { return s.currentMovie }
func (s *Session) MovieSerial() int     { return s.movieSerial }

func (s *Session) FinishMovie() (core.Step, error) {
	if s.step != core.StepAwaitMovie {
		return s.step, nil
	}
	s.currentMovie = ""
	s.step = core.StepContinue
	s.dirty = true
	return s.stepVM(4096)
}

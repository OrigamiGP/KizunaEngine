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
	audioKindVolume    = uint32(7)
	audioKindStopAll   = uint32(9)

	ptrMove       = uint32(0)
	ptrPress      = uint32(1)
	ptrRelease    = uint32(2)
	ptrTap        = uint32(3)
	ptrRightClick = uint32(4)
	ptrDrag       = uint32(6)

	optShowMessageFrame = uint32(0)
	optSkipOverlay      = uint32(1)
	optAutoMode         = uint32(2)

	audioNoTarget       = uint32(0xFFFFFFFF)
	audioChBGM          = uint32(1)
	audioChVoice        = uint32(2)
	audioChSELoopBase   = uint32(50)
	audioChSEBase       = uint32(100)
	audioChSEMax        = uint32(8)
	audioChUISERingBase = uint32(150)
	audioChUISERingMax  = uint32(8)

	maxBacklogEntries = 400
)

type Session struct {
	dir         string
	cacheDir    string
	assets      *assetStore
	screenW     int
	screenH     int
	ws2V13       bool
	uiProfile    advhdUIProfile
	classic1024  bool
	shirabe1024  bool
	gameTitle    string
	castoffMode  bool
	castoffState int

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
	titleSubmenu bool
	inReplay    bool
	lastErr     string

	// Dialogue & choices
	pendingSpeaker   string
	curSpeaker       string
	curText          string
	msgVisible       bool
	hideMsgBox       bool
	msgLocked        bool
	showMessageFrame bool
	skipMode         bool
	autoMode         bool
	backlog          []core.TextUnit
	choices          []ws2Choice
	choiceHover      int
	titleHover       int
	toolbarHover     int

	// 1:1 Native UI overlays (Gallery CG/Replay/BGM, Config System/Sound, Save/Load)
	uiMode          int
	uiReturnToTitle bool
	uiHover         int
	galleryPage       int
	galleryGroupIdx   int
	galleryVarIdx     int
	savePage          int
	cgThumbCache      map[int]*image.RGBA
	shirabeThumbCache map[string][]*cachedImg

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

	// Audio & Text Config
	titleBGM          string
	bgmFile           string
	lastVoice         string
	loopSEs           map[string]string
	loopSEChs         map[string]uint32
	nextLoopCh        uint32
	seSlot            uint32
	audioQueue        []core.AudioEvent
	sysOkSE           string
	sysCancelSE       string
	sysCursorSE       string
	sysQuickSE        string
	sysTitleVoices    []string
	sysConfigVoices   []string
	uiSERing          uint32
	sysVoiceSeq       uint64
	masterVol         float64
	bgmVol            float64
	seVol             float64
	voiceVol          float64
	msgSpeed          float64
	msgOpacity        float64
	autoSpeed         float64
	readMsgColor      bool
	skipAll           bool
	ceaseSkipOnChoice bool
	ceaseAutoOnChoice bool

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
		screenW:          screenWidth,
		screenH:          screenHeight,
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
		uiHover:          -1,
		masterVol:         1.0,
		bgmVol:            0.85,
		seVol:             0.90,
		voiceVol:          0.95,
		msgSpeed:          0.85,
		msgOpacity:        0.92,
		autoSpeed:         0.50,
		readMsgColor:      true,
		skipAll:           true,
		ceaseSkipOnChoice: true,
		ceaseAutoOnChoice: false,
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
	s.screenW, s.screenH = st.detectScreenSize()
	if s.frame.Bounds().Dx() != s.screenW || s.frame.Bounds().Dy() != s.screenH {
		s.frame = image.NewRGBA(image.Rect(0, 0, s.screenW, s.screenH))
	}
	s.ws2V13 = st.detectWS2V13()
	s.uiProfile = st.detectUIProfile(s.screenW, s.screenH)
	s.shirabe1024 = s.uiProfile == uiProfileShirabe1024
	s.classic1024 = s.uiProfile == uiProfileChigiri1024
	s.gameTitle = st.detectGameTitle()
	s.titleBGM = st.detectTitleBGM()
	s.sysOkSE, s.sysCancelSE, s.sysCursorSE, s.sysQuickSE, s.sysTitleVoices, s.sysConfigVoices = st.detectSystemAudio()
	s.sysVoiceSeq = uint64(time.Now().UnixNano())
	s.loadGlobalState()
	s.loadConfig()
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
	s.saveConfig()
	return nil
}

func (s *Session) Info() core.Info {
	title := s.gameTitle
	if title == "" {
		title = "虜ノ絆 ～奪われた学園に響く処女の喘ぎ～"
		base := filepath.Base(s.dir)
		if base != "" && base != "." && !strings.EqualFold(base, "kizuna") {
			title = base
		}
	}
	return core.Info{
		Width:      s.screenW,
		Height:     s.screenH,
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
	s.uiMode = uiNone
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
	s.titleSubmenu = false
	s.inReplay = false
	s.uiMode = uiNone
	s.uiHover = -1
	s.msgVisible = false
	s.titleHover = -1
	s.step = core.StepAwaitTitle
	s.dirty = true
	if s.titleBGM != "" {
		s.playBGM(s.titleBGM)
	}
	s.playSysVoice(s.sysTitleVoices)
}

func (s *Session) returnToReplayGallery() {
	savedPage := s.galleryPage
	s.stopAudioAll()
	s.clearAnimations()
	s.clearLayers()
	s.stack = nil
	s.choices = nil
	s.inTitle = false
	s.titleSubmenu = true
	s.inReplay = false
	s.msgVisible = false
	s.hideMsgBox = false
	s.frontValid = false
	s.captured = false
	s.uiReturnToTitle = true
	s.uiMode = uiGalleryReplay
	s.uiHover = -1
	s.galleryPage = savedPage
	s.step = core.StepAwaitInput
	s.dirty = true
	if s.titleBGM != "" {
		s.playBGM(s.titleBGM)
	}
}

func (s *Session) returnToTitle() {
	if s.inReplay {
		s.returnToReplayGallery()
		return
	}
	s.enterTitle()
}

func (s *Session) openUI(mode int, returnToTitle bool) {
	wasConfig := s.uiMode == uiConfigSystem || s.uiMode == uiConfigText || s.uiMode == uiConfigSound || s.uiMode == uiConfigShortcut
	isConfig := mode == uiConfigSystem || mode == uiConfigText || mode == uiConfigSound || mode == uiConfigShortcut
	s.uiReturnToTitle = returnToTitle
	s.inTitle = false
	s.uiMode = mode
	s.uiHover = -1
	s.bgMoviePath = ""
	if mode == uiGalleryCG || mode == uiGalleryReplay {
		s.galleryPage = 0
	}
	s.step = core.StepAwaitInput
	s.dirty = true
	if isConfig && !wasConfig {
		s.playSysVoice(s.sysConfigVoices)
	}
}

func (s *Session) closeUI() {
	if s.uiMode == uiConfigSystem || s.uiMode == uiConfigText || s.uiMode == uiConfigSound || s.uiMode == uiConfigShortcut {
		s.saveConfig()
	}
	s.uiMode = uiNone
	s.uiHover = -1
	s.bgMoviePath = ""
	if s.uiReturnToTitle {
		s.inTitle = true
		s.step = core.StepAwaitTitle
		if s.titleBGM != "" && !strings.EqualFold(s.bgmFile, s.titleBGM) {
			s.playBGM(s.titleBGM)
		}
	} else {
		if s.bgMovieName != "" {
			s.bgMoviePath = s.assets.resolveVideo(s.bgMovieName)
		}
		if len(s.choices) > 0 {
			s.step = core.StepAwaitChoice
		} else {
			s.step = core.StepAwaitInput
		}
	}
	s.dirty = true
}

func (s *Session) startNewGame() (core.Step, error) {
	s.stopAudioAll()
	s.playUIOkSE()
	s.clearAnimations()
	s.clearLayers()
	clear(s.vars)
	clear(s.flags)
	clear(s.tokens)
	if s.shirabe1024 {
		s.vars[200] = float32(s.castoffState)
	}
	s.inTitle = false
	s.titleSubmenu = false
	s.inReplay = false
	s.uiMode = uiNone
	s.msgVisible = false
	s.hideMsgBox = false
	s.frontValid = false
	s.captured = false
	s.stack = nil
	for i := 0; i <= 9; i++ {
		if s.assets.hasScript(fmt.Sprintf("P%d", i)) {
			s.setFlag(uint16(1020+i), true)
		}
	}
	entry := "S00_001"
	if !s.assets.hasScript(entry) {
		switch {
		case s.assets.hasScript("SA0001"):
			entry = "SA0001"
		case s.assets.hasScript("A001"):
			entry = "A001"
		default:
			entry = "start"
		}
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
	s.playUIOkSE()
	s.clearAnimations()
	s.clearLayers()
	clear(s.vars)
	clear(s.flags)
	if s.shirabe1024 {
		s.vars[200] = float32(s.castoffState)
	}
	s.inTitle = false
	s.titleSubmenu = false
	s.inReplay = true
	s.uiMode = uiNone
	s.msgVisible = false
	s.hideMsgBox = false
	s.frontValid = false
	s.captured = false
	s.stack = nil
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
	if s.inTitle || s.uiMode != uiNone || s.step == core.StepAwaitMovie {
		return s.step, nil
	}
	if s.hideMsgBox {
		s.hideMsgBox = false
		s.dirty = true
		return s.step, nil
	}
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
	if s.step == core.StepWait && !s.transActive && s.waitTimerMs <= 0 {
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
	s.playUIOkSE()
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
	if !s.inTitle || s.step != core.StepAwaitTitle || s.uiMode != uiNone {
		return nil
	}
	btns := s.activeTitleButtons()
	out := make([]core.TitleMenuItem, len(btns))
	for i, b := range btns {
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
		s.playUIOkSE()
		s.openUI(uiLoad, true)
		return s.step, nil
	case "continue":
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
			step, err := s.Load(uint32(best))
			if err == nil {
				s.playUIOkSE()
			}
			return step, err
		}
		return s.startNewGame()
	case "config":
		s.playUIOkSE()
		if s.classic1024 || s.shirabe1024 {
			s.openUI(uiConfigSystem, true)
		} else {
			s.openUI(uiConfigSound, true)
		}
		return s.step, nil
	case "patch01", "patch02":
		if s.assets.hasScript(key) {
			s.stopAudioAll()
			s.playUIOkSE()
			s.clearAnimations()
			s.clearLayers()
			clear(s.vars)
			clear(s.flags)
			clear(s.tokens)
			if s.shirabe1024 {
				s.vars[200] = float32(s.castoffState)
			}
			s.inTitle = false
			s.titleSubmenu = false
			s.inReplay = false
			s.uiMode = uiNone
			s.msgVisible = false
			s.hideMsgBox = false
			s.frontValid = false
			s.captured = false
			s.stack = nil
			if err := s.switchScript(strings.ToUpper(key)); err != nil {
				return s.fault(err)
			}
			s.step = core.StepContinue
			return s.stepVM(4096)
		}
		return s.step, nil
	case "museum":
		// 1:1 original Title -> GALLERY 5-button submenu in place!
		s.playUIOkSE()
		s.titleSubmenu = true
		s.titleHover = -1
		s.dirty = true
		return s.step, nil
	case "gallery_cg":
		s.playUIOkSE()
		s.openUI(uiGalleryCG, true)
		return s.step, nil
	case "gallery_replay":
		s.playUIOkSE()
		s.openUI(uiGalleryReplay, true)
		return s.step, nil
	case "gallery_bgm":
		s.playUIOkSE()
		s.openUI(uiGalleryBGM, true)
		return s.step, nil
	case "gallery_nms":
		s.playUIOkSE()
		s.openUI(uiGalleryReplay, true)
		return s.step, nil
	case "gallery_back":
		s.playUICancelSE()
		s.titleSubmenu = false
		s.titleHover = -1
		s.dirty = true
		return s.step, nil
	case "quit":
		s.stopAudioAll()
		s.requestHost("exit")
		return s.step, nil
	}
	return s.step, nil
}

func (s *Session) Pointer(op uint32, x, y int32) (core.Step, error) {
	px, py := int(x), int(y)

	if op == ptrRightClick {
		if s.uiMode == uiGalleryCGView {
			s.playUICancelSE()
			s.uiMode = uiGalleryCG
			s.bgMoviePath = ""
			s.dirty = true
			return s.step, nil
		}
		if s.uiMode != uiNone {
			s.playUICancelSE()
			s.closeUI()
			return s.step, nil
		}
		if s.inTitle && s.titleSubmenu {
			s.playUICancelSE()
			s.titleSubmenu = false
			s.titleHover = -1
			s.dirty = true
			return s.step, nil
		}
		if !s.inTitle && s.msgVisible {
			s.playUICancelSE()
			s.hideMsgBox = !s.hideMsgBox
			s.dirty = true
		}
		return s.step, nil
	}

	// Drag on Sound / Text Config sliders
	if op == ptrDrag {
		if s.shirabe1024 {
			if s.uiMode == uiConfigText {
				s.handleShirabeSliderAt(px, py, shirabeTextSliders)
				return s.step, nil
			}
			if s.uiMode == uiConfigSound {
				s.handleShirabeSliderAt(px, py, shirabeSoundSliders)
				return s.step, nil
			}
		} else if s.classic1024 {
			if s.uiMode == uiConfigSystem || s.uiMode == uiConfigSound || s.uiMode == uiConfigText {
				s.handleConfig1024SliderAt(px, py)
				return s.step, nil
			}
		} else {
			if s.uiMode == uiConfigSound {
				s.handleSoundSliderAt(px, py)
				return s.step, nil
			}
			if s.uiMode == uiConfigText {
				s.handleTextSliderAt(px, py)
				return s.step, nil
			}
		}
	}

	// Hover tracking (emit cursor SE only on ptrMove, never ptrPress, to avoid double click+hover audio on touch)
	if op == ptrMove || op == ptrPress {
		playHover := op == ptrMove
		if s.inTitle {
			btns := s.activeTitleButtons()
			hov := -1
			for i, b := range btns {
				if px >= b.x && px < b.x+b.w && py >= b.y && py < b.y+b.h {
					hov = i
					break
				}
			}
			if hov != s.titleHover {
				s.titleHover = hov
				s.dirty = true
				if playHover && hov >= 0 {
					s.playUICursorSE()
				}
			}
			return s.step, nil
		}
		if s.uiMode != uiNone {
			s.updateUIHover(px, py, playHover)
			if op == ptrPress {
				if s.shirabe1024 {
					if s.uiMode == uiConfigText {
						s.handleShirabeSliderAt(px, py, shirabeTextSliders)
					} else if s.uiMode == uiConfigSound {
						s.handleShirabeSliderAt(px, py, shirabeSoundSliders)
					}
				} else if s.classic1024 {
					if s.uiMode == uiConfigSystem || s.uiMode == uiConfigSound || s.uiMode == uiConfigText {
						s.handleConfig1024SliderAt(px, py)
					}
				} else if s.uiMode == uiConfigSound {
					s.handleSoundSliderAt(px, py)
				} else if s.uiMode == uiConfigText {
					s.handleTextSliderAt(px, py)
				}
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
				if playHover && hov >= 0 {
					s.playUICursorSE()
				}
			}
			return s.step, nil
		}
		if s.msgVisible && !s.hideMsgBox {
			hov := -1
			if s.shirabe1024 {
				for i, tb := range dialogueToolbarShirabe {
					if px >= tb.x-4 && px < tb.x+tb.w+4 && py >= tb.y-4 && py < tb.y+tb.h+4 {
						hov = i
						break
					}
				}
			} else if s.classic1024 {
				for i, tb := range dialogueToolbar1024 {
					if px >= tb.x-4 && px < tb.x+tb.w+4 && py >= tb.y-4 && py < tb.y+tb.h+4 {
						hov = i
						break
					}
				}
			} else {
				for i, tb := range dialogueToolbar {
					if px >= tb.x-4 && px < tb.x+tb.w+4 && py >= tb.y-4 && py < tb.y+tb.h+4 {
						hov = i
						break
					}
				}
			}
			if hov != s.toolbarHover {
				s.toolbarHover = hov
				s.dirty = true
				if playHover && hov >= 0 {
					s.playUICursorSE()
				}
			}
		}
		return s.step, nil
	}

	if op != ptrTap && op != ptrRelease {
		return s.step, nil
	}

	// Native UI overlay clicks
	if s.uiMode != uiNone {
		return s.handleUIClick(px, py)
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
	// Dialogue toolbar clicks
	if s.msgVisible && !s.hideMsgBox {
		if s.shirabe1024 {
			for _, tb := range dialogueToolbarShirabe {
				if px >= tb.x-4 && px < tb.x+tb.w+4 && py >= tb.y-4 && py < tb.y+tb.h+4 {
					return s.handleToolbarAction(tb.action)
				}
			}
		} else if s.classic1024 {
			for _, tb := range dialogueToolbar1024 {
				if px >= tb.x-6 && px < tb.x+tb.w+6 && py >= tb.y-6 && py < tb.y+tb.h+6 {
					return s.handleToolbarAction(tb.action)
				}
			}
		} else {
			for _, tb := range dialogueToolbar {
				if px >= tb.x-6 && px < tb.x+tb.w+6 && py >= tb.y-6 && py < tb.y+tb.h+6 {
					return s.handleToolbarAction(tb.action)
				}
			}
		}
	}
	return s.Advance()
}

func (s *Session) handleToolbarAction(act string) (core.Step, error) {
	switch act {
	case "qsave":
		_ = s.Save(0, "快速存档")
		s.playUIQuickSE()
	case "qload":
		step, err := s.Load(0)
		if err == nil {
			s.playUIQuickSE()
		} else {
			s.playUICancelSE()
		}
		return step, err
	case "save":
		s.playUIOkSE()
		s.openUI(uiSave, false)
	case "load":
		s.playUIOkSE()
		s.openUI(uiLoad, false)
	case "lock":
		s.playUIOkSE()
		s.msgLocked = !s.msgLocked
		s.dirty = true
	case "auto":
		s.playUIOkSE()
		s.requestHost("auto")
	case "skip":
		s.playUIOkSE()
		s.requestHost("skip")
	case "backlog", "prev":
		s.playUIOkSE()
		s.requestHost("backlog")
	case "voice":
		if s.lastVoice != "" {
			s.playVoice(s.lastVoice)
		} else {
			s.playUICancelSE()
		}
	case "hide":
		if !s.msgLocked {
			s.playUICancelSE()
			s.hideMsgBox = true
			s.dirty = true
		} else {
			s.playUICancelSE()
		}
	case "config":
		s.playUIOkSE()
		if s.classic1024 || s.shirabe1024 {
			s.openUI(uiConfigSystem, false)
		} else {
			s.openUI(uiConfigSound, false)
		}
	case "title":
		s.enterTitle()
	}
	return s.step, nil
}

func (s *Session) updateUIHover(px, py int, playHover bool) {
	if s.shirabe1024 {
		s.updateUIHoverShirabe(px, py, playHover)
		return
	}
	if s.classic1024 {
		s.updateUIHover1024(px, py, playHover)
		return
	}
	hov := -1
	switch s.uiMode {
	case uiGalleryCG, uiGalleryReplay:
		for i := 0; i < 12; i++ {
			fx, fy := galleryGridXY[i][0], galleryGridXY[i][1]
			if px >= fx && px < fx+224 && py >= fy && py < fy+139 {
				hov = i
				break
			}
		}
	case uiGalleryBGM:
		for i := 0; i < 18; i++ {
			col, row := i/9, i%9
			x, y := 132+col*522, 109+row*50
			if px >= x && px < x+496 && py >= y && py < y+44 {
				hov = i
				break
			}
		}
	case uiSave, uiLoad:
		for i := 0; i < 10; i++ {
			x, y := saveSlotGridXY[i][0], saveSlotGridXY[i][1]
			if px >= x && px < x+212 && py >= y && py < y+228 {
				hov = i
				break
			}
		}
	}
	if hov != s.uiHover {
		s.uiHover = hov
		s.dirty = true
		if playHover && hov >= 0 {
			s.playUICursorSE()
		}
	}
}

func (s *Session) handleSoundSliderAt(px, py int) bool {
	if px < 334 || px > 640 {
		return false
	}
	for _, sl := range soundSliders {
		if py >= sl.y-20 && py <= sl.y+24 {
			v := clamp01(float64(px-354) / 266.0)
			sl.set(s, v)
			s.dirty = true
			return true
		}
	}
	return false
}

func (s *Session) handleTextSliderAt(px, py int) bool {
	for _, sl := range textSliders {
		if px >= sl.x-20 && px <= sl.x+286 && py >= sl.y-20 && py <= sl.y+24 {
			v := clamp01(float64(px-sl.x) / 266.0)
			sl.set(s, v)
			s.dirty = true
			return true
		}
	}
	return false
}

func (s *Session) handleUIClick(px, py int) (core.Step, error) {
	if s.shirabe1024 {
		return s.handleUIClickShirabe(px, py)
	}
	if s.classic1024 {
		return s.handleUIClick1024(px, py)
	}
	// 1. Fullscreen CG viewer
	if s.uiMode == uiGalleryCGView {
		if s.galleryGroupIdx >= 0 && s.galleryGroupIdx < len(s.cgMetas) {
			g := s.cgMetas[s.galleryGroupIdx]
			if s.galleryVarIdx+1 < len(g.variants) {
				s.galleryVarIdx++
			} else {
				s.uiMode = uiGalleryCG
			}
			s.syncGalleryCGMovie()
			s.dirty = true
		}
		return s.step, nil
	}

	// 2. Gallery Screens (SYS_GalleryBase top 4 tabs + bottom 3 buttons)
	if s.uiMode == uiGalleryCG || s.uiMode == uiGalleryReplay || s.uiMode == uiGalleryBGM {
		// Top 4 tabs: GRAPHIC(388), SCENE(514), MUSIC(640), NMS(766), y=0..72
		if py >= 0 && py <= 72 {
			if px >= 388 && px < 514 {
				s.uiMode = uiGalleryCG
				s.galleryPage = 0
				s.dirty = true
				return s.step, nil
			}
			if px >= 514 && px < 640 {
				s.uiMode = uiGalleryReplay
				s.galleryPage = 0
				s.dirty = true
				return s.step, nil
			}
			if px >= 640 && px < 766 {
				s.uiMode = uiGalleryBGM
				s.dirty = true
				return s.step, nil
			}
			if px >= 766 && px < 892 {
				s.uiMode = uiGalleryReplay
				s.galleryPage = 0
				s.dirty = true
				return s.step, nil
			}
		}
		// Bottom 3 buttons: QUIT(766), TITLE(892), BACK(1018), y=655..720
		if py >= 655 {
			if px >= 766 && px < 892 {
				s.stopAudioAll()
				s.requestHost("exit")
				return s.step, nil
			}
			if px >= 892 && px < 1018 {
				s.enterTitle()
				return s.step, nil
			}
			if px >= 1018 && px < 1150 {
				s.closeUI()
				return s.step, nil
			}
		}
		switch s.uiMode {
		case uiGalleryCG:
			// Page diamonds at y=92..156, x=435+p*59
			totalPages := s.cgPageCount()
			if py >= 92 && py <= 156 {
				for p := 0; p < totalPages; p++ {
					bx := 435 + p*59
					if px >= bx && px < bx+56 {
						s.galleryPage = p
						s.dirty = true
						return s.step, nil
					}
				}
			}
			// 4x3 CG thumbnails
			for slot := 0; slot < 12; slot++ {
				fx, fy := galleryGridXY[slot][0], galleryGridXY[slot][1]
				if px >= fx && px < fx+224 && py >= fy && py < fy+139 {
					gi := s.cgIndexAt(s.galleryPage, slot)
					if gi >= 0 {
						s.galleryGroupIdx = gi
						s.galleryVarIdx = 0
						s.uiMode = uiGalleryCGView
						s.syncGalleryCGMovie()
						s.dirty = true
					}
					return s.step, nil
				}
			}
		case uiGalleryReplay:
			totalPages := s.replayPageCount()
			if py >= 92 && py <= 156 {
				for p := 0; p < totalPages; p++ {
					bx := 494 + p*59
					if px >= bx && px < bx+56 {
						s.galleryPage = p
						s.dirty = true
						return s.step, nil
					}
				}
			}
			for slot := 0; slot < 12; slot++ {
				fx, fy := galleryGridXY[slot][0], galleryGridXY[slot][1]
				if px >= fx && px < fx+224 && py >= fy && py < fy+139 {
					ri := s.replayIndexAt(s.galleryPage, slot)
					if ri >= 0 {
						return s.startReplay(ri)
					}
					return s.step, nil
				}
			}
		case uiGalleryBGM:
			for i := 0; i < 18; i++ {
				col, row := i/9, i%9
				x, y := 132+col*522, 109+row*50
				if px >= x && px < x+496 && py >= y && py < y+44 {
					s.playBGM(fmt.Sprintf("kizuna%02d.ogg", i+1))
					s.dirty = true
					return s.step, nil
				}
			}
			if px >= 605 && px <= 675 && py >= 560 && py <= 630 {
				s.stopBGM("*")
				s.dirty = true
				return s.step, nil
			}
		}
		return s.step, nil
	}

	// 3. Config / Save / Load Screens (sys_config_base top 8 tabs + bottom 4 buttons)
	if py >= 0 && py <= 72 {
		if px >= 136 && px < 262 {
			s.uiMode = uiConfigSystem
			s.dirty = true
			return s.step, nil
		}
		if px >= 262 && px < 388 {
			s.uiMode = uiConfigText
			s.dirty = true
			return s.step, nil
		}
		if px >= 388 && px < 514 {
			s.uiMode = uiConfigSound
			s.dirty = true
			return s.step, nil
		}
		if px >= 514 && px < 640 && !s.uiReturnToTitle {
			s.uiMode = uiSave
			s.dirty = true
			return s.step, nil
		}
		if px >= 640 && px < 766 {
			s.uiMode = uiLoad
			s.dirty = true
			return s.step, nil
		}
	}
	// Bottom 4 buttons: QUIT(640), TITLE(766), DEFAULT(892), BACK(1018)
	if py >= 655 {
		if px >= 640 && px < 766 {
			s.stopAudioAll()
			s.requestHost("exit")
			return s.step, nil
		}
		if px >= 766 && px < 892 {
			s.saveConfig()
			s.enterTitle()
			return s.step, nil
		}
		if px >= 892 && px < 1018 {
			if s.uiMode == uiConfigText {
				s.msgSpeed = 0.85
				s.msgOpacity = 0.92
				s.autoSpeed = 0.50
				s.readMsgColor = true
				s.skipAll = true
				s.ceaseSkipOnChoice = true
				s.ceaseAutoOnChoice = false
			} else {
				s.masterVol = 1.0
				s.bgmVol = 0.85
				s.seVol = 0.90
				s.voiceVol = 0.95
				s.applyAudioVolumes()
			}
			s.saveConfig()
			s.dirty = true
			return s.step, nil
		}
		if px >= 1018 && px < 1150 {
			s.closeUI()
			return s.step, nil
		}
	}

	switch s.uiMode {
	case uiConfigText:
		if s.handleTextSliderAt(px, py) {
			return s.step, nil
		}
		// 既読メッセージ色: 変える(354..482, 227..259) / 変えない(492..620, 227..259)
		if py >= 220 && py <= 266 {
			if px >= 354 && px <= 482 {
				s.readMsgColor = true
				s.dirty = true
				return s.step, nil
			}
			if px >= 492 && px <= 620 {
				s.readMsgColor = false
				s.dirty = true
				return s.step, nil
			}
		}
		// 選択肢でオートプレイを解除する (830..1090, 145..175)
		if px >= 830 && px <= 1090 && py >= 145 && py <= 175 {
			s.ceaseAutoOnChoice = !s.ceaseAutoOnChoice
			s.dirty = true
			return s.step, nil
		}
		// スキップ: 既読のみ(834..962, 197..229) / すべて(972..1100, 197..229)
		if py >= 192 && py <= 234 {
			if px >= 834 && px <= 962 {
				s.skipAll = false
				s.dirty = true
				return s.step, nil
			}
			if px >= 972 && px <= 1100 {
				s.skipAll = true
				s.dirty = true
				return s.step, nil
			}
		}
		// 選択肢でスキップを解除する (830..1090, 236..266)
		if px >= 830 && px <= 1090 && py >= 236 && py <= 266 {
			s.ceaseSkipOnChoice = !s.ceaseSkipOnChoice
			s.dirty = true
			return s.step, nil
		}
	case uiConfigSound:
		if s.handleSoundSliderAt(px, py) {
			return s.step, nil
		}
		if px >= 670 && px <= 1030 && py >= 420 && py <= 466 {
			s.requestHost("settings")
			return s.step, nil
		}
	case uiConfigSystem:
		if py >= 160 && py <= 202 {
			if px >= 520 && px <= 650 {
				s.showMessageFrame = true
				s.dirty = true
			} else if px >= 670 && px <= 800 {
				s.showMessageFrame = false
				s.dirty = true
			}
		} else if py >= 230 && py <= 272 {
			if px >= 520 && px <= 650 && !s.autoMode {
				s.requestHost("auto")
			} else if px >= 670 && px <= 800 && s.autoMode {
				s.requestHost("auto")
			}
		} else if py >= 300 && py <= 342 {
			if px >= 520 && px <= 650 && !s.skipMode {
				s.requestHost("skip")
			} else if px >= 670 && px <= 800 && s.skipMode {
				s.requestHost("skip")
			}
		} else if py >= 370 && py <= 412 {
			if px >= 520 && px <= 650 {
				s.fullUnlock = true
				s.dirty = true
			} else if px >= 670 && px <= 800 {
				s.fullUnlock = false
				s.dirty = true
			}
		} else if px >= 520 && px <= 800 && py >= 455 && py <= 501 {
			s.requestHost("settings")
		}
	case uiSave, uiLoad:
		// 10 page diamonds at x=317+p*59, y=96
		if py >= 92 && py <= 156 {
			for p := 0; p < 10; p++ {
				bx := 317 + p*59
				if px >= bx && px < bx+56 {
					s.savePage = p
					s.dirty = true
					return s.step, nil
				}
			}
		}
		// 10 slot cards (5x2)
		for i := 0; i < 10; i++ {
			x, y := saveSlotGridXY[i][0], saveSlotGridXY[i][1]
			if px >= x && px < x+212 && py >= y && py < y+228 {
				slot := uint32(s.savePage*10 + i)
				if s.uiMode == uiSave {
					_ = s.Save(slot, "")
					s.closeUI()
					return s.step, nil
				}
				if step, err := s.Load(slot); err == nil {
					return step, nil
				}
				return s.step, nil
			}
		}
	}
	return s.step, nil
}

// --- Audio Helpers (Strictly Isolated Channels, Sentinel 0xFFFFFFFF) ---

func (s *Session) applyAudioVolumes() {
	s.audioQueue = append(s.audioQueue,
		core.AudioEvent{Kind: audioKindVolume, Volume: s.masterVol * s.bgmVol, Channel: audioChBGM, Group: audioNoTarget},
		core.AudioEvent{Kind: audioKindVolume, Volume: s.masterVol * s.voiceVol, Channel: audioChVoice, Group: audioNoTarget},
	)
}

func (s *Session) playBGM(name string) {
	if s.assets == nil {
		return
	}
	p, err := s.assets.materializeAudio(name)
	if err != nil {
		return
	}
	s.bgmFile = name
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindBGM,
		Path:    p,
		Volume:  s.masterVol * s.bgmVol,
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
	if s.assets == nil {
		return
	}
	p, err := s.assets.materializeAudio(name)
	if err != nil {
		return
	}
	s.lastVoice = name
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindVoice,
		Path:    p,
		Volume:  s.masterVol * s.voiceVol,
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
	if s.assets == nil {
		return
	}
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
		Volume:  s.masterVol * s.seVol,
		Loop:    loop,
		Channel: ch,
		Group:   audioNoTarget,
	})
}

func (s *Session) playUISE(name string) {
	if s.assets == nil || name == "" {
		return
	}
	p, err := s.assets.materializeAudio(name)
	if err != nil {
		return
	}
	ch := audioChUISERingBase + (s.uiSERing % audioChUISERingMax)
	s.uiSERing++
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindSE,
		Path:    p,
		Volume:  s.masterVol * s.seVol,
		Loop:    false,
		Channel: ch,
		Group:   audioNoTarget,
	})
}

func (s *Session) playUIOkSE()     { s.playUISE(s.sysOkSE) }
func (s *Session) playUICancelSE() { s.playUISE(s.sysCancelSE) }
func (s *Session) playUICursorSE() { s.playUISE(s.sysCursorSE) }
func (s *Session) playUIQuickSE()  { s.playUISE(s.sysQuickSE) }

// playSysVoice plays a random heroine system voice (SysVoice.arc title_*/config_*)
// without overwriting s.lastVoice used by dialogue voice replay.
func (s *Session) playSysVoice(list []string) {
	if s.assets == nil || len(list) == 0 {
		return
	}
	s.sysVoiceSeq = s.sysVoiceSeq*6364136223846793005 + 1442695040888963407
	name := list[int((s.sysVoiceSeq>>32)%uint64(len(list)))]
	p, err := s.assets.materializeAudio(name)
	if err != nil {
		return
	}
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindVoice,
		Path:    p,
		Volume:  s.masterVol * s.voiceVol,
		Loop:    false,
		Channel: audioChVoice,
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
	if s.step == core.StepAwaitInput && s.uiMode == uiNone {
		await = 1
	}
	return core.TextState{
		Speaker:  s.curSpeaker,
		Text:     s.curText,
		Awaiting: await,
	}
}

func (s *Session) Choices() []core.Choice {
	return nil
}

func (s *Session) State() core.State {
	var pc uint32
	if len(s.stack) > 0 {
		pc = uint32(s.stack[len(s.stack)-1].pc)
	}
	waitMs := s.waitTimerMs
	if s.transActive && s.transDurMs > 0 {
		rem := s.transDurMs * (1.0 - clamp01(s.transProg))
		if rem > waitMs {
			waitMs = rem
		}
	}
	// Map autoSpeed (0.0 slow .. 1.0 fast) -> AutoWait (100 .. 5).
	autoWait := 100 - int(clamp01(s.autoSpeed)*95)
	if autoWait < 5 {
		autoWait = 5
	}
	return core.State{
		Bgm:                  s.bgmFile,
		PC:                   pc,
		Animating:            s.animating(),
		WaitMs:               uint32(waitMs),
		MessageWindowVisible: s.msgVisible && !s.hideMsgBox && s.uiMode == uiNone,
		EngineMessageWindow:  true,
		ReplayActive:         s.inReplay,
		HostRequest:          s.hostReq,
		HostRequestSerial:    s.hostReqSerial,
		CeaseSkip:            s.ceaseSkipOnChoice,
		SkipUnread:           s.skipAll,
		AutoWait:             autoWait,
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
	if s.uiMode == uiGalleryCG || s.uiMode == uiGalleryReplay {
		if delta > 0 {
			s.galleryPage++
		} else if delta < 0 && s.galleryPage > 0 {
			s.galleryPage--
		}
		s.dirty = true
		return s.step, nil
	}
	if delta < 0 && !s.inTitle && s.uiMode == uiNone {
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

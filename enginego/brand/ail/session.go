package ail

import (
	"fmt"
	"image"
	"image/color"
	"os"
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
	ptrCancelMap  = uint32(5)
	ptrDrag       = uint32(6)

	optShowMessageFrame = uint32(0)
	optSkipOverlay      = uint32(1)
	optAutoMode         = uint32(2)

	audioNoTarget = uint32(0xFFFFFFFF)
	audioChBGM    = uint32(1)
	audioChVoice  = uint32(2)
	audioChSELoop = uint32(100)
	audioChSEBase = uint32(101)
	audioChSEMax  = uint32(8)

	maxBacklogEntries = 400
)

// ailUIProfile explicitly isolates each AIL title's UI/title identity from day one
// so future AIL titles never inherit Majutai's hardcoded metadata or layout assumptions.
type ailUIProfile int

const (
	uiProfileGeneric ailUIProfile = iota
	uiProfileMajutai640
)

type Session struct {
	dir       string
	cacheDir  string
	uiProfile ailUIProfile

	assets  *assetStore
	decoder *textDecoder

	// VM state
	scriptCache map[int]*scriptBin
	curScript   *scriptBin
	pc          int
	callStack   []callFrame
	vars        [256]uint16
	readBitmap  [save00ReadBytes]byte
	globalDirty bool
	step        core.Step
	inReplay    bool
	lastErr     string

	// Dialogue & choices
	chapterTitle       string
	pendingLines       []string
	pendingChoicesMode bool
	curSpeaker         string
	curBodyLines       []string
	msgVisible         bool
	hideMsgBox         bool
	showMessageFrame   bool
	textBoxMode        int
	skipMode           bool
	autoMode           bool
	messageUnread      bool
	backlog            []core.TextUnit
	choices            []string
	choiceActive       bool
	choiceHover        int
	cgViewerWait       bool
	pendingAssign      pendingAssign
	lastPlaySnap       *slotSnapshot

	// Confirm prompt (CMD_ec)
	promptActive bool
	promptText   string

	// Native menu / button UI (CMD_ac / CMD_ae / CMD_aa / CMD_ef / CMD_c9 / CMD_d3 / CMD_6c)
	menuActive      bool
	menuBGID        int
	menuSheetID     int
	menuCount       int
	menuAllowCancel bool
	menuHeaderTip   string
	menuHover       int
	btnCols         buttonCols
	buttons         [maxButtons]menuButton
	savePage        int

	// Stage & animations
	staging         bool
	frontBG         bgSpec
	backBG          bgSpec
	frontSprites    []spriteObj
	backSprites     []spriteObj
	overlays        []int
	fadeColor       int
	frontFrameValid bool
	frame           *image.RGBA
	sceneBuf        *image.RGBA
	prevScene       *image.RGBA
	dirty           bool
	textRuns        []core.TextRun

	lastAnimTick   time.Time
	transActive    bool
	transProg      float64
	transDurMs     float64
	shakeActive    bool
	shakeDir       int
	shakeAmp       float64
	shakeElapsedMs float64
	shakeDurMs     float64
	flashActive    bool
	flashElapsedMs float64
	flashDurMs     float64
	waitTimerMs    float64

	// Audio
	bgmID         int
	bgmName       string
	playingBGM    bool
	bgmVol        float64
	seVol         float64
	voiceVol      float64
	loopSEID      int
	playingLoopSE bool
	seSlot        uint32
	queuedVoiceID int
	audioQueue    []core.AudioEvent

	// Movie
	currentMovie string
	movieSerial  int

	// Catalogs & Host requests
	cgGroups      []core.CgGroup
	replays       []replayEntry
	hostReq       string
	hostReqSerial uint32
}

func New() *Session {
	return &Session{
		scriptCache:      make(map[int]*scriptBin),
		frame:            image.NewRGBA(image.Rect(0, 0, screenWidth, screenHeight)),
		dirty:            true,
		showMessageFrame: true,
		bgmVol:           0.8,
		seVol:            0.85,
		voiceVol:         0.95,
		queuedVoiceID:    -1,
		menuHover:        -1,
		btnCols:          buttonCols{Normal: 1, Hover: 2, Disabled: 3, Selected: 3, DrawMode: 1},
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
	s.uiProfile = s.detectUIProfile()
	s.decoder = loadTextDecoder(dir)
	s.loadGlobalFile()
	s.buildCatalogs()

	// Boot directly into Title script (sall[0]) so the first frame is the native title menu.
	if err := s.loadScript(0); err != nil {
		s.lastErr = err.Error()
		return core.Info{}, err
	}
	s.step = core.StepContinue
	_, _ = s.stepVM(4096)
	return s.Info(), nil
}

func (s *Session) Close() error {
	s.stopAudioAll()
	s.saveGlobalFile()
	return nil
}

func (s *Session) detectUIProfile() ailUIProfile {
	if screenWidth != 640 || screenHeight != 480 || s.assets == nil {
		return uiProfileGeneric
	}
	if strings.EqualFold(filepath.Base(s.dir), "majutai") ||
		(s.assets.sall != nil && s.assets.sall.Count() >= 200 && len(s.assets.gall) >= 4) {
		return uiProfileMajutai640
	}
	return uiProfileGeneric
}

func (s *Session) Info() core.Info {
	title := filepath.Base(s.dir)
	if s.uiProfile == uiProfileMajutai640 && (title == "" || title == "." || strings.EqualFold(title, "majutai")) {
		title = "魔ヲ受胎セシ処女ノ苦悦"
	}
	return core.Info{
		Width:      screenWidth,
		Height:     screenHeight,
		Title:      title,
		Version:    "AIL (Team SOIF)",
		SceneCount: len(s.replays),
		EntryCount: 1 + len(s.replays),
	}
}

func (s *Session) Start(entry uint32) (core.Step, error) {
	s.stopAudioAll()
	s.clearAnimations()
	s.clearButtons()
	s.callStack = nil
	s.pendingLines = s.pendingLines[:0]
	s.choices = s.choices[:0]
	s.choiceActive = false
	s.menuActive = false
	s.msgVisible = false
	s.cgViewerWait = false
	s.promptActive = false
	s.pendingAssign = pendingAssign{}
	s.queuedVoiceID = -1
	s.overlays = s.overlays[:0]
	s.frontSprites = s.frontSprites[:0]
	s.backSprites = s.backSprites[:0]

	if entry == 0 {
		s.inReplay = false
		s.vars[0xF7] &^= 0x80
		if err := s.loadScript(0); err != nil {
			return s.fault(err)
		}
	} else {
		idx := int(entry - 1)
		if idx < 0 || idx >= len(s.replays) {
			return s.fault(fmt.Errorf("ail: invalid scene entry %d", entry))
		}
		rep := s.replays[idx]
		s.inReplay = true
		s.vars[0xF7] |= 0x80
		s.chapterTitle = rep.Title
		if err := s.loadScript(rep.ScriptID); err != nil {
			return s.fault(err)
		}
	}
	s.step = core.StepContinue
	return s.stepVM(4096)
}

func (s *Session) Run(budget uint32) (core.Step, error) {
	return s.stepVM(budget)
}

func (s *Session) CurrentStep() core.Step { return s.step }

func (s *Session) Advance() (core.Step, error) {
	if s.animating() {
		// Fast-forward current transition/wait/shake/slide cleanly on tap.
		s.clearAnimations()
		s.dirty = true
		s.step = core.StepContinue
		return s.stepVM(4096)
	}
	if s.cgViewerWait {
		s.cgViewerWait = false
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
	if !s.choiceActive || int(index) >= len(s.choices) {
		return s.step, nil
	}
	s.choiceActive = false
	s.choices = s.choices[:0]
	s.dirty = true
	s.finishPendingAssign(uint16(index))
	s.step = core.StepContinue
	return s.stepVM(4096)
}

// --- TitleMenuExposer (strictly scoped to Title script 0) ---

var titleKeys = []string{"start", "continue", "omake", "config", "exit"}
var titleLabels = []string{"开始游戏", "继续游戏", "鉴赏模式", "环境设置", "结束游戏"}

func (s *Session) TitleMenu() []core.TitleMenuItem {
	if s.step != core.StepAwaitTitle || s.curScriptID() != 0 || !s.menuActive {
		return nil
	}
	items := make([]core.TitleMenuItem, 0, len(titleKeys))
	for i, k := range titleKeys {
		b := &s.buttons[i]
		if !b.Active {
			continue
		}
		items = append(items, core.TitleMenuItem{
			Key:     k,
			Label:   titleLabels[i],
			X:       int32(b.HitX),
			Y:       int32(b.HitY),
			Width:   uint32(b.HitW),
			Height:  uint32(b.HitH),
			Enabled: b.Enabled,
		})
	}
	return items
}

func (s *Session) SelectTitleItem(key string) (core.Step, error) {
	if s.step != core.StepAwaitTitle || s.curScriptID() != 0 || !s.menuActive {
		return s.step, nil
	}
	for i, k := range titleKeys {
		if k == key {
			if !s.buttons[i].Enabled {
				return s.step, nil
			}
			return s.activateMenuButton(i)
		}
	}
	return s.step, nil
}

func (s *Session) activateMenuButton(idx int) (core.Step, error) {
	s.menuActive = false
	s.menuHover = -1
	s.dirty = true
	s.finishPendingAssign(uint16(idx))
	s.step = core.StepContinue
	return s.stepVM(4096)
}

func (s *Session) cancelCurrentMenu() (core.Step, error) {
	if s.cgViewerWait {
		// In sall[5], cancelling CG viewer exits back to CG menu cleanly.
		s.cgViewerWait = false
		if s.curScriptID() == 5 {
			_ = s.loadScript(5)
			s.step = core.StepContinue
			return s.stepVM(4096)
		}
		s.step = core.StepContinue
		return s.stepVM(4096)
	}
	if s.menuActive && s.menuAllowCancel {
		return s.activateMenuButton(255)
	}
	return s.step, nil
}

// --- Pointer / Key / Wheel ---

func (s *Session) Pointer(op uint32, x, y int32) (core.Step, error) {
	px, py := int(x), int(y)

	if op == ptrRightClick || op == ptrCancelMap {
		if s.menuActive || s.cgViewerWait {
			return s.cancelCurrentMenu()
		}
		if s.msgVisible {
			s.hideMsgBox = !s.hideMsgBox
			s.dirty = true
		}
		return s.step, nil
	}

	if s.choiceActive && len(s.choices) > 0 {
		hit := -1
		for i := range s.choices {
			rx, ry, rw, rh := s.choiceRowRect(i)
			if px >= rx && py >= ry && px < rx+rw && py < ry+rh {
				hit = i
				break
			}
		}
		if op == ptrMove || op == ptrPress || op == ptrDrag {
			if hit >= 0 && hit != s.choiceHover {
				s.choiceHover = hit
				s.dirty = true
			}
			return s.step, nil
		}
		if (op == ptrTap || op == ptrRelease) && hit >= 0 {
			return s.Choose(uint32(hit))
		}
		return s.step, nil
	}

	if s.menuActive {
		hit := -1
		limit := s.menuCount
		if limit <= 0 || limit > maxButtons {
			limit = maxButtons
		}
		for i := 0; i < limit; i++ {
			if s.buttons[i].hitTest(px, py) {
				hit = i
				break
			}
		}
		if op == ptrMove || op == ptrPress || op == ptrDrag {
			if hit != s.menuHover {
				s.menuHover = hit
				s.dirty = true
			}
			return s.step, nil
		}
		if (op == ptrTap || op == ptrRelease) && hit >= 0 {
			return s.activateMenuButton(hit)
		}
		return s.step, nil
	}

	// Dialogue / CG viewer / animation tap to advance.
	if op == ptrTap || op == ptrRelease {
		if s.hideMsgBox {
			s.hideMsgBox = false
			s.dirty = true
			return s.step, nil
		}
		return s.Advance()
	}
	return s.step, nil
}

func (s *Session) PressKey(code uint32) (core.Step, error) {
	switch code {
	case 0x1B, 0x08: // Esc / Backspace
		if s.menuActive || s.cgViewerWait {
			return s.cancelCurrentMenu()
		}
	case 0x0D, 0x20: // Enter / Space
		if s.choiceActive && s.choiceHover >= 0 && s.choiceHover < len(s.choices) {
			return s.Choose(uint32(s.choiceHover))
		}
		return s.Advance()
	}
	return s.step, nil
}

func (s *Session) Wheel(delta int32) (core.Step, error) {
	if delta < 0 && s.step == core.StepAwaitInput {
		return s.Advance()
	}
	return s.step, nil
}

// --- YesNoPrompter ---

func (s *Session) SubmitYesNo(yes bool) bool {
	if !s.promptActive {
		return false
	}
	s.promptActive = false
	s.promptText = ""
	if yes {
		s.finishPendingAssign(0) // AIL CMD_ec returns 0 for Yes/OK
	} else {
		s.finishPendingAssign(1)
	}
	s.step = core.StepContinue
	_, _ = s.stepVM(4096)
	return true
}

// --- Dialogue presentation ---

func (s *Session) presentDialogue(shake bool, shakeParam int) {
	s.curSpeaker = ""
	s.curBodyLines = s.curBodyLines[:0]
	for i, line := range s.pendingLines {
		if i == 0 {
			if spk, ok := extractSpeaker(line); ok {
				s.curSpeaker = spk
				continue
			}
		}
		s.curBodyLines = append(s.curBodyLines, line)
	}
	s.pendingLines = s.pendingLines[:0]
	s.msgVisible = true
	s.hideMsgBox = false
	s.menuActive = false
	s.choiceActive = false
	s.messageUnread = s.checkAndMarkRead()
	s.capturePlaySnapshot()

	// Append to backlog.
	var plainParts []string
	for _, l := range s.curBodyLines {
		pl := parseInlineTags(l)
		if pl.text != "" {
			plainParts = append(plainParts, pl.text)
		}
	}
	joined := strings.Join(plainParts, "\n")
	if joined != "" || s.curSpeaker != "" {
		unitText := joined
		if s.curSpeaker != "" {
			unitText = "【" + s.curSpeaker + "】" + joined
		}
		s.backlog = append(s.backlog, core.TextUnit{
			ID:   fmt.Sprintf("%d:%d", s.curScriptID(), s.pc),
			File: fmt.Sprintf("sall[%d]", s.curScriptID()),
			Text: unitText,
		})
		if len(s.backlog) > maxBacklogEntries {
			s.backlog = s.backlog[len(s.backlog)-maxBacklogEntries:]
		}
	}

	// Play queued voice (CMD_48) now that the dialogue line is on screen.
	if s.queuedVoiceID >= 0 {
		vid := s.queuedVoiceID
		s.queuedVoiceID = -1
		s.playVoice(vid)
	}
	if shake {
		amp := shakeParam
		if amp <= 0 {
			amp = 10
		}
		s.startShake(0, amp, 260)
	}
	s.dirty = true
}

// --- Audio helpers ---

func (s *Session) pushAudio(ev core.AudioEvent) {
	s.audioQueue = append(s.audioQueue, ev)
}

func (s *Session) playBGM(bgmID int) {
	if s.assets == nil {
		return
	}
	path, ok := s.assets.bgmPath(bgmID)
	if !ok {
		return
	}
	s.bgmID = bgmID
	s.bgmName = filepath.Base(path)
	s.playingBGM = true
	s.pushAudio(core.AudioEvent{
		Kind:    audioKindBGM,
		Path:    path,
		Volume:  s.bgmVol,
		Loop:    true,
		Channel: audioChBGM,
		Group:   audioNoTarget,
	})
}

func (s *Session) stopBGM() {
	s.playingBGM = false
	s.bgmName = ""
	s.pushAudio(core.AudioEvent{
		Kind:    audioKindStopBGM,
		Channel: audioChBGM,
		Group:   audioNoTarget,
	})
}

func (s *Session) playSE(seID int, loop bool) {
	if s.assets == nil {
		return
	}
	path, err := s.assets.materializeAudio(seID)
	if err != nil {
		return
	}
	var ch uint32
	if loop {
		ch = audioChSELoop
		s.loopSEID = seID
		s.playingLoopSE = true
	} else {
		ch = audioChSEBase + (s.seSlot % audioChSEMax)
		s.seSlot++
	}
	s.pushAudio(core.AudioEvent{
		Kind:    audioKindSE,
		Path:    path,
		Volume:  s.seVol,
		Loop:    loop,
		Channel: ch,
		Group:   audioNoTarget,
	})
}

func (s *Session) stopSE() {
	s.playingLoopSE = false
	s.pushAudio(core.AudioEvent{
		Kind:    audioKindStopSE,
		Channel: audioNoTarget,
		Group:   audioNoTarget,
	})
}

func (s *Session) playVoice(voiceID int) {
	if s.assets == nil {
		return
	}
	path, err := s.assets.materializeAudio(voiceID)
	if err != nil {
		return
	}
	s.pushAudio(core.AudioEvent{
		Kind:    audioKindVoice,
		Path:    path,
		Volume:  s.voiceVol,
		Loop:    false,
		Channel: audioChVoice,
		Group:   audioNoTarget,
	})
}

func (s *Session) stopVoice() {
	s.pushAudio(core.AudioEvent{
		Kind:    audioKindStopVoice,
		Channel: audioChVoice,
		Group:   audioNoTarget,
	})
}

func (s *Session) stopAudioAll() {
	s.playingBGM = false
	s.playingLoopSE = false
	s.bgmName = ""
	s.queuedVoiceID = -1
	s.pushAudio(core.AudioEvent{
		Kind:    audioKindStopAll,
		Channel: audioNoTarget,
		Group:   audioNoTarget,
	})
}

func (s *Session) Audio() []core.AudioEvent {
	if len(s.audioQueue) == 0 {
		return nil
	}
	out := make([]core.AudioEvent, len(s.audioQueue))
	copy(out, s.audioQueue)
	s.audioQueue = s.audioQueue[:0]
	return out
}

// --- MovieExposer & MovieFinisher ---

func (s *Session) startMovie(name string) bool {
	if s.assets == nil || name == "" {
		return false
	}
	candidates := []string{name, name + ".mpg", name + ".mp4", name + ".wmv"}
	for _, c := range candidates {
		if p, ok := s.assets.findFile(c); ok {
			s.currentMovie = p
			s.movieSerial++
			return true
		}
	}
	return false
}

func (s *Session) CurrentMovie() string { return s.currentMovie }
func (s *Session) MovieSerial() int     { return s.movieSerial }

func (s *Session) FinishMovie() (core.Step, error) {
	s.currentMovie = ""
	s.step = core.StepContinue
	return s.stepVM(4096)
}

// --- State / Text / Choices / Options / Assets / TextRuns ---

func (s *Session) Text() core.TextState {
	var plain []string
	for _, l := range s.curBodyLines {
		pl := parseInlineTags(l)
		if pl.text != "" {
			plain = append(plain, pl.text)
		}
	}
	var awaiting uint32
	if s.step == core.StepAwaitInput {
		awaiting = 1
	}
	return core.TextState{
		Speaker:  s.curSpeaker,
		Text:     strings.Join(plain, "\n"),
		Awaiting: awaiting,
	}
}

// Choices returns nil because AIL draws its own native choices in-frame (with Pointer hover/tap).
func (s *Session) Choices() []core.Choice { return nil }

func (s *Session) State() core.State {
	return core.State{
		Bgm:                  s.bgmName,
		PC:                   uint32(s.pc),
		Scene:                uint32(s.curScriptID()),
		Animating:            s.animating(),
		WaitMs:               uint32(s.waitTimerMs),
		MessageWindowVisible: s.msgVisible && !s.hideMsgBox && !s.menuActive,
		EngineMessageWindow:  true,
		AwaitingName:         s.promptActive,
		PromptIsYesNo:        s.promptActive,
		NamePrompt:           s.promptText,
		ReplayActive:         s.inReplay,
		HostRequest:          s.hostReq,
		HostRequestSerial:    s.hostReqSerial,
		MessageUnread:        s.messageUnread,
		CeaseSkip:            true,
		SkipUnread:           false,
		AutoWait:             50,
	}
}

func (s *Session) SetOption(key uint32, value bool) {
	switch key {
	case optShowMessageFrame:
		s.showMessageFrame = value
		s.dirty = true
	case optSkipOverlay:
		s.skipMode = value
	case optAutoMode:
		s.autoMode = value
	}
}

func (s *Session) TextRuns() []core.TextRun {
	if len(s.textRuns) == 0 {
		return nil
	}
	out := make([]core.TextRun, len(s.textRuns))
	copy(out, s.textRuns)
	return out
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

func (s *Session) AssetSize(path string) int {
	if s.assets == nil {
		return 0
	}
	p, ok := s.assets.findFile(path)
	if !ok {
		return 0
	}
	fi, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return int(fi.Size())
}

func (s *Session) ReadAsset(path string, dst unsafe.Pointer, n int) int {
	if s.assets == nil || dst == nil || n <= 0 {
		return 0
	}
	p, ok := s.assets.findFile(path)
	if !ok {
		return 0
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return 0
	}
	if len(raw) > n {
		raw = raw[:n]
	}
	out := unsafe.Slice((*byte)(dst), len(raw))
	copy(out, raw)
	return len(raw)
}

// --- Scenes / GalleryComposer / GalleryUnlocker ---

func (s *Session) Scenes() []core.Scene {
	out := make([]core.Scene, len(s.replays))
	for i, r := range s.replays {
		out[i] = core.Scene{
			ID:       r.ID,
			Name:     fmt.Sprintf("scene_%02d", i+1),
			Title:    r.Title,
			Group:    uint32(i / 12),
			Index:    uint32(i),
			Unlocked: s.SceneUnlocked(i),
		}
	}
	return out
}

func (s *Session) SceneUnlocked(index int) bool {
	if index < 0 || index >= len(s.replays) {
		return false
	}
	rep := s.replays[index]
	if rep.VarMask == 0 {
		return true
	}
	return (s.vars[rep.VarIdx] & rep.VarMask) != 0
}

func (s *Session) CgGroups() []core.CgGroup {
	return s.cgGroups
}

func (s *Session) CgUnlockedByName(name string) bool {
	id := parseGallName(name)
	if id < 0 {
		return false
	}
	return s.isCGUnlocked(id)
}

func (s *Session) ComposeImages(names []string) (core.Frame, bool) {
	if s.assets == nil || len(names) == 0 {
		return core.Frame{}, false
	}
	canvas := image.NewRGBA(image.Rect(0, 0, screenWidth, screenHeight))
	fillRGBA(canvas, color.RGBA{0, 0, 0, 255})
	loaded := false
	for _, nm := range names {
		id := parseGallName(nm)
		if id < 0 {
			continue
		}
		if ci, err := s.assets.loadImage(false, id); err == nil && ci != nil {
			blitImage(canvas, ci.img, ci.opaque, 0, 0, 0, 0, ci.img.Bounds().Dx(), ci.img.Bounds().Dy())
			loaded = true
		}
	}
	if !loaded {
		return core.Frame{}, false
	}
	return rgbaToGalleryFrame(canvas), true
}

func (s *Session) SelectFrame(name string) (core.Frame, bool) {
	return s.ComposeImages([]string{name})
}

func (s *Session) SetPreview(_ core.Frame) {}

package nekosdk

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"

	"kizuna/enginego/core"
)

const (
	defaultWidth     = 1280
	defaultHeight    = 720
	normalSlotPages  = 10
	slotsPerPage     = 8
	normalSlotCount  = normalSlotPages * slotsPerPage // 80 normal slots (0..79)
	quickSlotCount   = 8                              // 8 quick-save slots (80..87)
	quickSlotPageIdx = 10
	slotCount        = normalSlotCount + quickSlotCount // 88 total slots
)

// Exact flow01_000.txt route entry nodes verified from flow.pak.
var routeEntryNodes = [4]int32{136, 119, 95, 138} // Route A, B, C, D

type uiMode int

const (
	uiNone uiMode = iota
	uiTitle
	uiSave
	uiLoad
	uiCGGrid
	uiCGView
	uiReplay
	uiMusic
	uiConfig
)

type rect struct {
	x, y, w, h int
}

func (r rect) contains(px, py int) bool {
	return px >= r.x && py >= r.y && px < r.x+r.w && py < r.y+r.h
}

func (r rect) pad(dx, dy int) rect {
	return rect{r.x - dx, r.y - dy, r.w + dx*2, r.h + dy*2}
}

type spriteObj struct {
	Path            string `json:"path"`
	Anchor          int    `json:"anchor"` // 0=top-left (rinjin.exe 0x4e3c91), 1=center, 2=left(-256), 3=right(+256), 4=far-left(-512), 5=far-right(+512)
	X               int    `json:"x"`
	Y               int    `json:"y"`
	ScaleX          int    `json:"sx"` // permille (1000 = 1.0)
	ScaleY          int    `json:"sy"`
	CustomPivotX    bool   `json:"cpx,omitempty"`
	CustomPivotY    bool   `json:"cpy,omitempty"`
	ScalePivotX     int    `json:"spx,omitempty"`
	ScalePivotY     int    `json:"spy,omitempty"`
	RotDeg          int    `json:"rot,omitempty"` // degrees
	CustomRotPivotX bool   `json:"crpx,omitempty"`
	CustomRotPivotY bool   `json:"crpy,omitempty"`
	RotPivotX       int    `json:"rpx,omitempty"`
	RotPivotY       int    `json:"rpy,omitempty"`
	Blur            int    `json:"blur,omitempty"` // op=18 Ints[25]!=0 -> Ints[24] (0..255 Gaussian defocus)
	Alpha           int    `json:"alpha"`          // 0..256
	Visible         bool   `json:"visible"`
}

type savedLoopAudio struct {
	Path string  `json:"path"`
	Vol  float64 `json:"vol"`
	Loop bool    `json:"loop"`
}

type saveData struct {
	SavedAt        string                    `json:"saved_at"`
	Progress       string                    `json:"progress,omitempty"`
	RouteMode      int                       `json:"route_mode,omitempty"` // 0=通常進行, 1..4=ルートA..D, -1=non-main
	Summary        string                    `json:"summary"`
	Locked         bool                      `json:"locked,omitempty"`
	FlowScript     string                    `json:"flow_script"`
	FlowNodeID     int32                     `json:"flow_node_id"`
	ScrScript      string                    `json:"scr_script"`
	ScrNodeID      int32                     `json:"scr_node_id"`
	CurScrNodeID   int32                     `json:"cur_scr_node_id,omitempty"`
	LastChoice     int                       `json:"last_choice"`
	LocalVars      map[string]int32          `json:"local_vars,omitempty"`
	GlobalVars     map[string]int32          `json:"global_vars,omitempty"`
	Sprites        map[int]spriteObj         `json:"sprites"`
	PendingSprites map[int]spriteObj         `json:"pending_sprites,omitempty"`
	PendingDirty   bool                      `json:"pending_dirty,omitempty"`
	BgmRel         string                    `json:"bgm_rel"`
	BgmVol         float64                   `json:"bgm_vol,omitempty"`
	LastVoice      string                    `json:"last_voice"`
	LastVoiceRel   string                    `json:"last_voice_rel,omitempty"`
	ActiveSE       map[uint32]savedLoopAudio `json:"active_se,omitempty"`
	ActiveBGVoice  map[uint32]savedLoopAudio `json:"active_bg_voice,omitempty"`
	Speaker        string                    `json:"speaker"`
	Text           string                    `json:"text"`
	MsgVisible     bool                      `json:"msg_visible"`
	Choices        []string                  `json:"choices,omitempty"`
	ChoiceImg      string                    `json:"choice_img,omitempty"`
}

// Chinese fallback labels for Choices() when Flutter non-native overlay is active.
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

// nekosdkUIProfile explicitly isolates each 1:1 ported NekoSDK title's native UI
// from day one so future Waffle/NekoSDK titles never misroute into Rinjin's layout.
type nekosdkUIProfile int

const (
	uiProfileGeneric nekosdkUIProfile = iota
	uiProfileRinjin1280
)

type Session struct {
	dir       string
	cacheDir  string
	store     *AssetStore
	cfg       gameConfig
	uiProfile nekosdkUIProfile

	width  int
	height int

	scriptCache      map[string]*AdvScript
	cgGroups         []cgGroupEntry
	replays          []replayEntry
	bgmList          []string
	kodawariToNormal map[string]string
	normalToKodawari map[string]string
	blindOnToOff     map[string]string
	blindOffToOn     map[string]string
	hasBlindDLC      bool
	hasExFlow        bool
	hasExFlow2       bool

	// VM state
	flowScript      string
	flowNodeID      int32
	scrScript       string
	scrNodeID       int32
	curScrNodeID    int32
	lastChoice      int
	localVars       map[string]int32
	globalVars      map[string]int32
	globalVarsDirty bool
	inReplay        bool
	returnToCG      bool
	step            core.Step

	// Stage state
	pendingSprites map[int]spriteObj
	activeSprites  map[int]spriteObj
	pendingDirty   bool

	// Real-time visual effects & animations (op=2, op=9, op=19/20, op=25/26, op=50, op=53/54/55/115/140/141, op=74/75)
	spriteAnims      map[int]*spriteAnim
	spriteTweens     map[int][]*spriteTweenSeg
	stagedTweens     map[int][]*spriteTweenSeg
	stagedEndState   map[int]spriteObj
	shake            screenShake
	shakeLockedSlots map[int]bool
	flash                 screenFlash
	transition            screenTransition
	transPrevSprites      map[int]spriteObj
	transGen              uint64
	waitMs                uint32
	waitRemainingMs       float64
	motionBlur            bool
	motionBlurParam       float64
	motionBlurFading      bool
	motionBlurFadeStart   float64
	motionBlurFadeDur     float64
	motionBlurFadeElapsed float64
	motionBlurDecayFrames float64
	motionBlurValid       bool
	noiseActive           bool
	noiseSeed             float32
	lastEffectDtFrames    float64
	lastEffectAt          time.Time
	effectRand            *rand.Rand

	// GPU Display List state (core.GpuSceneReporter)
	gpuEnabled     bool
	gpuEnc         *core.GpuEncoder
	gpuTracker     *core.GpuTextureTracker
	gpuNextTexID   uint32
	gpuTexByKey    map[string]uint32
	gpuTexMeta     map[uint32]gpuTexAsset
	gpuUiTexGen    uint32
	gpuMotionValid bool
	gpuNeedResetMB bool

	// Rendering caches
	imgCache   map[string]*image.RGBA
	imgOpaque  map[string]bool
	thumbCache map[string]*image.RGBA
	frame      *image.RGBA
	stageBuf   *image.RGBA
	transPrev  *image.RGBA
	blurBuf    *image.RGBA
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
	choices          []string
	choiceImg        string
	routeMode        int // 0=通常進行, 1..4=ルートA..D, -1=non-main flow
	backlog          []core.TextUnit
	readSet          map[string]bool
	readDirty        bool
	messageUnread    bool

	// Audio state (non-colliding KizunaEngine channel map; 0xFFFFFFFF = noTarget)
	bgm                string
	bgmRel             string
	bgmVol             float64
	lastVoice          string
	lastVoiceRel       string
	audioQueue         []core.AudioEvent
	audioMatPath       map[string]string
	activeSEChs        map[uint32]bool
	activeSEState      map[uint32]savedLoopAudio
	activeBGVoiceChs   map[uint32]bool
	activeBGVoiceState map[uint32]savedLoopAudio
	uiSERing           uint32

	// Native 1:1 rinjin.exe UI & config state
	ui              uiMode
	uiPrev          uiMode
	configTab       int // 0=画面設定, 1=文字・操作設定, 2=音設定
	userCfg         userConfig
	userCfgBackup   userConfig
	titleSub        int  // 0=none, 1=start submenu, 2=gallery submenu
	titleRouteSub   bool // route A..D sub-submenu open
	titleSubFocus   int  // focused item index in active submenu (for highlight + tooltip)
	titleRouteFocus int  // focused item index in route A..D sub-submenu
	kodawari        bool // true=拘り表現 (default), false=通常表現
	blindOff        bool // false=目隠しあり (default), true=目隠しなし (DLC2 sys_2)
	gtMode          bool // msg_button.ini GOODTiming (GT機能 ON/OFF)
	extensionMode   bool // msg_button.ini Extension (延長)
	slotPage        int  // 0..9 normal pages, 10=QuickSave page
	qSaveCursor     int
	cgCat           int // 0=和樹とのエッチ, 1=金森とのエッチ
	cgPage          int
	cgGroupIdx      int // index into s.cgGroups
	cgVarIdx        int
	cgZoom          int // 0=100%, 1=125%, 2=150%
	cgPanX          int
	cgPanY          int
	cgBarVisible    bool
	replayCat       int // 0=和樹とのエッチ, 1=金森とのエッチ
	replayPage      int
	musicPlayingIdx int
	musicLoop       bool
	hoverX          int
	hoverY          int
	hoverValid      bool
	lastHoverKey    string
	dragActive      bool
	dragUI          uiMode
	dragLastAt      time.Time
	dragLastX       int
	dragLastY       int
	hostReq         string
	hostReqSerial   uint32
	lastErr         string
}

// Protocol constants aligned verbatim with app/lib/core/bridge/protocol_consts.dart.
const (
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
	optGpuCompositing   = uint32(3)

	audioNoTarget       = uint32(0xFFFFFFFF)
	audioChBGM          = uint32(1)
	audioChVoice        = uint32(2)
	audioChBGVoiceBase  = uint32(100)
	audioChScriptSEBase = uint32(200)
	audioChUISERingBase = uint32(500)

	maxBacklogEntries = 500
)

func New() *Session {
	return &Session{
		width:              defaultWidth,
		height:             defaultHeight,
		scriptCache:        make(map[string]*AdvScript),
		kodawariToNormal:   make(map[string]string),
		normalToKodawari:   make(map[string]string),
		blindOnToOff:       make(map[string]string),
		blindOffToOn:       make(map[string]string),
		localVars:          make(map[string]int32),
		globalVars:         make(map[string]int32),
		pendingSprites:     make(map[int]spriteObj),
		activeSprites:      make(map[int]spriteObj),
		spriteAnims:        make(map[int]*spriteAnim),
		spriteTweens:       make(map[int][]*spriteTweenSeg),
		stagedTweens:       make(map[int][]*spriteTweenSeg),
		stagedEndState:     make(map[int]spriteObj),
		shakeLockedSlots:   make(map[int]bool),
		effectRand:         rand.New(rand.NewSource(time.Now().UnixNano())),
		imgCache:           make(map[string]*image.RGBA),
		imgOpaque:          make(map[string]bool),
		thumbCache:         make(map[string]*image.RGBA),
		audioMatPath:       make(map[string]string),
		activeSEChs:        make(map[uint32]bool),
		activeSEState:      make(map[uint32]savedLoopAudio),
		activeBGVoiceChs:   make(map[uint32]bool),
		activeBGVoiceState: make(map[uint32]savedLoopAudio),
		readSet:            make(map[string]bool),
		userCfg:            defaultUserConfig(),
		userCfgBackup:      defaultUserConfig(),
		frame:              image.NewRGBA(image.Rect(0, 0, defaultWidth, defaultHeight)),
		dirty:              true,
		gpuEnabled:         true,
		gpuEnc:             core.NewGpuEncoder(),
		gpuTracker:         core.NewGpuTextureTracker(core.DefaultGpuTextureBudgetBytes),
		gpuNextTexID:       gpuFirstAssetTexID,
		gpuTexByKey:        make(map[string]uint32, 64),
		gpuTexMeta:         make(map[uint32]gpuTexAsset, 64),
		uiProfile:          uiProfileRinjin1280,
		showMessageFrame:   true,
		kodawari:           true,
		gtMode:             true,
		bgmVol:             0.85,
		cgBarVisible:       true,
		musicPlayingIdx:    -1,
		musicLoop:          true,
	}
}

// ComposeWritesBGRA tells capi.go that Compose writes RGBA directly so capi does NOT swap R/B.
func (s *Session) ComposeWritesBGRA() bool { return true }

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
	s.loadReadSet()
	s.loadGlobalVars()
	s.loadUserConfig()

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
	s.uiProfile = s.detectUIProfile()

	s.hasExFlow = s.cfg.ExFlow != "" && st.Has(s.cfg.ExFlow)
	s.hasExFlow2 = s.cfg.ExFlow2 != "" && st.Has(s.cfg.ExFlow2)

	// Load 拘り表現 <-> 通常表現 bidirectional texture swap tables (base + DLC1 + DLC2 + DLC3)
	s.kodawariToNormal = make(map[string]string)
	s.normalToKodawari = make(map[string]string)
	for _, p := range []string{
		"cfg/change_texture_list.ini",
		"sys_2/cfg/change_texture_list.ini",
		"sys_1/cfg/change_texture_list.ini",
		"sys_3/cfg/change_texture_list.ini",
	} {
		if raw, err := st.Read(p); err == nil {
			parseChangeTextureListINI(raw, s.kodawariToNormal, s.normalToKodawari)
		}
	}

	// Load DLC2 目隠しあり <-> 目隠しなし table (rinjin.exe 0x472117 / 0x4728a4)
	s.blindOnToOff = make(map[string]string)
	s.blindOffToOn = make(map[string]string)
	if raw, err := st.Read("sys_2/cfg/change_blind_list.ini"); err == nil {
		parseChangeTextureListINI(raw, s.blindOffToOn, s.blindOnToOff)
	}
	s.hasBlindDLC = len(s.blindOnToOff) > 0 || st.Has("sys_2/obj/h105_000.bmp")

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

func (s *Session) detectUIProfile() nekosdkUIProfile {
	if s.width != 1280 || s.height != 720 {
		return uiProfileGeneric
	}
	app := strings.ToLower(s.cfg.AppName)
	if strings.Contains(s.cfg.AppName, "隣人") || strings.Contains(app, "rinjin") {
		return uiProfileRinjin1280
	}
	if s.store != nil && (s.store.Has("obj/d000_000.bmp") || s.store.Has("obj/h000_000.bmp") || s.store.Has("cfg/change_texture_list.ini")) {
		return uiProfileRinjin1280
	}
	return uiProfileGeneric
}

func (s *Session) Close() error {
	s.flushReadSet()
	s.flushGlobalVars()
	s.saveUserConfig()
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

func (s *Session) emitHostRequest(req string) {
	if req == "exit" {
		s.stopAudioAll()
	}
	s.hostReq = req
	s.hostReqSerial++
}

func (s *Session) playUISE(rel string, vol float64) {
	if rel == "" {
		return
	}
	ch := audioChUISERingBase + (s.uiSERing % 8)
	s.uiSERing++
	s.playSE(rel, vol, false, ch)
}

// playClickSE plays rinjin.exe SYSTEM_SELECT (sys\sys_select.ogg) on UI confirm clicks.
func (s *Session) playClickSE() {
	if s.cfg.SysSelectSE != "" {
		s.playUISE(s.cfg.SysSelectSE, 0.85)
	} else if s.cfg.ClickSE != "" {
		s.playUISE(s.cfg.ClickSE, 0.85)
	}
}

// playCancelSE plays rinjin.exe SYSTEM_CANCEL (sys\sys_cancel.ogg) on UI back/cancel.
func (s *Session) playCancelSE() {
	if s.cfg.SysCancelSE != "" {
		s.playUISE(s.cfg.SysCancelSE, 0.85)
	}
}

// playIntersectSE plays rinjin.exe SYSTEM_INTERSECT (sys\sys_intersect.ogg) on button focus/hover.
func (s *Session) playIntersectSE() {
	if s.cfg.SysIntersectSE != "" {
		s.playUISE(s.cfg.SysIntersectSE, 0.75)
	}
}

// playDialogueClickSE plays rinjin.exe ClickSE (sys\se00_0046_click.ogg) on dialogue advance.
func (s *Session) playDialogueClickSE() {
	if s.cfg.ClickSE != "" {
		s.playUISE(s.cfg.ClickSE, 0.70)
	}
}

func (s *Session) enterTitle() {
	s.ui = uiTitle
	s.uiPrev = uiTitle
	s.titleSub = 0
	s.titleRouteSub = false
	s.inReplay = false
	s.returnToCG = false
	s.flowScript = ""
	s.scrScript = ""
	s.choices = nil
	s.choiceImg = ""
	s.curSpeaker = ""
	s.curText = ""
	s.msgVisible = false
	s.hideMsgBox = false
	s.musicPlayingIdx = -1
	s.clearAllEffects()
	s.step = core.StepAwaitTitle
	s.stopAudioAll()
	if s.cfg.TitleBGM != "" {
		s.playBGM(s.cfg.TitleBGM, 0.85, true)
	}
	s.dirty = true
}

func (s *Session) startFlowAt(flowPath string, startNode int32, replay bool) {
	s.ui = uiNone
	s.uiPrev = uiNone
	s.inReplay = replay
	s.localVars = make(map[string]int32)
	s.pendingSprites = make(map[int]spriteObj)
	s.activeSprites = make(map[int]spriteObj)
	s.pendingDirty = false
	s.clearAllEffects()
	s.choices = nil
	s.choiceImg = ""
	s.curSpeaker = ""
	s.curText = ""
	s.msgVisible = false
	s.hideMsgBox = false
	s.messageUnread = false
	s.backlog = s.backlog[:0]
	s.scrScript = ""
	s.scrNodeID = 0
	s.curScrNodeID = 0
	s.lastVoice = ""
	s.lastVoiceRel = ""
	s.flowScript = flowPath
	s.routeMode = inferRouteMode(flowPath, startNode)
	s.stopAudioAll()

	if sc, err := s.loadScript(flowPath); err == nil {
		if startNode > 0 && sc.Node(startNode) != nil {
			s.flowNodeID = startNode
		} else {
			s.flowNodeID = sc.StartID
		}
	} else {
		s.lastErr = err.Error()
		s.flowNodeID = -1
	}
	s.step = core.StepContinue
	s.dirty = true
}

func (s *Session) startFlow(flowPath string, replay bool) {
	s.startFlowAt(flowPath, 0, replay)
}

func (s *Session) Start(entry uint32) (core.Step, error) {
	if entry == 0 {
		if s.ui == uiTitle && s.step == core.StepAwaitTitle && (s.bgm != "" || s.cfg.TitleBGM == "") {
			return s.step, nil
		}
		s.enterTitle()
		return s.step, nil
	}
	idx := int(entry) - 1
	if idx >= 0 && idx < len(s.replays) {
		s.returnToCG = false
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
		s.globalVarsDirty = true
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
	if s.ui != uiNone || s.step == core.StepWait {
		return s.step, nil
	}
	if budget == 0 {
		budget = 4096
	}
	for i := uint32(0); i < budget; i++ {
		if s.scrScript != "" {
			if s.stepScr() {
				return s.step, nil
			}
			continue
		}
		if s.flowScript != "" {
			if s.stepFlow() {
				return s.step, nil
			}
			continue
		}
		if s.inReplay {
			s.inReplay = false
			if s.returnToCG {
				s.returnToCG = false
				s.ui = uiCGView
				s.cgBarVisible = true
				s.playCurrentCGBGM()
			} else {
				s.ui = uiReplay
				if s.cfg.TitleBGM != "" {
					s.playBGM(s.cfg.TitleBGM, 0.85, true)
				}
			}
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
	case 0, 43:
		s.flowNodeID = n.Ints[36]
	case 1:
		target := strings.TrimSpace(decodeSJISBytes(n.Strs[0]))
		s.flowNodeID = n.Ints[36]
		if target != "" {
			if sub, err := s.loadScript(target); err == nil {
				s.scrScript = target
				s.scrNodeID = sub.StartID
			}
		}
	case 2:
		if n.Ints[36] > 0 {
			s.flowNodeID = n.Ints[36]
		} else {
			s.flowScript = ""
		}
	case 3:
		img := strings.TrimSpace(decodeSJISBytes(n.Strs[0]))
		cmt := strings.TrimSpace(decodeSJISBytes(n.Strs[31]))
		s.choiceImg = img
		s.choices = resolveChoiceLabels(img, cmt)
		s.flowNodeID = n.Ints[36]
		s.step = core.StepAwaitChoice
		s.dirty = true
		return true
	case 4:
		if s.lastChoice == int(n.Ints[4]) {
			s.flowNodeID = n.Ints[36]
		} else {
			s.flowNodeID = n.Ints[37]
		}
	case 5:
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
	case 6:
		s.setVar(n.Ints[4], n.Ints[5], n.Ints[6], n.Ints[8], n.Ints[9])
		s.flowNodeID = n.Ints[36]
	case 22:
		s.flowScript = ""
	case 31:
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
	case 0, 1:
		s.scrNodeID = n.Ints[36]
	case 2: // [ウエイト]
		if s.pendingDirty {
			s.commitPendingSprites()
		}
		// Preserve tiny phase-offset waits (e.g. 25ms) between multi-layer op=19 starts,
		// EXCEPT when an op=9 transition or op=50 flash is actively running (in which case
		// an op=2 wait like 150ms explicitly waits for the transition/flash to play out).
		if n.Ints[4] > 0 && n.Ints[4] <= 200 && len(s.spriteAnims) > 0 && !s.transition.active && !s.flash.active {
			dtFrames := float64(n.Ints[4]) * effectFPS / 1000.0
			for _, a := range s.spriteAnims {
				if a != nil && !a.done {
					a.advance(dtFrames)
				}
			}
			s.scrNodeID = n.Ints[36]
		} else {
			s.scrNodeID = n.Ints[36]
			if n.Ints[4] > 0 && s.userCfg.WaitOn && !s.skipMode {
				ms := int(n.Ints[4]) * clampInt(s.userCfg.WaitScale, 0, 200) / 100
				if ms > 8000 {
					ms = 8000
				}
				if ms >= 50 {
					s.waitMs = uint32(ms)
					s.waitRemainingMs = float64(ms)
					s.step = core.StepWait
					s.dirty = true
					return true
				}
			}
		}
	case 4:
		s.msgVisible = false
		s.dirty = true
		s.scrNodeID = n.Ints[36]
	case 5:
		if s.pendingDirty {
			s.commitPendingSprites()
		}
		s.curScrNodeID = n.ID
		s.curSpeaker = decodeSpeaker(n.Strs[0])
		s.curText = cleanDialogue(decodeText(n.Strs[1]))
		s.msgVisible = true
		s.hideMsgBox = false
		s.markDialogueRead(s.scrScript, n.ID)
		s.appendBacklog(s.curSpeaker, s.scrScript, s.curText)
		if len(n.Strs[2]) > 0 {
			v := strings.TrimSpace(decodeSJISBytes(n.Strs[2]))
			if v != "" {
				s.playVoice(v, 1.0)
			} else {
				s.lastVoice = ""
				s.lastVoiceRel = ""
			}
		} else {
			s.lastVoice = ""
			s.lastVoiceRel = ""
		}
		s.scrNodeID = n.Ints[36]
		s.step = core.StepAwaitInput
		s.dirty = true
		return true
	case 9: // [画面更新] (rinjin.exe CTransUpdateCg: Fade/BitmapFade/Blur3/Zoom3/Zyami)
		kind := int(n.Ints[4])
		rawMs := int(n.Ints[5])
		maskPath := ""
		if kind == 2 {
			// Verified from rinjin.exe 0x4e3157: Strs[0] rule mask is ONLY loaded when type==2.
			maskPath = strings.TrimSpace(decodeSJISBytes(n.Strs[0]))
		}
		ms := rawMs * clampInt(s.userCfg.WaitScale, 0, 200) / 100
		if ms > 4000 {
			ms = 4000
		}
		// Zoom3 (53, 2371x), Blur3 (40, 21x), and Zyami (54, 7x) are self-animating
		// visual effects even when no sprite changed (!s.pendingDirty).
		selfAnimatingTrans := kind == 40 || kind == 53 || kind == 54
		if s.userCfg.EffectOn && !s.skipMode && kind != 0 && ms >= 50 &&
			(s.pendingDirty || selfAnimatingTrans) &&
			(len(s.activeSprites) > 0 || len(s.pendingSprites) > 0) {
			s.ensureStageBuffers()
			// Snapshot active sprite descriptors so pre-existing op=19 bounce / pre-op=9
			// op=25 camera pans keep moving smoothly in lockstep during op=9 transitions,
			// while new post-op=9 op=25 tweens (tagged with the bumped transGen) only
			// animate the incoming activeSprites!
			s.transPrevSprites = make(map[int]spriteObj, len(s.activeSprites))
			for k, v := range s.activeSprites {
				s.transPrevSprites[k] = v
			}
			s.transGen++
			if s.transGen == 0 {
				s.transGen = 1
			}
			s.commitPendingSprites()
			s.transition.start(kind, ms, maskPath)
			s.dirty = true
			// Verified from rinjin.exe 0x4e32f5 (CTransUpdateCg) & 282-script audit:
			// op=9 is NON-BLOCKING so immediate op=25 camera pullbacks (651x), op=19
			// bounces (171x), op=35 SEs (843x), op=53 shakes (21x), op=74 motion blur
			// (14x), and op=5 dialogue (1780x) overlap smoothly with Zoom3/Blur3/Fade;
			// scripts emit an explicit op=2 WAIT (249x) whenever blocking is desired.
			s.scrNodeID = n.Ints[36]
			return false
		}
		s.transition = screenTransition{}
		s.transPrevSprites = nil
		s.commitPendingSprites()
		s.scrNodeID = n.Ints[36]
	case 15:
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
			delete(s.spriteAnims, slot)
			delete(s.spriteTweens, slot)
			delete(s.stagedTweens, slot)
			delete(s.stagedEndState, slot)
			s.pendingDirty = true
		}
		s.scrNodeID = n.Ints[36]
	case 17:
		slot := int(n.Ints[4])
		delete(s.pendingSprites, slot)
		delete(s.spriteAnims, slot)
		delete(s.spriteTweens, slot)
		delete(s.stagedTweens, slot)
		delete(s.stagedEndState, slot)
		s.pendingDirty = true
		s.scrNodeID = n.Ints[36]
	case 18: // [画像情報変更] (rinjin.exe 0x4e41fc)
		slot := int(n.Ints[7])
		if _, ok := s.pendingSprites[slot]; ok {
			// Bake active op=25 tween on this slot, but preserve independent op=19 spriteAnim bounce.
			s.bakeSlotLiveState(slot)
			sp := s.pendingSprites[slot]
			allowCam := s.userCfg.CameraWork || !isCGSpritePath(sp.Path)
			if n.Ints[20] != 0 && allowCam {
				if n.Ints[4] == 1 {
					sp.X += int(n.Ints[5])
					sp.Y += int(n.Ints[6])
				} else {
					sp.X = int(n.Ints[5])
					sp.Y = int(n.Ints[6])
				}
			}
			if n.Ints[21] != 0 && allowCam {
				if n.Ints[8] > 0 {
					sp.ScaleX = int(n.Ints[8])
				}
				if n.Ints[9] > 0 {
					sp.ScaleY = int(n.Ints[9])
				}
				sp.CustomPivotX = n.Ints[12] == 0
				sp.CustomPivotY = n.Ints[13] == 0
				sp.ScalePivotX = int(n.Ints[10])
				sp.ScalePivotY = int(n.Ints[11])
			}
			if n.Ints[22] != 0 && allowCam {
				sp.RotDeg = int(n.Ints[14])
				sp.CustomRotPivotX = n.Ints[17] == 0
				sp.CustomRotPivotY = n.Ints[18] == 0
				sp.RotPivotX = int(n.Ints[15])
				sp.RotPivotY = int(n.Ints[16])
			}
			if n.Ints[23] != 0 {
				sp.Alpha = clampInt(int(n.Ints[19]), 0, 256)
			}
			if n.Ints[25] != 0 {
				// Verified from rinjin.exe 0x4e4357 -> CTalkCgImage::SetBlur (0x57b2b0).
				sp.Blur = clampInt(int(n.Ints[24]), 0, 255)
			}
			s.pendingSprites[slot] = sp
			s.pendingDirty = true
		}
		s.scrNodeID = n.Ints[36]
	case 25: // [画像情報変更EX] (rinjin.exe 0x46732f / 0x4f0682 / 0x4f0975 / 0x4f0d48)
		slot := int(n.Ints[7])
		if _, ok := s.pendingSprites[slot]; ok {
			// Replace running op=25 tween (baking its live state) so later zoom-outs are never
			// shadowed by long 3600f zoom-ins, while preserving independent op=19 bounce anime!
			if n.Ints[31] != 0 || len(s.spriteTweens[slot]) > 0 {
				s.bakeSlotLiveState(slot)
			}
			sp := s.pendingSprites[slot]
			prev := sp
			if len(s.stagedTweens[slot]) > 0 {
				prev = s.stagedEndState[slot]
			}
			next := prev
			allowCam := s.userCfg.CameraWork || !isCGSpritePath(sp.Path)
			hasPos := n.Ints[20] != 0 && allowCam
			hasScale := n.Ints[21] != 0 && allowCam
			hasRot := n.Ints[22] != 0 && allowCam
			hasAlpha := n.Ints[23] != 0

			if hasPos {
				if n.Ints[4] == 1 {
					next.X += int(n.Ints[5])
					next.Y += int(n.Ints[6])
				} else {
					next.X = int(n.Ints[5])
					next.Y = int(n.Ints[6])
				}
			}
			if hasScale {
				if n.Ints[8] > 0 {
					next.ScaleX = int(n.Ints[8])
				}
				if n.Ints[9] > 0 {
					next.ScaleY = int(n.Ints[9])
				}
				next.CustomPivotX = n.Ints[12] == 0
				next.CustomPivotY = n.Ints[13] == 0
				next.ScalePivotX = int(n.Ints[10])
				next.ScalePivotY = int(n.Ints[11])
			}
			if hasRot {
				next.RotDeg = int(n.Ints[14])
				next.CustomRotPivotX = n.Ints[17] == 0
				next.CustomRotPivotY = n.Ints[18] == 0
				next.RotPivotX = int(n.Ints[15])
				next.RotPivotY = int(n.Ints[16])
			}
			if hasAlpha {
				next.Alpha = clampInt(int(n.Ints[19]), 0, 256)
			}

			dur := int(n.Ints[29])
			easeOut := false
			if dur < 0 {
				dur = -dur
				easeOut = true
			}
			seg := &spriteTweenSeg{
				startFrame:      float64(maxInt(0, int(n.Ints[28]))),
				durFrames:       float64(dur),
				easingMode:      int(n.Ints[30]),
				easeOut:         easeOut,
				transGen:        s.transGen,
				hasPos:          hasPos,
				fromX:           float64(prev.X),
				fromY:           float64(prev.Y),
				toX:             float64(next.X),
				toY:             float64(next.Y),
				hasScale:        hasScale,
				fromSX:          float64(prev.ScaleX),
				fromSY:          float64(prev.ScaleY),
				toSX:            float64(next.ScaleX),
				toSY:            float64(next.ScaleY),
				customPivotX:    next.CustomPivotX,
				customPivotY:    next.CustomPivotY,
				scalePivotX:     next.ScalePivotX,
				scalePivotY:     next.ScalePivotY,
				hasRot:          hasRot,
				fromRot:         float64(prev.RotDeg),
				toRot:           float64(next.RotDeg),
				customRotPivotX: next.CustomRotPivotX,
				customRotPivotY: next.CustomRotPivotY,
				rotPivotX:       next.RotPivotX,
				rotPivotY:       next.RotPivotY,
				hasAlpha:        hasAlpha,
				fromA:           float64(prev.Alpha),
				toA:             float64(next.Alpha),
			}
			// Per rinjin.exe 0x467990: Ints[32]==0 stages into buffer without starting;
			// Ints[32]!=0 starts the staged chain now. Instant dur==0 with empty stage applies directly.
			startNow := n.Ints[32] != 0 || (dur == 0 && len(s.stagedTweens[slot]) == 0)
			s.stagedTweens[slot] = append(s.stagedTweens[slot], seg)
			s.stagedEndState[slot] = next

			if startNow {
				segs := s.stagedTweens[slot]
				finalSP := s.stagedEndState[slot]
				delete(s.stagedTweens, slot)
				delete(s.stagedEndState, slot)
				s.pendingSprites[slot] = finalSP
				s.pendingDirty = true
				if act, okAct := s.activeSprites[slot]; okAct && act.Path == finalSP.Path {
					s.activeSprites[slot] = finalSP
				}
				hasTimed := false
				for _, sg := range segs {
					if sg.durFrames > 0 && (sg.hasPos || sg.hasScale || sg.hasRot || sg.hasAlpha) {
						hasTimed = true
						break
					}
				}
				if hasTimed && s.userCfg.EffectOn && !s.skipMode {
					s.spriteTweens[slot] = segs
				} else {
					delete(s.spriteTweens, slot)
				}
				s.dirty = true
			}
		}
		s.scrNodeID = n.Ints[36]
	case 19: // [画像情報変更アニメ開始]
		slot := int(n.Ints[4])
		loop := n.Ints[5] != 0
		raw := decodeSJISBytes(n.Strs[0])
		// Keep running op=25 camera zoom/pan alive; op=19 bounce runs concurrently on top.
		if s.userCfg.EffectOn {
			if anim := parseSpriteAnimScript(raw, loop); anim != nil {
				s.spriteAnims[slot] = anim
				s.dirty = true
			}
		} else {
			delete(s.spriteAnims, slot)
		}
		s.scrNodeID = n.Ints[36]
	case 20: // [画像情報変更アニメ終了]
		slot := int(n.Ints[4])
		if slot == 0 {
			s.spriteAnims = make(map[int]*spriteAnim)
		} else {
			delete(s.spriteAnims, slot)
		}
		s.dirty = true
		s.scrNodeID = n.Ints[36]
	case 22:
		s.pendingSprites = make(map[int]spriteObj)
		s.spriteAnims = make(map[int]*spriteAnim)
		s.spriteTweens = make(map[int][]*spriteTweenSeg)
		s.stagedTweens = make(map[int][]*spriteTweenSeg)
		s.stagedEndState = make(map[int]spriteObj)
		s.motionBlurValid = false
		s.pendingDirty = true
		s.scrNodeID = n.Ints[36]
	case 23:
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
	case 26: // [画像情報変更EX中断]
		s.interruptSpriteTween(int(n.Ints[4]))
		s.dirty = true
		s.scrNodeID = n.Ints[36]
	case 30:
		p := strings.TrimSpace(decodeSJISBytes(n.Strs[0]))
		vol := float64(n.Ints[5]) / 100.0
		if vol <= 0 || vol > 1.0 {
			vol = 0.8
		}
		if p != "" {
			s.playBGM(p, vol, true)
		}
		s.scrNodeID = n.Ints[36]
	case 31, 32:
		s.stopBGM()
		s.scrNodeID = n.Ints[36]
	case 33: // [ＢＧＭ音量変更]
		vol := float64(n.Ints[5]) / 100.0
		if vol < 0 {
			vol = 0
		}
		if vol > 1.0 {
			vol = 1.0
		}
		s.bgmVol = vol
		if s.bgm != "" {
			s.audioQueue = append(s.audioQueue, core.AudioEvent{
				Kind:    audioKindVolume,
				Volume:  s.effectiveBGMVol(vol),
				Channel: audioChBGM,
				Group:   audioNoTarget,
			})
		}
		s.scrNodeID = n.Ints[36]
	case 35:
		p := strings.TrimSpace(decodeSJISBytes(n.Strs[0]))
		vol := float64(n.Ints[5]) / 100.0
		if vol <= 0 || vol > 1.0 {
			vol = 0.8
		}
		if p != "" {
			// In NEKOSDK_ADVSCRIPT2 op 35: ints[8]==0 means infinite loop (ambient), ints[8]==1 means play once!
			loop := n.Ints[8] == 0
			ch := audioChScriptSEBase + uint32(maxInt(0, int(n.Ints[4])))
			s.activeSEChs[ch] = true
			if loop {
				s.activeSEState[ch] = savedLoopAudio{Path: p, Vol: vol, Loop: true}
			} else {
				delete(s.activeSEState, ch)
			}
			s.playSE(p, vol, loop, ch)
		}
		s.scrNodeID = n.Ints[36]
	case 36: // SE stop single channel
		ch := audioChScriptSEBase + uint32(maxInt(0, int(n.Ints[4])))
		delete(s.activeSEChs, ch)
		delete(s.activeSEState, ch)
		s.audioQueue = append(s.audioQueue, core.AudioEvent{Kind: audioKindStopSE, Channel: ch, Group: audioNoTarget})
		s.scrNodeID = n.Ints[36]
	case 37: // SE stop all channels
		for ch := range s.activeSEChs {
			s.audioQueue = append(s.audioQueue, core.AudioEvent{Kind: audioKindStopSE, Channel: ch, Group: audioNoTarget})
		}
		s.activeSEChs = make(map[uint32]bool)
		s.activeSEState = make(map[uint32]savedLoopAudio)
		s.audioQueue = append(s.audioQueue, core.AudioEvent{Kind: audioKindStopSE, Channel: audioNoTarget, Group: audioNoTarget})
		s.scrNodeID = n.Ints[36]
	case 38: // [ＳＥ音量変更]
		ch := audioChScriptSEBase + uint32(maxInt(0, int(n.Ints[4])))
		vol := float64(n.Ints[5]) / 100.0
		if vol < 0 {
			vol = 0
		}
		if vol > 1.0 {
			vol = 1.0
		}
		rel := ""
		if st, ok := s.activeSEState[ch]; ok {
			rel = st.Path
			st.Vol = vol
			s.activeSEState[ch] = st
		}
		s.audioQueue = append(s.audioQueue, core.AudioEvent{
			Kind:    audioKindVolume,
			Volume:  s.effectiveSEVol(rel, vol),
			Channel: ch,
			Group:   audioNoTarget,
		})
		s.scrNodeID = n.Ints[36]
	case 40:
		s.stopAudioAll()
		s.scrNodeID = n.Ints[36]
	case 41: // Background / looping voice (e.g. breathing ch 5/6; ints[8]==0 means loop)
		p := strings.TrimSpace(decodeSJISBytes(n.Strs[0]))
		vol := float64(n.Ints[5]) / 100.0
		if vol <= 0 || vol > 1.0 {
			vol = 0.8
		}
		if p != "" {
			loop := n.Ints[8] == 0
			ch := audioChBGVoiceBase + uint32(maxInt(0, int(n.Ints[4])))
			s.activeBGVoiceChs[ch] = true
			if loop {
				s.activeBGVoiceState[ch] = savedLoopAudio{Path: p, Vol: vol, Loop: true}
			} else {
				delete(s.activeBGVoiceState, ch)
			}
			s.playBGVoice(p, vol, loop, ch)
		}
		s.scrNodeID = n.Ints[36]
	case 42: // Voice stop single channel
		ch := audioChBGVoiceBase + uint32(maxInt(0, int(n.Ints[4])))
		delete(s.activeBGVoiceChs, ch)
		delete(s.activeBGVoiceState, ch)
		s.audioQueue = append(s.audioQueue, core.AudioEvent{Kind: audioKindStopVoice, Channel: ch, Group: audioNoTarget})
		s.scrNodeID = n.Ints[36]
	case 43: // Voice stop all
		s.audioQueue = append(s.audioQueue, core.AudioEvent{Kind: audioKindStopVoice, Channel: audioChVoice, Group: audioNoTarget})
		for ch := range s.activeBGVoiceChs {
			s.audioQueue = append(s.audioQueue, core.AudioEvent{Kind: audioKindStopVoice, Channel: ch, Group: audioNoTarget})
		}
		s.activeBGVoiceChs = make(map[uint32]bool)
		s.activeBGVoiceState = make(map[uint32]savedLoopAudio)
		s.scrNodeID = n.Ints[36]
	case 44: // [ボイス音量変更]
		ch := audioChBGVoiceBase + uint32(maxInt(0, int(n.Ints[4])))
		vol := float64(n.Ints[5]) / 100.0
		if vol < 0 {
			vol = 0
		}
		if vol > 1.0 {
			vol = 1.0
		}
		rel := ""
		if st, ok := s.activeBGVoiceState[ch]; ok {
			rel = st.Path
			st.Vol = vol
			s.activeBGVoiceState[ch] = st
		}
		s.audioQueue = append(s.audioQueue, core.AudioEvent{
			Kind:    audioKindVolume,
			Volume:  s.effectiveVoiceVol(rel, vol, true),
			Channel: ch,
			Group:   audioNoTarget,
		})
		s.scrNodeID = n.Ints[36]
	case 50: // [フラッシュ] (rinjin.exe 0x466ee4..0x4671b2)
		s.scrNodeID = n.Ints[36]
		if s.userCfg.EffectOn && !s.skipMode {
			holdMs := maxInt(0, int(n.Ints[4]))
			fadeInMs := maxInt(0, int(n.Ints[9]))
			fadeOutMs := maxInt(0, int(n.Ints[11]))
			s.flash.start(int(n.Ints[5]), int(n.Ints[6]), int(n.Ints[7]), fadeInMs, holdMs, fadeOutMs)
			s.dirty = true
			// Verified from rinjin.exe 0x467167..0x4671b2: Ints[12] is waitMode:
			//   1 = wait fadeInMs (17x in rinjin so CG swaps at peak white!)
			//   2 = wait fadeInMs + holdMs
			//   3 = wait fadeInMs + holdMs + fadeOutMs
			//   4 = wait custom Ints[13] ms
			var flashWaitMs int
			switch int(n.Ints[12]) {
			case 1:
				flashWaitMs = fadeInMs
			case 2:
				flashWaitMs = fadeInMs + holdMs
			case 3:
				flashWaitMs = fadeInMs + holdMs + fadeOutMs
			case 4:
				flashWaitMs = maxInt(0, int(n.Ints[13]))
			}
			if flashWaitMs > 0 && s.userCfg.WaitOn {
				ms := flashWaitMs * clampInt(s.userCfg.WaitScale, 0, 200) / 100
				if ms > 8000 {
					ms = 8000
				}
				if ms >= 16 {
					s.waitMs = uint32(ms)
					s.waitRemainingMs = float64(ms)
					s.step = core.StepWait
					return true
				}
			}
		}
	case 51: // [ノイズ開始]
		if s.userCfg.EffectOn && !s.skipMode {
			s.noiseActive = true
			s.dirty = true
		}
		s.scrNodeID = n.Ints[36]
	case 52: // [ノイズ終了]
		if s.noiseActive {
			s.noiseActive = false
			s.dirty = true
		}
		s.scrNodeID = n.Ints[36]
	case 53: // [画面揺らし]
		kind := int(n.Ints[4])
		if s.userCfg.EffectOn && !(s.skipMode && (kind == 4 || kind == 5 || kind == 8)) {
			if s.effectRand == nil {
				s.effectRand = rand.New(rand.NewSource(time.Now().UnixNano()))
			}
			s.shake.startStandard(kind, float64(n.Ints[5]), s.effectRand)
			s.dirty = true
		}
		s.scrNodeID = n.Ints[36]
	case 54: // [画面揺らし停止]
		s.shake.stop(int(n.Ints[4]))
		s.dirty = true
		s.scrNodeID = n.Ints[36]
	case 55: // [画面揺らし_手ブレ]
		if s.userCfg.EffectOn {
			if s.effectRand == nil {
				s.effectRand = rand.New(rand.NewSource(time.Now().UnixNano()))
			}
			s.shake.startHandheld(
				float64(n.Ints[5]), float64(n.Ints[6]),
				float64(n.Ints[7]), float64(n.Ints[8]),
				n.Ints[9] != 0, n.Ints[10] != 0,
				s.effectRand,
			)
			s.dirty = true
		}
		s.scrNodeID = n.Ints[36]
	case 60:
		// Verified across all 33 op 60 [回想再生か？] nodes in scr.pak:
		// ints[36] = Normal play (!inReplay), ints[37] = Replay mode (inReplay).
		if !s.inReplay {
			s.scrNodeID = n.Ints[36]
		} else {
			s.scrNodeID = n.Ints[37]
		}
	case 74: // [モーションブラー開始] (rinjin.exe 0x4e5766 -> 0x50059c)
		if s.userCfg.EffectOn {
			p := float64(clampInt(int(n.Ints[4]), 1, 320))
			wasActive := s.motionBlur && (s.motionBlurValid || s.gpuMotionValid)
			s.motionBlur = true
			s.motionBlurParam = p
			s.motionBlurFading = false
			s.motionBlurFadeStart = 0
			s.motionBlurFadeDur = 0
			s.motionBlurFadeElapsed = 0
			s.motionBlurDecayFrames = 36
			if !wasActive {
				s.motionBlurValid = false
				s.gpuMotionValid = false
				s.gpuNeedResetMB = true
			}
		}
		s.scrNodeID = n.Ints[36]
	case 75: // [モーションブラー終了] (rinjin.exe 0x4e5794 -> 0x5005e8)
		fadeFrames := int(n.Ints[4])
		if !s.motionBlur || fadeFrames <= 0 || s.skipMode || !s.userCfg.EffectOn {
			s.motionBlur = false
			s.motionBlurParam = 0
			s.motionBlurFading = false
			s.motionBlurFadeStart = 0
			s.motionBlurFadeDur = 0
			s.motionBlurFadeElapsed = 0
			s.motionBlurDecayFrames = 0
			s.motionBlurValid = false
			s.gpuMotionValid = false
			s.gpuNeedResetMB = true
		} else {
			s.motionBlurFading = true
			s.motionBlurFadeStart = s.motionBlurParam
			s.motionBlurFadeDur = float64(fadeFrames)
			s.motionBlurFadeElapsed = 0
		}
		s.scrNodeID = n.Ints[36]
	case 115: // [画面揺らしEX] (rinjin.exe 0x4e92c5..0x4e932e)
		if s.userCfg.EffectOn {
			s.shake.startEx(
				float64(n.Ints[11]), float64(n.Ints[5]), float64(n.Ints[6]), float64(n.Ints[7]),
				float64(n.Ints[12]), float64(n.Ints[8]), float64(n.Ints[9]), float64(n.Ints[10]),
			)
			s.dirty = true
		}
		s.scrNodeID = n.Ints[36]
	case 140: // [画面揺らしロック]
		for _, sl := range parseSlotList(decodeSJISBytes(n.Strs[0])) {
			s.shakeLockedSlots[sl] = true
		}
		s.dirty = true
		s.scrNodeID = n.Ints[36]
	case 141: // [画面揺らしロック解除]
		slots := parseSlotList(decodeSJISBytes(n.Strs[0]))
		if len(slots) == 0 {
			s.shakeLockedSlots = make(map[int]bool)
		} else {
			for _, sl := range slots {
				delete(s.shakeLockedSlots, sl)
			}
		}
		s.dirty = true
		s.scrNodeID = n.Ints[36]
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

func (s *Session) playBGM(rel string, vol float64, loop bool) {
	p := s.materializeAudio(rel, "bgm")
	if p == "" {
		return
	}
	s.bgm = p
	s.bgmRel = rel
	s.bgmVol = vol
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindBGM,
		Path:    p,
		Volume:  s.effectiveBGMVol(vol),
		Loop:    loop,
		Channel: audioChBGM,
		Group:   audioNoTarget,
	})
}

func (s *Session) stopBGM() {
	s.bgm = ""
	s.bgmRel = ""
	s.audioQueue = append(s.audioQueue, core.AudioEvent{Kind: audioKindStopBGM, Channel: audioChBGM, Group: audioNoTarget})
}

func (s *Session) playSE(rel string, vol float64, loop bool, ch uint32) {
	eff := s.effectiveSEVol(rel, vol)
	if eff <= 0 {
		return
	}
	p := s.materializeAudio(rel, "se")
	if p == "" {
		return
	}
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindSE,
		Path:    p,
		Volume:  eff,
		Loop:    loop,
		Channel: ch,
		Group:   audioNoTarget,
	})
}

func (s *Session) playVoice(rel string, vol float64) {
	s.lastVoiceRel = rel
	p := s.materializeAudio(rel, "voice")
	if p == "" {
		return
	}
	s.lastVoice = p
	eff := s.effectiveVoiceVol(rel, vol, false)
	if eff <= 0 {
		return
	}
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindVoice,
		Path:    p,
		Volume:  eff,
		Channel: audioChVoice,
		Group:   audioNoTarget,
	})
}

func (s *Session) playBGVoice(rel string, vol float64, loop bool, ch uint32) {
	eff := s.effectiveVoiceVol(rel, vol, true)
	if eff <= 0 {
		return
	}
	p := s.materializeAudio(rel, "voice")
	if p == "" {
		return
	}
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindVoice,
		Path:    p,
		Volume:  eff,
		Loop:    loop,
		Channel: ch,
		Group:   audioNoTarget,
	})
}

func (s *Session) stopAudioAll() {
	s.bgm = ""
	s.bgmRel = ""
	s.activeSEChs = make(map[uint32]bool)
	s.activeSEState = make(map[uint32]savedLoopAudio)
	s.activeBGVoiceChs = make(map[uint32]bool)
	s.activeBGVoiceState = make(map[uint32]savedLoopAudio)
	s.audioQueue = append(s.audioQueue, core.AudioEvent{Kind: audioKindStopAll, Channel: audioNoTarget, Group: audioNoTarget})
}

// =========================================================================
// Image Caching, Texture Swapping (拘り表現/通常表現) & Atlas Blitting
// =========================================================================

// resolveTexturePath mirrors rinjin.exe 0x47279e -> 0x4727ed (change_texture_list) -> 0x4728a4 (change_blind_list):
// 1. kodawari=true maps col0 (通常) -> col1 (拘り); kodawari=false maps col1 (拘り) -> col0 (通常).
// 2. blindOff=true maps col0 (目隠しあり) -> col1 (目隠しなし); blindOff=false maps col1 -> col0.
func (s *Session) resolveTexturePath(rel string) string {
	key := normalizeNekoPath(rel)
	if s.kodawari {
		if alt, ok := s.normalToKodawari[key]; ok {
			key = alt
		}
	} else {
		if alt, ok := s.kodawariToNormal[key]; ok {
			key = alt
		}
	}
	if s.blindOff {
		if alt, ok := s.blindOnToOff[key]; ok {
			key = alt
		}
	} else {
		if alt, ok := s.blindOffToOn[key]; ok {
			key = alt
		}
	}
	return key
}

// hasKodawariVariant mirrors rinjin.exe 0x47272a: true when rel has an alternate 拘り/通常 texture.
func (s *Session) hasKodawariVariant(rel string) bool {
	key := normalizeNekoPath(rel)
	if key == "" {
		return false
	}
	if _, ok := s.kodawariToNormal[key]; ok {
		return true
	}
	if _, ok := s.normalToKodawari[key]; ok {
		return true
	}
	return false
}

func (s *Session) hasActiveKodawariSprite() bool {
	for _, sp := range s.activeSprites {
		if sp.Visible && sp.Alpha > 0 && s.hasKodawariVariant(sp.Path) {
			return true
		}
	}
	return false
}

func (s *Session) setKodawari(on bool) {
	if s.kodawari == on && s.userCfg.Kodawari == on {
		return
	}
	s.kodawari = on
	s.userCfg.Kodawari = on
	s.saveUserConfig()
	s.dirty = true
}

func isRGBAOpaque(img *image.RGBA) bool {
	if img == nil {
		return false
	}
	pix := img.Pix
	for i := 3; i < len(pix); i += 4 {
		if pix[i] != 255 {
			return false
		}
	}
	return true
}

func (s *Session) loadImageRaw(key string) *image.RGBA {
	if key == "" {
		return nil
	}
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
	if len(s.imgCache) >= 48 {
		for k := range s.imgCache {
			if !strings.HasPrefix(k, "obj/") && !strings.HasPrefix(k, "sys_1/obj/") && !strings.HasPrefix(k, "sys_3/obj/") {
				delete(s.imgCache, k)
				delete(s.imgOpaque, k)
				if len(s.imgCache) <= 32 {
					break
				}
			}
		}
	}
	s.imgCache[key] = img
	s.imgOpaque[key] = isRGBAOpaque(img)
	return img
}

func (s *Session) loadImageWithOpaque(rel string) (*image.RGBA, bool) {
	if rel == "" {
		return nil, false
	}
	resolved := s.resolveTexturePath(rel)
	if img := s.loadImageRaw(resolved); img != nil {
		return img, s.imgOpaque[resolved]
	}
	orig := normalizeNekoPath(rel)
	if orig != resolved {
		if img := s.loadImageRaw(orig); img != nil {
			return img, s.imgOpaque[orig]
		}
	}
	return nil, false
}

func (s *Session) loadImage(rel string) *image.RGBA {
	img, _ := s.loadImageWithOpaque(rel)
	return img
}

func (s *Session) loadThumb(rel string, tw, th int) *image.RGBA {
	if rel == "" {
		return nil
	}
	resolved := s.resolveTexturePath(rel)
	key := fmt.Sprintf("%s@%dx%d", resolved, tw, th)
	if img, ok := s.thumbCache[key]; ok {
		return img
	}
	src := s.loadImage(rel)
	if src == nil {
		return nil
	}
	if src.Bounds().Dx() == tw && src.Bounds().Dy() == th {
		return src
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

func cellRect(img *image.RGBA, cols, rows, c, r int) image.Rectangle {
	if img == nil || cols <= 0 || rows <= 0 {
		return image.Rectangle{}
	}
	cw := img.Bounds().Dx() / cols
	ch := img.Bounds().Dy() / rows
	return image.Rect(c*cw, r*ch, (c+1)*cw, (r+1)*ch)
}

func (s *Session) blitCell(img *image.RGBA, cols, rows, c, r, dx, dy int) {
	if img == nil {
		return
	}
	blitAlpha(s.frame, img, cellRect(img, cols, rows, c, r), dx, dy, 255)
}

// div255 computes exact v/255 for all v in [0, 65025] without integer division.
func div255(v uint32) uint8 {
	return uint8((v + 1 + (v >> 8)) >> 8)
}

func blitAlphaOpaque(dst *image.RGBA, src *image.RGBA, srcRect image.Rectangle, dx, dy int) {
	if src == nil {
		return
	}
	sb := srcRect.Intersect(src.Bounds())
	if sb.Empty() {
		return
	}
	db := dst.Bounds()
	x0 := maxInt(dx, db.Min.X)
	y0 := maxInt(dy, db.Min.Y)
	x1 := minInt(dx+sb.Dx(), db.Max.X)
	y1 := minInt(dy+sb.Dy(), db.Max.Y)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	sx0 := sb.Min.X + (x0 - dx)
	sy0 := sb.Min.Y + (y0 - dy)
	rowBytes := (x1 - x0) * 4
	for y := 0; y < y1-y0; y++ {
		sOff := (sy0+y)*src.Stride + sx0*4
		dOff := (y0+y)*dst.Stride + x0*4
		copy(dst.Pix[dOff:dOff+rowBytes], src.Pix[sOff:sOff+rowBytes])
	}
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
	x0 := maxInt(dx, db.Min.X)
	y0 := maxInt(dy, db.Min.Y)
	x1 := minInt(dx+sb.Dx(), db.Max.X)
	y1 := minInt(dy+sb.Dy(), db.Max.Y)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	sx0 := sb.Min.X + (x0 - dx)
	sy0 := sb.Min.Y + (y0 - dy)
	w := x1 - x0
	sPix := src.Pix
	dPix := dst.Pix
	a32 := uint32(alpha)
	parallelRows(0, y1-y0, func(startRow, endRow int) {
		for row := startRow; row < endRow; row++ {
			sBase := (sy0+row)*src.Stride + sx0*4
			dBase := (y0+row)*dst.Stride + x0*4
			for i := 0; i < w*4; i += 4 {
				si := sBase + i
				sa := uint32(sPix[si+3])
				if sa == 0 {
					continue
				}
				if a32 != 255 {
					sa = uint32(div255(sa * a32))
					if sa == 0 {
						continue
					}
				}
				di := dBase + i
				if sa == 255 {
					dPix[di+0] = sPix[si+0]
					dPix[di+1] = sPix[si+1]
					dPix[di+2] = sPix[si+2]
					dPix[di+3] = 255
					continue
				}
				inv := 255 - sa
				dPix[di+0] = div255(uint32(sPix[si+0])*sa + uint32(dPix[di+0])*inv)
				dPix[di+1] = div255(uint32(sPix[si+1])*sa + uint32(dPix[di+1])*inv)
				dPix[di+2] = div255(uint32(sPix[si+2])*sa + uint32(dPix[di+2])*inv)
				dPix[di+3] = 255
			}
		}
	})
}

// parallelRows splits large horizontal scanline ranges across up to 4 goroutines
// so 1280x720 multi-layer 60fps software compositing stays well under 2ms on mobile ARM64.
func parallelRows(y0, y1 int, fn func(startY, endY int)) {
	rows := y1 - y0
	workers := runtime.GOMAXPROCS(0)
	if workers > 4 {
		workers = 4
	}
	if workers < 2 || rows < 64 {
		fn(y0, y1)
		return
	}
	var wg sync.WaitGroup
	wg.Add(workers - 1)
	for w := 1; w < workers; w++ {
		sy := y0 + (rows*w)/workers
		ey := y0 + (rows*(w+1))/workers
		go func(a, b int) {
			defer wg.Done()
			fn(a, b)
		}(sy, ey)
	}
	fn(y0, y0+rows/workers)
	wg.Wait()
}

func blitScaledAlphaFast(dst *image.RGBA, src *image.RGBA, opaque bool, dx, dy, dw, dh int, alpha uint8) {
	if src == nil || alpha == 0 || dw <= 0 || dh <= 0 {
		return
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return
	}
	if dw == sw && dh == sh {
		if opaque && alpha == 255 {
			blitAlphaOpaque(dst, src, sb, dx, dy)
		} else {
			blitAlpha(dst, src, sb, dx, dy, alpha)
		}
		return
	}
	db := dst.Bounds()
	x0 := maxInt(dx, db.Min.X)
	y0 := maxInt(dy, db.Min.Y)
	x1 := minInt(dx+dw, db.Max.X)
	y1 := minInt(dy+dh, db.Max.Y)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	sPix := src.Pix
	dPix := dst.Pix
	stepX := (int64(sw) << 16) / int64(dw)
	uStart := int64(x0-dx) * stepX
	maxSX := sw - 1

	if opaque && alpha == 255 {
		parallelRows(y0, y1, func(startY, endY int) {
			for ty := startY; ty < endY; ty++ {
				sy := int((int64(ty-dy) * int64(sh)) / int64(dh))
				if sy < 0 {
					sy = 0
				} else if sy >= sh {
					sy = sh - 1
				}
				sRow := sy * src.Stride
				dRow := ty * dst.Stride
				u := uStart
				for tx := x0; tx < x1; tx++ {
					sx := int(u >> 16)
					if sx > maxSX {
						sx = maxSX
					}
					u += stepX
					si := sRow + sx*4
					di := dRow + tx*4
					dPix[di+0] = sPix[si+0]
					dPix[di+1] = sPix[si+1]
					dPix[di+2] = sPix[si+2]
					dPix[di+3] = 255
				}
			}
		})
		return
	}

	a32 := uint32(alpha)
	parallelRows(y0, y1, func(startY, endY int) {
		for ty := startY; ty < endY; ty++ {
			sy := int((int64(ty-dy) * int64(sh)) / int64(dh))
			if sy < 0 {
				sy = 0
			} else if sy >= sh {
				sy = sh - 1
			}
			sRow := sy * src.Stride
			dRow := ty * dst.Stride
			u := uStart
			for tx := x0; tx < x1; tx++ {
				sx := int(u >> 16)
				if sx > maxSX {
					sx = maxSX
				}
				u += stepX
				si := sRow + sx*4
				sa := uint32(sPix[si+3])
				if sa == 0 {
					continue
				}
				if a32 != 255 {
					sa = uint32(div255(sa * a32))
					if sa == 0 {
						continue
					}
				}
				di := dRow + tx*4
				if sa == 255 {
					dPix[di+0] = sPix[si+0]
					dPix[di+1] = sPix[si+1]
					dPix[di+2] = sPix[si+2]
					dPix[di+3] = 255
					continue
				}
				inv := 255 - sa
				dPix[di+0] = div255(uint32(sPix[si+0])*sa + uint32(dPix[di+0])*inv)
				dPix[di+1] = div255(uint32(sPix[si+1])*sa + uint32(dPix[di+1])*inv)
				dPix[di+2] = div255(uint32(sPix[si+2])*sa + uint32(dPix[di+2])*inv)
				dPix[di+3] = 255
			}
		}
	})
}

func blitScaledAlpha(dst *image.RGBA, src *image.RGBA, dx, dy, dw, dh int, alpha uint8) {
	blitScaledAlphaFast(dst, src, false, dx, dy, dw, dh, alpha)
}

func blitRotatedScaledAlpha(dst *image.RGBA, src *image.RGBA, cx, cy, pivX, pivY float64, scaleX, scaleY, rotDeg float64, alpha uint8) {
	if src == nil || alpha == 0 || scaleX <= 0 || scaleY <= 0 {
		return
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return
	}
	rad := rotDeg * math.Pi / 180.0
	cosR := math.Cos(rad)
	sinR := math.Sin(rad)
	invSX := 1.0 / scaleX
	invSY := 1.0 / scaleY

	// Compute destination bounding box from the 4 transformed corners.
	corners := [4][2]float64{
		{-pivX, -pivY},
		{float64(sw) - pivX, -pivY},
		{-pivX, float64(sh) - pivY},
		{float64(sw) - pivX, float64(sh) - pivY},
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, c := range corners {
		sx := c[0] * scaleX
		sy := c[1] * scaleY
		rx := cx + sx*cosR - sy*sinR
		ry := cy + sx*sinR + sy*cosR
		if rx < minX {
			minX = rx
		}
		if rx > maxX {
			maxX = rx
		}
		if ry < minY {
			minY = ry
		}
		if ry > maxY {
			maxY = ry
		}
	}
	db := dst.Bounds()
	x0 := maxInt(int(math.Floor(minX)), db.Min.X)
	y0 := maxInt(int(math.Floor(minY)), db.Min.Y)
	x1 := minInt(int(math.Ceil(maxX)), db.Max.X)
	y1 := minInt(int(math.Ceil(maxY)), db.Max.Y)
	if x0 >= x1 || y0 >= y1 {
		return
	}

	// Fixed-point 16.16 inverse affine deltas per destination pixel step.
	dux := int64(math.Round(cosR * invSX * 65536.0))
	dvx := int64(math.Round(-sinR * invSY * 65536.0))
	sPix := src.Pix
	dPix := dst.Pix
	a32 := uint32(alpha)

	parallelRows(y0, y1, func(startY, endY int) {
		dxf := float64(x0) - cx
		for ty := startY; ty < endY; ty++ {
			dyf := float64(ty) - cy
			u := int64(math.Round(((dxf*cosR+dyf*sinR)*invSX + pivX) * 65536.0))
			v := int64(math.Round(((-dxf*sinR+dyf*cosR)*invSY + pivY) * 65536.0))
			dRow := ty * dst.Stride
			for tx := x0; tx < x1; tx++ {
				sx := int(u >> 16)
				sy := int(v >> 16)
				u += dux
				v += dvx
				if sx < 0 || sx >= sw || sy < 0 || sy >= sh {
					continue
				}
				si := sy*src.Stride + sx*4
				sa := uint32(sPix[si+3])
				if sa == 0 {
					continue
				}
				if a32 != 255 {
					sa = uint32(div255(sa * a32))
					if sa == 0 {
						continue
					}
				}
				di := dRow + tx*4
				if sa == 255 {
					dPix[di+0] = sPix[si+0]
					dPix[di+1] = sPix[si+1]
					dPix[di+2] = sPix[si+2]
					dPix[di+3] = 255
					continue
				}
				inv := 255 - sa
				dPix[di+0] = div255(uint32(sPix[si+0])*sa + uint32(dPix[di+0])*inv)
				dPix[di+1] = div255(uint32(sPix[si+1])*sa + uint32(dPix[di+1])*inv)
				dPix[di+2] = div255(uint32(sPix[si+2])*sa + uint32(dPix[di+2])*inv)
				dPix[di+3] = 255
			}
		}
	})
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
	if x0 >= x1 || y0 >= y1 {
		return
	}
	dPix := dst.Pix
	sa := uint32(c.A)
	if sa == 255 {
		rowBytes := (x1 - x0) * 4
		firstOff := y0*dst.Stride + x0*4
		for i := 0; i < rowBytes; i += 4 {
			dPix[firstOff+i+0] = c.R
			dPix[firstOff+i+1] = c.G
			dPix[firstOff+i+2] = c.B
			dPix[firstOff+i+3] = 255
		}
		firstRow := dPix[firstOff : firstOff+rowBytes]
		for y := y0 + 1; y < y1; y++ {
			off := y*dst.Stride + x0*4
			copy(dPix[off:off+rowBytes], firstRow)
		}
		return
	}
	inv := 255 - sa
	cr := uint32(c.R) * sa
	cg := uint32(c.G) * sa
	cb := uint32(c.B) * sa
	parallelRows(y0, y1, func(startY, endY int) {
		for y := startY; y < endY; y++ {
			dRow := y * dst.Stride
			for x := x0; x < x1; x++ {
				di := dRow + x*4
				dPix[di+0] = div255(cr + uint32(dPix[di+0])*inv)
				dPix[di+1] = div255(cg + uint32(dPix[di+1])*inv)
				dPix[di+2] = div255(cb + uint32(dPix[di+2])*inv)
				dPix[di+3] = 255
			}
		}
	})
}

func blendCrossfade(dst, prev, cur *image.RGBA, t uint8) {
	if t == 0 {
		copy(dst.Pix, prev.Pix)
		return
	}
	if t == 255 {
		copy(dst.Pix, cur.Pix)
		return
	}
	a := uint32(t)
	inv := 255 - a
	dPix, pPix, cPix := dst.Pix, prev.Pix, cur.Pix
	dh := dst.Bounds().Dy()
	stride := dst.Stride
	parallelRows(0, dh, func(startY, endY int) {
		start := startY * stride
		end := endY * stride
		for i := start; i < end; i += 4 {
			dPix[i+0] = div255(uint32(cPix[i+0])*a + uint32(pPix[i+0])*inv)
			dPix[i+1] = div255(uint32(cPix[i+1])*a + uint32(pPix[i+1])*inv)
			dPix[i+2] = div255(uint32(cPix[i+2])*a + uint32(pPix[i+2])*inv)
			dPix[i+3] = 255
		}
	})
}

func blendMaskWipe(dst, prev, cur, mask *image.RGBA, progress float64) {
	if mask == nil || mask.Bounds().Dx() <= 0 || mask.Bounds().Dy() <= 0 {
		blendCrossfade(dst, prev, cur, uint8(clampInt(int(math.Round(progress*255.0)), 0, 255)))
		return
	}
	const soft = 48
	th := int(math.Round(progress*float64(255+soft))) - soft
	mb := mask.Bounds()
	mw, mh := mb.Dx(), mb.Dy()
	db := dst.Bounds()
	dw, dh := db.Dx(), db.Dy()
	dPix, pPix, cPix, mPix := dst.Pix, prev.Pix, cur.Pix, mask.Pix
	sameDim := mw == dw && mh == dh
	stepX := (int64(mw) << 16) / int64(dw)
	parallelRows(0, dh, func(startY, endY int) {
		for y := startY; y < endY; y++ {
			dRow := y * dst.Stride
			var mRow int
			if sameDim {
				mRow = y * mask.Stride
			} else {
				my := (y * mh) / dh
				mRow = my * mask.Stride
			}
			var u int64
			for x := 0; x < dw; x++ {
				var mi int
				if sameDim {
					mi = mRow + x*4
				} else {
					mx := int(u >> 16)
					if mx >= mw {
						mx = mw - 1
					}
					u += stepX
					mi = mRow + mx*4
				}
				m := int(mPix[mi])
				di := dRow + x*4
				if m <= th {
					dPix[di+0] = cPix[di+0]
					dPix[di+1] = cPix[di+1]
					dPix[di+2] = cPix[di+2]
					dPix[di+3] = 255
				} else if m >= th+soft {
					dPix[di+0] = pPix[di+0]
					dPix[di+1] = pPix[di+1]
					dPix[di+2] = pPix[di+2]
					dPix[di+3] = 255
				} else {
					a := uint32((th+soft-m)*255) / soft
					inv := 255 - a
					dPix[di+0] = div255(uint32(cPix[di+0])*a + uint32(pPix[di+0])*inv)
					dPix[di+1] = div255(uint32(cPix[di+1])*a + uint32(pPix[di+1])*inv)
					dPix[di+2] = div255(uint32(cPix[di+2])*a + uint32(pPix[di+2])*inv)
					dPix[di+3] = 255
				}
			}
		}
	})
}

// blendAndStoreMotionBlur blends prev (accumulated afterimage buffer) over dst
// with trailAlpha and stores the blended result back into prev in a single
// 4-way parallel pass (halving 3.69MB full-frame memory traffic at 60fps).
func blendAndStoreMotionBlur(dst, prev *image.RGBA, trailAlpha uint8) {
	if prev == nil || len(prev.Pix) != len(dst.Pix) {
		return
	}
	if trailAlpha == 0 {
		copy(prev.Pix, dst.Pix)
		return
	}
	a := uint32(trailAlpha)
	inv := 255 - a
	dPix, pPix := dst.Pix, prev.Pix
	dh := dst.Bounds().Dy()
	stride := dst.Stride
	parallelRows(0, dh, func(startY, endY int) {
		start := startY * stride
		end := endY * stride
		for i := start; i < end; i += 4 {
			r := div255(uint32(pPix[i+0])*a + uint32(dPix[i+0])*inv)
			g := div255(uint32(pPix[i+1])*a + uint32(dPix[i+1])*inv)
			b := div255(uint32(pPix[i+2])*a + uint32(dPix[i+2])*inv)
			dPix[i+0], pPix[i+0] = r, r
			dPix[i+1], pPix[i+1] = g, g
			dPix[i+2], pPix[i+2] = b, b
			dPix[i+3], pPix[i+3] = 255, 255
		}
	})
}

func (s *Session) drawDigits(digitsImg *image.RGBA, text string, x, y int, slashImg *image.RGBA) {
	if digitsImg == nil {
		return
	}
	dw := digitsImg.Bounds().Dx() / 10
	dh := digitsImg.Bounds().Dy()
	cx := x
	for i := 0; i < len(text); i++ {
		ch := text[i]
		if ch >= '0' && ch <= '9' {
			d := int(ch - '0')
			blitAlpha(s.frame, digitsImg, image.Rect(d*dw, 0, (d+1)*dw, dh), cx, y, 255)
			cx += dw
		} else if ch == '/' && slashImg != nil {
			blitAlpha(s.frame, slashImg, slashImg.Bounds(), cx, y-1, 255)
			cx += slashImg.Bounds().Dx()
		} else {
			cx += dw / 2
		}
	}
}

func (s *Session) isHovered(r rect) bool {
	return s.hoverValid && r.contains(s.hoverX, s.hoverY)
}

func (s *Session) canSaveNow() bool {
	return !s.inReplay && (s.flowScript != "" || s.scrScript != "")
}

// =========================================================================
// Frame Composition & 1:1 Native rinjin.exe 1280x720 UI
// =========================================================================

func (s *Session) ensureStageBuffers() {
	if s.stageBuf == nil || s.stageBuf.Bounds().Dx() != s.width || s.stageBuf.Bounds().Dy() != s.height {
		s.stageBuf = image.NewRGBA(image.Rect(0, 0, s.width, s.height))
	}
	if s.transPrev == nil || s.transPrev.Bounds().Dx() != s.width || s.transPrev.Bounds().Dy() != s.height {
		s.transPrev = image.NewRGBA(image.Rect(0, 0, s.width, s.height))
	}
	if s.blurBuf == nil || s.blurBuf.Bounds().Dx() != s.width || s.blurBuf.Bounds().Dy() != s.height {
		s.blurBuf = image.NewRGBA(image.Rect(0, 0, s.width, s.height))
	}
}

func (s *Session) Compose(dst unsafe.Pointer, n int) (bool, error) {
	need := s.width * s.height * 4
	if n < need {
		return false, errors.New("nekosdk: compose buffer too small")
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
	if s.ui != uiNone {
		fillRectAlpha(s.frame, rect{0, 0, s.width, s.height}, color.RGBA{0, 0, 0, 255})
	}

	switch s.ui {
	case uiTitle:
		s.renderTitle()
	case uiSave, uiLoad:
		s.renderSlots()
	case uiCGGrid:
		s.renderCGGrid()
	case uiCGView:
		s.renderCGView()
	case uiReplay:
		s.renderReplay()
	case uiMusic:
		s.renderMusic()
	case uiConfig:
		s.renderConfig()
	case uiNone:
		s.renderGameplay()
	}
}

// -------------------------------------------------------------------------
// Right Sidebar Menubar (CMenuBar: e003_000 + e004_000)
// -------------------------------------------------------------------------

var rightMenuYs = [9]int{120, 170, 220, 270, 320, 370, 440, 490, 646}

func rightMenuRect(i int) rect {
	return rect{1150, rightMenuYs[i], 108, 29}
}

func (s *Session) renderRightMenubar(activeCol int) {
	if bar := s.loadImage("obj/e003_000.bmp"); bar != nil {
		blitAlpha(s.frame, bar, bar.Bounds(), 1118, 0, 255)
	}
	e4 := s.loadImage("obj/e004_000.bmp")
	if e4 == nil {
		return
	}
	for c := 0; c < 9; c++ {
		r := rightMenuRect(c)
		row := 0
		if c == 0 && !s.canSaveNow() {
			row = 4 // セーブ disabled when not in gameplay
		} else if c == activeCol {
			row = 2
		} else if s.isHovered(r) {
			row = 1
		}
		s.blitCell(e4, 9, 5, c, row, r.x, r.y)
	}
}

func (s *Session) handleRightMenubarClick(px, py int) (bool, core.Step, error) {
	for c := 0; c < 9; c++ {
		if !rightMenuRect(c).contains(px, py) {
			continue
		}
		if c == 0 && !s.canSaveNow() {
			return true, s.step, nil
		}
		if c != 8 {
			s.playClickSE()
		}
		switch c {
		case 0: // セーブ
			s.ui = uiSave
			s.dirty = true
		case 1: // ロード
			s.ui = uiLoad
			s.dirty = true
		case 2: // CG鑑賞
			s.ui = uiCGGrid
			s.dirty = true
		case 3: // シーン鑑賞
			s.ui = uiReplay
			s.dirty = true
		case 4: // 音楽鑑賞
			s.ui = uiMusic
			s.dirty = true
		case 5: // 環境設定
			s.openConfig()
		case 6: // タイトルへ
			s.enterTitle()
		case 7: // ゲーム終了
			s.emitHostRequest("exit")
		case 8: // 戻る
			st, err := s.handleCancel()
			return true, st, err
		}
		return true, s.step, nil
	}
	return false, s.step, nil
}

// -------------------------------------------------------------------------
// 1. Title Screen (rinjin.exe 0x42d200..0x42f650)
// -------------------------------------------------------------------------

var titleMainYs = [8]int{185, 241, 297, 353, 409, 465, 521, 577}

func titleMainRect(i int) rect {
	return rect{150, titleMainYs[i], 170, 48}
}

func titleStartSubRect(i int) rect {
	return rect{362, 185 + i*56, 170, 48}
}

func titleRouteSubRect(i int) rect {
	return rect{574, 297 + i*56, 170, 48}
}

func titleGallerySubRect(i int) rect {
	return rect{362, 353 + i*56, 170, 48}
}

func (s *Session) renderTitle() {
	if s.uiProfile != uiProfileRinjin1280 {
		fillRectAlpha(s.frame, rect{0, 0, s.width, s.height}, color.RGBA{14, 12, 22, 255})
		title := s.cfg.AppName
		if title == "" {
			title = filepath.Base(s.dir)
		}
		s.textRuns = append(s.textRuns, core.TextRun{
			Text:    title,
			X:       int32(s.width / 8),
			Y:       int32(s.height / 4),
			Size:    34,
			Color:   0xFFFFFFFF,
			Outline: 0xEB000000,
			Shadow:  2,
			Bold:    true,
		})
		for _, item := range s.TitleMenu() {
			r := rect{int(item.X), int(item.Y), int(item.Width), int(item.Height)}
			bgCol := color.RGBA{26, 22, 38, 220}
			if s.isHovered(r) {
				bgCol = color.RGBA{78, 52, 92, 240}
			}
			fillRectAlpha(s.frame, r, bgCol)
			s.textRuns = append(s.textRuns, core.TextRun{
				Text:    item.Label,
				X:       int32(r.x + 18),
				Y:       int32(r.y + r.h/2 + 8),
				Size:    22,
				Color:   0xFFFFFFFF,
				Outline: 0xEB000000,
				Shadow:  1,
				Bold:    s.isHovered(r),
			})
		}
		return
	}
	if bg := s.loadImage("obj/d000_000.bmp"); bg != nil {
		blitScaledAlpha(s.frame, bg, 0, 0, s.width, s.height, 255)
	}
	if ov := s.loadImage("obj/d001_000.bmp"); ov != nil {
		blitAlpha(s.frame, ov, ov.Bounds(), 0, 0, 255)
	}
	if logo := s.loadImage("obj/d002_000.bmp"); logo != nil {
		b := logo.Bounds()
		blitScaledAlpha(s.frame, logo, 32, 14, b.Dx()/2, b.Dy()/2, 255)
	}
	if cp := s.loadImage("obj/d004_000.bmp"); cp != nil {
		blitAlpha(s.frame, cp, cp.Bounds(), 14, 690, 255)
	}

	// Tooltip tracking
	tipImg := ""
	tipRows, tipRow := 1, 0

	// Main 8 menu buttons: obj/d006_000.bmp (8x5, 170x48)
	if d6 := s.loadImage("obj/d006_000.bmp"); d6 != nil {
		for i := 0; i < 8; i++ {
			r := titleMainRect(i)
			row := 0
			disabled := i == 5 || i == 7 // 説明書 & Webアンケート
			if disabled {
				row = 4
			} else if (i == 0 && s.titleSub == 1) || (i == 3 && s.titleSub == 2) {
				row = 2
			} else if s.isHovered(r) {
				row = 1
				tipImg, tipRows, tipRow = "obj/d007_000.bmp", 8, i
			}
			s.blitCell(d6, 8, 5, i, row, r.x, r.y)
		}
	}

	// Start Submenu (X=362)
	if s.titleSub == 1 {
		for i := 0; i < 6; i++ {
			if (i == 4 && !s.hasExFlow) || (i == 5 && !s.hasExFlow2) {
				continue
			}
			if s.isHovered(titleStartSubRect(i)) {
				s.titleSubFocus = i
				break
			}
		}
		d61 := s.loadImage("obj/d006_001.bmp")
		for i := 0; i < 3; i++ {
			r := titleStartSubRect(i)
			row := 0
			if i == 2 && s.titleRouteSub {
				row = 2
			} else if !s.titleRouteSub && (s.isHovered(r) || s.titleSubFocus == i) {
				row = 1
				tipImg, tipRows, tipRow = "obj/d007_001.bmp", 3, i
			}
			s.blitCell(d61, 3, 5, i, row, r.x, r.y)
		}
		// 桃華視点
		if d64 := s.loadImage("obj/d006_004.bmp"); d64 != nil {
			r := titleStartSubRect(3)
			row := 0
			if !s.titleRouteSub && (s.isHovered(r) || s.titleSubFocus == 3) {
				row = 1
				tipImg, tipRows, tipRow = "obj/d007_004.bmp", 1, 0
			}
			s.blitCell(d64, 1, 5, 0, row, r.x, r.y)
		}
		// 金森視点 (DLC1)
		if s.hasExFlow {
			if d24 := s.loadImage("sys_1/obj/d206_004.bmp"); d24 != nil {
				r := titleStartSubRect(4)
				row := 0
				if !s.titleRouteSub && (s.isHovered(r) || s.titleSubFocus == 4) {
					row = 1
					tipImg, tipRows, tipRow = "sys_1/obj/d207_005.bmp", 1, 0
				}
				s.blitCell(d24, 1, 5, 0, row, r.x, r.y)
			}
		}
		// 高宮夫妻のその後 (DLC3)
		if s.hasExFlow2 {
			if d34 := s.loadImage("sys_3/obj/d306_004.bmp"); d34 != nil {
				r := titleStartSubRect(5)
				row := 0
				if !s.titleRouteSub && (s.isHovered(r) || s.titleSubFocus == 5) {
					row = 1
					tipImg, tipRows, tipRow = "sys_3/obj/d307_005.bmp", 1, 0
				}
				s.blitCell(d34, 1, 5, 0, row, r.x, r.y)
			}
		}
		// Route sub-submenu (X=574: ルートA~D)
		if s.titleRouteSub {
			for i := 0; i < 4; i++ {
				if s.isHovered(titleRouteSubRect(i)) {
					s.titleRouteFocus = i
					break
				}
			}
			if d62 := s.loadImage("obj/d006_002.bmp"); d62 != nil {
				for i := 0; i < 4; i++ {
					r := titleRouteSubRect(i)
					row := 0
					if s.isHovered(r) || s.titleRouteFocus == i {
						row = 1
						tipImg, tipRows, tipRow = "obj/d007_002.bmp", 4, i
					}
					s.blitCell(d62, 4, 5, i, row, r.x, r.y)
				}
			}
		}
	}

	// Gallery Submenu (X=362)
	if s.titleSub == 2 {
		for i := 0; i < 3; i++ {
			if s.isHovered(titleGallerySubRect(i)) {
				s.titleSubFocus = i
				break
			}
		}
		if d63 := s.loadImage("obj/d006_003.bmp"); d63 != nil {
			for i := 0; i < 3; i++ {
				r := titleGallerySubRect(i)
				row := 0
				if s.isHovered(r) || s.titleSubFocus == i {
					row = 1
					tipImg, tipRows, tipRow = "obj/d007_003.bmp", 3, i
				}
				s.blitCell(d63, 3, 5, i, row, r.x, r.y)
			}
		}
	}

	// Tooltip bar at (150, 666)
	if tipImg != "" {
		if tip := s.loadImage(tipImg); tip != nil {
			s.blitCell(tip, 1, tipRows, 0, tipRow, 150, 666)
		}
	}
}

func (s *Session) handleTitleClick(px, py int) (core.Step, error) {
	// Route sub-submenu (X=574)
	if s.titleSub == 1 && s.titleRouteSub {
		for i := 0; i < 4; i++ {
			if titleRouteSubRect(i).contains(px, py) {
				s.playClickSE()
				s.startFlowAt(s.cfg.MainFlow, routeEntryNodes[i], false)
				return s.Run(4096)
			}
		}
	}
	// Start submenu (X=362)
	if s.titleSub == 1 {
		for i := 0; i < 6; i++ {
			if !titleStartSubRect(i).contains(px, py) {
				continue
			}
			switch i {
			case 0: // プロローグから
				s.playClickSE()
				s.startFlow(s.cfg.FirstFlow, false)
				return s.Run(4096)
			case 1: // 本編から
				s.playClickSE()
				s.startFlow(s.cfg.MainFlow, false)
				return s.Run(4096)
			case 2: // ルート選択
				s.playClickSE()
				s.titleRouteSub = !s.titleRouteSub
				s.dirty = true
				return s.step, nil
			case 3: // 桃華視点
				s.playClickSE()
				s.startFlow(s.cfg.SubFlow, false)
				return s.Run(4096)
			case 4: // 金森視点
				if s.hasExFlow {
					s.playClickSE()
					s.startFlow(s.cfg.ExFlow, false)
					return s.Run(4096)
				}
			case 5: // 高宮夫妻のその後
				if s.hasExFlow2 {
					s.playClickSE()
					s.startFlow(s.cfg.ExFlow2, false)
					return s.Run(4096)
				}
			}
		}
	}
	// Gallery submenu (X=362)
	if s.titleSub == 2 {
		for i := 0; i < 3; i++ {
			if !titleGallerySubRect(i).contains(px, py) {
				continue
			}
			s.playClickSE()
			s.uiPrev = uiTitle
			s.step = core.StepAwaitInput
			switch i {
			case 0:
				s.ui = uiCGGrid
			case 1:
				s.ui = uiReplay
			case 2:
				s.ui = uiMusic
			}
			s.dirty = true
			return s.step, nil
		}
	}
	// Main 8 menu buttons (X=150)
	for i := 0; i < 8; i++ {
		if !titleMainRect(i).contains(px, py) {
			continue
		}
		switch i {
		case 0: // はじめる
			s.playClickSE()
			if s.titleSub == 1 {
				s.titleSub = 0
				s.titleRouteSub = false
			} else {
				s.titleSub = 1
				s.titleRouteSub = false
			}
			s.dirty = true
		case 1: // つづきから
			s.playClickSE()
			s.uiPrev = uiTitle
			s.ui = uiLoad
			s.step = core.StepAwaitInput
			s.dirty = true
		case 2: // クイックロード
			s.playClickSE()
			if st, err := s.quickLoadLatest(); err == nil {
				return st, nil
			}
			s.uiPrev = uiTitle
			s.slotPage = quickSlotPageIdx
			s.ui = uiLoad
			s.step = core.StepAwaitInput
			s.dirty = true
		case 3: // 鑑賞モード
			s.playClickSE()
			if s.titleSub == 2 {
				s.titleSub = 0
			} else {
				s.titleSub = 2
				s.titleRouteSub = false
			}
			s.dirty = true
		case 4: // 環境設定
			s.playClickSE()
			s.openConfig()
		case 6: // ゲーム終了
			s.playClickSE()
			s.emitHostRequest("exit")
		}
		return s.step, nil
	}
	// Clicking empty space closes open submenus
	if s.titleSub != 0 {
		s.titleSub = 0
		s.titleRouteSub = false
		s.dirty = true
	}
	return s.step, nil
}

// -------------------------------------------------------------------------
// 2 & 4. Shared Native Gallery Architecture (CG & Replay: f000..f006)
// -------------------------------------------------------------------------

func galleryCatRect(cat int) rect {
	if cat == 0 {
		return rect{57, 601, 154, 46}
	}
	return rect{231, 601, 154, 46}
}

func galleryKodawariRect(isKodawariBtn bool) rect {
	if isKodawariBtn {
		return rect{231, 655, 75, 38}
	}
	return rect{311, 655, 75, 38}
}

func galleryPageRect(p int) rect {
	return rect{410 + p*56, 26, 44, 44}
}

func galleryCardRect(i int) rect {
	c, r := i%4, i/4
	return rect{476 + c*199, 136 + r*163, 180, 150}
}

var galleryBackRect = rect{1148, 34, 108, 29}

func (s *Session) cgIndicesForCat(cat int) []int {
	var out []int
	for i, g := range s.cgGroups {
		if g.Category == cat {
			out = append(out, i)
		}
	}
	return out
}

func (s *Session) replayIndicesForCat(cat int) []int {
	var out []int
	for i, r := range s.replays {
		if r.Page == cat {
			out = append(out, i)
		}
	}
	return out
}

func (s *Session) renderGalleryChrome(isReplay bool, cat, curPage, totalPages int) {
	if cat == 0 {
		if bg := s.loadImage("obj/f000_000.bmp"); bg != nil {
			blitScaledAlpha(s.frame, bg, 0, 0, s.width, s.height, 255)
		}
	} else {
		if bg := s.loadImage("obj/f000_001.bmp"); bg != nil {
			blitScaledAlpha(s.frame, bg, 0, 0, s.width, s.height, 255)
		}
	}
	if ov := s.loadImage("obj/e001_000.bmp"); ov != nil {
		blitAlpha(s.frame, ov, ov.Bounds(), 0, 0, 255)
	}
	// Dual standing sprites matching rinjin.exe 0x437260
	if cat == 0 {
		if sp1 := s.loadImage("obj/f002_001.bmp"); sp1 != nil {
			blitAlpha(s.frame, sp1, sp1.Bounds(), -74, 52, 255)
		}
		if sp0 := s.loadImage("obj/f002_000.bmp"); sp0 != nil {
			blitAlpha(s.frame, sp0, sp0.Bounds(), 52, 58, 255)
		}
	} else {
		if sp3 := s.loadImage("obj/f002_003.bmp"); sp3 != nil {
			blitAlpha(s.frame, sp3, sp3.Bounds(), -93, 52, 255)
		}
		if sp2 := s.loadImage("obj/f002_002.bmp"); sp2 != nil {
			blitAlpha(s.frame, sp2, sp2.Bounds(), 52, 58, 255)
		}
	}
	if panel := s.loadImage("obj/f003_001.bmp"); panel != nil {
		blitAlpha(s.frame, panel, panel.Bounds(), 0, 557, 255)
	}
	if f1 := s.loadImage("obj/f001_000.bmp"); f1 != nil {
		hdrRow := 0
		if isReplay {
			hdrRow = 1
		}
		s.blitCell(f1, 1, 2, 0, hdrRow, 0, 0)
	}
	// Category tabs f003_000 (2x5)
	if f3 := s.loadImage("obj/f003_000.bmp"); f3 != nil {
		for c := 0; c < 2; c++ {
			r := galleryCatRect(c)
			row := 0
			if c == cat {
				row = 2
			} else if s.isHovered(r) {
				row = 1
			}
			s.blitCell(f3, 2, 5, c, row, r.x, r.y)
		}
	}
	// Texture expression toggle f004_000 (2x5: col0=拘り表現, col1=通常表現)
	if f4 := s.loadImage("obj/f004_000.bmp"); f4 != nil {
		r0 := galleryKodawariRect(true)
		row0 := 0
		if s.kodawari {
			row0 = 2
		} else if s.isHovered(r0) {
			row0 = 1
		}
		s.blitCell(f4, 2, 5, 0, row0, r0.x, r0.y)

		r1 := galleryKodawariRect(false)
		row1 := 0
		if !s.kodawari {
			row1 = 2
		} else if s.isHovered(r1) {
			row1 = 1
		}
		s.blitCell(f4, 2, 5, 1, row1, r1.x, r1.y)
	}
	// Page numbers e006_000 (10x5)
	if e6 := s.loadImage("obj/e006_000.bmp"); e6 != nil {
		if totalPages > 10 {
			totalPages = 10
		}
		for p := 0; p < totalPages; p++ {
			r := galleryPageRect(p)
			row := 0
			if p == curPage {
				row = 2
			} else if s.isHovered(r) {
				row = 1
			}
			s.blitCell(e6, 10, 5, p, row, r.x, r.y)
		}
	}
	// Top-right Back button (e004 col 8 戻る)
	if e4 := s.loadImage("obj/e004_000.bmp"); e4 != nil {
		row := 0
		if s.isHovered(galleryBackRect) {
			row = 1
		}
		s.blitCell(e4, 9, 5, 8, row, galleryBackRect.x, galleryBackRect.y)
	}
}

func (s *Session) renderCGGrid() {
	indices := s.cgIndicesForCat(s.cgCat)
	const perPage = 12
	maxPage := (len(indices) + perPage - 1) / perPage
	if maxPage < 1 {
		maxPage = 1
	}
	if s.cgPage >= maxPage {
		s.cgPage = 0
	}
	s.renderGalleryChrome(false, s.cgCat, s.cgPage, maxPage)

	f5 := s.loadImage("obj/f005_000.bmp")
	f6d := s.loadImage("obj/f006_000.bmp")
	f6s := s.loadImage("obj/f006_001.bmp")

	for i := 0; i < perPage; i++ {
		pos := s.cgPage*perPage + i
		if pos >= len(indices) {
			break
		}
		g := s.cgGroups[indices[pos]]
		r := galleryCardRect(i)
		row := 0
		if s.isHovered(r) {
			row = 1
		}
		s.blitCell(f5, 1, 5, 0, row, r.x, r.y)

		srcName := g.Thumb
		if srcName == "" && len(g.Variants) > 0 {
			srcName = g.Variants[0]
		}
		if th := s.loadThumb(srcName, 160, 90); th != nil {
			blitAlpha(s.frame, th, th.Bounds(), r.x+10, r.y+14, 255)
		} else if len(g.Variants) > 0 {
			if th := s.loadThumb(g.Variants[0], 160, 90); th != nil {
				blitAlpha(s.frame, th, th.Bounds(), r.x+10, r.y+14, 255)
			}
		}
		n := len(g.Variants)
		s.drawDigits(f6d, fmt.Sprintf("%d/%d", n, n), r.x+104, r.y+122, f6s)
	}
}

func (s *Session) handleCGGridClick(px, py int) (core.Step, error) {
	if galleryBackRect.contains(px, py) {
		return s.handleCancel()
	}
	for c := 0; c < 2; c++ {
		if galleryCatRect(c).contains(px, py) {
			s.playClickSE()
			if s.cgCat != c {
				s.cgCat = c
				s.cgPage = 0
				s.dirty = true
			}
			return s.step, nil
		}
	}
	if galleryKodawariRect(true).contains(px, py) {
		s.playClickSE()
		s.setKodawari(true)
		return s.step, nil
	}
	if galleryKodawariRect(false).contains(px, py) {
		s.playClickSE()
		s.setKodawari(false)
		return s.step, nil
	}
	indices := s.cgIndicesForCat(s.cgCat)
	const perPage = 12
	maxPage := (len(indices) + perPage - 1) / perPage
	if maxPage < 1 {
		maxPage = 1
	}
	for p := 0; p < maxPage && p < 10; p++ {
		if galleryPageRect(p).contains(px, py) {
			s.playClickSE()
			s.cgPage = p
			s.dirty = true
			return s.step, nil
		}
	}
	for i := 0; i < perPage; i++ {
		pos := s.cgPage*perPage + i
		if pos >= len(indices) {
			break
		}
		if galleryCardRect(i).contains(px, py) {
			s.playClickSE()
			s.cgGroupIdx = indices[pos]
			s.cgVarIdx = 0
			s.cgZoom = 0
			s.cgPanX = 0
			s.cgPanY = 0
			s.cgBarVisible = true
			s.ui = uiCGView
			s.playCurrentCGBGM()
			s.dirty = true
			return s.step, nil
		}
	}
	return s.step, nil
}

// -------------------------------------------------------------------------
// 3. CG Viewer (rinjin.exe 0x43fe00: j000..j003 + l001)
// -------------------------------------------------------------------------

var (
	cgHideBarRect = rect{1240, 569, 24, 24}
	cgBGMBarRect  = rect{277, 646, 160, 20}
	cgZoomRects   = [3]rect{{511, 644, 27, 27}, {547, 644, 27, 27}, {583, 644, 27, 27}}
	cgActRects    = [3]rect{{636, 643, 71, 28}, {721, 643, 71, 28}, {1182, 643, 71, 28}}
	cgNavRects    = [5]rect{{806, 643, 46, 28}, {861, 643, 46, 28}, {1006, 643, 46, 28}, {1061, 643, 46, 28}, {1121, 643, 46, 28}}
)

func (s *Session) playCurrentCGBGM() {
	if s.cgGroupIdx >= 0 && s.cgGroupIdx < len(s.cgGroups) {
		if b := s.cgGroups[s.cgGroupIdx].BGM; b != "" {
			s.playBGM(b, 0.85, true)
		}
	}
}

func (s *Session) renderCGView() {
	if s.cgGroupIdx < 0 || s.cgGroupIdx >= len(s.cgGroups) {
		return
	}
	g := s.cgGroups[s.cgGroupIdx]
	if s.cgVarIdx < 0 || s.cgVarIdx >= len(g.Variants) {
		return
	}
	curCG := g.Variants[s.cgVarIdx]
	if img, opaque := s.loadImageWithOpaque(curCG); img != nil {
		scalePct := 100
		if s.cgZoom == 1 {
			scalePct = 125
		} else if s.cgZoom == 2 {
			scalePct = 150
		}
		dw := s.width * scalePct / 100
		dh := s.height * scalePct / 100
		maxPanX := (dw - s.width) / 2
		maxPanY := (dh - s.height) / 2
		s.cgPanX = clampInt(s.cgPanX, -maxPanX, maxPanX)
		s.cgPanY = clampInt(s.cgPanY, -maxPanY, maxPanY)
		dx := (s.width-dw)/2 + s.cgPanX
		dy := (s.height-dh)/2 + s.cgPanY
		blitScaledAlphaFast(s.frame, img, opaque, dx, dy, dw, dh, 255)
	}
	if !s.cgBarVisible {
		return
	}
	if bar := s.loadImage("obj/j000_000.bmp"); bar != nil {
		blitAlpha(s.frame, bar, bar.Bounds(), 0, 479, 255)
	}
	// BGM volume bar fill inside j000_000 box (277, 646, 160x20)
	if !s.userCfg.Mutes[0] && !s.userCfg.Mutes[1] {
		bw := cgBGMBarRect.w * clampInt(s.userCfg.Volumes[1], 0, 100) / 100
		if bw > 0 {
			fillRectAlpha(s.frame, rect{cgBGMBarRect.x, cgBGMBarRect.y + 2, bw, cgBGMBarRect.h - 4}, color.RGBA{228, 224, 245, 220})
		}
	}
	// Zoom percentage digits (j002_001.bmp: 110x14 -> 10 digits of 11x14)
	if j21 := s.loadImage("obj/j002_001.bmp"); j21 != nil {
		zoomStr := "100"
		if s.cgZoom == 1 {
			zoomStr = "125"
		} else if s.cgZoom == 2 {
			zoomStr = "150"
		}
		dw := j21.Bounds().Dx() / 10
		dh := j21.Bounds().Dy()
		blitAlpha(s.frame, j21, image.Rect(int(zoomStr[0]-'0')*dw, 0, int(zoomStr[0]-'0'+1)*dw, dh), 535, 616, 255)
		blitAlpha(s.frame, j21, image.Rect(int(zoomStr[1]-'0')*dw, 0, int(zoomStr[1]-'0'+1)*dw, dh), 558, 616, 255)
		blitAlpha(s.frame, j21, image.Rect(int(zoomStr[2]-'0')*dw, 0, int(zoomStr[2]-'0'+1)*dw, dh), 569, 616, 255)
	}
	if l1 := s.loadImage("obj/l001_000.bmp"); l1 != nil {
		row := 0
		if s.isHovered(cgHideBarRect) {
			row = 1
		}
		s.blitCell(l1, 3, 5, 0, row, cgHideBarRect.x, cgHideBarRect.y)
	}
	if j3 := s.loadImage("obj/j003_000.bmp"); j3 != nil {
		for i := 0; i < 3; i++ {
			row := 0
			if (i == 0 && s.cgZoom == 0) || (i == 2 && s.cgZoom == 2) {
				row = 4
			} else if s.isHovered(cgZoomRects[i]) {
				row = 1
			}
			s.blitCell(j3, 3, 5, i, row, cgZoomRects[i].x, cgZoomRects[i].y)
		}
	}
	if j10 := s.loadImage("obj/j001_000.bmp"); j10 != nil {
		// col 0: 拘り表現 (row 0/1) <-> 通常表現 (row 2/3), disabled (row 4) when CG has no variant
		// Verified from obj/j001_000.bmp sheet & rinjin.exe 0x442de5..0x442e34.
		canSwap := s.hasKodawariVariant(curCG)
		row0 := 4
		if canSwap {
			if s.kodawari {
				row0 = 0 // 拘り表現
				if s.isHovered(cgActRects[0]) {
					row0 = 1
				}
			} else {
				row0 = 2 // 通常表現
				if s.isHovered(cgActRects[0]) {
					row0 = 3
				}
			}
		}
		s.blitCell(j10, 3, 5, 0, row0, cgActRects[0].x, cgActRects[0].y)

		// col 1: シーン再生
		row1 := 0
		if g.Flow == "" {
			row1 = 4
		} else if s.isHovered(cgActRects[1]) {
			row1 = 1
		}
		s.blitCell(j10, 3, 5, 1, row1, cgActRects[1].x, cgActRects[1].y)

		// col 2: 鑑賞終了
		row2 := 0
		if s.isHovered(cgActRects[2]) {
			row2 = 1
		}
		s.blitCell(j10, 3, 5, 2, row2, cgActRects[2].x, cgActRects[2].y)
	}
	if j11 := s.loadImage("obj/j001_001.bmp"); j11 != nil {
		for i := 0; i < 5; i++ {
			row := 0
			if s.isHovered(cgNavRects[i]) {
				row = 1
			}
			s.blitCell(j11, 5, 5, i, row, cgNavRects[i].x, cgNavRects[i].y)
		}
	}
	if j2 := s.loadImage("obj/j002_000.bmp"); j2 != nil {
		s.drawDigits(j2, fmt.Sprintf("%02d", s.cgVarIdx+1), 922, 648, nil)
		s.drawDigits(j2, fmt.Sprintf("%02d", len(g.Variants)), 968, 648, nil)
	}
}

func (s *Session) stepCGGroup(delta int) {
	indices := s.cgIndicesForCat(s.cgCat)
	if len(indices) == 0 {
		return
	}
	pos := 0
	for i, idx := range indices {
		if idx == s.cgGroupIdx {
			pos = i
			break
		}
	}
	pos = (pos + delta + len(indices)) % len(indices)
	s.cgGroupIdx = indices[pos]
	s.cgVarIdx = 0
	s.cgZoom = 0
	s.cgPanX = 0
	s.cgPanY = 0
	s.playCurrentCGBGM()
	s.dirty = true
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
		next = 0
	}
	s.cgVarIdx = next
	s.dirty = true
}

func (s *Session) handleCGViewClick(px, py int) (core.Step, error) {
	if !s.cgBarVisible {
		s.cgBarVisible = true
		s.dirty = true
		return s.step, nil
	}
	if cgHideBarRect.pad(8, 8).contains(px, py) {
		s.playClickSE()
		s.cgBarVisible = false
		s.dirty = true
		return s.step, nil
	}
	if cgBGMBarRect.pad(6, 10).contains(px, py) {
		s.playClickSE()
		s.userCfg.Volumes[1] = clampInt((px-cgBGMBarRect.x)*100/cgBGMBarRect.w, 0, 100)
		s.userCfg.Mutes[1] = false
		s.applyLiveBGMVolume()
		s.saveUserConfig()
		s.dirty = true
		return s.step, nil
	}
	// Zoom buttons (-, 1:1, +)
	for i := 0; i < 3; i++ {
		if !cgZoomRects[i].pad(4, 8).contains(px, py) {
			continue
		}
		if (i == 0 && s.cgZoom == 0) || (i == 2 && s.cgZoom == 2) {
			return s.step, nil
		}
		s.playClickSE()
		switch i {
		case 0:
			if s.cgZoom > 0 {
				s.cgZoom--
			}
			if s.cgZoom == 0 {
				s.cgPanX, s.cgPanY = 0, 0
			}
		case 1:
			s.cgZoom = 0
			s.cgPanX, s.cgPanY = 0, 0
		case 2:
			if s.cgZoom < 2 {
				s.cgZoom++
			}
		}
		s.dirty = true
		return s.step, nil
	}
	// Action buttons (拘り表現, シーン再生, 鑑賞終了)
	if cgActRects[0].contains(px, py) {
		if s.cgGroupIdx >= 0 && s.cgGroupIdx < len(s.cgGroups) {
			g := s.cgGroups[s.cgGroupIdx]
			if s.cgVarIdx >= 0 && s.cgVarIdx < len(g.Variants) && s.hasKodawariVariant(g.Variants[s.cgVarIdx]) {
				s.playClickSE()
				s.setKodawari(!s.kodawari)
			}
		}
		return s.step, nil
	}
	if cgActRects[1].contains(px, py) {
		if s.cgGroupIdx >= 0 && s.cgGroupIdx < len(s.cgGroups) {
			if fl := s.cgGroups[s.cgGroupIdx].Flow; fl != "" {
				s.playClickSE()
				s.returnToCG = true
				s.startFlow(fl, true)
				return s.Run(4096)
			}
		}
		return s.step, nil
	}
	if cgActRects[2].contains(px, py) {
		s.playCancelSE()
		s.ui = uiCGGrid
		if s.cfg.TitleBGM != "" {
			s.playBGM(s.cfg.TitleBGM, 0.85, true)
		}
		s.dirty = true
		return s.step, nil
	}
	// Nav buttons (<< < > >> ▶)
	for i := 0; i < 5; i++ {
		if !cgNavRects[i].contains(px, py) {
			continue
		}
		s.playClickSE()
		switch i {
		case 0:
			s.stepCGGroup(-1)
		case 1:
			s.advanceCGVariant(-1)
		case 2:
			s.advanceCGVariant(1)
		case 3:
			s.stepCGGroup(1)
		case 4:
			if s.cgGroupIdx >= 0 && s.cgGroupIdx < len(s.cgGroups) && s.cgVarIdx+1 < len(s.cgGroups[s.cgGroupIdx].Variants) {
				s.advanceCGVariant(1)
			} else {
				s.stepCGGroup(1)
			}
		}
		return s.step, nil
	}
	// Tapping CG area above bar advances variant
	if py < 610 {
		s.advanceCGVariant(1)
	}
	return s.step, nil
}

// -------------------------------------------------------------------------
// 4. Replay Gallery (シーン鑑賞: shared f000..f005 chrome)
// -------------------------------------------------------------------------

func (s *Session) renderReplay() {
	indices := s.replayIndicesForCat(s.replayCat)
	const perPage = 12
	maxPage := (len(indices) + perPage - 1) / perPage
	if maxPage < 1 {
		maxPage = 1
	}
	if s.replayPage >= maxPage {
		s.replayPage = 0
	}
	s.renderGalleryChrome(true, s.replayCat, s.replayPage, maxPage)

	f5 := s.loadImage("obj/f005_000.bmp")
	for i := 0; i < perPage; i++ {
		pos := s.replayPage*perPage + i
		if pos >= len(indices) {
			break
		}
		rep := s.replays[indices[pos]]
		r := galleryCardRect(i)
		row := 0
		if s.isHovered(r) {
			row = 1
		}
		s.blitCell(f5, 1, 5, 0, row, r.x, r.y)
		if th := s.loadThumb(rep.Thumb, 160, 90); th != nil {
			blitAlpha(s.frame, th, th.Bounds(), r.x+10, r.y+14, 255)
		}
	}
}

func (s *Session) handleReplayClick(px, py int) (core.Step, error) {
	if galleryBackRect.contains(px, py) {
		return s.handleCancel()
	}
	for c := 0; c < 2; c++ {
		if galleryCatRect(c).contains(px, py) {
			s.playClickSE()
			if s.replayCat != c {
				s.replayCat = c
				s.replayPage = 0
				s.dirty = true
			}
			return s.step, nil
		}
	}
	if galleryKodawariRect(true).contains(px, py) {
		s.playClickSE()
		s.setKodawari(true)
		return s.step, nil
	}
	if galleryKodawariRect(false).contains(px, py) {
		s.playClickSE()
		s.setKodawari(false)
		return s.step, nil
	}
	indices := s.replayIndicesForCat(s.replayCat)
	const perPage = 12
	maxPage := (len(indices) + perPage - 1) / perPage
	if maxPage < 1 {
		maxPage = 1
	}
	for p := 0; p < maxPage && p < 10; p++ {
		if galleryPageRect(p).contains(px, py) {
			s.playClickSE()
			s.replayPage = p
			s.dirty = true
			return s.step, nil
		}
	}
	for i := 0; i < perPage; i++ {
		pos := s.replayPage*perPage + i
		if pos >= len(indices) {
			break
		}
		if galleryCardRect(i).contains(px, py) {
			s.playClickSE()
			s.returnToCG = false
			s.startFlow(s.replays[indices[pos]].Flow, true)
			return s.Run(4096)
		}
	}
	return s.step, nil
}

// -------------------------------------------------------------------------
// 5. Music Gallery (rinjin.exe 0x44c340: g000..g007 + right menubar)
// -------------------------------------------------------------------------

func musicTrackRect(idx int) rect {
	c, r := idx/5, idx%5
	return rect{51 + c*500, 95 + r*86, 500, 72}
}

func musicCtrlRect(i int) rect {
	return rect{380 + i*44, 575, 40, 40}
}

func (s *Session) renderMusic() {
	if bg := s.loadImage("obj/g000_000.bmp"); bg != nil {
		blitScaledAlpha(s.frame, bg, 0, 0, s.width, s.height, 255)
	}
	if ov := s.loadImage("obj/e001_000.bmp"); ov != nil {
		blitAlpha(s.frame, ov, ov.Bounds(), 0, 0, 255)
	}
	if hdr := s.loadImage("obj/g001_000.bmp"); hdr != nil {
		blitAlpha(s.frame, hdr, hdr.Bounds(), 0, 0, 255)
	}
	if g2 := s.loadImage("obj/g002_000.bmp"); g2 != nil {
		maxTracks := len(s.bgmList)
		if maxTracks > 10 {
			maxTracks = 10
		}
		for i := 0; i < maxTracks; i++ {
			r := musicTrackRect(i)
			row := 0
			if s.musicPlayingIdx == i {
				row = 2
			} else if s.isHovered(r) {
				row = 1
			}
			s.blitCell(g2, 10, 5, i, row, r.x, r.y)
		}
	}
	if deck := s.loadImage("obj/g003_000.bmp"); deck != nil {
		blitAlpha(s.frame, deck, deck.Bounds(), 360, 558, 255)
	}
	tipRow := 0
	if s.musicPlayingIdx >= 0 {
		tipRow = 1
	}
	if g4 := s.loadImage("obj/g004_000.bmp"); g4 != nil {
		for i := 0; i < 7; i++ {
			r := musicCtrlRect(i)
			row := 0
			if (i == 1 && s.musicPlayingIdx >= 0) || (i == 5 && s.musicLoop) {
				row = 2
			}
			if s.isHovered(r) {
				row = 1
				tipRow = i + 1
			}
			s.blitCell(g4, 7, 5, i, row, r.x, r.y)
		}
	}
	if g7 := s.loadImage("obj/g007_000.bmp"); g7 != nil {
		if tipRow >= 8 {
			tipRow = 7
		}
		s.blitCell(g7, 1, 8, 0, tipRow, 380, 666)
	}
	s.renderRightMenubar(4)
}

func (s *Session) playMusicTrack(idx int) {
	if len(s.bgmList) == 0 {
		return
	}
	idx = (idx + len(s.bgmList)) % len(s.bgmList)
	s.musicPlayingIdx = idx
	s.playBGM(s.bgmList[idx], 0.9, s.musicLoop)
	s.dirty = true
}

func (s *Session) handleMusicClick(px, py int) (core.Step, error) {
	if handled, st, err := s.handleRightMenubarClick(px, py); handled {
		if s.ui == uiTitle && s.cfg.TitleBGM != "" {
			s.musicPlayingIdx = -1
		}
		return st, err
	}
	for i := 0; i < len(s.bgmList) && i < 10; i++ {
		if musicTrackRect(i).contains(px, py) {
			s.playClickSE()
			s.playMusicTrack(i)
			return s.step, nil
		}
	}
	for i := 0; i < 7; i++ {
		if !musicCtrlRect(i).contains(px, py) {
			continue
		}
		s.playClickSE()
		switch i {
		case 0: // Prev
			if s.musicPlayingIdx < 0 {
				s.playMusicTrack(len(s.bgmList) - 1)
			} else {
				s.playMusicTrack(s.musicPlayingIdx - 1)
			}
		case 1: // Play
			if s.musicPlayingIdx < 0 {
				s.playMusicTrack(0)
			} else {
				s.playMusicTrack(s.musicPlayingIdx)
			}
		case 2, 3: // Pause / Stop
			s.musicPlayingIdx = -1
			s.stopBGM()
			s.dirty = true
		case 4: // Next
			if s.musicPlayingIdx < 0 {
				s.playMusicTrack(0)
			} else {
				s.playMusicTrack(s.musicPlayingIdx + 1)
			}
		case 5: // Loop toggle
			s.musicLoop = !s.musicLoop
			if s.musicPlayingIdx >= 0 {
				s.playMusicTrack(s.musicPlayingIdx)
			} else {
				s.dirty = true
			}
		case 6: // Random
			if len(s.bgmList) > 0 {
				s.playMusicTrack(rand.Intn(len(s.bgmList)))
			}
		}
		return s.step, nil
	}
	return s.step, nil
}

// -------------------------------------------------------------------------
// 6. Save / Load (rinjin.exe 0x450840: e000..e013 + right menubar)
// -------------------------------------------------------------------------

func slotPageRect(p int) rect {
	return rect{410 + p*50, 26, 44, 44}
}

var slotQuickTabRect = rect{910, 26, 150, 44}

func slotCardRect(i int) rect {
	c, r := i/4, i%4
	return rect{26 + c*546, 95 + r*140, 531, 132}
}

func slotLockRect(i int) rect {
	c, r := i/4, i%4
	return rect{472 + c*546, 158 + r*140, 26, 26}
}

func slotDelRect(i int) rect {
	c, r := i/4, i%4
	return rect{502 + c*546, 158 + r*140, 26, 26}
}

func (s *Session) renderSlots() {
	if bg := s.loadImage("obj/e000_000.bmp"); bg != nil {
		blitScaledAlpha(s.frame, bg, 0, 0, s.width, s.height, 255)
	}
	if ov := s.loadImage("obj/e001_000.bmp"); ov != nil {
		blitAlpha(s.frame, ov, ov.Bounds(), 0, 0, 255)
	}
	if e2 := s.loadImage("obj/e002_000.bmp"); e2 != nil {
		hdrRow := 0
		if s.ui == uiLoad {
			hdrRow = 1
		}
		s.blitCell(e2, 1, 2, 0, hdrRow, 0, 0)
	}
	if e6 := s.loadImage("obj/e006_000.bmp"); e6 != nil {
		for p := 0; p < normalSlotPages; p++ {
			r := slotPageRect(p)
			row := 0
			if s.slotPage == p {
				row = 2
			} else if s.isHovered(r) {
				row = 1
			}
			s.blitCell(e6, 10, 5, p, row, r.x, r.y)
		}
	}
	if e6q := s.loadImage("obj/e006_001.bmp"); e6q != nil {
		row := 0
		if s.slotPage == quickSlotPageIdx {
			row = 2
		} else if s.isHovered(slotQuickTabRect) {
			row = 1
		}
		s.blitCell(e6q, 1, 5, 0, row, slotQuickTabRect.x, slotQuickTabRect.y)
	}

	e7 := s.loadImage("obj/e007_000.bmp")
	e8No := s.loadImage("obj/e008_000.bmp")
	e8Num := s.loadImage("obj/e008_001.bmp")
	e9Num := s.loadImage("obj/e009_000.bmp")
	e9Slash := s.loadImage("obj/e009_002.bmp")
	e9Colon := s.loadImage("obj/e009_003.bmp")
	e10 := s.loadImage("obj/e010_000.bmp")
	e12 := s.loadImage("obj/e012_000.bmp")
	e13 := s.loadImage("obj/e013_000.bmp")
	e14New := s.loadImage("obj/e014_000.bmp")
	latestSlot := s.findLatestSlot()

	for i := 0; i < slotsPerPage; i++ {
		idx := s.slotPage*slotsPerPage + i
		r := slotCardRect(i)
		row := 0
		if s.isHovered(r) {
			row = 1
		}
		s.blitCell(e7, 1, 5, 0, row, r.x, r.y)

		// Native slot number badge (e008_000 "No." + e008_001 digits)
		dispNum := idx + 1
		if s.slotPage == quickSlotPageIdx {
			dispNum = i + 1
		}
		if e8No != nil {
			blitAlpha(s.frame, e8No, e8No.Bounds(), r.x+444, r.y+15, 255)
		}
		s.drawDigits(e8Num, fmt.Sprintf("%02d", dispNum), r.x+476, r.y+12, nil)

		var sd saveData
		b, err := os.ReadFile(s.savePath(uint32(idx)))
		if err != nil || json.Unmarshal(b, &sd) != nil {
			continue
		}
		// 160x90 screenshot thumbnail at (x+14, y+21)
		thumbPath := ""
		for _, sk := range []int{102, 100} {
			if sp, ok := sd.Sprites[sk]; ok && sp.Path != "" {
				thumbPath = sp.Path
				break
			}
		}
		if thumbPath != "" {
			if th := s.loadThumb(thumbPath, 160, 90); th != nil {
				blitAlpha(s.frame, th, th.Bounds(), r.x+14, r.y+21, 255)
			}
		}
		if idx == latestSlot && e14New != nil {
			blitAlpha(s.frame, e14New, e14New.Bounds(), r.x+10, r.y+12, 255)
		}
		// Native 進行状況 sprite (e010_000: row 0=通常進行, 1..4=ルートA..D) for main flow, or label for non-main flows
		isMainFlow := sd.FlowScript == "" || strings.Contains(normalizeNekoPath(sd.FlowScript), "flow01_")
		if e10 != nil && isMainFlow && sd.RouteMode >= 0 && sd.RouteMode <= 4 {
			s.blitCell(e10, 1, 5, 0, sd.RouteMode, r.x+276, r.y+34)
		} else {
			prog := sd.Progress
			if prog == "" {
				prog = "通常進行"
			}
			s.textRuns = append(s.textRuns, core.TextRun{
				Text:    prog,
				X:       int32(r.x + 276),
				Y:       int32(r.y + 52),
				Size:    18,
				Color:   0xFFFFE8A8,
				Outline: 0xEE100E18,
				Shadow:  1,
				Width:   165,
			})
		}
		// Native timestamp digits (e009_000/002/003) with TextRun fallback
		if e9Num != nil {
			s.drawTimestampDigits(e9Num, e9Slash, e9Colon, sd.SavedAt, r.x+258, r.y+62)
		} else {
			s.textRuns = append(s.textRuns, core.TextRun{
				Text:    sd.SavedAt,
				X:       int32(r.x + 258),
				Y:       int32(r.y + 76),
				Size:    18,
				Color:   0xFFF8F8FC,
				Outline: 0xEE100E18,
				Shadow:  1,
				Width:   185,
			})
		}
		sum := sd.Summary
		if len([]rune(sum)) > 17 {
			sum = string([]rune(sum)[:17]) + "…"
		}
		s.textRuns = append(s.textRuns, core.TextRun{
			Text:    sum,
			X:       int32(r.x + 190),
			Y:       int32(r.y + 110),
			Size:    18,
			Color:   0xFFF8F8FC,
			Outline: 0xEE100E18,
			Shadow:  1,
			Width:   320,
		})
		// Lock & Delete buttons
		lr := slotLockRect(i)
		lRow := 0
		if sd.Locked {
			lRow = 2
		} else if s.isHovered(lr) {
			lRow = 1
		}
		s.blitCell(e12, 1, 5, 0, lRow, lr.x, lr.y)

		dr := slotDelRect(i)
		dRow := 0
		if sd.Locked {
			dRow = 4
		} else if s.isHovered(dr) {
			dRow = 1
		}
		s.blitCell(e13, 1, 5, 0, dRow, dr.x, dr.y)
	}

	activeCol := 0
	if s.ui == uiLoad {
		activeCol = 1
	}
	s.renderRightMenubar(activeCol)
}

func (s *Session) handleSlotClick(px, py int) (core.Step, error) {
	if handled, st, err := s.handleRightMenubarClick(px, py); handled {
		return st, err
	}
	for p := 0; p < normalSlotPages; p++ {
		if slotPageRect(p).contains(px, py) {
			s.playClickSE()
			s.slotPage = p
			s.dirty = true
			return s.step, nil
		}
	}
	if slotQuickTabRect.contains(px, py) {
		s.playClickSE()
		s.slotPage = quickSlotPageIdx
		s.dirty = true
		return s.step, nil
	}
	for i := 0; i < slotsPerPage; i++ {
		slot := uint32(s.slotPage*slotsPerPage + i)
		// Check Lock / Delete buttons first
		if slotLockRect(i).contains(px, py) {
			if s.toggleSlotLock(slot) {
				s.playClickSE()
				s.dirty = true
			}
			return s.step, nil
		}
		if slotDelRect(i).contains(px, py) {
			if s.deleteSlot(slot) {
				s.playClickSE()
				s.dirty = true
			}
			return s.step, nil
		}
		if slotCardRect(i).contains(px, py) {
			s.playClickSE()
			if s.ui == uiSave {
				if s.slotPage == quickSlotPageIdx {
					return s.step, nil // QuickSave tab is read-only in manual Save screen
				}
				if !s.isSlotLocked(slot) {
					_ = s.Save(slot, "")
					s.dirty = true
				}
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

// -------------------------------------------------------------------------
// 7 & 8. Gameplay (cfg/msg_button.ini l000/l001/l002 + rinjin.exe n000/n001)
// -------------------------------------------------------------------------

var (
	msgRightBtnRects = [3]rect{
		{1240, 569, 24, 24}, // HideWin
		{1240, 596, 24, 24}, // Voice
		{1240, 624, 24, 24}, // LogMode
	}
	// Exact cfg/msg_button.ini bottom-right 4 buttons
	msgExpressRect = rect{907, 689, 63, 26}  // EXpress (obj/l008_000.bmp col 0)
	msgGTRect      = rect{980, 690, 126, 26} // GOODTiming (obj/l008_001.bmp col 0)
	msgEjacRect    = rect{1116, 689, 63, 26} // Ejaculation (obj/l008_000.bmp col 1)
	msgExtRect     = rect{1181, 689, 63, 26} // Extension (obj/l008_000.bmp col 2)
	choiceBtnRects = [2]rect{
		{467, 195, 345, 74},
		{467, 308, 345, 74},
	}
)

func msgBottomBtnRect(i int) rect {
	return rect{13 + i*73, 690, 71, 26}
}

func (s *Session) renderStageTo(dst *image.RGBA) {
	s.renderSpriteMapTo(dst, s.activeSprites)
}

func (s *Session) renderSpriteMapTo(dst *image.RGBA, sprites map[int]spriteObj) {
	s.renderSpriteMapWithGenTo(dst, sprites, 0)
}

func (s *Session) renderSpriteMapWithGenTo(dst *image.RGBA, sprites map[int]spriteObj, maxTransGen uint64) {
	slots := make([]int, 0, len(sprites))
	for k := range sprites {
		slots = append(slots, k)
	}
	sort.Ints(slots)

	type drawItem struct {
		img    *image.RGBA
		opaque bool
		dx, dy int
		dw, dh int
		cx, cy float64
		pivX   float64
		pivY   float64
		scaleX float64
		scaleY float64
		rotDeg float64
		alpha  uint8
	}
	items := make([]drawItem, 0, len(slots))

	shakeX, shakeY := 0, 0
	if s.userCfg.EffectOn {
		shakeX, shakeY = s.shake.offset()
	}

	for _, slot := range slots {
		sp := sprites[slot]
		if segs := s.spriteTweens[slot]; len(segs) > 0 {
			sp = applySpriteTweensBefore(sp, segs, maxTransGen)
		}
		if !sp.Visible || sp.Alpha <= 0 || sp.Path == "" {
			continue
		}
		img, opaque := s.loadImageWithOpaque(sp.Path)
		if img == nil {
			continue
		}
		if !s.userCfg.CameraWork && isCGSpritePath(sp.Path) {
			sp.X, sp.Y = 0, 0
			sp.ScaleX, sp.ScaleY = 1000, 1000
			sp.CustomPivotX, sp.CustomPivotY = false, false
			sp.RotDeg = 0
		}
		b := img.Bounds()
		imgW, imgH := b.Dx(), b.Dy()
		sx := sp.ScaleX
		sy := sp.ScaleY
		if sx <= 0 {
			sx = 1000
		}
		if sy <= 0 {
			sy = 1000
		}
		dw := imgW * sx / 1000
		dh := imgH * sy / 1000

		// Exact rinjin.exe CTransLoadSprite (0x4e3b1a..0x4e3cb0) anchor math:
		// Anchor 0 = top-left (X, Y); Anchor 1..5 = centered + {0, -256, +256, -512, +512}.
		baseX, baseY := sp.X, sp.Y
		switch sp.Anchor {
		case 1:
			baseX += (s.width - imgW) / 2
			baseY += (s.height - imgH) / 2
		case 2:
			baseX += (s.width - imgW) / 2
			if imgW < s.width {
				baseX -= 256
			}
			baseY += (s.height - imgH) / 2
		case 3:
			baseX += (s.width - imgW) / 2
			if imgW < s.width {
				baseX += 256
			}
			baseY += (s.height - imgH) / 2
		case 4:
			baseX += (s.width - imgW) / 2
			if imgW < s.width {
				baseX -= 512
			}
			baseY += (s.height - imgH) / 2
		case 5:
			baseX += (s.width - imgW) / 2
			if imgW < s.width {
				baseX += 512
			}
			baseY += (s.height - imgH) / 2
		}

		pivX := imgW / 2
		if sp.CustomPivotX {
			pivX = sp.ScalePivotX
		}
		pivY := imgH / 2
		if sp.CustomPivotY {
			pivY = sp.ScalePivotY
		}

		animDX, animDY := 0, 0
		if s.userCfg.EffectOn {
			if anim := s.spriteAnims[slot]; anim != nil {
				animDX, animDY = anim.offset()
			}
		}
		shDX, shDY := 0, 0
		if !s.shakeLockedSlots[slot] {
			shDX, shDY = shakeX, shakeY
		}

		dx := baseX + pivX - (pivX*sx)/1000 + animDX + shDX
		dy := baseY + pivY - (pivY*sy)/1000 + animDY + shDY
		a := sp.Alpha
		if a > 255 {
			a = 255
		}
		rotDeg := float64(sp.RotDeg % 360)
		items = append(items, drawItem{
			img:    img,
			opaque: opaque,
			dx:     dx,
			dy:     dy,
			dw:     dw,
			dh:     dh,
			cx:     float64(baseX+pivX+animDX+shDX),
			cy:     float64(baseY+pivY+animDY+shDY),
			pivX:   float64(pivX),
			pivY:   float64(pivY),
			scaleX: float64(sx) / 1000.0,
			scaleY: float64(sy) / 1000.0,
			rotDeg: rotDeg,
			alpha:  uint8(a),
		})
	}

	// Skip redundant 921,600-pixel black clear when bottom-most sprite is opaque and covers entire canvas.
	needClear := true
	if len(items) > 0 {
		it := items[0]
		if it.opaque && it.alpha == 255 && it.rotDeg == 0 &&
			it.dx <= 0 && it.dy <= 0 && it.dx+it.dw >= s.width && it.dy+it.dh >= s.height {
			needClear = false
		}
	}
	if needClear {
		fillRectAlpha(dst, rect{0, 0, s.width, s.height}, color.RGBA{0, 0, 0, 255})
	}

	for _, it := range items {
		if it.rotDeg != 0 {
			blitRotatedScaledAlpha(dst, it.img, it.cx, it.cy, it.pivX, it.pivY, it.scaleX, it.scaleY, it.rotDeg, it.alpha)
		} else {
			blitScaledAlphaFast(dst, it.img, it.opaque, it.dx, it.dy, it.dw, it.dh, it.alpha)
		}
	}
}

func (s *Session) renderGameplay() {
	if s.transition.active && s.transPrevSprites != nil && s.userCfg.EffectOn {
		s.ensureStageBuffers()
		s.renderSpriteMapWithGenTo(s.transPrev, s.transPrevSprites, s.transGen)
		s.renderSpriteMapWithGenTo(s.stageBuf, s.activeSprites, 0)
		u := s.transition.progress()
		if s.transition.kind == 2 && s.transition.maskPath != "" {
			mask := s.loadImage(s.transition.maskPath)
			blendMaskWipe(s.frame, s.transPrev, s.stageBuf, mask, u)
		} else {
			blendCrossfade(s.frame, s.transPrev, s.stageBuf, uint8(clampInt(int(math.Round(u*255.0)), 0, 255)))
		}
	} else {
		s.renderStageTo(s.frame)
	}

	// 1:1 rinjin.exe 0x500db3 -> CMotionBlur::Render (0x5bca59..0x5bcb6b):
	// runs after stage/transition rendering (before message window), accumulating
	// 3-pass ghosting trails (~77.5% persistence for param=200, ~93.0% for param=300).
	if s.motionBlur && s.userCfg.EffectOn {
		s.ensureStageBuffers()
		if s.motionBlurValid {
			trail := motionBlurTrailAlpha(s.motionBlurParam, s.lastEffectDtFrames)
			blendAndStoreMotionBlur(s.frame, s.blurBuf, trail)
		} else {
			copy(s.blurBuf.Pix, s.frame.Pix)
			s.motionBlurValid = true
		}
	}

	if fa := s.flash.alpha(); fa > 0 && s.userCfg.EffectOn {
		fillRectAlpha(s.frame, rect{0, 0, s.width, s.height}, color.RGBA{s.flash.r, s.flash.g, s.flash.b, fa})
	}

	// 1:1 native message window matching cfg/init.ini + cfg/msg_button.ini + cfg/msg_button_playview.ini
	if s.showMessageFrame && s.msgVisible && !s.hideMsgBox && (s.curText != "" || s.curSpeaker != "") {
		if win := s.loadImage("obj/l000_000.bmp"); win != nil {
			a := uint8(clampInt(s.userCfg.MsgOpacity, 0, 100) * 255 / 100)
			blitAlpha(s.frame, win, win.Bounds(), 0, 479, a)
		}

		// Track hovered tutorial bar (cfg/msg_button.ini tutorial fields)
		var tutImg string
		var tutRows, tutRow, tutX, tutY int

		// Right 3 buttons (obj/l001_000.bmp 3x5)
		if l1 := s.loadImage("obj/l001_000.bmp"); l1 != nil {
			for i := 0; i < 3; i++ {
				row := 0
				disabled := i == 1 && s.lastVoice == "" && s.lastVoiceRel == ""
				if disabled {
					row = 4
				} else if s.isHovered(msgRightBtnRects[i]) {
					row = 1
					tutImg, tutRows, tutRow, tutX, tutY = "obj/l004_000.bmp", 10, i, 932, 523
				}
				s.blitCell(l1, 3, 5, i, row, msgRightBtnRects[i].x, msgRightBtnRects[i].y)
			}
		}

		// Bottom-left 9 buttons (obj/l002_000.bmp 9x5 + replay obj/k000_000.bmp 1x5)
		if l2 := s.loadImage("obj/l002_000.bmp"); l2 != nil {
			for i := 0; i < 9; i++ {
				r := msgBottomBtnRect(i)
				hov := s.isHovered(r)
				if i == 8 && s.inReplay {
					// cfg/msg_button_playview.ini: 鑑賞終了 (obj/k000_000.bmp) at (597, 690)
					if k0 := s.loadImage("obj/k000_000.bmp"); k0 != nil {
						kRow := 0
						if hov {
							kRow = 1
							tutImg, tutRows, tutRow, tutX, tutY = "obj/k001_000.bmp", 1, 0, 932, 523
						}
						s.blitCell(k0, 1, 5, 0, kRow, r.x, r.y)
						continue
					}
				}
				row := 0
				disabled := (i == 0 || i == 2) && s.inReplay
				active := (i == 4 && s.autoMode) || (i == 5 && s.skipMode)
				if disabled {
					row = 4
				} else if active {
					row = 2
					if hov {
						row = 3
					}
				} else if hov {
					row = 1
				}
				if hov && !disabled {
					switch i {
					case 0:
						tutImg, tutRows, tutRow, tutX, tutY = "obj/l004_001.bmp", 1, 0, 590, 523
					case 1:
						tutImg, tutRows, tutRow, tutX, tutY = "obj/l004_002.bmp", 1, 0, 832, 523
					default:
						tutImg, tutRows, tutRow, tutX, tutY = "obj/l004_000.bmp", 10, i+1, 932, 523
					}
				}
				s.blitCell(l2, 9, 5, i, row, r.x, r.y)
			}
		}

		// Bottom-right 4 buttons (cfg/msg_button.ini): EXpress(907,689), GOODTiming(980,690), Ejaculation(1116,689), Extension(1181,689)
		if l8 := s.loadImage("obj/l008_000.bmp"); l8 != nil {
			// Col 0: EXpress (row 0/1 = 拘り表現, row 2/3 = 通常表現, row 4 = 切替不可)
			expRow := 4
			if s.hasActiveKodawariSprite() {
				if s.kodawari {
					expRow = 0
					if s.isHovered(msgExpressRect) {
						expRow = 1
						tutImg, tutRows, tutRow, tutX, tutY = "obj/l009_000.bmp", 3, 0, 807, 523
					}
				} else {
					expRow = 2
					if s.isHovered(msgExpressRect) {
						expRow = 3
						tutImg, tutRows, tutRow, tutX, tutY = "obj/l009_000.bmp", 3, 0, 807, 523
					}
				}
			}
			s.blitCell(l8, 3, 5, 0, expRow, msgExpressRect.x, msgExpressRect.y)

			// Col 1: Ejaculation (射精 — disabled row 4 outside interactive ejaculation loop)
			ejacRow := 4
			if s.isHovered(msgEjacRect) {
				tutImg, tutRows, tutRow, tutX, tutY = "obj/l009_000.bmp", 3, 1, 807, 523
			}
			s.blitCell(l8, 3, 5, 1, ejacRow, msgEjacRect.x, msgEjacRect.y)

			// Col 2: Extension (延長 — disabled row 4 outside active H-loop unless toggled)
			extRow := 4
			if s.extensionMode {
				extRow = 2
				if s.isHovered(msgExtRect) {
					extRow = 3
				}
			}
			if s.isHovered(msgExtRect) {
				tutImg, tutRows, tutRow, tutX, tutY = "obj/l009_000.bmp", 3, 2, 807, 523
			}
			s.blitCell(l8, 3, 5, 2, extRow, msgExtRect.x, msgExtRect.y)
		}

		// GOODTiming (GT機能 ON/OFF: obj/l008_001.bmp 1x5 at 980, 690)
		if l81 := s.loadImage("obj/l008_001.bmp"); l81 != nil {
			gtRow := 2 // row 2/3 = GT機能 OFF
			if s.gtMode {
				gtRow = 0 // row 0/1 = GT機能 ON
			}
			if s.isHovered(msgGTRect) {
				gtRow++
				tutImg, tutRows, tutRow, tutX, tutY = "obj/l009_001.bmp", 1, 0, 893, 523
			}
			s.blitCell(l81, 1, 5, 0, gtRow, msgGTRect.x, msgGTRect.y)
		}

		// Hover tutorial text (cfg/msg_button.ini tutorial layer at y=523)
		if tutImg != "" && s.userCfg.CheckFlags[5] {
			if ti := s.loadImage(tutImg); ti != nil {
				s.blitCell(ti, 1, tutRows, 0, tutRow, tutX, tutY)
			}
		}

		// Click-wait mark (cfg/init.ini: MsgWaitMarkFilename=obj\l003_000.bmp at 1048, 637)
		if s.step == core.StepAwaitInput {
			if wm := s.loadImage("obj/l003_000.bmp"); wm != nil {
				blitAlpha(s.frame, wm, wm.Bounds(), 1048, 637, 255)
			}
		}

		// Exact cfg/init.ini speaker & dialogue coordinates/colors:
		// MsgNamePosX=140, MsgNamePosY=558, MsgNameColor=255,255,255
		// MsgStringPosX=140, MsgStringPosY=588, MsgFontSize=26, MsgLineInterval=5 (pitch 31), MsgMaxCharNum=64 (32 CJK), MsgMaxLineNum=3
		if s.curSpeaker != "" {
			s.textRuns = append(s.textRuns, core.TextRun{
				Text:    s.curSpeaker,
				X:       140,
				Y:       582,
				Size:    26,
				Color:   0xFFFFFFFF,
				Outline: 0xEE000000,
				Shadow:  2,
				Width:   420,
				Bold:    true,
			})
		}
		lines := wrapText(s.curText, 32)
		if len(lines) > 3 {
			lines = lines[:3]
		}
		for i, line := range lines {
			s.textRuns = append(s.textRuns, core.TextRun{
				Text:    line,
				X:       140,
				Y:       int32(612 + i*31),
				Size:    26,
				Color:   0xFFFFFFFF,
				Outline: 0xEE000000,
				Shadow:  2,
				Width:   1020,
			})
		}
	}

	// 1:1 rinjin.exe (0x411900 / 0x412c45) native choice overlay
	if s.step == core.StepAwaitChoice && len(s.choices) > 0 && s.showMessageFrame {
		fillRectAlpha(s.frame, rect{0, 0, s.width, s.height}, color.RGBA{8, 8, 18, 125})
		if hdr := s.loadImage("obj/n000_000.bmp"); hdr != nil {
			blitAlpha(s.frame, hdr, hdr.Bounds(), 483, 107, 255)
		}
		if n1 := s.loadImage(s.choiceImg); n1 != nil {
			for i := 0; i < 2 && i < len(s.choices); i++ {
				row := 0
				if s.isHovered(choiceBtnRects[i]) {
					row = 1
				}
				s.blitCell(n1, 2, 5, i, row, choiceBtnRects[i].x, choiceBtnRects[i].y)
			}
		}
	}
}

func (s *Session) handleGameplayClick(px, py int) (core.Step, error) {
	if s.step == core.StepWait {
		if s.userCfg.SkipWaitOnClick {
			return s.Advance()
		}
		return s.step, nil
	}
	if s.hideMsgBox {
		s.hideMsgBox = false
		s.dirty = true
		return s.step, nil
	}
	if s.step == core.StepAwaitChoice && len(s.choices) > 0 {
		for i := 0; i < 2 && i < len(s.choices); i++ {
			if choiceBtnRects[i].contains(px, py) {
				s.playClickSE()
				return s.Choose(uint32(i))
			}
		}
		return s.step, nil
	}
	if s.showMessageFrame && s.msgVisible {
		// Right 3 buttons (l001_000): invisible touch padding (44x34, non-overlapping) for mobile ergonomics.
		for i := 0; i < 3; i++ {
			if !msgRightBtnRects[i].pad(10, 5).contains(px, py) {
				continue
			}
			switch i {
			case 0: // HideWin
				s.playClickSE()
				s.hideMsgBox = true
				s.dirty = true
			case 1: // Voice repeat
				if s.lastVoiceRel != "" {
					s.playVoice(s.lastVoiceRel, 1.0)
				} else if s.lastVoice != "" {
					eff := s.effectiveVoiceVol(s.lastVoice, 1.0, false)
					if eff > 0 {
						s.audioQueue = append(s.audioQueue, core.AudioEvent{
							Kind:    audioKindVoice,
							Path:    s.lastVoice,
							Volume:  eff,
							Channel: audioChVoice,
							Group:   audioNoTarget,
						})
					}
				}
			case 2: // LogMode
				s.playClickSE()
				s.emitHostRequest("backlog")
			}
			return s.step, nil
		}
		// Bottom-right 4 buttons (l008_000 + l008_001) with mobile bottom-edge touch padding.
		bottomHit := func(r rect) bool {
			return (rect{r.x, r.y - 8, r.w, r.h + 14}).contains(px, py)
		}
		if bottomHit(msgExpressRect) {
			if s.hasActiveKodawariSprite() {
				s.playClickSE()
				s.setKodawari(!s.kodawari)
			}
			return s.step, nil
		}
		if bottomHit(msgGTRect) {
			s.playClickSE()
			s.gtMode = !s.gtMode
			s.dirty = true
			return s.step, nil
		}
		if bottomHit(msgEjacRect) || bottomHit(msgExtRect) {
			// Swallow click on disabled H-loop controls so it doesn't accidentally advance dialogue
			return s.step, nil
		}
		// Bottom 9 buttons (l002_000 + replay k000_000) with mobile bottom-edge touch padding.
		for i := 0; i < 9; i++ {
			if !bottomHit(msgBottomBtnRect(i)) {
				continue
			}
			if (i == 0 || i == 2) && s.inReplay {
				return s.step, nil
			}
			s.playClickSE()
			switch i {
			case 0: // クイックセーブ
				_ = s.quickSaveNext()
			case 1: // クイックロード
				if st, err := s.quickLoadLatest(); err == nil {
					return st, nil
				}
			case 2: // セーブ
				s.uiPrev = uiNone
				s.ui = uiSave
				s.dirty = true
			case 3: // ロード
				s.uiPrev = uiNone
				s.ui = uiLoad
				s.dirty = true
			case 4: // オート
				s.emitHostRequest("auto")
			case 5: // スキップ
				s.emitHostRequest("skip")
			case 6: // 環境設定
				s.openConfig()
			case 7: // タイトルへ
				s.enterTitle()
			case 8: // ゲーム終了 or 鑑賞終了 (inReplay)
				if s.inReplay {
					s.exitReplay()
				} else {
					s.emitHostRequest("exit")
				}
			}
			return s.step, nil
		}
	}
	return s.Advance()
}

func (s *Session) exitReplay() {
	s.inReplay = false
	s.flowScript = ""
	s.scrScript = ""
	s.choices = nil
	s.choiceImg = ""
	s.curSpeaker = ""
	s.curText = ""
	s.msgVisible = false
	s.hideMsgBox = false
	s.clearAllEffects()
	s.stopAudioAll()
	if s.returnToCG {
		s.returnToCG = false
		s.ui = uiCGView
		s.cgBarVisible = true
		s.playCurrentCGBGM()
	} else {
		s.ui = uiReplay
		if s.cfg.TitleBGM != "" {
			s.playBGM(s.cfg.TitleBGM, 0.85, true)
		}
	}
	s.step = core.StepAwaitInput
	s.dirty = true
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
			s.playClickSE()
			s.advanceCGVariant(1)
		}
		return s.step, nil
	}
	if s.hideMsgBox {
		s.hideMsgBox = false
		s.dirty = true
		return s.step, nil
	}
	if s.step == core.StepWait {
		// Finish the waited op=2 / op=50 timer cleanly without killing active
		// non-blocking op=9 transitions, op=19 bounces, op=25 zooms, shake, or motion blur.
		// (When skipMode is active, snap any running transition so fast-skip stays instant.)
		if s.skipMode {
			s.transition = screenTransition{}
			s.transPrevSprites = nil
		}
		s.waitMs = 0
		s.waitRemainingMs = 0
		s.step = core.StepContinue
		s.dirty = true
		return s.Run(4096)
	}
	if s.step == core.StepAwaitChoice {
		return s.step, nil
	}
	// Native rinjin.exe does NOT play ClickSE on dialogue/replay advance (ClickSE is title-only).
	if s.userCfg.StopVoiceOnClick {
		s.audioQueue = append(s.audioQueue, core.AudioEvent{Kind: audioKindStopVoice, Channel: audioChVoice, Group: audioNoTarget})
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

func (s *Session) hitHoverKey(px, py int) string {
	switch s.ui {
	case uiTitle:
		for i := 0; i < 8; i++ {
			if i == 5 || i == 7 {
				continue
			}
			if titleMainRect(i).contains(px, py) {
				return fmt.Sprintf("t_main_%d", i)
			}
		}
		if s.titleSub == 1 {
			for i := 0; i < 6; i++ {
				if (i == 4 && !s.hasExFlow) || (i == 5 && !s.hasExFlow2) {
					continue
				}
				if titleStartSubRect(i).contains(px, py) {
					return fmt.Sprintf("t_sub1_%d", i)
				}
			}
			if s.titleRouteSub {
				for i := 0; i < 4; i++ {
					if titleRouteSubRect(i).contains(px, py) {
						return fmt.Sprintf("t_route_%d", i)
					}
				}
			}
		} else if s.titleSub == 2 {
			for i := 0; i < 3; i++ {
				if titleGallerySubRect(i).contains(px, py) {
					return fmt.Sprintf("t_sub2_%d", i)
				}
			}
		}
	case uiCGGrid, uiReplay:
		if galleryBackRect.contains(px, py) {
			return "g_back"
		}
		for c := 0; c < 2; c++ {
			if galleryCatRect(c).contains(px, py) {
				return fmt.Sprintf("g_cat_%d", c)
			}
		}
		if galleryKodawariRect(true).contains(px, py) {
			return "g_kod_1"
		}
		if galleryKodawariRect(false).contains(px, py) {
			return "g_kod_0"
		}
		for p := 0; p < 10; p++ {
			if galleryPageRect(p).contains(px, py) {
				return fmt.Sprintf("g_page_%d", p)
			}
		}
		for i := 0; i < 12; i++ {
			if galleryCardRect(i).contains(px, py) {
				return fmt.Sprintf("g_card_%d", i)
			}
		}
	case uiCGView:
		if s.cgBarVisible {
			if cgHideBarRect.contains(px, py) {
				return "cgv_hide"
			}
			for i := 0; i < 3; i++ {
				if cgZoomRects[i].contains(px, py) {
					return fmt.Sprintf("cgv_z_%d", i)
				}
				if cgActRects[i].contains(px, py) {
					return fmt.Sprintf("cgv_a_%d", i)
				}
			}
			for i := 0; i < 5; i++ {
				if cgNavRects[i].contains(px, py) {
					return fmt.Sprintf("cgv_n_%d", i)
				}
			}
		}
	case uiMusic:
		for i := 0; i < 9; i++ {
			if rightMenuRect(i).contains(px, py) {
				return fmt.Sprintf("rm_%d", i)
			}
		}
		for i := 0; i < 10; i++ {
			if musicTrackRect(i).contains(px, py) {
				return fmt.Sprintf("mus_t_%d", i)
			}
		}
		for i := 0; i < 7; i++ {
			if musicCtrlRect(i).contains(px, py) {
				return fmt.Sprintf("mus_c_%d", i)
			}
		}
	case uiSave, uiLoad:
		for i := 0; i < 9; i++ {
			if rightMenuRect(i).contains(px, py) {
				return fmt.Sprintf("rm_%d", i)
			}
		}
		for p := 0; p < normalSlotPages; p++ {
			if slotPageRect(p).contains(px, py) {
				return fmt.Sprintf("sl_p_%d", p)
			}
		}
		if slotQuickTabRect.contains(px, py) {
			return "sl_pq"
		}
		for i := 0; i < slotsPerPage; i++ {
			if slotCardRect(i).contains(px, py) {
				return fmt.Sprintf("sl_c_%d", i)
			}
		}
	case uiConfig:
		return s.hitConfigHoverKey(px, py)
	case uiNone:
		if s.step == core.StepAwaitChoice {
			for i := 0; i < 2; i++ {
				if choiceBtnRects[i].contains(px, py) {
					return fmt.Sprintf("ch_%d", i)
				}
			}
		} else if s.showMessageFrame && s.msgVisible && !s.hideMsgBox {
			for i := 0; i < 3; i++ {
				if msgRightBtnRects[i].contains(px, py) {
					return fmt.Sprintf("mr_%d", i)
				}
			}
			if msgExpressRect.contains(px, py) && s.hasActiveKodawariSprite() {
				return "mb_express"
			}
			if msgGTRect.contains(px, py) {
				return "mb_gt"
			}
			if msgEjacRect.contains(px, py) {
				return "mb_ejac"
			}
			if msgExtRect.contains(px, py) {
				return "mb_ext"
			}
			for i := 0; i < 9; i++ {
				if (i == 0 || i == 2) && s.inReplay {
					continue
				}
				if msgBottomBtnRect(i).contains(px, py) {
					return fmt.Sprintf("mb_%d", i)
				}
			}
		}
	}
	return ""
}

func (s *Session) Pointer(op uint32, x int32, y int32) (core.Step, error) {
	px, py := int(x), int(y)
	// Handle mobile touch drag (KzPointer.drag = 6): config sliders, CG BGM bar, zoomed CG pan.
	// Note: Flutter onPanEnd does not send a release event, so we detect a new drag gesture
	// whenever UI mode changed, >250ms elapsed since the last drag sample, or dragActive was cleared.
	if op == ptrDrag {
		now := time.Now()
		continuing := s.dragActive && s.dragUI == s.ui && now.Sub(s.dragLastAt) <= 250*time.Millisecond
		s.hoverX, s.hoverY, s.hoverValid = px, py, true
		switch s.ui {
		case uiConfig:
			s.handleConfigDrag(px, py)
		case uiCGView:
			if s.cgBarVisible && cgBGMBarRect.pad(8, 14).contains(px, py) {
				v := clampInt((px-cgBGMBarRect.x)*100/cgBGMBarRect.w, 0, 100)
				if v != s.userCfg.Volumes[1] || s.userCfg.Mutes[1] {
					s.userCfg.Volumes[1] = v
					s.userCfg.Mutes[1] = false
					s.applyLiveBGMVolume()
					s.dirty = true
				}
			} else if s.cgZoom > 0 && continuing {
				dx := px - s.dragLastX
				dy := py - s.dragLastY
				if dx > -360 && dx < 360 && dy > -260 && dy < 260 {
					s.cgPanX += dx
					s.cgPanY += dy
					s.dirty = true
				}
			}
		}
		s.dragActive = true
		s.dragUI = s.ui
		s.dragLastAt = now
		s.dragLastX, s.dragLastY = px, py
		return s.step, nil
	}
	s.dragActive = false
	// Handle both KzPointer.move (0) and KzPointer.press (1) for hover/focus highlights & intersect SE.
	if op == ptrMove || op == ptrPress {
		if !s.hoverValid || s.hoverX != px || s.hoverY != py {
			s.hoverX, s.hoverY, s.hoverValid = px, py, true
			hk := s.hitHoverKey(px, py)
			if hk != "" && hk != s.lastHoverKey {
				s.playIntersectSE()
			}
			s.lastHoverKey = hk
			s.dirty = true
		}
		return s.step, nil
	}
	if op == ptrRightClick {
		return s.handleCancel()
	}
	if op != ptrTap {
		return s.step, nil
	}
	s.hoverX, s.hoverY, s.hoverValid = px, py, true
	switch s.ui {
	case uiTitle:
		return s.handleTitleClick(px, py)
	case uiSave, uiLoad:
		return s.handleSlotClick(px, py)
	case uiCGGrid:
		return s.handleCGGridClick(px, py)
	case uiCGView:
		return s.handleCGViewClick(px, py)
	case uiReplay:
		return s.handleReplayClick(px, py)
	case uiMusic:
		return s.handleMusicClick(px, py)
	case uiConfig:
		return s.handleConfigClick(px, py)
	case uiNone:
		return s.handleGameplayClick(px, py)
	}
	return s.step, nil
}

func (s *Session) handleCancel() (core.Step, error) {
	switch s.ui {
	case uiTitle:
		if s.titleRouteSub {
			s.playCancelSE()
			s.titleRouteSub = false
			s.dirty = true
		} else if s.titleSub != 0 {
			s.playCancelSE()
			s.titleSub = 0
			s.dirty = true
		}
	case uiCGView:
		s.playCancelSE()
		s.ui = uiCGGrid
		if s.cfg.TitleBGM != "" {
			s.playBGM(s.cfg.TitleBGM, 0.85, true)
		}
		s.dirty = true
	case uiCGGrid, uiReplay, uiMusic:
		s.playCancelSE()
		if s.uiPrev == uiNone && (s.flowScript != "" || s.scrScript != "") {
			s.ui = uiNone
			s.dirty = true
		} else {
			s.enterTitle()
		}
	case uiSave, uiLoad:
		s.playCancelSE()
		if s.uiPrev != uiNone {
			s.ui = s.uiPrev
		} else {
			s.ui = uiNone
		}
		if s.ui == uiTitle {
			s.step = core.StepAwaitTitle
		}
		s.dirty = true
	case uiConfig:
		s.playCancelSE()
		s.closeConfig(true)
	case uiNone:
		s.playCancelSE()
		if s.hideMsgBox {
			s.hideMsgBox = false
			s.dirty = true
			return s.step, nil
		}
		switch s.userCfg.RightClickAction {
		case 0: // WIN開閉
			s.hideMsgBox = true
		case 1: // テキストスキップ
			s.emitHostRequest("skip")
		case 2: // 環境設定
			s.openConfig()
		case 3: // セーブ
			if !s.inReplay {
				s.uiPrev = uiNone
				s.ui = uiSave
			}
		case 4: // ロード
			s.uiPrev = uiNone
			s.ui = uiLoad
		default:
			s.hideMsgBox = true
		}
		s.dirty = true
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
	var out []core.TitleMenuItem
	add := func(key, label string, r rect) {
		out = append(out, core.TitleMenuItem{
			Key:     key,
			Label:   label,
			X:       int32(r.x),
			Y:       int32(r.y),
			Width:   uint32(r.w),
			Height:  uint32(r.h),
			Enabled: true,
		})
	}
	mainItems := []struct {
		idx   int
		key   string
		label string
	}{
		{0, "start", "はじめる"},
		{1, "load", "つづきから"},
		{2, "qload", "クイックロード"},
		{3, "gallery", "鑑賞モード"},
		{4, "settings", "環境設定"},
		{6, "exit", "ゲーム終了"},
	}
	for _, it := range mainItems {
		add(it.key, it.label, titleMainRect(it.idx))
	}
	// Expose active Start submenu & Route sub-submenu to Flutter TitleLayer
	if s.titleSub == 1 {
		add("sub_prologue", "プロローグから", titleStartSubRect(0))
		add("sub_main", "本編から", titleStartSubRect(1))
		add("sub_route", "ルート選択", titleStartSubRect(2))
		add("sub_momoka", "桃華視点", titleStartSubRect(3))
		if s.hasExFlow {
			add("sub_kanamori", "金森視点", titleStartSubRect(4))
		}
		if s.hasExFlow2 {
			add("sub_epilogue", "高宮夫妻のその後", titleStartSubRect(5))
		}
		if s.titleRouteSub {
			add("route_a", "ルートA", titleRouteSubRect(0))
			add("route_b", "ルートB", titleRouteSubRect(1))
			add("route_c", "ルートC", titleRouteSubRect(2))
			add("route_d", "ルートD", titleRouteSubRect(3))
		}
	}
	// Expose active Gallery submenu to Flutter TitleLayer
	if s.titleSub == 2 {
		add("cg", "CG鑑賞", titleGallerySubRect(0))
		add("replay", "シーン鑑賞", titleGallerySubRect(1))
		add("music", "音楽鑑賞", titleGallerySubRect(2))
	}
	return out
}

func (s *Session) SelectTitleItem(key string) (core.Step, error) {
	s.playClickSE()
	switch key {
	case "start":
		if s.titleSub == 1 {
			s.titleSub = 0
		} else {
			s.titleSub = 1
			s.titleSubFocus = 0
		}
		s.titleRouteSub = false
		s.dirty = true
	case "sub_prologue":
		s.titleSubFocus = 0
		s.startFlow(s.cfg.FirstFlow, false)
		return s.Run(4096)
	case "sub_main":
		s.titleSubFocus = 1
		s.startFlow(s.cfg.MainFlow, false)
		return s.Run(4096)
	case "sub_route":
		s.titleSubFocus = 2
		s.titleRouteSub = !s.titleRouteSub
		if s.titleRouteSub {
			s.titleRouteFocus = 0
		}
		s.dirty = true
	case "sub_momoka":
		s.titleSubFocus = 3
		s.startFlow(s.cfg.SubFlow, false)
		return s.Run(4096)
	case "sub_kanamori":
		s.titleSubFocus = 4
		if s.hasExFlow {
			s.startFlow(s.cfg.ExFlow, false)
			return s.Run(4096)
		}
	case "sub_epilogue":
		s.titleSubFocus = 5
		if s.hasExFlow2 {
			s.startFlow(s.cfg.ExFlow2, false)
			return s.Run(4096)
		}
	case "route_a":
		s.titleRouteFocus = 0
		s.startFlowAt(s.cfg.MainFlow, routeEntryNodes[0], false)
		return s.Run(4096)
	case "route_b":
		s.titleRouteFocus = 1
		s.startFlowAt(s.cfg.MainFlow, routeEntryNodes[1], false)
		return s.Run(4096)
	case "route_c":
		s.titleRouteFocus = 2
		s.startFlowAt(s.cfg.MainFlow, routeEntryNodes[2], false)
		return s.Run(4096)
	case "route_d":
		s.titleRouteFocus = 3
		s.startFlowAt(s.cfg.MainFlow, routeEntryNodes[3], false)
		return s.Run(4096)
	case "load":
		s.uiPrev = uiTitle
		s.ui = uiLoad
		s.step = core.StepAwaitInput
		s.dirty = true
	case "qload":
		if st, err := s.quickLoadLatest(); err == nil {
			return st, nil
		}
		s.uiPrev = uiTitle
		s.slotPage = quickSlotPageIdx
		s.ui = uiLoad
		s.step = core.StepAwaitInput
		s.dirty = true
	case "gallery":
		if s.titleSub == 2 {
			s.titleSub = 0
		} else {
			s.titleSub = 2
			s.titleSubFocus = 0
		}
		s.titleRouteSub = false
		s.dirty = true
	case "cg":
		s.titleSubFocus = 0
		s.uiPrev = uiTitle
		s.ui = uiCGGrid
		s.step = core.StepAwaitInput
		s.dirty = true
	case "replay":
		s.titleSubFocus = 1
		s.uiPrev = uiTitle
		s.ui = uiReplay
		s.step = core.StepAwaitInput
		s.dirty = true
	case "music":
		s.titleSubFocus = 2
		s.uiPrev = uiTitle
		s.ui = uiMusic
		s.step = core.StepAwaitInput
		s.dirty = true
	case "settings":
		s.openConfig()
	case "exit":
		s.emitHostRequest("exit")
	}
	return s.step, nil
}

// =========================================================================
// Save / Load / QuickSave / Lock / Delete (persisted under <gameDir>/savedata/)
// =========================================================================

func (s *Session) drawTimestampDigits(digitsImg, slashImg, colonImg *image.RGBA, text string, x, y int) {
	if digitsImg == nil {
		return
	}
	dw := digitsImg.Bounds().Dx() / 10
	dh := digitsImg.Bounds().Dy()
	cx := x
	for i := 0; i < len(text); i++ {
		ch := text[i]
		switch {
		case ch >= '0' && ch <= '9':
			d := int(ch - '0')
			blitAlpha(s.frame, digitsImg, image.Rect(d*dw, 0, (d+1)*dw, dh), cx, y, 255)
			cx += dw
		case ch == '/' && slashImg != nil:
			blitAlpha(s.frame, slashImg, slashImg.Bounds(), cx, y, 255)
			cx += slashImg.Bounds().Dx()
		case ch == ':' && colonImg != nil:
			blitAlpha(s.frame, colonImg, colonImg.Bounds(), cx, y, 255)
			cx += colonImg.Bounds().Dx()
		default:
			cx += dw / 2
		}
	}
}

func (s *Session) readSetPath() string {
	if s.dir == "" {
		return ""
	}
	return filepath.Join(s.dir, "savedata", "nekosdk_read.json")
}

func (s *Session) loadReadSet() {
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
		if os.WriteFile(p, raw, 0o644) == nil {
			s.readDirty = false
		}
	}
}

func (s *Session) markDialogueRead(scr string, nodeID int32) {
	key := fmt.Sprintf("%s:%d", normalizeNekoPath(scr), nodeID)
	if s.readSet[key] {
		s.messageUnread = false
		return
	}
	s.messageUnread = true
	s.readSet[key] = true
	s.readDirty = true
}

func (s *Session) appendBacklog(speaker, scr, text string) {
	if text == "" && speaker == "" {
		return
	}
	s.backlog = append(s.backlog, core.TextUnit{
		ID:   speaker,
		File: normalizeNekoPath(scr),
		Text: text,
	})
	if len(s.backlog) > maxBacklogEntries {
		s.backlog = s.backlog[len(s.backlog)-maxBacklogEntries:]
	}
}

func inferRouteMode(flowPath string, startNode int32) int {
	fl := normalizeNekoPath(flowPath)
	if strings.Contains(fl, "flow01_") {
		for i, nid := range routeEntryNodes {
			if startNode == nid {
				return i + 1 // 1..4 = ルートA..D
			}
		}
		return 0 // 通常進行
	}
	return -1
}

func (s *Session) findLatestSlot() int {
	bestSlot := -1
	var bestMod time.Time
	for i := 0; i < slotCount; i++ {
		if fi, err := os.Stat(s.savePath(uint32(i))); err == nil {
			if bestSlot < 0 || fi.ModTime().After(bestMod) {
				bestSlot = i
				bestMod = fi.ModTime()
			}
		}
	}
	return bestSlot
}

func (s *Session) savePath(slot uint32) string {
	return filepath.Join(s.dir, "savedata", fmt.Sprintf("nekosdk_slot_%02d.json", slot))
}

func (s *Session) currentProgressLabel() string {
	switch s.routeMode {
	case 0:
		return "通常進行"
	case 1:
		return "ルート選択（ルートA）"
	case 2:
		return "ルート選択（ルートB）"
	case 3:
		return "ルート選択（ルートC）"
	case 4:
		return "ルート選択（ルートD）"
	}
	fl := normalizeNekoPath(s.flowScript)
	switch {
	case strings.Contains(fl, "flow00_"):
		return "序章剧情"
	case strings.Contains(fl, "flow02_"):
		return "桃华视角"
	case strings.Contains(fl, "flow_ex2_"):
		return "夫妻后日谈"
	case strings.Contains(fl, "flow_ex_"):
		return "金森视角"
	default:
		return "通常進行"
	}
}

func isGenericSavePlaceholder(title string) bool {
	switch strings.TrimSpace(title) {
	case "", "存档", "存檔", "Save", "SAVE", "セーブ":
		return true
	default:
		return false
	}
}

func (s *Session) isSlotLocked(slot uint32) bool {
	b, err := os.ReadFile(s.savePath(slot))
	if err != nil {
		return false
	}
	var sd saveData
	return json.Unmarshal(b, &sd) == nil && sd.Locked
}

func (s *Session) toggleSlotLock(slot uint32) bool {
	p := s.savePath(slot)
	b, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	var sd saveData
	if json.Unmarshal(b, &sd) != nil {
		return false
	}
	sd.Locked = !sd.Locked
	raw, err := json.MarshalIndent(sd, "", "  ")
	if err != nil {
		return false
	}
	return os.WriteFile(p, raw, 0o644) == nil
}

func (s *Session) deleteSlot(slot uint32) bool {
	if s.isSlotLocked(slot) {
		return false
	}
	return os.Remove(s.savePath(slot)) == nil
}

func (s *Session) quickSaveNext() error {
	for tries := 0; tries < quickSlotCount; tries++ {
		slot := uint32(normalSlotCount + ((s.qSaveCursor + tries) % quickSlotCount))
		if !s.isSlotLocked(slot) {
			s.qSaveCursor = (s.qSaveCursor + tries + 1) % quickSlotCount
			return s.Save(slot, "")
		}
	}
	return errors.New("nekosdk: all quick save slots locked")
}

func (s *Session) quickLoadLatest() (core.Step, error) {
	var bestSlot int = -1
	var bestMod time.Time
	for i := 0; i < quickSlotCount; i++ {
		slot := uint32(normalSlotCount + i)
		if fi, err := os.Stat(s.savePath(slot)); err == nil {
			if bestSlot < 0 || fi.ModTime().After(bestMod) {
				bestSlot = int(slot)
				bestMod = fi.ModTime()
			}
		}
	}
	if bestSlot < 0 {
		return s.step, errors.New("nekosdk: no quick save found")
	}
	return s.Load(uint32(bestSlot))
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
			prog := sd.Progress
			if prog == "" {
				prog = "通常進行"
			}
			out[i].Exists = true
			out[i].SavedAt = sd.SavedAt
			out[i].Title = prog
			out[i].Summary = sd.Summary
		}
	}
	return out
}

func (s *Session) globalVarsPath() string {
	if s.dir == "" {
		return ""
	}
	return filepath.Join(s.dir, "savedata", "nekosdk_global.json")
}

func (s *Session) loadGlobalVars() {
	p := s.globalVarsPath()
	if p == "" {
		return
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var m map[string]int32
	if json.Unmarshal(raw, &m) == nil && m != nil {
		s.globalVars = m
	}
}

func (s *Session) flushGlobalVars() {
	if !s.globalVarsDirty {
		return
	}
	p := s.globalVarsPath()
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	if raw, err := json.MarshalIndent(s.globalVars, "", "  "); err == nil {
		if os.WriteFile(p, raw, 0o644) == nil {
			s.globalVarsDirty = false
		}
	}
}

func (s *Session) Save(slot uint32, title string) error {
	if s.flowScript == "" && s.scrScript == "" {
		return errors.New("nekosdk: no active session to save")
	}
	dir := filepath.Join(s.dir, "savedata")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	s.flushReadSet()
	s.flushGlobalVars()
	summary := ""
	if !isGenericSavePlaceholder(title) {
		summary = strings.TrimSpace(title)
	}
	if summary == "" {
		if s.curSpeaker != "" {
			summary = s.curSpeaker + " " + s.curText
		} else {
			summary = s.curText
		}
		if strings.TrimSpace(summary) == "" {
			summary = filepath.Base(s.scrScript)
		}
	}
	var seSnap map[uint32]savedLoopAudio
	if len(s.activeSEState) > 0 {
		seSnap = make(map[uint32]savedLoopAudio, len(s.activeSEState))
		for k, v := range s.activeSEState {
			seSnap[k] = v
		}
	}
	var bgvSnap map[uint32]savedLoopAudio
	if len(s.activeBGVoiceState) > 0 {
		bgvSnap = make(map[uint32]savedLoopAudio, len(s.activeBGVoiceState))
		for k, v := range s.activeBGVoiceState {
			bgvSnap[k] = v
		}
	}
	var pendSnap map[int]spriteObj
	if s.pendingDirty && len(s.pendingSprites) > 0 {
		pendSnap = make(map[int]spriteObj, len(s.pendingSprites))
		for k, v := range s.pendingSprites {
			pendSnap[k] = v
		}
	}
	sd := saveData{
		SavedAt:        time.Now().Format("2006/01/02 15:04"),
		Progress:       s.currentProgressLabel(),
		RouteMode:      s.routeMode,
		Summary:        summary,
		FlowScript:     s.flowScript,
		FlowNodeID:     s.flowNodeID,
		ScrScript:      s.scrScript,
		ScrNodeID:      s.scrNodeID,
		CurScrNodeID:   s.curScrNodeID,
		LastChoice:     s.lastChoice,
		LocalVars:      s.localVars,
		GlobalVars:     s.globalVars,
		Sprites:        s.activeSprites,
		PendingSprites: pendSnap,
		PendingDirty:   s.pendingDirty,
		BgmRel:         s.bgmRel,
		BgmVol:         s.bgmVol,
		LastVoice:      s.lastVoice,
		LastVoiceRel:   s.lastVoiceRel,
		ActiveSE:       seSnap,
		ActiveBGVoice:  bgvSnap,
		Speaker:        s.curSpeaker,
		Text:           s.curText,
		MsgVisible:     s.msgVisible,
		Choices:        s.choices,
		ChoiceImg:      s.choiceImg,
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
	s.returnToCG = false
	s.flowScript = sd.FlowScript
	s.flowNodeID = sd.FlowNodeID
	s.scrScript = sd.ScrScript
	s.scrNodeID = sd.ScrNodeID
	s.curScrNodeID = sd.CurScrNodeID
	if !strings.Contains(normalizeNekoPath(sd.FlowScript), "flow01_") {
		s.routeMode = -1
	} else {
		s.routeMode = sd.RouteMode
	}
	s.lastChoice = sd.LastChoice
	if sd.LocalVars != nil {
		s.localVars = sd.LocalVars
	} else {
		s.localVars = make(map[string]int32)
	}
	for k, v := range sd.GlobalVars {
		if _, exists := s.globalVars[k]; !exists {
			s.globalVars[k] = v
		}
	}
	s.activeSprites = make(map[int]spriteObj, len(sd.Sprites))
	s.pendingSprites = make(map[int]spriteObj, len(sd.Sprites))
	s.clearAllEffects()
	for k, v := range sd.Sprites {
		s.activeSprites[k] = v
		s.pendingSprites[k] = v
	}
	if sd.PendingDirty && len(sd.PendingSprites) > 0 {
		s.pendingSprites = make(map[int]spriteObj, len(sd.PendingSprites))
		for k, v := range sd.PendingSprites {
			s.pendingSprites[k] = v
		}
		s.pendingDirty = true
	} else {
		s.pendingDirty = false
	}
	s.curSpeaker = sd.Speaker
	s.curText = sd.Text
	s.msgVisible = sd.MsgVisible
	s.hideMsgBox = false
	s.backlog = s.backlog[:0]
	if s.curText != "" || s.curSpeaker != "" {
		s.appendBacklog(s.curSpeaker, s.scrScript, s.curText)
	}
	s.choices = sd.Choices
	s.choiceImg = sd.ChoiceImg
	s.lastVoice = sd.LastVoice
	s.lastVoiceRel = sd.LastVoiceRel
	s.stopAudioAll()
	if sd.BgmRel != "" {
		bvol := sd.BgmVol
		if bvol <= 0 || bvol > 1.0 {
			bvol = 0.8
		}
		s.playBGM(sd.BgmRel, bvol, true)
	}
	for ch, st := range sd.ActiveSE {
		if st.Path != "" && st.Loop {
			s.activeSEChs[ch] = true
			s.activeSEState[ch] = st
			s.playSE(st.Path, st.Vol, true, ch)
		}
	}
	for ch, st := range sd.ActiveBGVoice {
		if st.Path != "" && st.Loop {
			s.activeBGVoiceChs[ch] = true
			s.activeBGVoiceState[ch] = st
			s.playBGVoice(st.Path, st.Vol, true, ch)
		}
	}
	if sd.LastVoiceRel != "" {
		s.playVoice(sd.LastVoiceRel, 1.0)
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
	var wms uint32
	if s.ui == uiNone && s.step == core.StepWait {
		wms = s.waitMs
	}
	return core.State{
		Bgm:                  s.bgm,
		PC:                   uint32(s.scrNodeID),
		Animating:            s.ui == uiNone && (s.hasActiveEffects() || s.step == core.StepWait),
		WaitMs:               wms,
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
		if s.skipMode != value {
			s.skipMode = value
			s.dirty = true
		}
	case optAutoMode:
		if s.autoMode != value {
			s.autoMode = value
			s.dirty = true
		}
	case optGpuCompositing:
		if s.gpuEnabled != value {
			s.gpuEnabled = value
			s.dirty = true
		}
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

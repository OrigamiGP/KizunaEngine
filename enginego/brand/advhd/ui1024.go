package advhd

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"kizuna/enginego/core"
)

// 1:1 native 1024x768 UI profile for AdvHD v1.3 titles (e.g. Toriko no Chigiri The Motion).

var title1024MainButtons = []titleBtnSpec{
	{key: "start", label: "開始", x: 768, y: 277, w: 235, h: 75, hoverBar: 19, hoverIcon: 25, normalIcon: 31},
	{key: "load", label: "読込", x: 768, y: 353, w: 235, h: 75, hoverBar: 20, hoverIcon: 26, normalIcon: 32},
	{key: "continue", label: "一時読込", x: 768, y: 428, w: 235, h: 75, hoverBar: 21, hoverIcon: 27, normalIcon: 33},
	{key: "config", label: "設定", x: 768, y: 503, w: 235, h: 75, hoverBar: 22, hoverIcon: 28, normalIcon: 34},
	{key: "museum", label: "おまけ", x: 768, y: 578, w: 235, h: 75, hoverBar: 23, hoverIcon: 29, normalIcon: 35},
	{key: "quit", label: "終了", x: 768, y: 653, w: 235, h: 75, hoverBar: 24, hoverIcon: 30, normalIcon: 36},
}

var title1024GalleryButtons = []titleBtnSpec{
	{key: "gallery_cg", label: "CG鑑賞", x: 520, y: 427, w: 248, h: 78, hoverBar: 1, hoverIcon: 5, normalIcon: 9},
	{key: "gallery_replay", label: "シーン回想", x: 520, y: 506, w: 248, h: 72, hoverBar: 2, hoverIcon: 6, normalIcon: 10},
	{key: "gallery_bgm", label: "音楽鑑賞", x: 520, y: 575, w: 248, h: 79, hoverBar: 3, hoverIcon: 7, normalIcon: 11},
	{key: "gallery_nms", label: "NMS", x: 520, y: 654, w: 248, h: 73, hoverBar: 4, hoverIcon: 8, normalIcon: 12},
	{key: "gallery_back", label: "戻る", x: 768, y: 578, w: 235, h: 75, hoverBar: 23, hoverIcon: 23, normalIcon: 23},
}

func (s *Session) activeTitleButtons1024() []titleBtnSpec {
	if s.titleSubmenu {
		return title1024GalleryButtons
	}
	return title1024MainButtons
}

func (s *Session) renderTitleScreen1024(dst *image.RGBA) {
	fillRGBA(dst, color.RGBA{0, 0, 0, 255})
	pa, err := s.assets.loadPNA("Sys_title.pna")
	if err != nil || pa == nil {
		s.addCenteredText("虜ノ契 The Motion", 512, 260, 44, 0xFFFFFFFF, 0xEB000000, 2, true)
		return
	}
	// Layer 63 is the full 1024x768 title illustration (skip layer 62 which is a gray mask).
	drawPNALayer(dst, pa, 63, 0, 0)

	if s.titleSubmenu {
		// Draw right-side main menu with おまけ (index 4) highlighted in active crimson (layer 23).
		for i, b := range title1024MainButtons {
			if i == 4 {
				drawPNALayer(dst, pa, b.hoverBar, 0, 0)
			} else {
				drawPNALayer(dst, pa, b.normalIcon, 0, 0)
			}
		}
		// Draw left-side 4 gallery submenu buttons.
		for i := 0; i < 4; i++ {
			b := title1024GalleryButtons[i]
			if i == s.titleHover {
				drawPNALayer(dst, pa, b.hoverIcon, 0, 0)
			} else {
				drawPNALayer(dst, pa, b.normalIcon, 0, 0)
			}
		}
		return
	}

	for i, b := range title1024MainButtons {
		if i == s.titleHover {
			drawPNALayer(dst, pa, b.hoverIcon, 0, 0)
		} else {
			drawPNALayer(dst, pa, b.normalIcon, 0, 0)
		}
	}
}

// --- 1024x768 Dialogue Box & Choices ---

type dlgToolBtn1024 struct {
	action string
	x, y   int
	w, h   int
	norm   int
	hover  int
	active int
}

const msw1024Y = 598

// Exact 1:1 Sys_Msw.pna (1024x170) 8-button bottom toolbar at y=598+137=735.
var dialogueToolbar1024 = []dlgToolBtn1024{
	{action: "skip", x: 71, y: msw1024Y + 137, w: 98, h: 26, norm: 11, hover: 1, active: 31},
	{action: "auto", x: 183, y: msw1024Y + 137, w: 98, h: 26, norm: 12, hover: 2, active: 32},
	{action: "backlog", x: 295, y: msw1024Y + 137, w: 98, h: 26, norm: 13, hover: 3, active: 33},
	{action: "qsave", x: 407, y: msw1024Y + 137, w: 98, h: 26, norm: 14, hover: 4, active: 34},
	{action: "qload", x: 519, y: msw1024Y + 137, w: 98, h: 26, norm: 15, hover: 5, active: 35},
	{action: "voice", x: 631, y: msw1024Y + 137, w: 98, h: 26, norm: 16, hover: 6, active: 36},
	{action: "config", x: 743, y: msw1024Y + 137, w: 98, h: 26, norm: 17, hover: 7, active: 37},
	{action: "hide", x: 855, y: msw1024Y + 137, w: 98, h: 26, norm: 18, hover: 8, active: 38},
}

func (s *Session) renderDialogueBox1024(dst *image.RGBA) {
	pa, err := s.assets.loadPNA("Sys_Msw.pna")
	if err == nil && pa != nil {
		// Layer 43 is the 1024x166 message frame background (skip guide layers 41 & 42).
		drawPNALayerAlpha(dst, pa, 43, 0, msw1024Y, s.msgOpacity)
		for i, tb := range dialogueToolbar1024 {
			isOn := (tb.action == "auto" && s.autoMode) || (tb.action == "skip" && s.skipMode)
			if isOn {
				drawPNALayer(dst, pa, tb.active, 0, msw1024Y)
			} else if i == s.toolbarHover {
				drawPNALayer(dst, pa, tb.hover, 0, msw1024Y)
			} else {
				drawPNALayer(dst, pa, tb.norm, 0, msw1024Y)
			}
		}
	} else {
		fillRectBlend(dst, 0, msw1024Y, s.screenW, 170, color.RGBA{12, 10, 16, 210})
	}

	if s.curSpeaker != "" {
		s.textRuns = append(s.textRuns, core.TextRun{
			Text:    s.curSpeaker,
			X:       24,
			Y:       msw1024Y + 60,
			Size:    24,
			Color:   0xFFFFE096,
			Outline: 0xEB000000,
			Shadow:  2,
			Width:   170,
			Bold:    true,
		})
	}
	lines := wrapLinesCJK(s.curText, 30)
	if len(lines) > 3 {
		lines = lines[:3]
	}
	for i, ln := range lines {
		s.textRuns = append(s.textRuns, core.TextRun{
			Text:    ln,
			X:       202,
			Y:       msw1024Y + 56 + int32(i*30),
			Size:    24,
			Color:   0xFFFFFFFF,
			Outline: 0xEB000000,
			Shadow:  2,
			Width:   790,
		})
	}
}

func (s *Session) choiceRect1024(idx, total int) (int, int, int, int) {
	const btnW, btnH, gap = 520, 44, 18
	totalH := total*btnH + (total-1)*gap
	startY := (s.screenH - totalH) / 2
	if startY < 100 {
		startY = 100
	}
	x := (s.screenW - btnW) / 2
	y := startY + idx*(btnH+gap)
	return x, y, btnW, btnH
}

func (s *Session) renderChoices1024(dst *image.RGBA) {
	fillRectBlend(dst, 0, 0, s.screenW, s.screenH, color.RGBA{0, 0, 0, 128})
	paBtn, _ := s.assets.loadPNA("Sys_Select.pna")
	n := len(s.choices)
	for i, ch := range s.choices {
		bx, by, bw, bh := s.choiceRect1024(i, n)
		hovered := i == s.choiceHover
		if paBtn != nil {
			lidx := 3 // normal dark pill
			if hovered {
				lidx = 2 // orange glow hover
			}
			drawPNALayer(dst, paBtn, lidx, bx, by)
		} else {
			c := color.RGBA{38, 34, 48, 225}
			if hovered {
				c = color.RGBA{112, 66, 36, 240}
			}
			fillRectBlend(dst, bx, by, bw, bh, c)
		}
		col := uint32(0xFFF5F5F5)
		if hovered {
			col = 0xFFFFF2C8
		}
		s.addCenteredText(ch.Text, s.screenW/2, by+28, 22, col, 0xEB000000, 2, hovered)
	}
}

// --- 1024x768 CG Gallery (SYS_GalleryCg.pna + SYS_GalleryTHCG.pna, 3 pages x 20 slots = 55 CGs) ---

var cg1024ThumbBase = [3]int{1, 23, 45}

func (s *Session) cg1024PageCount() int {
	p := (len(s.cgMetas) + 19) / 20
	if p < 1 {
		return 1
	}
	if p > 3 {
		return 3
	}
	return p
}

func (s *Session) renderGalleryCG1024(dst *image.RGBA) {
	s.bgMoviePath = ""
	fillRGBA(dst, color.RGBA{10, 8, 14, 255})
	gcg, _ := s.assets.loadPNA("SYS_GalleryCg.pna")
	thPna, _ := s.assets.loadPNA("SYS_GalleryTHCG.pna")

	totalPages := s.cg1024PageCount()
	if s.galleryPage < 0 {
		s.galleryPage = 0
	}
	if s.galleryPage >= totalPages {
		s.galleryPage = totalPages - 1
	}
	if gcg != nil {
		drawPNALayer(dst, gcg, 90, 0, 0) // Fullscreen BG + CG鑑賞 header
		drawPNALayer(dst, gcg, 1, 0, 0)  // Top-right 戻る (854, 21)
		// Bottom 3 page buttons: 一(428), 二(492), 三(556) at y=688
		for p := 0; p < totalPages; p++ {
			if p == s.galleryPage {
				drawPNALayer(dst, gcg, 19-p, 0, 0)
			} else {
				drawPNALayer(dst, gcg, 9-p, 0, 0)
			}
		}
	}

	for slot := 0; slot < 20; slot++ {
		gi := s.galleryPage*20 + slot
		if gi >= len(s.cgMetas) {
			break
		}
		col, row := slot%5, slot/5
		fx, fy := 22+col*200, 81+row*150
		if gcg != nil {
			if slot == s.uiHover {
				drawPNALayer(dst, gcg, 46+slot, 0, 0)
			} else {
				drawPNALayer(dst, gcg, 24+slot, 0, 0)
			}
		}
		drawn := false
		if thPna != nil && s.galleryPage < len(cg1024ThumbBase) {
			tIdx := cg1024ThumbBase[s.galleryPage] + slot
			if ci, meta, ok := thPna.decodeLayer(tIdx); ok && ci != nil {
				blitRGBA(dst, ci.img, ci.opaque, int(meta.X), int(meta.Y), 255)
				drawn = true
			}
		}
		if !drawn {
			if thumb := s.getOrBuildCGThumb(gi); thumb != nil {
				blitScaledRGBA(dst, thumb, fx+1, fy+1, 180, 135, 255)
			} else {
				fillRectBlend(dst, fx+1, fy+1, 180, 135, color.RGBA{26, 22, 34, 235})
				s.addCenteredText(s.cgMetas[gi].name, fx+94, fy+78, 18, 0xFFFFE096, 0xEB000000, 1, true)
			}
		}
	}
}

// --- 1024x768 Replay Gallery (SYS_GalleryReplay.pna + SYS_GalleryTHReplay.pna, 4 heroines / 5 pages / 36 replays) ---

type replay1024PageSpec struct {
	exePage    int // var[101] in replay_exe.ws2
	bgLayer    int // SYS_GalleryReplay.pna heroine background
	thBase     int // SYS_GalleryTHReplay.pna first thumbnail layer
	heroineIdx int
	heroine    string
	btnX       int // bottom page button x (y=688, 40x40)
	btnNorm    int
	btnAct     int
}

var replay1024Pages = []replay1024PageSpec{
	{exePage: 1, bgLayer: 112, thBase: 1, heroineIdx: 0, heroine: "里緒", btnX: 108, btnNorm: 60, btnAct: 70},
	{exePage: 2, bgLayer: 112, thBase: 12, heroineIdx: 0, heroine: "里緒", btnX: 156, btnNorm: 59, btnAct: 69},
	{exePage: 4, bgLayer: 111, thBase: 34, heroineIdx: 1, heroine: "未夢", btnX: 356, btnNorm: 43, btnAct: 53},
	{exePage: 7, bgLayer: 110, thBase: 67, heroineIdx: 2, heroine: "杏子", btnX: 605, btnNorm: 26, btnAct: 36},
	{exePage: 10, bgLayer: 109, thBase: 100, heroineIdx: 3, heroine: "エクストラ", btnX: 852, btnNorm: 9, btnAct: 19},
}

func (s *Session) replay1024IndexAt(page, slot int) int {
	if page < 0 || page >= len(replay1024Pages) || slot < 0 || slot >= 9 {
		return -1
	}
	wantPage := replay1024Pages[page].exePage
	wantSlot := slot + 1
	for i, r := range s.replays {
		if r.page == wantPage && r.slot == wantSlot {
			return i
		}
	}
	return -1
}

func (s *Session) renderGalleryReplay1024(dst *image.RGBA) {
	s.bgMoviePath = ""
	fillRGBA(dst, color.RGBA{10, 8, 14, 255})
	grep, _ := s.assets.loadPNA("SYS_GalleryReplay.pna")
	thRep, _ := s.assets.loadPNA("SYS_GalleryTHReplay.pna")

	if s.galleryPage < 0 {
		s.galleryPage = 0
	}
	if s.galleryPage >= len(replay1024Pages) {
		s.galleryPage = len(replay1024Pages) - 1
	}
	spec := replay1024Pages[s.galleryPage]

	if grep != nil {
		drawPNALayer(dst, grep, spec.bgLayer, 0, 0) // Heroine-specific background
		drawPNALayer(dst, grep, 1, 0, 0)            // Top-right 戻る (854, 21)
		for p, ps := range replay1024Pages {
			if p == s.galleryPage {
				drawPNALayer(dst, grep, ps.btnAct, 0, 0)
			} else {
				drawPNALayer(dst, grep, ps.btnNorm, 0, 0)
			}
		}
	}

	for slot := 0; slot < 9; slot++ {
		ri := s.replay1024IndexAt(s.galleryPage, slot)
		if ri < 0 {
			continue
		}
		col, row := slot%3, slot/3
		fx, fy := 22+col*200, 81+row*150
		if grep != nil {
			if slot == s.uiHover {
				drawPNALayer(dst, grep, 86+slot, 0, 0)
			} else {
				drawPNALayer(dst, grep, 75+slot, 0, 0)
			}
		}
		drawn := false
		if thRep != nil {
			if ci, meta, ok := thRep.decodeLayer(spec.thBase + slot); ok && ci != nil {
				blitRGBA(dst, ci.img, ci.opaque, int(meta.X), int(meta.Y), 255)
				drawn = true
			}
		}
		if !drawn {
			fillRectBlend(dst, fx+1, fy+1, 180, 135, color.RGBA{28, 22, 36, 235})
			s.addCenteredText(s.replays[ri].title, fx+94, fy+78, 18, 0xFFFFE096, 0xEB000000, 1, true)
		}
	}

	// Scene title / heroine indicator in the シーンタイトル box (28..568, 565..670)
	infoText := fmt.Sprintf("【%s】点击缩略图开始回想 · 点击底部角色框切换角色", spec.heroine)
	if s.uiHover >= 0 && s.uiHover < 9 {
		if ri := s.replay1024IndexAt(s.galleryPage, s.uiHover); ri >= 0 {
			infoText = fmt.Sprintf("【%s】%s", spec.heroine, s.replays[ri].title)
		}
	}
	s.textRuns = append(s.textRuns, core.TextRun{
		Text:    infoText,
		X:       44,
		Y:       636,
		Size:    20,
		Color:   0xFFFFF0D4,
		Outline: 0xEB000000,
		Shadow:  1,
		Width:   520,
	})
}

// --- 1024x768 BGM Gallery (SYS_GalleryBGM.pna, 20 tracks: OP, bgm01..18, ED) ---

var chigiriBGMFiles = [20]string{
	"OP.ogg",
	"bgm01.ogg", "bgm02.ogg", "bgm03.ogg", "bgm04.ogg", "bgm05.ogg",
	"bgm06.ogg", "bgm07.ogg", "bgm08.ogg", "bgm09.ogg", "bgm10.ogg",
	"bgm11.ogg", "bgm12.ogg", "bgm13.ogg", "bgm14.ogg", "bgm15.ogg",
	"bgm16.ogg", "bgm17.ogg", "bgm18.ogg",
	"ED.ogg",
}

func (s *Session) renderGalleryBGM1024(dst *image.RGBA) {
	s.bgMoviePath = ""
	fillRGBA(dst, color.RGBA{10, 8, 14, 255})
	gbgm, _ := s.assets.loadPNA("SYS_GalleryBGM.pna")
	if gbgm == nil {
		return
	}
	drawPNALayer(dst, gbgm, 77, 0, 0) // BG + 音楽鑑賞 header
	drawPNALayer(dst, gbgm, 1, 0, 0)  // Top-right 戻る (854, 21)
	for i := 0; i < 20; i++ {
		playing := strings.EqualFold(s.bgmFile, chigiriBGMFiles[i])
		if playing {
			drawPNALayer(dst, gbgm, 56+i, 0, 0)
		} else if i == s.uiHover {
			drawPNALayer(dst, gbgm, 34+i, 0, 0)
		} else {
			drawPNALayer(dst, gbgm, 12+i, 0, 0)
		}
	}
	// Bottom-center 音楽停止 at (456, 688, 112x40)
	if s.bgmFile != "" {
		drawPNALayer(dst, gbgm, 8, 0, 0)
	} else {
		drawPNALayer(dst, gbgm, 6, 0, 0)
	}
}

// --- 1024x768 All-in-One Config Screen (sys_config_P1.pna + sys_config_base.pna) ---

type cfg1024SliderSpec struct {
	y   int
	get func(*Session) float64
	set func(*Session, float64)
}

var cfg1024Sliders = []cfg1024SliderSpec{
	{y: 223, get: func(s *Session) float64 { return s.msgSpeed }, set: func(s *Session, v float64) { s.msgSpeed = v }},
	{y: 255, get: func(s *Session) float64 { return s.autoSpeed }, set: func(s *Session, v float64) { s.autoSpeed = v }},
	// テキストウィンドウ透明度: left=濃 (opaque 1.0), right=薄 (transparent 0.15)
	{y: 331, get: func(s *Session) float64 { return clamp01((1.0 - s.msgOpacity) / 0.85) }, set: func(s *Session, v float64) { s.msgOpacity = clamp01(1.0 - v*0.85) }},
	{y: 463, get: func(s *Session) float64 { return s.bgmVol }, set: func(s *Session, v float64) { s.bgmVol = v; s.applyAudioVolumes() }},
	{y: 495, get: func(s *Session) float64 { return s.voiceVol }, set: func(s *Session, v float64) { s.voiceVol = v; s.applyAudioVolumes() }},
	{y: 527, get: func(s *Session) float64 { return s.seVol }, set: func(s *Session, v float64) { s.seVol = v; s.applyAudioVolumes() }},
	{y: 559, get: func(s *Session) float64 { return s.masterVol }, set: func(s *Session, v float64) { s.masterVol = v; s.applyAudioVolumes() }},
}

func (s *Session) handleConfig1024SliderAt(px, py int) bool {
	if px < 530 || px > 880 {
		return false
	}
	for _, sl := range cfg1024Sliders {
		if py >= sl.y-12 && py <= sl.y+28 {
			v := clamp01(float64(px-550) / 308.0)
			sl.set(s, v)
			s.dirty = true
			return true
		}
	}
	return false
}

func (s *Session) renderConfig1024(dst *image.RGBA) {
	s.bgMoviePath = ""
	fillRGBA(dst, color.RGBA{10, 8, 14, 255})
	cp1, _ := s.assets.loadPNA("sys_config_P1.pna")
	cb, _ := s.assets.loadPNA("sys_config_base.pna")
	if cp1 != nil {
		drawPNALayer(dst, cp1, 125, 0, 0) // Full all-in-one config BG
		// SKIP判定 toggles at y=292: 既読のみ (12 active / 68 norm), 全て (13 active / 69 norm)
		if !s.skipAll {
			drawPNALayer(dst, cp1, 12, 0, 0)
			drawPNALayer(dst, cp1, 69, 0, 0)
		} else {
			drawPNALayer(dst, cp1, 68, 0, 0)
			drawPNALayer(dst, cp1, 13, 0, 0)
		}
		// すっぽんぽんシステム toggles at y=660: 通常 (24/80), 全裸 (25/81)
		if !s.castoffMode {
			drawPNALayer(dst, cp1, 24, 0, 0)
			drawPNALayer(dst, cp1, 81, 0, 0)
		} else {
			drawPNALayer(dst, cp1, 80, 0, 0)
			drawPNALayer(dst, cp1, 25, 0, 0)
		}
		// Message preview box (117 frame with live msgOpacity)
		drawPNALayerAlpha(dst, cp1, 117, 0, 0, s.msgOpacity)
	}
	if cb != nil {
		drawPNALayer(dst, cb, 6, 0, 0) // デフォルト (718, 62)
		drawPNALayer(dst, cb, 1, 0, 0) // 戻る (854, 62)
	}

	// Clean top-right navigation strip (y=18..54) above デフォルト/戻る
	if !s.uiReturnToTitle {
		fillRectBlend(dst, 410, 18, 120, 36, color.RGBA{72, 34, 46, 235})
		s.addCenteredText("保存 SAVE", 470, 43, 18, 0xFFFFF0D8, 0xEB000000, 1, true)
		fillRectBlend(dst, 542, 18, 120, 36, color.RGBA{52, 36, 72, 235})
		s.addCenteredText("読込 LOAD", 602, 43, 18, 0xFFFFF0D8, 0xEB000000, 1, true)
		fillRectBlend(dst, 674, 18, 120, 36, color.RGBA{58, 38, 42, 235})
		s.addCenteredText("标题 TITLE", 734, 43, 18, 0xFFFFF0D8, 0xEB000000, 1, true)
	}
	fillRectBlend(dst, 806, 18, 172, 36, color.RGBA{64, 48, 76, 235})
	s.addCenteredText("KizunaEngine 设置", 892, 43, 18, 0xFFFFF0D0, 0xEB000000, 1, true)

	// Draw 7 live interactive sliders (x=550..858, w=308)
	for _, sl := range cfg1024Sliders {
		val := clamp01(sl.get(s))
		fillW := int(math.Round(val * 308.0))
		if fillW > 0 {
			fillRectBlend(dst, 550, sl.y+5, fillW, 8, color.RGBA{204, 62, 92, 235})
		}
		kx := 550 + int(math.Round(val*290.0))
		if cp1 != nil {
			if ci, _, ok := cp1.decodeLayer(85); ok && ci != nil {
				blitRGBA(dst, ci.img, ci.opaque, kx, sl.y, 255)
			} else {
				fillRectBlend(dst, kx, sl.y, 18, 18, color.RGBA{245, 210, 225, 255})
			}
		} else {
			fillRectBlend(dst, kx, sl.y, 18, 18, color.RGBA{245, 210, 225, 255})
		}
		s.textRuns = append(s.textRuns, core.TextRun{
			Text:    fmt.Sprintf("%d%%", int(math.Round(val*100))),
			X:       872,
			Y:       int32(sl.y + 16),
			Size:    16,
			Color:   0xFFFFE096,
			Outline: 0xEB000000,
			Shadow:  1,
		})
	}
	s.textRuns = append(s.textRuns, core.TextRun{
		Text:    "预览文本 · 拖动滑条调节",
		X:       580,
		Y:       395,
		Size:    18,
		Color:   0xFFFFFFFF,
		Outline: 0xEB000000,
		Shadow:  1,
	})
}

// --- 1024x768 Save / Load Screen (sys_config_P4.pna + sys_config_base.pna, 2x5 cards x 10 pages) ---

func save1024SlotRect(i int) (int, int, int, int) {
	col, row := i/5, i%5
	return 24 + col*488, 112 + row*112, 488, 112
}

func (s *Session) renderConfigSaveLoad1024(dst *image.RGBA) {
	s.bgMoviePath = ""
	fillRGBA(dst, color.RGBA{10, 8, 14, 255})
	cp4, _ := s.assets.loadPNA("sys_config_P4.pna")
	cb, _ := s.assets.loadPNA("sys_config_base.pna")
	if cp4 != nil {
		if s.uiMode == uiSave {
			drawPNALayer(dst, cp4, 95, 0, 0) // 保存 BG
		} else {
			drawPNALayer(dst, cp4, 96, 0, 0) // 読込 BG
		}
		// 10 page buttons: 一..十 at x=284+p*48, y=680 (norm=66-p, active=92-p)
		for p := 0; p < 10; p++ {
			if p == s.savePage {
				drawPNALayer(dst, cp4, 92-p, 0, 0)
			} else {
				drawPNALayer(dst, cp4, 66-p, 0, 0)
			}
		}
	}
	if cb != nil {
		drawPNALayer(dst, cb, 1, 0, 0) // 戻る (854, 62)
		if s.uiMode == uiSave {
			drawPNALayer(dst, cb, 21, 0, 0) // 読込へ (702, 62)
		} else if !s.uiReturnToTitle {
			drawPNALayer(dst, cb, 16, 0, 0) // 保存へ (702, 62)
		}
	}

	slots := s.Slots()
	start := s.savePage * 10
	for i := 0; i < 10; i++ {
		idx := start + i
		if idx >= len(slots) {
			break
		}
		x, y, w, h := save1024SlotRect(i)
		if cp4 != nil {
			if i == s.uiHover {
				if s.uiMode == uiSave {
					drawPNALayer(dst, cp4, 18+i, 0, 0)
				} else {
					drawPNALayer(dst, cp4, 30+i, 0, 0)
				}
			} else {
				drawPNALayer(dst, cp4, 6+i, 0, 0)
			}
		} else {
			fillRectBlend(dst, x+4, y+4, w-8, h-8, color.RGBA{34, 30, 46, 230})
		}

		sl := slots[idx]
		header := fmt.Sprintf("NO.%02d", idx+1)
		if sl.Exists {
			dateStr := sl.SavedAt
			if len(dateStr) > 16 {
				dateStr = dateStr[5:16]
			}
			header = fmt.Sprintf("NO.%02d   %s   %s", idx+1, sl.Title, dateStr)
			s.textRuns = append(s.textRuns, core.TextRun{
				Text: header, X: int32(x + 24), Y: int32(y + 34), Size: 18, Color: 0xFFFFE096, Outline: 0xEB000000, Shadow: 1, Bold: true, Width: 440,
			})
			lines := wrapLinesCJK(sl.Summary, 22)
			if len(lines) > 2 {
				lines = lines[:2]
			}
			for li, ln := range lines {
				s.textRuns = append(s.textRuns, core.TextRun{
					Text: ln, X: int32(x + 24), Y: int32(y + 64 + li*26), Size: 18, Color: 0xFFFFFFFF, Outline: 0xEB000000, Shadow: 1, Width: 440,
				})
			}
		} else {
			s.textRuns = append(s.textRuns, core.TextRun{
				Text: header, X: int32(x + 24), Y: int32(y + 34), Size: 18, Color: 0xFFFFE096, Outline: 0xEB000000, Shadow: 1, Bold: true,
			})
			s.addCenteredText("NO DATA", x+w/2, y+68, 18, 0x99CFC8D8, 0xEB000000, 1, false)
		}
	}
}

// --- 1024x768 Pointer Hover & Click Dispatch ---

func (s *Session) updateUIHover1024(px, py int, playHover bool) {
	hov := -1
	switch s.uiMode {
	case uiGalleryCG:
		for slot := 0; slot < 20; slot++ {
			col, row := slot%5, slot/5
			fx, fy := 22+col*200, 81+row*150
			if px >= fx && px < fx+188 && py >= fy && py < fy+145 {
				hov = slot
				break
			}
		}
	case uiGalleryReplay:
		for slot := 0; slot < 9; slot++ {
			col, row := slot%3, slot/3
			fx, fy := 22+col*200, 81+row*150
			if px >= fx && px < fx+188 && py >= fy && py < fy+145 {
				hov = slot
				break
			}
		}
	case uiGalleryBGM:
		for i := 0; i < 20; i++ {
			col, row := i/10, i%10
			x, y := 46+col*496, 86+row*60
			if px >= x && px < x+436 && py >= y && py < y+44 {
				hov = i
				break
			}
		}
	case uiSave, uiLoad:
		for i := 0; i < 10; i++ {
			x, y, w, h := save1024SlotRect(i)
			if px >= x && px < x+w && py >= y && py < y+h {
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

func (s *Session) handleUIClick1024(px, py int) (core.Step, error) {
	// 1. Fullscreen CG viewer
	if s.uiMode == uiGalleryCGView {
		if s.galleryGroupIdx >= 0 && s.galleryGroupIdx < len(s.cgMetas) {
			g := s.cgMetas[s.galleryGroupIdx]
			if s.galleryVarIdx+1 < len(g.variants) {
				s.galleryVarIdx++
				s.playUIOkSE()
			} else {
				s.uiMode = uiGalleryCG
				s.playUICancelSE()
			}
			s.syncGalleryCGMovie()
			s.dirty = true
		}
		return s.step, nil
	}

	// 2. Gallery Screens (CG / Replay / BGM)
	if s.uiMode == uiGalleryCG || s.uiMode == uiGalleryReplay || s.uiMode == uiGalleryBGM {
		// Top-right 戻る at (854, 21, 124x37)
		if px >= 845 && px <= 990 && py >= 12 && py <= 66 {
			s.playUICancelSE()
			s.closeUI()
			return s.step, nil
		}
		switch s.uiMode {
		case uiGalleryCG:
			// Bottom 3 page buttons at x=428, 492, 556, y=688 (40x40)
			if py >= 680 && py <= 740 {
				totalPages := s.cg1024PageCount()
				for p := 0; p < totalPages; p++ {
					bx := 428 + p*64
					if px >= bx-6 && px < bx+46 {
						s.galleryPage = p
						s.dirty = true
						return s.step, nil
					}
				}
			}
			// 5x4 CG thumbnails
			for slot := 0; slot < 20; slot++ {
				col, row := slot%5, slot/5
				fx, fy := 22+col*200, 81+row*150
				if px >= fx && px < fx+188 && py >= fy && py < fy+145 {
					gi := s.galleryPage*20 + slot
					if gi < len(s.cgMetas) {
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
			// Bottom page buttons & heroine boxes (y=678..748)
			if py >= 678 && py <= 748 {
				for p, ps := range replay1024Pages {
					if px >= ps.btnX-4 && px < ps.btnX+44 {
						s.galleryPage = p
						s.dirty = true
						return s.step, nil
					}
				}
				// Tapping anywhere in a heroine's bottom bar switches to her page
				if px >= 16 && px < 256 {
					s.galleryPage = 0
					s.dirty = true
					return s.step, nil
				}
				if px >= 264 && px < 508 {
					s.galleryPage = 2
					s.dirty = true
					return s.step, nil
				}
				if px >= 514 && px < 756 {
					s.galleryPage = 3
					s.dirty = true
					return s.step, nil
				}
				if px >= 764 && px < 1008 {
					s.galleryPage = 4
					s.dirty = true
					return s.step, nil
				}
			}
			// 3x3 Replay thumbnails
			for slot := 0; slot < 9; slot++ {
				col, row := slot%3, slot/3
				fx, fy := 22+col*200, 81+row*150
				if px >= fx && px < fx+188 && py >= fy && py < fy+145 {
					ri := s.replay1024IndexAt(s.galleryPage, slot)
					if ri >= 0 {
						return s.startReplay(ri)
					}
					return s.step, nil
				}
			}
		case uiGalleryBGM:
			for i := 0; i < 20; i++ {
				col, row := i/10, i%10
				x, y := 46+col*496, 86+row*60
				if px >= x && px < x+436 && py >= y && py < y+44 {
					s.playBGM(chigiriBGMFiles[i])
					s.dirty = true
					return s.step, nil
				}
			}
			if px >= 448 && px <= 576 && py >= 680 && py <= 736 {
				s.stopBGM("*")
				s.dirty = true
				return s.step, nil
			}
		}
		return s.step, nil
	}

	// 3. Config Screen (All-in-One sys_config_P1.pna)
	if s.uiMode == uiConfigSystem || s.uiMode == uiConfigText || s.uiMode == uiConfigSound {
		// Top strip (y=14..56): SAVE / LOAD / TITLE / KizunaEngine Settings
		if py >= 14 && py <= 56 {
			if !s.uiReturnToTitle {
				if px >= 410 && px <= 530 {
					s.saveConfig()
					s.uiMode = uiSave
					s.dirty = true
					return s.step, nil
				}
				if px >= 542 && px <= 662 {
					s.saveConfig()
					s.uiMode = uiLoad
					s.dirty = true
					return s.step, nil
				}
				if px >= 674 && px <= 794 {
					s.saveConfig()
					s.enterTitle()
					return s.step, nil
				}
			}
			if px >= 806 && px <= 984 {
				s.saveConfig()
				s.requestHost("settings")
				return s.step, nil
			}
		}
		// Top-right デフォルト(718, 62) & 戻る(854, 62)
		if py >= 56 && py <= 104 {
			if px >= 712 && px <= 846 {
				s.masterVol = 1.0
				s.bgmVol = 0.85
				s.seVol = 0.90
				s.voiceVol = 0.95
				s.msgSpeed = 0.85
				s.msgOpacity = 0.92
				s.autoSpeed = 0.50
				s.skipAll = true
				s.castoffMode = false
				s.applyAudioVolumes()
				s.saveConfig()
				s.dirty = true
				return s.step, nil
			}
			if px >= 848 && px <= 988 {
				s.closeUI()
				return s.step, nil
			}
		}
		// 7 live sliders
		if s.handleConfig1024SliderAt(px, py) {
			return s.step, nil
		}
		// SKIP判定 (y=286..322): 既読のみ (548..700), 全て (708..860)
		if py >= 286 && py <= 322 {
			if px >= 548 && px <= 700 {
				s.skipAll = false
				s.dirty = true
				return s.step, nil
			}
			if px >= 708 && px <= 860 {
				s.skipAll = true
				s.dirty = true
				return s.step, nil
			}
		}
		// すっぽんぽんシステム (y=652..690): 通常 (548..700), 全裸 (708..860)
		if py >= 652 && py <= 690 {
			if px >= 548 && px <= 700 {
				s.castoffMode = false
				s.dirty = true
				return s.step, nil
			}
			if px >= 708 && px <= 860 {
				s.castoffMode = true
				s.dirty = true
				return s.step, nil
			}
		}
		return s.step, nil
	}

	// 4. Save / Load Screen (sys_config_P4.pna)
	if s.uiMode == uiSave || s.uiMode == uiLoad {
		if py >= 56 && py <= 104 {
			if px >= 848 && px <= 988 {
				s.closeUI()
				return s.step, nil
			}
			if px >= 696 && px <= 832 {
				if s.uiMode == uiSave {
					s.uiMode = uiLoad
					s.dirty = true
				} else if !s.uiReturnToTitle {
					s.uiMode = uiSave
					s.dirty = true
				}
				return s.step, nil
			}
		}
		// 10 page buttons at x=284+p*48, y=680
		if py >= 674 && py <= 730 {
			for p := 0; p < 10; p++ {
				bx := 284 + p*48
				if px >= bx-4 && px < bx+44 {
					s.savePage = p
					s.dirty = true
					return s.step, nil
				}
			}
		}
		// 2x5 slot cards
		for i := 0; i < 10; i++ {
			x, y, w, h := save1024SlotRect(i)
			if px >= x && px < x+w && py >= y && py < y+h {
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

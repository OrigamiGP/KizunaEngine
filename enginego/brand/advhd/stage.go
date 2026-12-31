package advhd

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unsafe"

	"kizuna/enginego/core"
)

const (
	screenWidth  = 1280
	screenHeight = 720
)

// ComposeWritesBGRA declares that Compose writes RGBA8888 directly for Flutter,
// preventing capi.go from swapping R and B channels (which would turn skin tones blue).
func (s *Session) ComposeWritesBGRA() bool { return true }

func (s *Session) animating() bool {
	if s.transActive || s.shakeActive || s.waitTimerMs > 0 {
		return true
	}
	for _, L := range s.layers {
		if len(L.Anims) > 0 {
			return true
		}
	}
	return false
}

func (s *Session) clearAnimations() {
	s.transActive = false
	s.transBlocking = false
	s.shakeActive = false
	s.waitTimerMs = 0
	for _, L := range s.layers {
		L.Anims = nil
	}
}

func evalEase(kind int, p float64) float64 {
	if p <= 0 {
		return 0
	}
	if p >= 1 {
		return 1
	}
	switch kind {
	case 1: // Sine ease-in
		return 1.0 - math.Cos(p*math.Pi*0.5)
	case 2: // Sine ease-out
		return math.Sin(p * math.Pi * 0.5)
	case 3: // Sine ease-in-out
		return (1.0 - math.Cos(p*math.Pi)) * 0.5
	default:
		return p
	}
}

func (s *Session) advanceAnimations() {
	now := time.Now()
	if s.lastAnimTick.IsZero() {
		s.lastAnimTick = now
		return
	}
	dtMs := float64(now.Sub(s.lastAnimTick).Microseconds()) / 1000.0
	s.lastAnimTick = now
	if dtMs <= 0 {
		return
	}
	// Clamp single tick to 100ms to prevent huge jumps after returning from background.
	if dtMs > 100 {
		dtMs = 100
	}

	changed := false
	if s.waitTimerMs > 0 {
		s.waitTimerMs -= dtMs
		if s.waitTimerMs <= 0 {
			s.waitTimerMs = 0
			if s.step == core.StepWait && !s.transActive {
				s.step = core.StepContinue
			}
		}
		changed = true
	}
	if s.transActive {
		if s.transDurMs <= 0 {
			s.transProg = 1
		} else {
			s.transProg += dtMs / s.transDurMs
		}
		if s.transProg >= 1 {
			s.transProg = 1
			s.transActive = false
			s.transBlocking = false
			if s.step == core.StepWait && s.waitTimerMs <= 0 {
				s.step = core.StepContinue
			}
		}
		changed = true
	}
	if s.shakeActive {
		s.shakeElapsedMs += dtMs
		if s.shakeElapsedMs >= s.shakeDurMs {
			s.shakeActive = false
		}
		changed = true
	}

	var autoDelete []string
	for key, L := range s.layers {
		if len(L.Anims) == 0 {
			continue
		}
		changed = true
		kept := L.Anims[:0]
		for i := range L.Anims {
			a := &L.Anims[i]
			allDone := true
			for j := range a.channels {
				ch := &a.channels[j]
				if ch.done {
					continue
				}
				ch.elapsed += dtMs
				if ch.elapsed < ch.delayMs {
					allDone = false
					continue
				}
				activeMs := ch.elapsed - ch.delayMs
				p := 1.0
				if ch.durMs > 1e-6 {
					p = activeMs / ch.durMs
				}
				if p >= 1.0 {
					p = 1.0
				}
				t := evalEase(ch.easing, p)
				dt := t - ch.lastT
				ch.lastT = t
				switch ch.prop {
				case 0: // RGBA / alpha
					for k := 0; k < 4; k++ {
						L.RGBA[k] = clamp01(L.RGBA[k] + ch.delta[k]*dt)
					}
					L.Alpha = L.RGBA[3]
				case 1: // Position delta
					L.X += ch.delta[0] * dt
					L.Y += ch.delta[1] * dt
				case 2: // Scale delta
					L.SX += ch.delta[0] * dt
					L.SY += ch.delta[1] * dt
				}
				if p >= 1.0 {
					if ch.rep < 0 {
						ch.elapsed = ch.delayMs
						ch.lastT = 0
						allDone = false
					} else if ch.rep > 0 {
						ch.rep--
						ch.elapsed = ch.delayMs
						ch.lastT = 0
						allDone = false
					} else {
						ch.done = true
					}
				} else {
					allDone = false
				}
			}
			if allDone {
				if a.autoDel {
					autoDelete = append(autoDelete, key)
				}
			} else {
				kept = append(kept, *a)
			}
		}
		L.Anims = kept
	}
	for _, key := range autoDelete {
		delete(s.layers, key)
	}
	if changed {
		s.dirty = true
	}
}

func (s *Session) capturePrevScene() {
	if s.prevScene == nil {
		s.prevScene = image.NewRGBA(image.Rect(0, 0, screenWidth, screenHeight))
	}
	s.renderSceneOnly(s.prevScene)
}

func (s *Session) orderedLayerKeys() []string {
	if len(s.layerOrder) > 0 {
		seen := make(map[string]bool, len(s.layerOrder))
		out := make([]string, 0, len(s.layers))
		for _, k := range s.layerOrder {
			if _, ok := s.layers[k]; ok {
				out = append(out, k)
				seen[k] = true
			}
		}
		var extra []string
		for k := range s.layers {
			if !seen[k] {
				extra = append(extra, k)
			}
		}
		sort.Strings(extra)
		return append(out, extra...)
	}
	keys := make([]string, 0, len(s.layers))
	for k := range s.layers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (s *Session) renderSceneOnly(dst *image.RGBA) {
	if s.bgMoviePath != "" {
		// Looping MEV event CGs are fullscreen 1280x720 dynamic CGs rendered by
		// Flutter's hardware BgMovieLayer underneath; keep the scene transparent
		// so residual static layers cannot occlude the video, while dialogue/UI
		// still composite cleanly on top.
		clear(dst.Pix)
		return
	}
	fillRGBA(dst, color.RGBA{0, 0, 0, 255})

	var shakeX, shakeY int
	if s.shakeActive && s.shakeDurMs > 0 {
		decay := 1.0 - s.shakeElapsedMs/s.shakeDurMs
		if decay < 0 {
			decay = 0
		}
		phase := s.shakeElapsedMs * 0.09
		shakeX = int(math.Round(math.Sin(phase) * s.shakeAmpX * decay))
		shakeY = int(math.Round(math.Cos(phase*1.3) * s.shakeAmpY * decay))
	}

	for _, key := range s.orderedLayerKeys() {
		L := s.layers[key]
		if !L.Visible || L.Alpha <= 0.001 || L.Image == "" {
			continue
		}
		alpha := uint8(math.Round(clamp01(L.Alpha) * 255.0))
		dx := int(math.Round(L.X)) + shakeX
		dy := int(math.Round(L.Y)) + shakeY
		sx, sy := L.SX, L.SY
		if sx <= 0 {
			sx = 1
		}
		if sy <= 0 {
			sy = 1
		}
		if strings.HasSuffix(strings.ToLower(L.Image), ".pna") {
			pa, err := s.assets.loadPNA(L.Image)
			if err != nil || pa == nil {
				continue
			}
			frames := resolveLayerFrames(L, pa)
			// Draw back-to-front: higher PNA index is backmost, index 0 is frontmost.
			sort.Slice(frames, func(i, j int) bool { return frames[i] > frames[j] })
			for _, fidx := range frames {
				ci, meta, ok := pa.decodeLayer(int(fidx))
				if !ok || ci == nil {
					continue
				}
				la := uint8(math.Round(float64(alpha) * meta.Opacity))
				if la == 0 {
					continue
				}
				px := dx + int(math.Round(float64(meta.X)*sx))
				py := dy + int(math.Round(float64(meta.Y)*sy))
				if math.Abs(sx-1.0) < 0.001 && math.Abs(sy-1.0) < 0.001 {
					blitRGBA(dst, ci.img, ci.opaque, px, py, la)
				} else {
					dw := int(math.Round(float64(ci.img.Bounds().Dx()) * sx))
					dh := int(math.Round(float64(ci.img.Bounds().Dy()) * sy))
					blitScaledRGBA(dst, ci.img, px, py, dw, dh, la)
				}
			}
		} else {
			ci, err := s.assets.loadPNG(L.Image)
			if err != nil || ci == nil {
				continue
			}
			if math.Abs(sx-1.0) < 0.001 && math.Abs(sy-1.0) < 0.001 {
				blitRGBA(dst, ci.img, ci.opaque, dx, dy, alpha)
			} else {
				dw := int(math.Round(float64(ci.img.Bounds().Dx()) * sx))
				dh := int(math.Round(float64(ci.img.Bounds().Dy()) * sy))
				blitScaledRGBA(dst, ci.img, dx, dy, dw, dh, alpha)
			}
		}
	}
}

func resolveLayerFrames(L *layerState, pa *pnaAsset) []uint16 {
	if len(L.Frames) == 0 {
		// Default: draw all non-empty non-mask layers.
		out := make([]uint16, 0, len(pa.Layers))
		for _, m := range pa.Layers {
			if m.DataLen > 0 && m.Kind == 0 {
				out = append(out, uint16(m.Index))
			}
		}
		return out
	}
	frames := append([]uint16(nil), L.Frames...)
	if len(L.FrameEnabled) > 0 {
		bodySelected := false
		bodyOK := false
		for _, f := range frames {
			if en, ok := L.FrameEnabled[f]; ok {
				bodySelected = true
				if en {
					bodyOK = true
				}
			}
		}
		if bodySelected && !bodyOK {
			kept := frames[:0]
			for _, f := range frames {
				if _, ok := L.FrameEnabled[f]; !ok {
					kept = append(kept, f)
				}
			}
			frames = kept
			var best uint16
			have := false
			for k, en := range L.FrameEnabled {
				if en && (!have || k < best) {
					best = k
					have = true
				}
			}
			if have {
				frames = append(frames, best)
			}
		}
	}
	return frames
}

func (s *Session) Compose(dst unsafe.Pointer, n int) (bool, error) {
	if s.animating() {
		s.advanceAnimations()
	}
	if !s.dirty {
		return false, nil
	}
	need := screenWidth * screenHeight * 4
	if dst == nil || n < need {
		return false, fmt.Errorf("advhd: compose buffer too small (%d < %d)", n, need)
	}
	s.textRuns = s.textRuns[:0]

	switch {
	case s.galleryMode != galleryNone:
		s.renderGalleryOverlay(s.frame)
	case s.saveOverlay != saveOverlayNone:
		s.renderSaveOverlay(s.frame)
	case s.inTitle:
		s.renderTitleScreen(s.frame)
	default:
		if s.transActive && s.prevScene != nil {
			if s.sceneBuf == nil {
				s.sceneBuf = image.NewRGBA(image.Rect(0, 0, screenWidth, screenHeight))
			}
			s.renderSceneOnly(s.sceneBuf)
			blendFrames(s.frame, s.prevScene, s.sceneBuf, s.transProg)
		} else {
			s.renderSceneOnly(s.frame)
		}
		if s.step == core.StepAwaitChoice && len(s.choices) > 0 {
			s.renderChoices(s.frame)
		} else if s.msgVisible && !s.hideMsgBox && s.showMessageFrame {
			s.renderDialogueBox(s.frame)
		}
	}

	out := unsafe.Slice((*byte)(dst), need)
	copy(out, s.frame.Pix[:need])
	s.dirty = false
	return true, nil
}

// --- Native UI Renderers (1:1 Original PNA Atlases, Skipping Green #00FF00 Hitbox Masks) ---

type titleBtnSpec struct {
	key        string
	label      string
	x, y, w, h int
	hoverBar   int
	hoverIcon  int
	normalIcon int
}

var mainTitleButtons = []titleBtnSpec{
	{key: "start", label: "开始游戏", x: 272, y: 655, w: 126, h: 65, hoverBar: 49, hoverIcon: 50, normalIcon: 51},
	{key: "load", label: "读取进度", x: 398, y: 655, w: 126, h: 65, hoverBar: 55, hoverIcon: 56, normalIcon: 57},
	{key: "continue", label: "继续游戏", x: 524, y: 655, w: 126, h: 65, hoverBar: 61, hoverIcon: 62, normalIcon: 63},
	{key: "config", label: "环境设定", x: 650, y: 655, w: 126, h: 65, hoverBar: 67, hoverIcon: 68, normalIcon: 69},
	{key: "museum", label: "鉴赏模式", x: 776, y: 655, w: 126, h: 65, hoverBar: 73, hoverIcon: 74, normalIcon: 75},
	{key: "quit", label: "结束游戏", x: 902, y: 655, w: 126, h: 65, hoverBar: 79, hoverIcon: 80, normalIcon: 81},
}

func (s *Session) renderTitleScreen(dst *image.RGBA) {
	fillRGBA(dst, color.RGBA{0, 0, 0, 255})
	pa, err := s.assets.loadPNA("SYS_Title.pna")
	if err != nil || pa == nil {
		// Fallback text title if SYS_Title.pna unavailable (e.g. synthetic test).
		s.addCenteredText("虜ノ絆", 640, 260, 48, 0xFFFFFFFF, 0xEB000000, 2, true)
		for i, b := range mainTitleButtons {
			col := uint32(0xFFE0E0E0)
			if i == s.titleHover {
				col = 0xFFFFE082
			}
			s.addCenteredText(b.label, b.x+b.w/2, b.y+42, 24, col, 0xEB000000, 2, i == s.titleHover)
		}
		return
	}

	drawIdx := func(idx int) {
		ci, meta, ok := pa.decodeLayer(idx)
		if !ok || ci == nil || isGreenMask(ci.img) {
			return
		}
		a := uint8(math.Round(meta.Opacity * 255.0))
		if a == 0 {
			return
		}
		blitRGBA(dst, ci.img, ci.opaque, int(meta.X), int(meta.Y), a)
	}

	// Background (85), Logo (5), Brand & Copyright (1, 2).
	drawIdx(85)
	drawIdx(5)
	drawIdx(1)
	drawIdx(2)

	// Draw subtle dark bottom bar under buttons (49..79 hover bar if hovered, else translucent bar).
	if s.titleHover >= 0 && s.titleHover < len(mainTitleButtons) {
		drawIdx(mainTitleButtons[s.titleHover].hoverBar)
	} else {
		fillRectBlend(dst, 272, 655, 756, 65, color.RGBA{12, 10, 14, 175})
	}
	for i, b := range mainTitleButtons {
		if i == s.titleHover {
			drawIdx(b.hoverIcon)
		} else {
			drawIdx(b.normalIcon)
		}
	}
}

type dlgToolBtn struct {
	action string
	x, y   int
	w, h   int
	norm   int
	hover  int
}

// Bottom toolbar icons in Sys_Msw.pna (anchored at y = 560 + 130 = 690).
var dialogueToolbar = []dlgToolBtn{
	{action: "qsave", x: 822, y: 690, w: 26, h: 26, norm: 34, hover: 33},
	{action: "qload", x: 858, y: 690, w: 26, h: 26, norm: 39, hover: 38},
	{action: "save", x: 894, y: 690, w: 26, h: 26, norm: 44, hover: 43},
	{action: "load", x: 930, y: 690, w: 26, h: 26, norm: 49, hover: 48},
	{action: "auto", x: 979, y: 690, w: 26, h: 26, norm: 54, hover: 53},
	{action: "skip", x: 1015, y: 690, w: 26, h: 26, norm: 64, hover: 63},
	{action: "backlog", x: 1051, y: 690, w: 26, h: 26, norm: 69, hover: 68},
	{action: "voice", x: 1087, y: 690, w: 26, h: 26, norm: 74, hover: 73},
	{action: "hide", x: 1123, y: 690, w: 26, h: 26, norm: 79, hover: 78},
	{action: "settings", x: 1159, y: 690, w: 26, h: 26, norm: 84, hover: 83},
	{action: "title", x: 1231, y: 690, w: 26, h: 26, norm: 94, hover: 93},
}

func (s *Session) renderDialogueBox(dst *image.RGBA) {
	const mswY = 560
	pa, err := s.assets.loadPNA("Sys_Msw.pna")
	if err == nil && pa != nil {
		drawMsw := func(idx int) {
			ci, meta, ok := pa.decodeLayer(idx)
			if !ok || ci == nil || isGreenMask(ci.img) {
				return
			}
			a := uint8(math.Round(meta.Opacity * 255.0))
			if a == 0 {
				return
			}
			blitRGBA(dst, ci.img, ci.opaque, int(meta.X), mswY+int(meta.Y), a)
		}
		drawMsw(99)
		drawMsw(97)
		if s.autoMode {
			drawMsw(3)
		}
		if s.skipMode {
			drawMsw(4)
		}
		for i, tb := range dialogueToolbar {
			if i == s.toolbarHover {
				drawMsw(tb.hover)
			} else {
				drawMsw(tb.norm)
			}
		}
	} else {
		fillRectBlend(dst, 0, mswY, screenWidth, 160, color.RGBA{12, 10, 16, 210})
	}

	// KizunaVN.ttf TextRuns (verified via offline preview: zero overlap with y=690 toolbar).
	if s.curSpeaker != "" {
		s.textRuns = append(s.textRuns, core.TextRun{
			Text:    "【" + s.curSpeaker + "】",
			X:       108,
			Y:       mswY + 32,
			Size:    26,
			Color:   0xFFFFE096,
			Outline: 0xEB000000,
			Shadow:  2,
			Width:   1060,
			Bold:    true,
		})
	}
	lines := wrapLinesCJK(s.curText, 36)
	if len(lines) > 3 {
		lines = lines[:3]
	}
	for i, ln := range lines {
		s.textRuns = append(s.textRuns, core.TextRun{
			Text:    ln,
			X:       112,
			Y:       mswY + 64 + int32(i*31),
			Size:    27,
			Color:   0xFFFFFFFF,
			Outline: 0xEB000000,
			Shadow:  2,
			Width:   1060,
		})
	}
}

func (s *Session) choiceRect(idx, total int) (int, int, int, int) {
	const btnW, btnH, gap = 1130, 70, 26
	totalH := total*btnH + (total-1)*gap
	startY := (screenHeight - totalH) / 2
	if startY < 100 {
		startY = 100
	}
	x := (screenWidth - btnW) / 2
	y := startY + idx*(btnH+gap)
	return x, y, btnW, btnH
}

func (s *Session) renderChoices(dst *image.RGBA) {
	if paBg, err := s.assets.loadPNA("SYS_SelectBack.pna"); err == nil && paBg != nil {
		if ci, meta, ok := paBg.decodeLayer(0); ok && ci != nil && !isGreenMask(ci.img) {
			blitRGBA(dst, ci.img, ci.opaque, int(meta.X), int(meta.Y), 230)
		}
	} else {
		fillRectBlend(dst, 0, 0, screenWidth, screenHeight, color.RGBA{0, 0, 0, 140})
	}

	paBtn, _ := s.assets.loadPNA("SYS_Select.pna")
	n := len(s.choices)
	for i, ch := range s.choices {
		bx, by, bw, bh := s.choiceRect(i, n)
		hovered := i == s.choiceHover
		if paBtn != nil {
			lidx := 0
			if hovered {
				lidx = 1
			}
			if ci, _, ok := paBtn.decodeLayer(lidx); ok && ci != nil {
				blitRGBA(dst, ci.img, ci.opaque, bx, by, 255)
			}
		} else {
			c := color.RGBA{38, 34, 48, 225}
			if hovered {
				c = color.RGBA{86, 72, 46, 240}
			}
			fillRectBlend(dst, bx, by, bw, bh, c)
		}
		col := uint32(0xFFF5F5F5)
		if hovered {
			col = 0xFFFFF5D2
		}
		s.addCenteredText(ch.Text, screenWidth/2, by+46, 30, col, 0xEB000000, 2, hovered)
	}
}

// --- Native Gallery (CG + Replay) & Save/Load Overlays ---

const (
	galleryNone = 0
	galleryCG   = 1
	galleryView = 2
	galleryRep  = 3

	saveOverlayNone = 0
	saveOverlaySave = 1
	saveOverlayLoad = 2
)

func (s *Session) renderGalleryOverlay(dst *image.RGBA) {
	if s.galleryMode == galleryView {
		fillRGBA(dst, color.RGBA{0, 0, 0, 255})
		if s.galleryGroupIdx >= 0 && s.galleryGroupIdx < len(s.cgMetas) {
			g := s.cgMetas[s.galleryGroupIdx]
			if s.galleryVarIdx >= 0 && s.galleryVarIdx < len(g.variants) {
				v := g.variants[s.galleryVarIdx]
				if v.movie != "" {
					// Looping MEV CG video!
					if p := s.assets.resolveVideo(v.movie); p != "" {
						s.bgMoviePath = p
						clear(dst.Pix)
					}
				} else {
					s.bgMoviePath = ""
					if img, ok := s.renderPNAStatic(v.pna, v.frames); ok {
						blitScaledRGBA(dst, img, 0, 0, screenWidth, screenHeight, 255)
					}
				}
				hint := fmt.Sprintf("%s  (%d/%d)  点击切换 / 右键返回", g.name, s.galleryVarIdx+1, len(g.variants))
				fillRectBlend(dst, 0, 682, screenWidth, 38, color.RGBA{0, 0, 0, 150})
				s.addCenteredText(hint, 640, 709, 22, 0xFFF0E6D2, 0xEB000000, 1, false)
			}
		}
		return
	}

	s.bgMoviePath = ""
	fillRGBA(dst, color.RGBA{18, 16, 22, 255})
	if pa, err := s.assets.loadPNA("SYS_GalleryBase.pna"); err == nil && pa != nil {
		for idx := len(pa.Layers) - 1; idx >= 0; idx-- {
			m := pa.Layers[idx]
			if m.W == 1280 && m.H == 720 && m.DataLen > 0 {
				if ci, _, ok := pa.decodeLayer(idx); ok && !isGreenMask(ci.img) {
					blitRGBA(dst, ci.img, ci.opaque, 0, 0, 255)
					break
				}
			}
		}
	}
	fillRectBlend(dst, 0, 0, screenWidth, 64, color.RGBA{10, 8, 14, 210})
	// Tabs: CG / 回想 / 返回
	tabs := []struct {
		label  string
		x      int
		active bool
	}{
		{"CG 鉴赏", 40, s.galleryMode == galleryCG},
		{"场景回想", 200, s.galleryMode == galleryRep},
		{"返回标题", 1100, false},
	}
	for _, tb := range tabs {
		bg := color.RGBA{45, 40, 56, 220}
		col := uint32(0xFFE0D8CC)
		if tb.active {
			bg = color.RGBA{120, 86, 52, 240}
			col = 0xFFFFF4D6
		}
		fillRectBlend(dst, tb.x, 12, 140, 40, bg)
		s.addCenteredText(tb.label, tb.x+70, 40, 22, col, 0xEB000000, 1, tb.active)
	}

	const cols, rows = 4, 3
	const perPage = cols * rows
	if s.galleryMode == galleryCG {
		totalPages := (len(s.cgMetas) + perPage - 1) / perPage
		if totalPages < 1 {
			totalPages = 1
		}
		if s.galleryPage >= totalPages {
			s.galleryPage = totalPages - 1
		}
		start := s.galleryPage * perPage
		for slot := 0; slot < perPage; slot++ {
			gi := start + slot
			if gi >= len(s.cgMetas) {
				break
			}
			r, c := slot/cols, slot%cols
			x, y, w, h := 60+c*295, 92+r*185, 270, 160
			fillRectBlend(dst, x, y, w, h, color.RGBA{30, 26, 38, 225})
			g := s.cgMetas[gi]
			if len(g.variants) > 0 && g.variants[0].pna != "" {
				if thumb, ok := s.renderPNAStatic(g.variants[0].pna, g.variants[0].frames); ok {
					blitScaledRGBA(dst, thumb, x+4, y+4, w-8, h-32, 255)
				}
			}
			s.addCenteredText(fmt.Sprintf("%s (%d)", g.name, len(g.variants)), x+w/2, y+h-6, 18, 0xFFF2EAD8, 0xEB000000, 1, false)
		}
		s.drawPageFooter(dst, s.galleryPage+1, totalPages)
	} else if s.galleryMode == galleryRep {
		totalPages := (len(s.replays) + perPage - 1) / perPage
		if totalPages < 1 {
			totalPages = 1
		}
		if s.galleryPage >= totalPages {
			s.galleryPage = totalPages - 1
		}
		start := s.galleryPage * perPage
		for slot := 0; slot < perPage; slot++ {
			ri := start + slot
			if ri >= len(s.replays) {
				break
			}
			r, c := slot/cols, slot%cols
			x, y, w, h := 60+c*295, 92+r*185, 270, 160
			fillRectBlend(dst, x, y, w, h, color.RGBA{36, 30, 46, 230})
			s.addCenteredText(s.replays[ri].title, x+w/2, y+90, 22, 0xFFFFE8B8, 0xEB000000, 1, false)
		}
		s.drawPageFooter(dst, s.galleryPage+1, totalPages)
	}
}

func (s *Session) renderSaveOverlay(dst *image.RGBA) {
	fillRGBA(dst, color.RGBA{16, 14, 22, 255})
	fillRectBlend(dst, 0, 0, screenWidth, 64, color.RGBA{10, 8, 16, 220})
	hdr := "保存进度"
	if s.saveOverlay == saveOverlayLoad {
		hdr = "读取进度"
	}
	s.textRuns = append(s.textRuns, core.TextRun{
		Text: hdr, X: 48, Y: 44, Size: 28, Color: 0xFFFFE096, Outline: 0xEB000000, Shadow: 2, Bold: true,
	})
	fillRectBlend(dst, 1100, 12, 140, 40, color.RGBA{60, 48, 66, 230})
	s.addCenteredText("返回", 1170, 40, 22, 0xFFF2EAD8, 0xEB000000, 1, false)

	slots := s.Slots()
	const perPage = 8
	totalPages := (maxSaveSlots + perPage - 1) / perPage
	if s.savePage >= totalPages {
		s.savePage = totalPages - 1
	}
	start := s.savePage * perPage
	for i := 0; i < perPage; i++ {
		idx := start + i
		if idx >= len(slots) {
			break
		}
		sl := slots[idx]
		col := i % 2
		row := i / 2
		x, y, w, h := 60+col*590, 88+row*136, 565, 118
		bg := color.RGBA{34, 30, 44, 230}
		if sl.Exists {
			bg = color.RGBA{46, 40, 58, 235}
		}
		fillRectBlend(dst, x, y, w, h, bg)
		label := fmt.Sprintf("NO.%02d  %s", idx+1, sl.Title)
		if !sl.Exists {
			label = fmt.Sprintf("NO.%02d  （空档位）", idx+1)
		}
		s.textRuns = append(s.textRuns, core.TextRun{
			Text: label, X: int32(x + 18), Y: int32(y + 34), Size: 22, Color: 0xFFFFE096, Outline: 0xEB000000, Shadow: 1, Width: int32(w - 36), Bold: true,
		})
		if sl.Exists {
			s.textRuns = append(s.textRuns, core.TextRun{
				Text: sl.SavedAt, X: int32(x + 18), Y: int32(y + 62), Size: 18, Color: 0xFFBDB5C8, Outline: 0xEB000000, Width: int32(w - 36),
			})
			s.textRuns = append(s.textRuns, core.TextRun{
				Text: sl.Summary, X: int32(x + 18), Y: int32(y + 94), Size: 20, Color: 0xFFFFFFFF, Outline: 0xEB000000, Shadow: 1, Width: int32(w - 36),
			})
		}
	}
	s.drawPageFooter(dst, s.savePage+1, totalPages)
}

func (s *Session) drawPageFooter(dst *image.RGBA, cur, total int) {
	fillRectBlend(dst, 420, 660, 120, 42, color.RGBA{54, 46, 68, 230})
	s.addCenteredText("上一页", 480, 690, 22, 0xFFF2EAD8, 0xEB000000, 1, false)
	s.addCenteredText(fmt.Sprintf("%d / %d", cur, total), 640, 690, 22, 0xFFFFE096, 0xEB000000, 1, true)
	fillRectBlend(dst, 740, 660, 120, 42, color.RGBA{54, 46, 68, 230})
	s.addCenteredText("下一页", 800, 690, 22, 0xFFF2EAD8, 0xEB000000, 1, false)
}

// --- GalleryComposer (pre-swap R/B to cancel capi.go frameResponse swapRB!) ---

func (s *Session) renderPNAStatic(pnaName string, frames []uint16) (*image.RGBA, bool) {
	pa, err := s.assets.loadPNA(pnaName)
	if err != nil || pa == nil {
		return nil, false
	}
	w, h := pa.Width, pa.Height
	if w <= 0 || h <= 0 {
		w, h = screenWidth, screenHeight
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	fillRGBA(out, color.RGBA{0, 0, 0, 255})
	use := append([]uint16(nil), frames...)
	if len(use) == 0 {
		for _, m := range pa.Layers {
			if m.DataLen > 0 && m.Kind == 0 {
				use = append(use, uint16(m.Index))
			}
		}
	}
	sort.Slice(use, func(i, j int) bool { return use[i] > use[j] })
	for _, fidx := range use {
		ci, meta, ok := pa.decodeLayer(int(fidx))
		if !ok || ci == nil {
			continue
		}
		a := uint8(math.Round(meta.Opacity * 255.0))
		blitRGBA(out, ci.img, ci.opaque, int(meta.X), int(meta.Y), a)
	}
	return out, true
}

func (s *Session) ComposeImages(names []string) (core.Frame, bool) {
	if len(names) == 0 {
		return core.Frame{}, false
	}
	key := names[0]
	var img *image.RGBA
	if pna, rest, hasHash := strings.Cut(key, "#"); hasHash {
		var frames []uint16
		for _, tok := range strings.Split(rest, ",") {
			if v, err := strconv.Atoi(strings.TrimSpace(tok)); err == nil && v >= 0 {
				frames = append(frames, uint16(v))
			}
		}
		var ok bool
		img, ok = s.renderPNAStatic(pna, frames)
		if !ok {
			return core.Frame{}, false
		}
	} else if strings.HasSuffix(strings.ToLower(key), ".pna") {
		var ok bool
		img, ok = s.renderPNAStatic(key, nil)
		if !ok {
			return core.Frame{}, false
		}
	} else {
		ci, err := s.assets.loadPNG(key)
		if err != nil || ci == nil {
			return core.Frame{}, false
		}
		img = ci.img
	}
	// Pre-swap R/B because capi.go frameResponse unconditionally swaps R/B!
	pix := make([]byte, len(img.Pix))
	copy(pix, img.Pix)
	for i := 0; i+3 < len(pix); i += 4 {
		pix[i], pix[i+2] = pix[i+2], pix[i]
	}
	return core.Frame{
		Width:  img.Bounds().Dx(),
		Height: img.Bounds().Dy(),
		Pixels: pix,
	}, true
}

func (s *Session) SelectFrame(name string) (core.Frame, bool) {
	return s.ComposeImages([]string{name})
}

func (s *Session) SetPreview(_ core.Frame) {}

// --- Fast Software Raster Helpers ---

func fillRGBA(dst *image.RGBA, c color.RGBA) {
	pix := dst.Pix
	if c.R == 0 && c.G == 0 && c.B == 0 && c.A == 0 {
		clear(pix)
		return
	}
	for i := 0; i+3 < len(pix); i += 4 {
		pix[i] = c.R
		pix[i+1] = c.G
		pix[i+2] = c.B
		pix[i+3] = c.A
	}
}

func fillRectBlend(dst *image.RGBA, x, y, w, h int, c color.RGBA) {
	if c.A == 0 || w <= 0 || h <= 0 {
		return
	}
	dw, dh := dst.Bounds().Dx(), dst.Bounds().Dy()
	x0, y0 := x, y
	x1, y1 := x+w, y+h
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > dw {
		x1 = dw
	}
	if y1 > dh {
		y1 = dh
	}
	sa := uint32(c.A)
	inv := 255 - sa
	sr, sg, sb := uint32(c.R)*sa, uint32(c.G)*sa, uint32(c.B)*sa
	for py := y0; py < y1; py++ {
		row := py * dst.Stride
		for px := x0; px < x1; px++ {
			o := row + px*4
			da := uint32(dst.Pix[o+3])
			dst.Pix[o] = uint8((sr + uint32(dst.Pix[o])*inv + 127) / 255)
			dst.Pix[o+1] = uint8((sg + uint32(dst.Pix[o+1])*inv + 127) / 255)
			dst.Pix[o+2] = uint8((sb + uint32(dst.Pix[o+2])*inv + 127) / 255)
			outA := sa + (da*inv+127)/255
			if outA > 255 {
				outA = 255
			}
			dst.Pix[o+3] = uint8(outA)
		}
	}
}

func blitRGBA(dst, src *image.RGBA, srcOpaque bool, dx, dy int, alpha uint8) {
	if alpha == 0 {
		return
	}
	dw, dh := dst.Bounds().Dx(), dst.Bounds().Dy()
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	sx0, sy0 := 0, 0
	if dx < 0 {
		sx0 = -dx
		dx = 0
	}
	if dy < 0 {
		sy0 = -dy
		dy = 0
	}
	cw := sw - sx0
	if dx+cw > dw {
		cw = dw - dx
	}
	ch := sh - sy0
	if dy+ch > dh {
		ch = dh - dy
	}
	if cw <= 0 || ch <= 0 {
		return
	}
	if srcOpaque && alpha == 255 {
		rowBytes := cw * 4
		for y := 0; y < ch; y++ {
			so := (sy0+y)*src.Stride + sx0*4
			do := (dy+y)*dst.Stride + dx*4
			copy(dst.Pix[do:do+rowBytes], src.Pix[so:so+rowBytes])
		}
		return
	}
	aMul := uint32(alpha)
	for y := 0; y < ch; y++ {
		sRow := (sy0+y)*src.Stride + sx0*4
		dRow := (dy+y)*dst.Stride + dx*4
		for x := 0; x < cw; x++ {
			so := sRow + x*4
			sa := (uint32(src.Pix[so+3]) * aMul) >> 8
			if sa == 0 {
				continue
			}
			do := dRow + x*4
			if sa >= 254 {
				dst.Pix[do] = src.Pix[so]
				dst.Pix[do+1] = src.Pix[so+1]
				dst.Pix[do+2] = src.Pix[so+2]
				dst.Pix[do+3] = 255
				continue
			}
			inv := 255 - sa
			dst.Pix[do] = uint8((uint32(src.Pix[so])*sa + uint32(dst.Pix[do])*inv + 127) >> 8)
			dst.Pix[do+1] = uint8((uint32(src.Pix[so+1])*sa + uint32(dst.Pix[do+1])*inv + 127) >> 8)
			dst.Pix[do+2] = uint8((uint32(src.Pix[so+2])*sa + uint32(dst.Pix[do+2])*inv + 127) >> 8)
			outA := sa + ((uint32(dst.Pix[do+3])*inv + 127) >> 8)
			if outA > 255 {
				outA = 255
			}
			dst.Pix[do+3] = uint8(outA)
		}
	}
}

// blitScaledRGBA uses 16.16 fixed-point stepping (zero division inside pixel loop).
func blitScaledRGBA(dst, src *image.RGBA, dx, dy, tw, th int, alpha uint8) {
	if alpha == 0 || tw <= 0 || th <= 0 {
		return
	}
	dw, dh := dst.Bounds().Dx(), dst.Bounds().Dy()
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	if sw <= 0 || sh <= 0 {
		return
	}
	stepX := (sw << 16) / tw
	stepY := (sh << 16) / th
	x0, y0 := dx, dy
	x1, y1 := dx+tw, dy+th
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > dw {
		x1 = dw
	}
	if y1 > dh {
		y1 = dh
	}
	if x0 >= x1 || y0 >= y1 {
		return
	}
	aMul := uint32(alpha)
	for py := y0; py < y1; py++ {
		sy := ((py - dy) * stepY) >> 16
		if sy >= sh {
			sy = sh - 1
		}
		sRow := sy * src.Stride
		dRow := py * dst.Stride
		fx := (x0 - dx) * stepX
		for px := x0; px < x1; px++ {
			sx := fx >> 16
			fx += stepX
			if sx >= sw {
				sx = sw - 1
			}
			so := sRow + sx*4
			sa := (uint32(src.Pix[so+3]) * aMul) >> 8
			if sa == 0 {
				continue
			}
			do := dRow + px*4
			if sa >= 254 {
				dst.Pix[do] = src.Pix[so]
				dst.Pix[do+1] = src.Pix[so+1]
				dst.Pix[do+2] = src.Pix[so+2]
				dst.Pix[do+3] = 255
				continue
			}
			inv := 255 - sa
			dst.Pix[do] = uint8((uint32(src.Pix[so])*sa + uint32(dst.Pix[do])*inv + 127) >> 8)
			dst.Pix[do+1] = uint8((uint32(src.Pix[so+1])*sa + uint32(dst.Pix[do+1])*inv + 127) >> 8)
			dst.Pix[do+2] = uint8((uint32(src.Pix[so+2])*sa + uint32(dst.Pix[do+2])*inv + 127) >> 8)
			outA := sa + ((uint32(dst.Pix[do+3])*inv + 127) >> 8)
			if outA > 255 {
				outA = 255
			}
			dst.Pix[do+3] = uint8(outA)
		}
	}
}

func blendFrames(dst, a, b *image.RGBA, prog float64) {
	t := uint32(math.Round(clamp01(prog) * 256.0))
	inv := 256 - t
	ap, bp, dp := a.Pix, b.Pix, dst.Pix
	n := len(dp)
	for i := 0; i < n; i++ {
		dp[i] = uint8((uint32(ap[i])*inv + uint32(bp[i])*t) >> 8)
	}
}

// --- Text Layout Helpers (KizunaVN.ttf Left-Aligned Baseline Coordinates) ---

func estimateTextWidthPx(s string, size int) int {
	w := 0.0
	fs := float64(size)
	for _, r := range s {
		if r < 0x80 {
			if unicode.IsSpace(r) {
				w += fs * 0.35
			} else {
				w += fs * 0.56
			}
		} else {
			w += fs * 1.0
		}
	}
	return int(math.Round(w))
}

func (s *Session) addCenteredText(text string, cx, baselineY, size int, col, outline uint32, shadow int, bold bool) {
	w := estimateTextWidthPx(text, size)
	x := cx - w/2
	if x < 0 {
		x = 0
	}
	s.textRuns = append(s.textRuns, core.TextRun{
		Text:    text,
		X:       int32(x),
		Y:       int32(baselineY),
		Size:    int32(size),
		Color:   col,
		Outline: outline,
		Shadow:  int32(shadow),
		Align:   0,
		Width:   int32(w + size*2),
		Bold:    bold,
	})
}

func wrapLinesCJK(text string, maxCols int) []string {
	if text == "" {
		return nil
	}
	var out []string
	for _, para := range strings.Split(text, "\n") {
		if para == "" {
			continue
		}
		var cur strings.Builder
		col := 0.0
		for _, r := range para {
			rw := 1.0
			if r < 0x80 {
				rw = 0.55
			}
			if col+rw > float64(maxCols) && cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
				col = 0
			}
			cur.WriteRune(r)
			col += rw
		}
		if cur.Len() > 0 {
			out = append(out, cur.String())
		}
	}
	return out
}

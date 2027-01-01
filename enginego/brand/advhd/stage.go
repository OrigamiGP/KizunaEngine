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

const (
	uiNone          = 0
	uiGalleryCG     = 1
	uiGalleryCGView = 2
	uiGalleryReplay = 3
	uiGalleryBGM    = 4
	uiConfigSystem  = 5
	uiConfigSound   = 6
	uiSave          = 7
	uiLoad           = 8
	uiConfigText     = 9
	uiConfigShortcut = 10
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
				case 0:
					for k := 0; k < 4; k++ {
						L.RGBA[k] = clamp01(L.RGBA[k] + ch.delta[k]*dt)
					}
					L.Alpha = L.RGBA[3]
				case 1:
					L.X += ch.delta[0] * dt
					L.Y += ch.delta[1] * dt
				case 2:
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
	if s.prevScene == nil || s.prevScene.Bounds().Dx() != s.screenW || s.prevScene.Bounds().Dy() != s.screenH {
		s.prevScene = image.NewRGBA(image.Rect(0, 0, s.screenW, s.screenH))
	}
	if s.transActive {
		// Preserve currently displayed blended frame across consecutive transitions so it never jumps back.
		if s.sceneBuf == nil || s.sceneBuf.Bounds().Dx() != s.screenW || s.sceneBuf.Bounds().Dy() != s.screenH {
			s.sceneBuf = image.NewRGBA(image.Rect(0, 0, s.screenW, s.screenH))
		}
		s.renderSceneOnly(s.sceneBuf)
		blendFrames(s.prevScene, s.prevScene, s.sceneBuf, s.transProg)
		return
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
	need := s.screenW * s.screenH * 4
	if dst == nil || n < need {
		return false, fmt.Errorf("advhd: compose buffer too small (%d < %d)", n, need)
	}
	s.textRuns = s.textRuns[:0]

	switch s.uiMode {
	case uiGalleryCG:
		if s.shirabe1024 {
			s.renderGalleryCGShirabe(s.frame)
		} else if s.classic1024 {
			s.renderGalleryCG1024(s.frame)
		} else {
			s.renderGalleryCG(s.frame)
		}
	case uiGalleryCGView:
		s.renderGalleryCGView(s.frame)
	case uiGalleryReplay:
		if s.shirabe1024 {
			s.renderGalleryReplayShirabe(s.frame)
		} else if s.classic1024 {
			s.renderGalleryReplay1024(s.frame)
		} else {
			s.renderGalleryReplay(s.frame)
		}
	case uiGalleryBGM:
		if s.shirabe1024 {
			s.renderGalleryBGMShirabe(s.frame)
		} else if s.classic1024 {
			s.renderGalleryBGM1024(s.frame)
		} else {
			s.renderGalleryBGM(s.frame)
		}
	case uiConfigSystem:
		if s.shirabe1024 {
			s.renderConfigSystemShirabe(s.frame)
		} else if s.classic1024 {
			s.renderConfig1024(s.frame)
		} else {
			s.renderConfigSystem(s.frame)
		}
	case uiConfigText:
		if s.shirabe1024 {
			s.renderConfigTextShirabe(s.frame)
		} else if s.classic1024 {
			s.renderConfig1024(s.frame)
		} else {
			s.renderConfigText(s.frame)
		}
	case uiConfigSound:
		if s.shirabe1024 {
			s.renderConfigSoundShirabe(s.frame)
		} else if s.classic1024 {
			s.renderConfig1024(s.frame)
		} else {
			s.renderConfigSound(s.frame)
		}
	case uiConfigShortcut:
		s.renderConfigShortcutShirabe(s.frame)
	case uiSave, uiLoad:
		if s.shirabe1024 {
			s.renderConfigSaveLoadShirabe(s.frame)
		} else if s.classic1024 {
			s.renderConfigSaveLoad1024(s.frame)
		} else {
			s.renderConfigSaveLoad(s.frame)
		}
	default:
		if s.inTitle {
			if s.shirabe1024 {
				s.renderTitleScreenShirabe(s.frame)
			} else if s.classic1024 {
				s.renderTitleScreen1024(s.frame)
			} else {
				s.renderTitleScreen(s.frame)
			}
		} else {
			if s.transActive && s.prevScene != nil {
				if s.sceneBuf == nil || s.sceneBuf.Bounds().Dx() != s.screenW || s.sceneBuf.Bounds().Dy() != s.screenH {
					s.sceneBuf = image.NewRGBA(image.Rect(0, 0, s.screenW, s.screenH))
				}
				s.renderSceneOnly(s.sceneBuf)
				blendFrames(s.frame, s.prevScene, s.sceneBuf, s.transProg)
			} else {
				s.renderSceneOnly(s.frame)
			}
			if s.step == core.StepAwaitChoice && len(s.choices) > 0 {
				if s.shirabe1024 {
					s.renderChoicesShirabe(s.frame)
				} else if s.classic1024 {
					s.renderChoices1024(s.frame)
				} else {
					s.renderChoices(s.frame)
				}
			} else if s.msgVisible && !s.hideMsgBox && s.showMessageFrame {
				if s.shirabe1024 {
					s.renderDialogueBoxShirabe(s.frame)
				} else if s.classic1024 {
					s.renderDialogueBox1024(s.frame)
				} else {
					s.renderDialogueBox(s.frame)
				}
			}
		}
	}

	out := unsafe.Slice((*byte)(dst), need)
	copy(out, s.frame.Pix[:need])
	s.dirty = false
	return true, nil
}

// --- PNA Drawing Helper (Auto-Skips #00FF00 & #FF0000 Hitbox Masks) ---

func drawPNALayer(dst *image.RGBA, pa *pnaAsset, idx int, ox, oy int) {
	drawPNALayerAlpha(dst, pa, idx, ox, oy, 1.0)
}

func drawPNALayerAlpha(dst *image.RGBA, pa *pnaAsset, idx int, ox, oy int, alphaMul float64) {
	if pa == nil || alphaMul <= 0.001 {
		return
	}
	ci, meta, ok := pa.decodeLayer(idx)
	if !ok || ci == nil || isHitboxMask(ci.img) {
		return
	}
	a := uint8(math.Round(meta.Opacity * clamp01(alphaMul) * 255.0))
	if a == 0 {
		return
	}
	blitRGBA(dst, ci.img, ci.opaque, ox+int(meta.X), oy+int(meta.Y), a)
}

// --- 1:1 Title Screen (Main 6 Buttons + In-Place 5-Button Gallery Submenu) ---

type titleBtnSpec struct {
	key        string
	label      string
	x, y, w, h int
	hoverBar   int
	hoverIcon  int
	normalIcon int
}

var mainTitleButtons = []titleBtnSpec{
	{key: "start", label: "START", x: 272, y: 655, w: 126, h: 65, hoverBar: 49, hoverIcon: 50, normalIcon: 51},
	{key: "load", label: "LOAD", x: 398, y: 655, w: 126, h: 65, hoverBar: 55, hoverIcon: 56, normalIcon: 57},
	{key: "continue", label: "CONTINUE", x: 524, y: 655, w: 126, h: 65, hoverBar: 61, hoverIcon: 62, normalIcon: 63},
	{key: "config", label: "CONFIG", x: 650, y: 655, w: 126, h: 65, hoverBar: 67, hoverIcon: 68, normalIcon: 69},
	{key: "museum", label: "GALLERY", x: 776, y: 655, w: 126, h: 65, hoverBar: 73, hoverIcon: 74, normalIcon: 75},
	{key: "quit", label: "QUIT", x: 902, y: 655, w: 126, h: 65, hoverBar: 79, hoverIcon: 80, normalIcon: 81},
}

// Original 5-button Gallery submenu inside SYS_Title.pna (layers 16..42).
var gallerySubTitleButtons = []titleBtnSpec{
	{key: "gallery_cg", label: "GRAPHIC", x: 398, y: 655, w: 126, h: 65, hoverBar: 16, hoverIcon: 17, normalIcon: 18},
	{key: "gallery_replay", label: "SCENE", x: 524, y: 655, w: 126, h: 65, hoverBar: 22, hoverIcon: 23, normalIcon: 24},
	{key: "gallery_bgm", label: "MUSIC", x: 650, y: 655, w: 126, h: 65, hoverBar: 28, hoverIcon: 29, normalIcon: 30},
	{key: "gallery_nms", label: "NMS", x: 776, y: 655, w: 126, h: 65, hoverBar: 34, hoverIcon: 35, normalIcon: 36},
	{key: "gallery_back", label: "BACK", x: 902, y: 655, w: 126, h: 65, hoverBar: 40, hoverIcon: 41, normalIcon: 42},
}

func (s *Session) activeTitleButtons() []titleBtnSpec {
	if s.shirabe1024 {
		return s.activeTitleButtonsShirabe()
	}
	if s.classic1024 {
		return s.activeTitleButtons1024()
	}
	if s.titleSubmenu {
		return gallerySubTitleButtons
	}
	return mainTitleButtons
}

func (s *Session) renderTitleScreen(dst *image.RGBA) {
	fillRGBA(dst, color.RGBA{0, 0, 0, 255})
	btns := s.activeTitleButtons()
	pa, err := s.assets.loadPNA("SYS_Title.pna")
	if err != nil || pa == nil || s.uiProfile == uiProfileGeneric {
		// Anti-black-screen fallback for unported AdvHD titles: auto-locate the largest
		// non-mask layer in SYS_Title.pna instead of drawing a hardcoded Kizuna layer index.
		if pa != nil {
			bestIdx, bestArea := -1, 0
			for i := len(pa.Layers) - 1; i >= 0; i-- {
				m := pa.Layers[i]
				if m.DataLen == 0 || m.W <= 0 || m.H <= 0 {
					continue
				}
				area := int(m.W) * int(m.H)
				if area <= bestArea {
					continue
				}
				if ci, _, ok := pa.decodeLayer(i); ok && ci != nil && !isHitboxMask(ci.img) {
					bestIdx = i
					bestArea = area
				}
			}
			if bestIdx >= 0 {
				drawPNALayer(dst, pa, bestIdx, 0, 0)
			}
		} else {
			title := s.gameTitle
			if title == "" {
				title = "虜ノ絆"
			}
			s.addCenteredText(title, s.screenW/2, s.screenH/3, 44, 0xFFFFFFFF, 0xEB000000, 2, true)
		}
		for i, b := range btns {
			fillRectBlend(dst, b.x, b.y, b.w, b.h, color.RGBA{12, 10, 18, 185})
			col := uint32(0xFFE0E0E0)
			if i == s.titleHover {
				col = 0xFFFFE082
			}
			s.addCenteredText(b.label, b.x+b.w/2, b.y+42, 24, col, 0xEB000000, 2, i == s.titleHover)
		}
		return
	}

	drawPNALayer(dst, pa, 85, 0, 0) // BG illustration
	drawPNALayer(dst, pa, 5, 0, 0)  // Game logo
	drawPNALayer(dst, pa, 1, 0, 0)  // Brand
	drawPNALayer(dst, pa, 2, 0, 0)  // Copyright

	if s.titleHover >= 0 && s.titleHover < len(btns) {
		drawPNALayer(dst, pa, btns[s.titleHover].hoverBar, 0, 0)
	} else if s.titleSubmenu {
		fillRectBlend(dst, 398, 655, 630, 65, color.RGBA{12, 10, 14, 175})
	} else {
		fillRectBlend(dst, 272, 655, 756, 65, color.RGBA{12, 10, 14, 175})
	}
	for i, b := range btns {
		if i == s.titleHover {
			drawPNALayer(dst, pa, b.hoverIcon, 0, 0)
		} else {
			drawPNALayer(dst, pa, b.normalIcon, 0, 0)
		}
	}
}

// --- 1:1 Dialogue Box & Choices ---

type dlgToolBtn struct {
	action string
	x, y   int
	w, h   int
	norm   int
	hover  int
}

// Exact 1:1 Sys_Msw.pna toolbar buttons (base+0 = hover/active, base+1 = enabled normal, base+2 = disabled gray).
var dialogueToolbar = []dlgToolBtn{
	{action: "qsave", x: 822, y: 690, w: 26, h: 26, norm: 33, hover: 32},
	{action: "save", x: 858, y: 690, w: 26, h: 26, norm: 38, hover: 37},
	{action: "qload", x: 894, y: 690, w: 26, h: 26, norm: 43, hover: 42},
	{action: "load", x: 930, y: 690, w: 26, h: 26, norm: 48, hover: 47},
	{action: "lock", x: 979, y: 690, w: 26, h: 26, norm: 53, hover: 52},
	{action: "backlog", x: 1015, y: 690, w: 26, h: 26, norm: 63, hover: 62},
	{action: "prev", x: 1051, y: 690, w: 26, h: 26, norm: 68, hover: 67},
	{action: "auto", x: 1087, y: 690, w: 26, h: 26, norm: 73, hover: 72},
	{action: "skip", x: 1123, y: 690, w: 26, h: 26, norm: 78, hover: 77},
	{action: "voice", x: 1159, y: 690, w: 26, h: 26, norm: 83, hover: 82},
	{action: "config", x: 1195, y: 690, w: 26, h: 26, norm: 88, hover: 87},
	{action: "hide", x: 1231, y: 690, w: 26, h: 26, norm: 93, hover: 92},
}

func (s *Session) renderDialogueBox(dst *image.RGBA) {
	const mswY = 560
	pa, err := s.assets.loadPNA("Sys_Msw.pna")
	if err == nil && pa != nil {
		drawPNALayerAlpha(dst, pa, 99, 0, mswY, s.msgOpacity)
		drawPNALayerAlpha(dst, pa, 97, 0, mswY, s.msgOpacity)
		if s.autoMode {
			drawPNALayer(dst, pa, 3, 0, mswY)
		}
		if s.skipMode {
			drawPNALayer(dst, pa, 4, 0, mswY)
		}
		for i, tb := range dialogueToolbar {
			active := i == s.toolbarHover ||
				(tb.action == "auto" && s.autoMode) ||
				(tb.action == "skip" && s.skipMode)
			if tb.action == "lock" && s.msgLocked {
				if active {
					drawPNALayer(dst, pa, 57, 0, mswY)
				} else {
					drawPNALayer(dst, pa, 58, 0, mswY)
				}
				continue
			}
			if active {
				drawPNALayer(dst, pa, tb.hover, 0, mswY)
			} else {
				drawPNALayer(dst, pa, tb.norm, 0, mswY)
			}
		}
	} else {
		fillRectBlend(dst, 0, mswY, screenWidth, 160, color.RGBA{12, 10, 16, 210})
	}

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
	if s.shirabe1024 {
		return s.choiceRectShirabe(idx, total)
	}
	if s.classic1024 {
		return s.choiceRect1024(idx, total)
	}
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
		drawPNALayer(dst, paBg, 0, 0, 0)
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
			drawPNALayer(dst, paBtn, lidx, bx, by)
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

// --- 1:1 Original Gallery Base & Sub-Pages (SYS_GalleryBase / Cg / Replay / BGM) ---

var galleryGridXY = [12][2]int{
	{132, 168}, {396, 168}, {660, 168}, {924, 168},
	{132, 324}, {396, 324}, {660, 324}, {924, 324},
	{132, 480}, {396, 480}, {660, 480}, {924, 480},
}

func (s *Session) renderGalleryBase(dst *image.RGBA, activeTab int) {
	fillRGBA(dst, color.RGBA{14, 12, 18, 255})
	gb, err := s.assets.loadPNA("SYS_GalleryBase.pna")
	if err != nil || gb == nil {
		return
	}
	drawPNALayer(dst, gb, 61, 0, 0)
	drawPNALayer(dst, gb, 60, 0, 0)
	// Left vertical banner: 1=GRAPHIC, 2=SCENE, 3=MUSIC, 4=NMS
	bannerIdx := 1 + activeTab
	if bannerIdx >= 1 && bannerIdx <= 4 {
		drawPNALayer(dst, gb, bannerIdx, 0, 0)
	}
	// Top 4 tabs: base+2 = active (crimson with white icon/text baked in), base+1 = normal icon.
	for tab := 0; tab < 4; tab++ {
		base := 8 + tab*6
		if tab == activeTab {
			drawPNALayer(dst, gb, base+2, 0, 0)
		} else {
			drawPNALayer(dst, gb, base+1, 0, 0)
		}
	}
	// Bottom 3 crisp buttons: QUIT (x=766), TITLE (x=892), BACK (x=1018)
	drawPNALayer(dst, gb, 41, 0, 0)
	drawPNALayer(dst, gb, 46, 0, 0)
	drawPNALayer(dst, gb, 51, 0, 0)
}

const (
	baseCGCount     = 83
	baseCGPages     = 7
	baseReplayCount = 44
	baseReplayPages = 4
)

func (s *Session) cgPageCount() int {
	if len(s.cgMetas) <= baseCGCount {
		p := (len(s.cgMetas) + 11) / 12
		if p < 1 {
			return 1
		}
		return p
	}
	dlc := len(s.cgMetas) - baseCGCount
	return baseCGPages + (dlc+11)/12
}

func (s *Session) cgIndexAt(page, slot int) int {
	if page < baseCGPages {
		gi := page*12 + slot
		if gi < baseCGCount && gi < len(s.cgMetas) {
			return gi
		}
		return -1
	}
	gi := baseCGCount + (page-baseCGPages)*12 + slot
	if gi < len(s.cgMetas) {
		return gi
	}
	return -1
}

func (s *Session) replayPageCount() int {
	if len(s.replays) <= baseReplayCount {
		p := (len(s.replays) + 11) / 12
		if p < 1 {
			return 1
		}
		return p
	}
	dlc := len(s.replays) - baseReplayCount
	return baseReplayPages + (dlc+11)/12
}

func (s *Session) replayIndexAt(page, slot int) int {
	if page < baseReplayPages {
		ri := page*12 + slot
		if ri < baseReplayCount && ri < len(s.replays) {
			return ri
		}
		return -1
	}
	ri := baseReplayCount + (page-baseReplayPages)*12 + slot
	if ri < len(s.replays) {
		return ri
	}
	return -1
}

func (s *Session) loadDLCThumb(dlcIdx int, isReplay bool) *cachedImg {
	suffix := "CG"
	if isReplay {
		suffix = "Replay"
	}
	var pnaName string
	var layerIdx int
	if dlcIdx < 6 {
		pnaName = fmt.Sprintf("P0SYS_GalleryTH%s.pna", suffix)
		layerIdx = 9 + dlcIdx // 1..6 sepia, 9..14 full color
	} else {
		pNum := dlcIdx - 5 // P1..P9
		pnaName = fmt.Sprintf("P%dSYS_GalleryTH%s.pna", pNum, suffix)
		layerIdx = 4 // 1 sepia, 4 full color
	}
	pa, err := s.assets.loadPNA(pnaName)
	if err != nil || pa == nil {
		return nil
	}
	ci, _, ok := pa.decodeLayer(layerIdx)
	if !ok || ci == nil {
		return nil
	}
	return ci
}

func (s *Session) renderGalleryCG(dst *image.RGBA) {
	s.bgMoviePath = ""
	s.renderGalleryBase(dst, 0)
	gcg, _ := s.assets.loadPNA("SYS_GalleryCg.pna")
	pcg, _ := s.assets.loadPNA("PSYS_GalleryCG.pna")
	totalPages := s.cgPageCount()
	if s.galleryPage >= totalPages {
		s.galleryPage = totalPages - 1
	}
	// Use PSYS_GalleryCG.pna (9 original diamonds at x=435+p*59, y=96) when DLC exists, else SYS_GalleryCg.pna (7).
	pagePna := gcg
	maxDiamonds := 7
	if pcg != nil && totalPages > 7 {
		pagePna = pcg
		maxDiamonds = 9
	}
	for p := 0; p < maxDiamonds && p < totalPages; p++ {
		base := 3 + p*5
		if p == s.galleryPage {
			drawPNALayer(dst, pagePna, base+2, 0, 0)
		} else {
			drawPNALayer(dst, pagePna, base+1, 0, 0)
		}
	}

	thPna, _ := s.assets.loadPNA("SYS_GalleryCg_th.pna")
	for slot := 0; slot < 12; slot++ {
		gi := s.cgIndexAt(s.galleryPage, slot)
		if gi < 0 {
			continue
		}
		fx, fy := galleryGridXY[slot][0], galleryGridXY[slot][1]
		frameBase := 40 + slot*5
		if gcg != nil {
			if slot == s.uiHover {
				drawPNALayer(dst, gcg, frameBase, 0, 0)
			} else {
				drawPNALayer(dst, gcg, frameBase+1, 0, 0)
			}
		}
		drawn := false
		if gi < baseCGCount && thPna != nil {
			if ci, _, ok := thPna.decodeLayer(86 + gi); ok && ci != nil {
				blitRGBA(dst, ci.img, ci.opaque, fx+17, fy+16, 255)
				drawn = true
			}
		} else if gi >= baseCGCount {
			if ci := s.loadDLCThumb(gi-baseCGCount, false); ci != nil {
				blitRGBA(dst, ci.img, ci.opaque, fx+17, fy+16, 255)
				drawn = true
			}
		}
		if !drawn {
			if thumb := s.getOrBuildCGThumb(gi); thumb != nil {
				blitRGBA(dst, thumb, true, fx+17, fy+16, 255)
			} else {
				g := s.cgMetas[gi]
				fillRectBlend(dst, fx+17, fy+16, 190, 107, color.RGBA{26, 22, 34, 235})
				s.addCenteredText(g.name, fx+112, fy+78, 18, 0xFFFFE096, 0xEB000000, 1, true)
			}
		}
	}
}

func (s *Session) getOrBuildCGThumb(gi int) *image.RGBA {
	if s.cgThumbCache == nil {
		s.cgThumbCache = make(map[int]*image.RGBA)
	}
	if im, ok := s.cgThumbCache[gi]; ok {
		return im
	}
	if gi < 0 || gi >= len(s.cgMetas) || len(s.cgMetas[gi].variants) == 0 {
		return nil
	}
	v := s.cgMetas[gi].variants[0]
	if v.pna == "" {
		s.cgThumbCache[gi] = nil
		return nil
	}
	var full *image.RGBA
	if strings.HasSuffix(strings.ToLower(v.pna), ".pna") {
		var ok bool
		full, ok = s.renderPNAStatic(v.pna, v.frames)
		if !ok || full == nil {
			s.cgThumbCache[gi] = nil
			return nil
		}
	} else {
		ci, err := s.assets.loadPNG(v.pna)
		if err != nil || ci == nil {
			s.cgThumbCache[gi] = nil
			return nil
		}
		full = ci.img
	}
	thumb := image.NewRGBA(image.Rect(0, 0, 190, 107))
	blitScaledRGBA(thumb, full, 0, 0, 190, 107, 255)
	s.cgThumbCache[gi] = thumb
	return thumb
}

// syncGalleryCGMovie updates s.bgMoviePath immediately when entering or stepping
// through uiGalleryCGView so State().BgMovie is already accurate on the host's
// _sync() before Compose() runs.
func (s *Session) syncGalleryCGMovie() {
	if s.uiMode != uiGalleryCGView || s.galleryGroupIdx < 0 || s.galleryGroupIdx >= len(s.cgMetas) {
		s.bgMoviePath = ""
		return
	}
	g := s.cgMetas[s.galleryGroupIdx]
	if s.galleryVarIdx < 0 || s.galleryVarIdx >= len(g.variants) {
		s.bgMoviePath = ""
		return
	}
	v := g.variants[s.galleryVarIdx]
	if v.movie != "" {
		s.bgMoviePath = s.assets.resolveVideo(v.movie)
	} else {
		s.bgMoviePath = ""
	}
}

func (s *Session) renderGalleryCGView(dst *image.RGBA) {
	fillRGBA(dst, color.RGBA{0, 0, 0, 255})
	if s.galleryGroupIdx < 0 || s.galleryGroupIdx >= len(s.cgMetas) {
		return
	}
	g := s.cgMetas[s.galleryGroupIdx]
	if s.galleryVarIdx < 0 || s.galleryVarIdx >= len(g.variants) {
		return
	}
	v := g.variants[s.galleryVarIdx]
	if v.movie != "" {
		if p := s.assets.resolveVideo(v.movie); p != "" {
			s.bgMoviePath = p
			clear(dst.Pix)
		}
	} else {
		s.bgMoviePath = ""
		var img *image.RGBA
		if strings.HasSuffix(strings.ToLower(v.pna), ".pna") {
			if im, ok := s.renderPNAStatic(v.pna, v.frames); ok {
				img = im
			}
		} else if ci, err := s.assets.loadPNG(v.pna); err == nil && ci != nil {
			img = ci.img
		}
		if img != nil {
			if img.Bounds().Dx() == s.screenW && img.Bounds().Dy() == s.screenH {
				blitRGBA(dst, img, true, 0, 0, 255)
			} else {
				blitScaledRGBA(dst, img, 0, 0, s.screenW, s.screenH, 255)
			}
		}
	}
	hint := fmt.Sprintf("%s  (%d / %d)  轻点下一差分 · 右键/返回键退出", g.name, s.galleryVarIdx+1, len(g.variants))
	fillRectBlend(dst, 0, s.screenH-38, s.screenW, 38, color.RGBA{0, 0, 0, 145})
	s.addCenteredText(hint, s.screenW/2, s.screenH-11, 20, 0xFFF2EAD8, 0xEB000000, 1, false)
}

func (s *Session) renderGalleryReplay(dst *image.RGBA) {
	s.bgMoviePath = ""
	s.renderGalleryBase(dst, 1)
	grep, _ := s.assets.loadPNA("SYS_GalleryReplay.pna")
	prep, _ := s.assets.loadPNA("PSYS_GalleryReplay.pna")
	totalPages := s.replayPageCount()
	if s.galleryPage >= totalPages {
		s.galleryPage = totalPages - 1
	}
	// Use PSYS_GalleryReplay.pna (6 original diamonds at x=494+p*59, y=96) when DLC exists, else SYS_GalleryReplay.pna (5).
	pagePna := grep
	maxDiamonds := 5
	if prep != nil && totalPages > 4 {
		pagePna = prep
		maxDiamonds = 6
	}
	for p := 0; p < maxDiamonds && p < totalPages; p++ {
		base := 3 + p*5
		if p == s.galleryPage {
			drawPNALayer(dst, pagePna, base+2, 0, 0)
		} else {
			drawPNALayer(dst, pagePna, base+1, 0, 0)
		}
	}
	thPna, _ := s.assets.loadPNA("SYS_GalleryReplay_th.pna")
	for slot := 0; slot < 12; slot++ {
		ri := s.replayIndexAt(s.galleryPage, slot)
		if ri < 0 {
			continue
		}
		fx, fy := galleryGridXY[slot][0], galleryGridXY[slot][1]
		frameBase := 30 + slot*5
		if grep != nil {
			if slot == s.uiHover {
				drawPNALayer(dst, grep, frameBase, 0, 0)
			} else {
				drawPNALayer(dst, grep, frameBase+1, 0, 0)
			}
		}
		drawn := false
		if ri < baseReplayCount && thPna != nil {
			if ci, _, ok := thPna.decodeLayer(47 + ri); ok && ci != nil {
				blitRGBA(dst, ci.img, ci.opaque, fx+17, fy+16, 255)
				drawn = true
			}
		} else if ri >= baseReplayCount {
			if ci := s.loadDLCThumb(ri-baseReplayCount, true); ci != nil {
				blitRGBA(dst, ci.img, ci.opaque, fx+17, fy+16, 255)
				drawn = true
			}
		}
		if !drawn {
			fillRectBlend(dst, fx+17, fy+16, 190, 107, color.RGBA{28, 22, 36, 235})
			s.addCenteredText(s.replays[ri].title, fx+112, fy+78, 18, 0xFFFFE096, 0xEB000000, 1, true)
		}
	}
}

func (s *Session) renderGalleryBGM(dst *image.RGBA) {
	s.bgMoviePath = ""
	s.renderGalleryBase(dst, 2)
	gbgm, _ := s.assets.loadPNA("SYS_GalleryBGM.pna")
	if gbgm == nil {
		return
	}
	drawPNALayer(dst, gbgm, 99, 0, 0)
	for i := 0; i < 18; i++ {
		base := 3 + i*5
		fname := fmt.Sprintf("kizuna%02d.ogg", i+1)
		playing := strings.EqualFold(s.bgmFile, fname)
		if playing {
			drawPNALayer(dst, gbgm, base, 0, 0)
		} else if i == s.uiHover {
			drawPNALayer(dst, gbgm, base+1, 0, 0)
		} else {
			drawPNALayer(dst, gbgm, base+2, 0, 0)
		}
	}
	// Stop / pause circle button at (615, 569, 50x50)
	if s.bgmFile != "" {
		drawPNALayer(dst, gbgm, 95, 0, 0)
	} else {
		drawPNALayer(dst, gbgm, 97, 0, 0)
	}
}

// --- 1:1 Original Config / Save / Load Screens (sys_config_base + P1 / P3 / P4) ---

func (s *Session) renderConfigBase(dst *image.RGBA, activeTab int) {
	fillRGBA(dst, color.RGBA{14, 12, 18, 255})
	cb, err := s.assets.loadPNA("sys_config_base.pna")
	if err != nil || cb == nil {
		return
	}
	drawPNALayer(dst, cb, 114, 0, 0)
	drawPNALayer(dst, cb, 113, 0, 0)
	// Left vertical banner: 1..8
	if activeTab >= 0 && activeTab < 8 {
		drawPNALayer(dst, cb, 1+activeTab, 0, 0)
	}
	// Top 8 tabs: x=136 + tab*126, y=3 (base+2 = crimson active with crisp white icon/text, base+1 = normal icon).
	for tab := 0; tab < 8; tab++ {
		base := 12 + tab*6
		if tab == activeTab {
			drawPNALayer(dst, cb, base+2, 0, 0)
		} else {
			drawPNALayer(dst, cb, base+1, 0, 0)
		}
	}
	// Bottom bar crisp buttons: QUIT(640), TITLE(766), DEFAULT(892), BACK(1018)
	drawPNALayer(dst, cb, 73, 0, 0)
	drawPNALayer(dst, cb, 78, 0, 0)
	drawPNALayer(dst, cb, 93, 0, 0)
	drawPNALayer(dst, cb, 98, 0, 0)
}

type soundSliderSpec struct {
	label string
	y     int
	get   func(*Session) float64
	set   func(*Session, float64)
}

var soundSliders = []soundSliderSpec{
	{label: "主音量", y: 117, get: func(s *Session) float64 { return s.masterVol }, set: func(s *Session, v float64) { s.masterVol = v; s.applyAudioVolumes() }},
	{label: "BGM音量", y: 167, get: func(s *Session) float64 { return s.bgmVol }, set: func(s *Session, v float64) { s.bgmVol = v; s.applyAudioVolumes() }},
	{label: "SE音量", y: 217, get: func(s *Session) float64 { return s.seVol }, set: func(s *Session, v float64) { s.seVol = v; s.applyAudioVolumes() }},
	{label: "语音音量", y: 367, get: func(s *Session) float64 { return s.voiceVol }, set: func(s *Session, v float64) { s.voiceVol = v; s.applyAudioVolumes() }},
}

func (s *Session) renderConfigSound(dst *image.RGBA) {
	s.bgMoviePath = ""
	s.renderConfigBase(dst, 2) // SOUND tab
	cp3, err := s.assets.loadPNA("sys_config_P3.pna")
	if err == nil && cp3 != nil {
		drawPNALayer(dst, cp3, 358, 0, 0)
		drawPNALayer(dst, cp3, 356, 0, 0)
		// Original Japanese labels 1..24 (skipping 25 which is a single knob dot)
		for i := 1; i <= 24; i++ {
			drawPNALayer(dst, cp3, i, 0, 0)
		}
	}
	// Draw active fill bars & knobs for the 4 live volume sliders (x=354, w=266).
	for _, sl := range soundSliders {
		val := clamp01(sl.get(s))
		fillW := int(math.Round(val * 266.0))
		fillRectBlend(dst, 354, sl.y-1, 266, 10, color.RGBA{45, 40, 52, 220})
		if fillW > 0 {
			fillRectBlend(dst, 354, sl.y-1, fillW, 10, color.RGBA{204, 72, 64, 245})
		}
		kx := 354 + fillW - 7
		fillRectBlend(dst, kx, sl.y-7, 14, 22, color.RGBA{245, 232, 205, 255})
		s.textRuns = append(s.textRuns, core.TextRun{
			Text:    fmt.Sprintf("%d%%", int(math.Round(val*100))),
			X:       628,
			Y:       int32(sl.y + 10),
			Size:    18,
			Color:   0xFFFFE096,
			Outline: 0xEB000000,
			Shadow:  1,
		})
	}
	// Right-lower clean area: host settings button safely mapped to /game-settings (no overlap with Japanese labels!)
	fillRectBlend(dst, 670, 420, 360, 46, color.RGBA{64, 48, 72, 235})
	s.addCenteredText("打开 KizunaEngine 引擎设置", 850, 451, 21, 0xFFFFF0D0, 0xEB000000, 1, true)
	s.addCenteredText("点击或拖动左侧滑条即时调节音量 · 点击右下角 BACK 返回", 640, 591, 20, 0xFFE6DCC8, 0xEB000000, 1, false)
}

func (s *Session) renderConfigSystem(dst *image.RGBA) {
	s.bgMoviePath = ""
	s.renderConfigBase(dst, 0) // SYSTEM tab
	cp1, err := s.assets.loadPNA("sys_config_P1.pna")
	if err == nil && cp1 != nil {
		drawPNALayer(dst, cp1, 289, 0, 0)
	}
	// Interactive Chinese toggle buttons on SYSTEM page
	rows := []struct {
		label string
		on    bool
		y     int
	}{
		{"显示对话框边框", s.showMessageFrame, 160},
		{"自动推进模式 (AUTO)", s.autoMode, 230},
		{"快速跳过模式 (SKIP)", s.skipMode, 300},
		{"全 CG / 全回想解锁状态", s.fullUnlock, 370},
	}
	for _, r := range rows {
		s.textRuns = append(s.textRuns, core.TextRun{
			Text: r.label, X: 160, Y: int32(r.y + 30), Size: 24, Color: 0xFFF5EFE4, Outline: 0xEB000000, Shadow: 1,
		})
		onBg, offBg := color.RGBA{46, 42, 56, 220}, color.RGBA{46, 42, 56, 220}
		if r.on {
			onBg = color.RGBA{168, 46, 52, 240}
		} else {
			offBg = color.RGBA{112, 86, 56, 240}
		}
		fillRectBlend(dst, 520, r.y, 130, 42, onBg)
		s.addCenteredText("开启", 585, r.y+29, 22, 0xFFFFFFFF, 0xEB000000, 1, r.on)
		fillRectBlend(dst, 670, r.y, 130, 42, offBg)
		s.addCenteredText("关闭", 735, r.y+29, 22, 0xFFFFFFFF, 0xEB000000, 1, !r.on)
	}
	fillRectBlend(dst, 520, 455, 280, 46, color.RGBA{64, 48, 72, 235})
	s.addCenteredText("打开 KizunaEngine 引擎设置", 660, 486, 21, 0xFFFFF0D0, 0xEB000000, 1, true)
}

type textSliderSpec struct {
	x, y int
	get  func(*Session) float64
	set  func(*Session, float64)
}

var textSliders = []textSliderSpec{
	{x: 354, y: 120, get: func(s *Session) float64 { return s.msgSpeed }, set: func(s *Session, v float64) { s.msgSpeed = v }},
	{x: 354, y: 180, get: func(s *Session) float64 { return s.msgOpacity }, set: func(s *Session, v float64) { s.msgOpacity = v }},
	{x: 834, y: 120, get: func(s *Session) float64 { return s.autoSpeed }, set: func(s *Session, v float64) { s.autoSpeed = v }},
}

func (s *Session) renderConfigText(dst *image.RGBA) {
	s.bgMoviePath = ""
	s.renderConfigBase(dst, 1) // TEXT tab
	cp2, err := s.assets.loadPNA("sys_config_P2.pna")
	if err == nil && cp2 != nil {
		drawPNALayer(dst, cp2, 174, 0, 0) // Inner panel frame
		drawPNALayer(dst, cp2, 172, 0, 0) // Bottom help bar
		// Original Japanese labels & slider min/max annotations
		for _, idx := range []int{1, 2, 3, 4, 5, 6, 10, 11, 32, 33, 66, 67, 86, 105} {
			drawPNALayer(dst, cp2, idx, 0, 0)
		}
		// Toggle: 既読メッセージ色 (変える: 55 active / 56 inactive; 変えない: 60 active / 61 inactive)
		if s.readMsgColor {
			drawPNALayer(dst, cp2, 55, 0, 0)
			drawPNALayer(dst, cp2, 61, 0, 0)
		} else {
			drawPNALayer(dst, cp2, 56, 0, 0)
			drawPNALayer(dst, cp2, 60, 0, 0)
		}
		// Checkbox: 選択肢でオートプレイを解除する (91 checked / 89 unchecked)
		if s.ceaseAutoOnChoice {
			drawPNALayer(dst, cp2, 91, 0, 0)
		} else {
			drawPNALayer(dst, cp2, 89, 0, 0)
		}
		// Toggle: スキップ (既読のみ: 96 active / 97 inactive; すべて: 101 active / 102 inactive)
		if !s.skipAll {
			drawPNALayer(dst, cp2, 96, 0, 0)
			drawPNALayer(dst, cp2, 102, 0, 0)
		} else {
			drawPNALayer(dst, cp2, 97, 0, 0)
			drawPNALayer(dst, cp2, 101, 0, 0)
		}
		// Checkbox: 選択肢でスキップを解除する (110 checked / 108 unchecked)
		if s.ceaseSkipOnChoice {
			drawPNALayer(dst, cp2, 110, 0, 0)
		} else {
			drawPNALayer(dst, cp2, 108, 0, 0)
		}
		// Message sample preview box (158 background + 151 translucent window scaled by msgOpacity)
		drawPNALayer(dst, cp2, 158, 0, 0)
		drawPNALayerAlpha(dst, cp2, 151, 0, 0, s.msgOpacity)
	}
	// Draw the 3 live interactive sliders (w=266)
	for _, sl := range textSliders {
		val := clamp01(sl.get(s))
		fillW := int(math.Round(val * 266.0))
		fillRectBlend(dst, sl.x, sl.y-1, 266, 10, color.RGBA{45, 40, 52, 220})
		if fillW > 0 {
			fillRectBlend(dst, sl.x, sl.y-1, fillW, 10, color.RGBA{204, 72, 64, 245})
		}
		kx := sl.x + fillW - 7
		fillRectBlend(dst, kx, sl.y-7, 14, 22, color.RGBA{245, 232, 205, 255})
		s.textRuns = append(s.textRuns, core.TextRun{
			Text:    fmt.Sprintf("%d%%", int(math.Round(val*100))),
			X:       int32(sl.x + 274),
			Y:       int32(sl.y + 10),
			Size:    18,
			Color:   0xFFFFE096,
			Outline: 0xEB000000,
			Shadow:  1,
		})
	}
	// Live sample dialogue inside the preview frame (117, 441..528)
	sampleCol := uint32(0xFFFFFFFF)
	if s.readMsgColor {
		sampleCol = 0xFFFFF2C8
	}
	s.textRuns = append(s.textRuns, core.TextRun{
		Text:    "【文本预览】拖动上方滑条实时调节对话框不透明度、自动播放与跳过选项。",
		X:       150,
		Y:       485,
		Size:    24,
		Color:   sampleCol,
		Outline: 0xEB000000,
		Shadow:  2,
		Width:   980,
	})
	s.addCenteredText("点击或拖动滑条/开关实时生效 · 点击右下角 BACK 返回", 640, 591, 20, 0xFFE6DCC8, 0xEB000000, 1, false)
}

var saveSlotGridXY = [10][2]int{
	{82, 169}, {308, 169}, {534, 169}, {760, 169}, {986, 169},
	{82, 411}, {308, 411}, {534, 411}, {760, 411}, {986, 411},
}

func (s *Session) renderConfigSaveLoad(dst *image.RGBA) {
	s.bgMoviePath = ""
	activeTab := 3 // SAVE tab
	if s.uiMode == uiLoad {
		activeTab = 4 // LOAD tab
	}
	s.renderConfigBase(dst, activeTab)
	cp4, _ := s.assets.loadPNA("sys_config_P4.pna")
	if cp4 != nil {
		// 10 original page diamonds (layers 5..52, step 5: base+2 active white, base+1 normal) at x=317+p*59, y=96
		for p := 0; p < 10; p++ {
			base := 5 + p*5
			if p == s.savePage {
				drawPNALayer(dst, cp4, base+2, 0, 0)
			} else {
				drawPNALayer(dst, cp4, base+1, 0, 0)
			}
		}
	}
	slots := s.Slots()
	start := s.savePage * 10
	for i := 0; i < 10; i++ {
		idx := start + i
		if idx >= len(slots) {
			break
		}
		x, y := saveSlotGridXY[i][0], saveSlotGridXY[i][1]
		cardBase := 499 + i*6
		if cp4 != nil {
			if i == s.uiHover {
				drawPNALayer(dst, cp4, cardBase, 0, 0)
			} else {
				drawPNALayer(dst, cp4, cardBase+1, 0, 0)
			}
		} else {
			fillRectBlend(dst, x, y, 212, 228, color.RGBA{34, 30, 46, 230})
		}
		sl := slots[idx]
		header := fmt.Sprintf("NO.%02d", idx+1)
		s.textRuns = append(s.textRuns, core.TextRun{
			Text: header, X: int32(x + 14), Y: int32(y + 30), Size: 20, Color: 0xFFFFE096, Outline: 0xEB000000, Shadow: 1, Bold: true,
		})
		if sl.Exists {
			s.textRuns = append(s.textRuns, core.TextRun{
				Text: sl.Title, X: int32(x + 14), Y: int32(y + 62), Size: 18, Color: 0xFFFFF4D8, Outline: 0xEB000000, Width: 184,
			})
			dateStr := sl.SavedAt
			if len(dateStr) > 16 {
				dateStr = dateStr[5:16]
			}
			s.textRuns = append(s.textRuns, core.TextRun{
				Text: dateStr, X: int32(x + 14), Y: int32(y + 92), Size: 16, Color: 0xFFBDB5C8, Outline: 0xEB000000, Width: 184,
			})
			lines := wrapLinesCJK(sl.Summary, 10)
			if len(lines) > 3 {
				lines = lines[:3]
			}
			for li, ln := range lines {
				s.textRuns = append(s.textRuns, core.TextRun{
					Text: ln, X: int32(x + 14), Y: int32(y + 128 + li*24), Size: 17, Color: 0xFFFFFFFF, Outline: 0xEB000000, Shadow: 1, Width: 184,
				})
			}
		} else {
			s.addCenteredText("NO DATA", x+106, y+124, 18, 0x99CFC8D8, 0xEB000000, 1, false)
		}
	}
}

// --- GalleryComposer (direct 0-based PNA/WPAP index compositing & R/B pre-swap) ---

// renderPNAStatic composites 0-based PNA/WPAP sublayers back-to-front (descending index),
// matching both opcode 0x39 and CG_PAGE.ws2 InitPnaCgBrowser verbatim.
func (s *Session) renderPNAStatic(pnaName string, frames []uint16) (*image.RGBA, bool) {
	pa, err := s.assets.loadPNA(pnaName)
	if err != nil || pa == nil {
		return nil, false
	}
	w, h := pa.Width, pa.Height
	if w <= 0 || h <= 0 {
		w, h = s.screenW, s.screenH
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	fillRGBA(out, color.RGBA{0, 0, 0, 255})
	cnt := len(pa.Layers)
	var idxs []int
	if len(frames) == 0 {
		for _, m := range pa.Layers {
			if m.DataLen > 0 && m.Kind == 0 {
				idxs = append(idxs, m.Index)
			}
		}
	} else {
		for _, f := range frames {
			idx := int(f)
			if idx >= 0 && idx < cnt {
				idxs = append(idxs, idx)
			}
		}
	}
	sort.Slice(idxs, func(i, j int) bool { return idxs[i] > idxs[j] })
	for _, fidx := range idxs {
		ci, meta, ok := pa.decodeLayer(fidx)
		if !ok || ci == nil || isHitboxMask(ci.img) {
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

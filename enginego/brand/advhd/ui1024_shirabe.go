package advhd

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"kizuna/enginego/core"
)

// 1:1 native 1024x768 multi-page UI profile for Toriko no Shirabe The Motion
// (Sys_title / Sys_Msw / SYS_GalleryBase+Cg+Replay+BGM+THCG/1/2+THReplay/1/2 /
// sys_config_base+P1+P2+P3+P4+P6).

var shirabeTitleMainButtons = []titleBtnSpec{
	{key: "start", label: "はじめから", x: 747, y: 38, w: 252, h: 46, hoverBar: 40, hoverIcon: 40, normalIcon: 41},
	{key: "load", label: "つづきから", x: 747, y: 89, w: 252, h: 45, hoverBar: 45, hoverIcon: 45, normalIcon: 46},
	{key: "config", label: "コンフィグ", x: 747, y: 140, w: 252, h: 45, hoverBar: 50, hoverIcon: 50, normalIcon: 51},
	{key: "museum", label: "ギャラリー", x: 747, y: 192, w: 252, h: 46, hoverBar: 55, hoverIcon: 55, normalIcon: 56},
	{key: "quit", label: "ゲーム終了", x: 747, y: 684, w: 252, h: 46, hoverBar: 60, hoverIcon: 60, normalIcon: 61},
}

var shirabeTitleGalleryButtons = []titleBtnSpec{
	{key: "gallery_cg", label: "CG鑑賞", x: 747, y: 38, w: 252, h: 46, hoverBar: 3, hoverIcon: 3, normalIcon: 4},
	{key: "gallery_replay", label: "シーン鑑賞", x: 747, y: 90, w: 252, h: 45, hoverBar: 8, hoverIcon: 8, normalIcon: 9},
	{key: "gallery_bgm", label: "音楽鑑賞", x: 747, y: 141, w: 252, h: 45, hoverBar: 13, hoverIcon: 13, normalIcon: 14},
	{key: "gallery_nms", label: "NMS鑑賞", x: 747, y: 192, w: 252, h: 46, hoverBar: 18, hoverIcon: 18, normalIcon: 19},
	{key: "patch01", label: "性宴パッチ", x: 747, y: 243, w: 252, h: 46, hoverBar: 23, hoverIcon: 23, normalIcon: 24},
	{key: "patch02", label: "蹂躙パッチ", x: 747, y: 294, w: 252, h: 46, hoverBar: 28, hoverIcon: 28, normalIcon: 29},
	{key: "gallery_back", label: "戻る", x: 873, y: 345, w: 126, h: 46, hoverBar: 33, hoverIcon: 33, normalIcon: 34},
}

func (s *Session) activeTitleButtonsShirabe() []titleBtnSpec {
	if s.titleSubmenu {
		return shirabeTitleGalleryButtons
	}
	return shirabeTitleMainButtons
}

func (s *Session) renderTitleScreenShirabe(dst *image.RGBA) {
	fillRGBA(dst, color.RGBA{0, 0, 0, 255})
	pa, err := s.assets.loadPNA("Sys_title.pna")
	if err != nil || pa == nil {
		s.addCenteredText("虜ノ旋律 The Motion", 512, 260, 40, 0xFFFFFFFF, 0xEB000000, 2, true)
		return
	}
	// Layer 66 is the full 1024x768 title illustration.
	// Skip layer 0 which is a 0.25-alpha colored hitbox mask strip.
	drawPNALayer(dst, pa, 66, 0, 0)

	btns := s.activeTitleButtonsShirabe()
	for i, b := range btns {
		if i == s.titleHover {
			drawPNALayer(dst, pa, b.hoverIcon, 0, 0)
		} else {
			drawPNALayer(dst, pa, b.normalIcon, 0, 0)
		}
	}
}

// --- Enlarged 1024x768 Dialogue Box (Sys_Msw.pna 642x168 scaled 1.40x -> 899x235) ---
// The original PC box (640x156) only spans 62.5% of the 1024px canvas, making both
// text and the 10 bottom buttons cramped on phone screens. Scaling the box & toolbar
// 1.40x fills 88% width (x=62..961, y=541..765) with crisp bilinear filtering,
// enlarged thumb-friendly buttons (81x36), and large 34px dialogue text (33px speaker).

const (
	shirabeMswSrcX  = 191
	shirabeMswScale = 1.40
	shirabeMswDstX  = 62  // (1024 - round(642*1.40)) / 2
	shirabeMswDstY  = 541 // anchors L71/L72 bottom at y=765 (3px above bottom edge)
)

type shirabeToolBtn struct {
	action string
	x, y   int
	w, h   int
	hover  int
	norm   int
}

func makeShirabeToolBtn(action string, origX, origY, origW, origH, hover, norm int) shirabeToolBtn {
	return shirabeToolBtn{
		action: action,
		x:      shirabeMswDstX + int(math.Round(float64(origX-shirabeMswSrcX)*shirabeMswScale)),
		y:      shirabeMswDstY + int(math.Round(float64(origY)*shirabeMswScale)),
		w:      int(math.Round(float64(origW) * shirabeMswScale)),
		h:      int(math.Round(float64(origH) * shirabeMswScale)),
		hover:  hover,
		norm:   norm,
	}
}

var dialogueToolbarShirabe = []shirabeToolBtn{
	makeShirabeToolBtn("qsave", 204, 131, 58, 26, 21, 22),
	makeShirabeToolBtn("qload", 266, 131, 59, 26, 26, 27),
	makeShirabeToolBtn("save", 327, 131, 59, 26, 31, 32),
	makeShirabeToolBtn("load", 390, 131, 59, 26, 36, 37),
	makeShirabeToolBtn("voice", 451, 131, 59, 26, 41, 42),
	makeShirabeToolBtn("backlog", 514, 131, 59, 26, 46, 47),
	makeShirabeToolBtn("prev", 575, 131, 59, 26, 51, 52),
	makeShirabeToolBtn("skip", 638, 131, 59, 26, 56, 57),
	makeShirabeToolBtn("auto", 699, 131, 59, 26, 61, 62),
	makeShirabeToolBtn("config", 762, 131, 58, 26, 66, 67),
	makeShirabeToolBtn("hide", 796, 0, 32, 30, 16, 17),
}

// blitScaledBilinearRGBA blends a straight-RGBA image with alpha-weighted bilinear
// filtering so upscaled UI frames and icons stay smooth without dark edge halos.
func blitScaledBilinearRGBA(dst, src *image.RGBA, dx, dy, tw, th int, alpha uint8) {
	if alpha == 0 || tw <= 0 || th <= 0 || dst == nil || src == nil {
		return
	}
	dw, dh := dst.Bounds().Dx(), dst.Bounds().Dy()
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	if sw <= 0 || sh <= 0 {
		return
	}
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
	scaleX := float64(sw) / float64(tw)
	scaleY := float64(sh) / float64(th)
	aMul := uint32(alpha)
	for py := y0; py < y1; py++ {
		fy := (float64(py-dy)+0.5)*scaleY - 0.5
		if fy < 0 {
			fy = 0
		}
		if fy > float64(sh-1) {
			fy = float64(sh - 1)
		}
		iy0 := int(fy)
		iy1 := iy0 + 1
		if iy1 >= sh {
			iy1 = sh - 1
		}
		wy1 := uint32(math.Round((fy - float64(iy0)) * 256.0))
		wy0 := 256 - wy1
		row0 := iy0 * src.Stride
		row1 := iy1 * src.Stride
		dRow := py * dst.Stride
		for px := x0; px < x1; px++ {
			fx := (float64(px-dx)+0.5)*scaleX - 0.5
			if fx < 0 {
				fx = 0
			}
			if fx > float64(sw-1) {
				fx = float64(sw - 1)
			}
			ix0 := int(fx)
			ix1 := ix0 + 1
			if ix1 >= sw {
				ix1 = sw - 1
			}
			wx1 := uint32(math.Round((fx - float64(ix0)) * 256.0))
			wx0 := 256 - wx1

			w00 := (wx0 * wy0) >> 8
			w10 := (wx1 * wy0) >> 8
			w01 := (wx0 * wy1) >> 8
			w11 := (wx1 * wy1) >> 8

			o00 := row0 + ix0*4
			o10 := row0 + ix1*4
			o01 := row1 + ix0*4
			o11 := row1 + ix1*4

			a00 := uint32(src.Pix[o00+3]) * w00
			a10 := uint32(src.Pix[o10+3]) * w10
			a01 := uint32(src.Pix[o01+3]) * w01
			a11 := uint32(src.Pix[o11+3]) * w11
			aSum := a00 + a10 + a01 + a11
			if aSum == 0 {
				continue
			}
			sa := ((aSum >> 8) * aMul) >> 8
			if sa == 0 {
				continue
			}
			if sa > 255 {
				sa = 255
			}
			r := (uint32(src.Pix[o00])*a00 + uint32(src.Pix[o10])*a10 + uint32(src.Pix[o01])*a01 + uint32(src.Pix[o11])*a11 + aSum/2) / aSum
			g := (uint32(src.Pix[o00+1])*a00 + uint32(src.Pix[o10+1])*a10 + uint32(src.Pix[o01+1])*a01 + uint32(src.Pix[o11+1])*a11 + aSum/2) / aSum
			b := (uint32(src.Pix[o00+2])*a00 + uint32(src.Pix[o10+2])*a10 + uint32(src.Pix[o01+2])*a01 + uint32(src.Pix[o11+2])*a11 + aSum/2) / aSum

			do := dRow + px*4
			if sa >= 254 {
				dst.Pix[do] = uint8(r)
				dst.Pix[do+1] = uint8(g)
				dst.Pix[do+2] = uint8(b)
				dst.Pix[do+3] = 255
				continue
			}
			inv := 255 - sa
			dst.Pix[do] = uint8((r*sa + uint32(dst.Pix[do])*inv + 127) >> 8)
			dst.Pix[do+1] = uint8((g*sa + uint32(dst.Pix[do+1])*inv + 127) >> 8)
			dst.Pix[do+2] = uint8((b*sa + uint32(dst.Pix[do+2])*inv + 127) >> 8)
			outA := sa + ((uint32(dst.Pix[do+3])*inv + 127) >> 8)
			if outA > 255 {
				outA = 255
			}
			dst.Pix[do+3] = uint8(outA)
		}
	}
}

func drawPNALayerScaledAlpha(dst *image.RGBA, pa *pnaAsset, idx int, dstOx, dstOy, srcOx, srcOy int, scale, alphaMul float64) {
	if pa == nil || alphaMul <= 0.001 || scale <= 0 {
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
	dx := dstOx + int(math.Round(float64(int(meta.X)-srcOx)*scale))
	dy := dstOy + int(math.Round(float64(int(meta.Y)-srcOy)*scale))
	tw := int(math.Round(float64(ci.img.Bounds().Dx()) * scale))
	th := int(math.Round(float64(ci.img.Bounds().Dy()) * scale))
	blitScaledBilinearRGBA(dst, ci.img, dx, dy, tw, th, a)
}

func (s *Session) renderDialogueBoxShirabe(dst *image.RGBA) {
	pa, err := s.assets.loadPNA("Sys_Msw.pna")
	if err == nil && pa != nil {
		// Layer 72: blue semi-transparent fill (191,4,642x156), Layer 71: staff-line frame (192,4,640x156).
		drawPNALayerScaledAlpha(dst, pa, 72, shirabeMswDstX, shirabeMswDstY, shirabeMswSrcX, 0, shirabeMswScale, s.msgOpacity)
		drawPNALayerScaledAlpha(dst, pa, 71, shirabeMswDstX, shirabeMswDstY, shirabeMswSrcX, 0, shirabeMswScale, math.Max(0.35, s.msgOpacity))
		// Place AUTO / SKIP badges cleanly above the top-left corner of the enlarged box.
		badgeX := shirabeMswDstX + 4
		if s.autoMode {
			if ci, _, ok := pa.decodeLayer(75); ok && ci != nil {
				blitRGBA(dst, ci.img, ci.opaque, badgeX, shirabeMswDstY-ci.img.Bounds().Dy()+4, 255)
				badgeX += ci.img.Bounds().Dx() + 8
			}
		}
		if s.skipMode {
			if ci, _, ok := pa.decodeLayer(76); ok && ci != nil {
				blitRGBA(dst, ci.img, ci.opaque, badgeX, shirabeMswDstY-ci.img.Bounds().Dy()+4, 255)
			}
		}
		for i, tb := range dialogueToolbarShirabe {
			active := i == s.toolbarHover ||
				(tb.action == "auto" && s.autoMode) ||
				(tb.action == "skip" && s.skipMode)
			lidx := tb.norm
			if active {
				lidx = tb.hover
			}
			drawPNALayerScaledAlpha(dst, pa, lidx, shirabeMswDstX, shirabeMswDstY, shirabeMswSrcX, 0, shirabeMswScale, 1.0)
		}
	} else {
		fillRectBlend(dst, shirabeMswDstX, shirabeMswDstY+6, 899, 218, color.RGBA{18, 28, 64, 210})
	}

	if s.curSpeaker != "" {
		s.textRuns = append(s.textRuns, core.TextRun{
			Text:    s.curSpeaker,
			X:       114,
			Y:       shirabeMswDstY + 38,
			Size:    32,
			Color:   0xFFFFE49E,
			Outline: 0xEB000000,
			Shadow:  2,
			Width:   780,
			Bold:    true,
		})
	}
	// Enlarged inner text frame spans x=114..942 (828px wide), y=589..722 (133px tall).
	// Single fixed 30px body font (27 CJK cols/line, up to 4 lines at dy=33) ensures
	// uniform typography across every sentence with zero font-size jumping or clipping.
	lines := wrapLinesCJK(s.curText, 27)
	if len(lines) > 4 {
		lines = lines[:4]
	}
	for i, ln := range lines {
		s.textRuns = append(s.textRuns, core.TextRun{
			Text:    ln,
			X:       114,
			Y:       shirabeMswDstY + 76 + int32(i*33),
			Size:    30,
			Color:   0xFFFFFFFF,
			Outline: 0xEB000000,
			Shadow:  2,
			Width:   828,
		})
	}
}

const shirabeChoiceScale = 1.35

func (s *Session) choiceRectShirabe(idx, total int) (int, int, int, int) {
	const btnW, btnH, gap = 875, 66, 22 // 648x49 scaled 1.35x for clear readability & touch
	totalH := total*btnH + (total-1)*gap
	startY := (s.screenH - totalH) / 2
	if startY < 80 {
		startY = 80
	}
	x := (s.screenW - btnW) / 2
	y := startY + idx*(btnH+gap)
	return x, y, btnW, btnH
}

func (s *Session) renderChoicesShirabe(dst *image.RGBA) {
	fillRectBlend(dst, 0, 0, s.screenW, s.screenH, color.RGBA{0, 0, 0, 128})
	paBtn, _ := s.assets.loadPNA("Sys_Select.pna")
	n := len(s.choices)
	for i, ch := range s.choices {
		bx, by, bw, bh := s.choiceRectShirabe(i, n)
		hovered := i == s.choiceHover
		if paBtn != nil {
			// L4 is the full 648x49 blue pill base; L3 is normal bracket frame;
			// L1+L2 are the golden highlight glow & bracket overlays when hovered.
			drawPNALayerScaledAlpha(dst, paBtn, 4, bx, by, 0, 0, shirabeChoiceScale, 1.0)
			if hovered {
				drawPNALayerScaledAlpha(dst, paBtn, 1, bx, by, 0, 0, shirabeChoiceScale, 1.0)
				drawPNALayerScaledAlpha(dst, paBtn, 2, bx, by, 0, 0, shirabeChoiceScale, 1.0)
			} else {
				drawPNALayerScaledAlpha(dst, paBtn, 3, bx, by, 0, 0, shirabeChoiceScale, 1.0)
			}
		} else {
			c := color.RGBA{30, 36, 62, 225}
			if hovered {
				c = color.RGBA{86, 62, 112, 240}
			}
			fillRectBlend(dst, bx, by, bw, bh, c)
		}
		col := uint32(0xFFF5F5F5)
		if hovered {
			col = 0xFFFFF2C8
		}
		s.addCenteredText(ch.Text, s.screenW/2, by+45, 32, col, 0xEB000000, 2, hovered)
	}
}

// --- 1024x768 Gallery Base & Thumbnail Helpers ---

func (s *Session) loadShirabeThumbs(pnaName string) []*cachedImg {
	if s.shirabeThumbCache == nil {
		s.shirabeThumbCache = make(map[string][]*cachedImg)
	}
	if cached, ok := s.shirabeThumbCache[pnaName]; ok {
		return cached
	}
	pa, err := s.assets.loadPNA(pnaName)
	if err != nil || pa == nil {
		s.shirabeThumbCache[pnaName] = nil
		return nil
	}
	// Each page stores a pair of contiguous 168x126 runs separated by sentinels:
	// even run = full-color unlocked, odd run = green-tinted locked; pages and slots
	// are both stored in reverse order.
	var runs [][]int
	var cur []int
	for _, m := range pa.Layers {
		if m.DataLen > 0 && m.W == 168 && m.H == 126 {
			cur = append(cur, m.Index)
		} else if len(cur) > 0 {
			runs = append(runs, cur)
			cur = nil
		}
	}
	if len(cur) > 0 {
		runs = append(runs, cur)
	}
	if len(runs) == 0 {
		s.shirabeThumbCache[pnaName] = nil
		return nil
	}
	var out []*cachedImg
	for r := len(runs) - 2; r >= 0; r -= 2 {
		run := runs[r]
		for j := len(run) - 1; j >= 0; j-- {
			if ci, _, ok := pa.decodeLayer(run[j]); ok && ci != nil {
				out = append(out, ci)
			}
		}
	}
	if len(runs)%2 == 1 {
		// Safety fallback for single-run archives.
		for j := len(runs[len(runs)-1]) - 1; j >= 0; j-- {
			if ci, _, ok := pa.decodeLayer(runs[len(runs)-1][j]); ok && ci != nil {
				out = append(out, ci)
			}
		}
	}
	s.shirabeThumbCache[pnaName] = out
	return out
}

func (s *Session) renderGalleryBaseShirabe(dst *image.RGBA, activeTab int, drawWhiteSheet bool) {
	if drawWhiteSheet {
		fillRGBA(dst, color.RGBA{240, 238, 235, 255})
	}
	gb, err := s.assets.loadPNA("SYS_GalleryBase.pna")
	if err != nil || gb == nil {
		return
	}
	if drawWhiteSheet {
		drawPNALayer(dst, gb, 45, 0, 0) // White sheet base
	}
	drawPNALayer(dst, gb, 43, 0, 0) // Header strip
	// Top 4 tabs: 0=NMS(L2), 1=CG(L8), 2=Scene(L14), 3=Music(L20)
	// +0 = active outline/fill, +1 = hover tooltip, +2 = normal gold, +3 = disabled
	tabBases := [4]int{2, 8, 14, 20}
	for t := 0; t < 4; t++ {
		base := tabBases[t]
		if t == activeTab {
			drawPNALayer(dst, gb, base, 0, 0)
		} else {
			drawPNALayer(dst, gb, base+2, 0, 0)
		}
	}
	// Top-right D.C. (Title, L27) & Fine (Quit, L32)
	drawPNALayer(dst, gb, 27, 0, 0)
	drawPNALayer(dst, gb, 32, 0, 0)
}

func (s *Session) shirabeCGPageBounds(page int) (indices []int, thPna string, thOffset int) {
	var base, p1, p2 []int
	for i, g := range s.cgMetas {
		switch {
		case g.groupID <= 82:
			base = append(base, i)
		case g.groupID <= 110:
			p1 = append(p1, i)
		default:
			p2 = append(p2, i)
		}
	}
	switch {
	case page >= 0 && page < 6:
		start := page * 16
		if start < len(base) {
			end := start + 16
			if end > len(base) {
				end = len(base)
			}
			return base[start:end], "SYS_GalleryTHCG.pna", start
		}
		return nil, "SYS_GalleryTHCG.pna", 0
	case page == 6:
		return p1, "SYS_GalleryTHCG1.pna", 0
	case page == 7:
		return p2, "SYS_GalleryTHCG2.pna", 0
	}
	return nil, "SYS_GalleryTHCG.pna", 0
}

func (s *Session) shirabeCGSlotXY(slot int) (int, int) {
	return 103 + (slot%4)*216, 116 + (slot/4)*138
}

func (s *Session) renderGalleryCGShirabe(dst *image.RGBA) {
	s.bgMoviePath = ""
	gcg, _ := s.assets.loadPNA("SYS_GalleryCg.pna")
	if gcg != nil {
		drawPNALayer(dst, gcg, 140, 0, 0)
		s.renderGalleryBaseShirabe(dst, 1, false)
	} else {
		s.renderGalleryBaseShirabe(dst, 1, true)
	}
	if gcg != nil {
		// Page buttons: 1..6 (base L37,32,27,22,17,12), 性宴パッチ (L7), 蹂躙パッチ (L2)
		for p := 0; p < 6; p++ {
			base := 37 - p*5
			if p == s.galleryPage {
				drawPNALayer(dst, gcg, base+1, 0, 0) // red active
			} else {
				drawPNALayer(dst, gcg, base+2, 0, 0) // gray normal
			}
		}
		if s.galleryPage == 6 {
			drawPNALayer(dst, gcg, 8, 0, 0)
		} else {
			drawPNALayer(dst, gcg, 9, 0, 0)
		}
		if s.galleryPage == 7 {
			drawPNALayer(dst, gcg, 3, 0, 0)
		} else {
			drawPNALayer(dst, gcg, 4, 0, 0)
		}
	}

	if s.galleryPage < 0 {
		s.galleryPage = 0
	}
	if s.galleryPage > 7 {
		s.galleryPage = 7
	}
	idxs, thName, thOff := s.shirabeCGPageBounds(s.galleryPage)
	thumbs := s.loadShirabeThumbs(thName)

	for slot, gi := range idxs {
		if slot >= 16 {
			break
		}
		tx, ty := s.shirabeCGSlotXY(slot)
		if gcg != nil {
			frameBase := 134 - slot*6
			if slot == s.uiHover {
				drawPNALayer(dst, gcg, frameBase, 0, 0) // green hover frame
			} else {
				drawPNALayer(dst, gcg, frameBase+2, 0, 0) // white normal frame
			}
		}
		tIdx := thOff + slot
		if tIdx >= 0 && tIdx < len(thumbs) && thumbs[tIdx] != nil {
			blitRGBA(dst, thumbs[tIdx].img, thumbs[tIdx].opaque, tx, ty, 255)
		} else if thumb := s.getOrBuildCGThumb(gi); thumb != nil {
			blitScaledRGBA(dst, thumb, tx, ty, 168, 126, 255)
		} else {
			fillRectBlend(dst, tx, ty, 168, 126, color.RGBA{34, 30, 44, 230})
			s.addCenteredText(s.cgMetas[gi].name, tx+84, ty+70, 16, 0xFFFFE096, 0xEB000000, 1, true)
		}
	}
}

func (s *Session) shirabeReplayPageBounds(page int) (indices []int, thPna string, thOffset int) {
	var base, p1, p2 []int
	for i, r := range s.replays {
		switch {
		case r.id <= 61:
			base = append(base, i)
		case r.id < 80:
			p1 = append(p1, i)
		default:
			p2 = append(p2, i)
		}
	}
	switch {
	case page >= 0 && page < 4:
		start := page * 16
		if start < len(base) {
			end := start + 16
			if end > len(base) {
				end = len(base)
			}
			return base[start:end], "SYS_GalleryTHReplay.pna", start
		}
		return nil, "SYS_GalleryTHReplay.pna", 0
	case page == 4:
		return p1, "SYS_GalleryTHReplay1.pna", 0
	case page == 5:
		return p2, "SYS_GalleryTHReplay2.pna", 0
	}
	return nil, "SYS_GalleryTHReplay.pna", 0
}

func (s *Session) renderGalleryReplayShirabe(dst *image.RGBA) {
	s.bgMoviePath = ""
	grep, _ := s.assets.loadPNA("SYS_GalleryReplay.pna")
	if grep != nil {
		drawPNALayer(dst, grep, 139, 0, 0)
	} else {
		fillRGBA(dst, color.RGBA{240, 238, 235, 255})
	}
	if gb, _ := s.assets.loadPNA("SYS_GalleryBase.pna"); gb != nil {
		drawPNALayer(dst, gb, 43, 0, 0)
		for t, base := range [4]int{2, 8, 14, 20} {
			if t == 2 {
				drawPNALayer(dst, gb, base, 0, 0)
			} else {
				drawPNALayer(dst, gb, base+2, 0, 0)
			}
		}
		drawPNALayer(dst, gb, 27, 0, 0)
		drawPNALayer(dst, gb, 32, 0, 0)
	}
	if grep != nil {
		// Pages 1..4 (L37, 32, 27, 22), 性宴パッチ (L7 at 547,668), 蹂躙パッチ (L2 at 671,668)
		for p := 0; p < 4; p++ {
			base := 37 - p*5
			if p == s.galleryPage {
				drawPNALayer(dst, grep, base+1, 0, 0)
			} else {
				drawPNALayer(dst, grep, base+2, 0, 0)
			}
		}
		if s.galleryPage == 4 {
			drawPNALayer(dst, grep, 8, 0, 0)
		} else {
			drawPNALayer(dst, grep, 9, 0, 0)
		}
		if s.galleryPage == 5 {
			drawPNALayer(dst, grep, 3, 0, 0)
		} else {
			drawPNALayer(dst, grep, 4, 0, 0)
		}
	}

	if s.galleryPage < 0 {
		s.galleryPage = 0
	}
	if s.galleryPage > 5 {
		s.galleryPage = 5
	}
	idxs, thName, thOff := s.shirabeReplayPageBounds(s.galleryPage)
	thumbs := s.loadShirabeThumbs(thName)

	for slot, ri := range idxs {
		if slot >= 16 {
			break
		}
		tx, ty := s.shirabeCGSlotXY(slot)
		if grep != nil {
			frameBase := 133 - slot*6
			if slot == s.uiHover {
				drawPNALayer(dst, grep, frameBase, 0, 0)
			} else {
				drawPNALayer(dst, grep, frameBase+2, 0, 0)
			}
		}
		tIdx := thOff + slot
		if tIdx >= 0 && tIdx < len(thumbs) && thumbs[tIdx] != nil {
			blitRGBA(dst, thumbs[tIdx].img, thumbs[tIdx].opaque, tx, ty, 255)
		} else {
			fillRectBlend(dst, tx, ty, 168, 126, color.RGBA{34, 30, 44, 230})
			s.addCenteredText(s.replays[ri].title, tx+84, ty+70, 16, 0xFFFFE096, 0xEB000000, 1, true)
		}
	}
}

// --- 1024x768 BGM Gallery (19 tracks: shirabe01..17, shirabeed, shirabeop) ---

var shirabeBGMFiles = [19]string{
	"shirabe01.ogg", "shirabe02.ogg", "shirabe03.ogg", "shirabe04.ogg", "shirabe05.ogg",
	"shirabe06.ogg", "shirabe07.ogg", "shirabe08.ogg", "shirabe09.ogg", "shirabe10.ogg",
	"shirabe11.ogg", "shirabe12.ogg", "shirabe13.ogg", "shirabe14.ogg", "shirabe15.ogg",
	"shirabe16.ogg", "shirabe17.ogg", "shirabeed.ogg", "shirabeop.ogg",
}

var shirabeBGMButtonBases = [19]int{
	109, 103, 97, 91, 85, 79, 73, 67, 61, 55,
	49, 43, 37, 31, 25, 19, 13, 7, 1,
}

func shirabeBGMBtnRect(i int) (int, int, int, int) {
	if i < 10 {
		return 406, 128 + i*51, 64, 40
	}
	return 803, 128 + (i-10)*51, 64, 40
}

func (s *Session) renderGalleryBGMShirabe(dst *image.RGBA) {
	s.bgMoviePath = ""
	gbgm, _ := s.assets.loadPNA("SYS_GalleryBGM.pna")
	if gbgm == nil {
		fillRGBA(dst, color.RGBA{240, 238, 235, 255})
		return
	}
	drawPNALayer(dst, gbgm, 121, 0, 0)
	drawPNALayer(dst, gbgm, 120, 0, 0) // BGM 01..19 labels
	if gb, _ := s.assets.loadPNA("SYS_GalleryBase.pna"); gb != nil {
		drawPNALayer(dst, gb, 43, 0, 0)
		for t, base := range [4]int{2, 8, 14, 20} {
			if t == 3 {
				drawPNALayer(dst, gb, base, 0, 0)
			} else {
				drawPNALayer(dst, gb, base+2, 0, 0)
			}
		}
		drawPNALayer(dst, gb, 27, 0, 0)
		drawPNALayer(dst, gb, 32, 0, 0)
	}
	for i := 0; i < 19; i++ {
		base := shirabeBGMButtonBases[i]
		playing := strings.EqualFold(s.bgmFile, shirabeBGMFiles[i])
		if playing {
			drawPNALayer(dst, gbgm, base, 0, 0) // green play active
		} else if i == s.uiHover {
			drawPNALayer(dst, gbgm, base+1, 0, 0) // red hover note
		} else {
			drawPNALayer(dst, gbgm, base+2, 0, 0) // white normal note
		}
	}
	// Stop button at (480, 675, 64x40)
	if s.bgmFile != "" {
		drawPNALayer(dst, gbgm, 115, 0, 0)
	} else {
		drawPNALayer(dst, gbgm, 117, 0, 0)
	}
}

// --- 1024x768 Multi-Page Config (sys_config_base + P1 System / P2 Text / P3 Sound / P4 SaveLoad / P6 Shortcut) ---

func (s *Session) renderConfigBaseShirabe(dst *image.RGBA, activeTab int) {
	cb, _ := s.assets.loadPNA("sys_config_base.pna")
	if cb == nil {
		return
	}
	drawPNALayer(dst, cb, 76, 0, 0) // Top bar (0,2 1024x34)
	// Tabs: 0=System(3), 1=Text(9), 2=Sound(15), 3=Shortcut(33), 4=Save(21), 5=Load(27)
	tabSpecs := [6]int{3, 9, 15, 33, 21, 27}
	for t, base := range tabSpecs {
		if t == 4 && s.uiReturnToTitle {
			drawPNALayer(dst, cb, base+3, 0, 0) // disable Save from title
			continue
		}
		if t == activeTab {
			drawPNALayer(dst, cb, base, 0, 0) // active white-outlined tab
		} else {
			drawPNALayer(dst, cb, base+2, 0, 0) // normal gold tab
		}
	}
	// Right-top icons: Default (806, L46), Return (858, L51), Title D.C. (908, L61), Quit Fine (960, L66)
	drawPNALayer(dst, cb, 46, 0, 0)
	drawPNALayer(dst, cb, 51, 0, 0)
	drawPNALayer(dst, cb, 61, 0, 0)
	drawPNALayer(dst, cb, 66, 0, 0)
}

func (s *Session) renderConfigSystemShirabe(dst *image.RGBA) {
	s.bgMoviePath = ""
	cp1, _ := s.assets.loadPNA("sys_config_P1.pna")
	if cp1 != nil {
		drawPNALayer(dst, cp1, 231, 0, 0) // Staff-sheet BG
		drawPNALayer(dst, cp1, 1, 0, 0)   // Original Japanese labels
		// 着衣切り替え 3-state buttons at y=614: 着衣 (L172/174, 0), 下着 (L178/180, 2), 裸 (L184/186, 1)
		if s.castoffState == 0 {
			drawPNALayer(dst, cp1, 172, 0, 0)
		} else {
			drawPNALayer(dst, cp1, 174, 0, 0)
		}
		if s.castoffState == 2 {
			drawPNALayer(dst, cp1, 178, 0, 0)
		} else {
			drawPNALayer(dst, cp1, 180, 0, 0)
		}
		if s.castoffState == 1 {
			drawPNALayer(dst, cp1, 184, 0, 0)
		} else {
			drawPNALayer(dst, cp1, 186, 0, 0)
		}
	} else {
		fillRGBA(dst, color.RGBA{240, 238, 235, 255})
	}
	s.renderConfigBaseShirabe(dst, 0)

	// Interactive KizunaEngine controls placed neatly over unused PC-only desktop slots.
	rows := []struct {
		label string
		on    bool
		y     int
	}{
		{"显示对话框边框", s.showMessageFrame, 148},
		{"自动推进 (AUTO)", s.autoMode, 252},
		{"全 CG / 回想解锁", s.fullUnlock, 392},
	}
	for _, r := range rows {
		fillRectBlend(dst, 144, r.y, 196, 36, color.RGBA{34, 28, 40, 215})
		s.textRuns = append(s.textRuns, core.TextRun{
			Text: r.label, X: 152, Y: int32(r.y + 26), Size: 21, Color: 0xFFFFF4DC, Outline: 0xEB000000, Shadow: 1,
		})
		onBg, offBg := color.RGBA{56, 52, 66, 220}, color.RGBA{56, 52, 66, 220}
		if r.on {
			onBg = color.RGBA{176, 52, 64, 240}
		} else {
			offBg = color.RGBA{116, 88, 56, 240}
		}
		fillRectBlend(dst, 344, r.y, 68, 36, onBg)
		s.addCenteredText("开", 378, r.y+26, 21, 0xFFFFFFFF, 0xEB000000, 1, r.on)
		fillRectBlend(dst, 418, r.y, 68, 36, offBg)
		s.addCenteredText("关", 452, r.y+26, 21, 0xFFFFFFFF, 0xEB000000, 1, !r.on)
	}
	// Host settings shortcut button -> safely routed to /game-settings.
	fillRectBlend(dst, 154, 510, 324, 46, color.RGBA{58, 44, 72, 235})
	s.addCenteredText("打开 KizunaEngine 引擎设置", 316, 541, 22, 0xFFFFF0D0, 0xEB000000, 1, true)
	s.addCenteredText("右下角「着衣 / 下着 / 裸」控制立绘脱衣状态 (var[200])", 685, 668, 18, 0xFF3A3038, 0, 0, false)
}

type shirabeSliderSpec struct {
	x, y int
	get  func(*Session) float64
	set  func(*Session, float64)
}

var shirabeTextSliders = []shirabeSliderSpec{
	{x: 280, y: 156, get: func(s *Session) float64 { return s.msgSpeed }, set: func(s *Session, v float64) { s.msgSpeed = v }},
	{x: 280, y: 253, get: func(s *Session) float64 { return s.msgOpacity }, set: func(s *Session, v float64) { s.msgOpacity = v }},
	{x: 674, y: 288, get: func(s *Session) float64 { return s.autoSpeed }, set: func(s *Session, v float64) { s.autoSpeed = v }},
}

var shirabeSoundSliders = []shirabeSliderSpec{
	{x: 278, y: 153, get: func(s *Session) float64 { return s.masterVol }, set: func(s *Session, v float64) { s.masterVol = v; s.applyAudioVolumes() }},
	{x: 278, y: 222, get: func(s *Session) float64 { return s.bgmVol }, set: func(s *Session, v float64) { s.bgmVol = v; s.applyAudioVolumes() }},
	{x: 278, y: 290, get: func(s *Session) float64 { return s.seVol }, set: func(s *Session, v float64) { s.seVol = v; s.applyAudioVolumes() }},
	{x: 278, y: 359, get: func(s *Session) float64 { return s.seVol }, set: func(s *Session, v float64) { s.seVol = v; s.applyAudioVolumes() }},
	{x: 278, y: 427, get: func(s *Session) float64 { return s.masterVol }, set: func(s *Session, v float64) { s.masterVol = v; s.applyAudioVolumes() }},
	{x: 278, y: 496, get: func(s *Session) float64 { return s.voiceVol }, set: func(s *Session, v float64) { s.voiceVol = v; s.applyAudioVolumes() }},
	{x: 278, y: 564, get: func(s *Session) float64 { return s.voiceVol }, set: func(s *Session, v float64) { s.voiceVol = v; s.applyAudioVolumes() }},
	{x: 278, y: 633, get: func(s *Session) float64 { return s.voiceVol }, set: func(s *Session, v float64) { s.voiceVol = v; s.applyAudioVolumes() }},
}

func (s *Session) drawShirabeSlider(dst *image.RGBA, pa *pnaAsset, knobIdx int, sl shirabeSliderSpec) {
	const trackW = 174
	val := clamp01(sl.get(s))
	fillW := int(math.Round(val * float64(trackW)))
	fillRectBlend(dst, sl.x+2, sl.y+7, trackW, 6, color.RGBA{45, 42, 54, 180})
	if fillW > 0 {
		fillRectBlend(dst, sl.x+2, sl.y+7, fillW, 6, color.RGBA{46, 134, 178, 240})
	}
	kx := sl.x + int(math.Round(val*float64(trackW-16)))
	if pa != nil {
		if ci, _, ok := pa.decodeLayer(knobIdx); ok && ci != nil {
			blitRGBA(dst, ci.img, ci.opaque, kx, sl.y, 255)
		} else {
			fillRectBlend(dst, kx, sl.y, 18, 18, color.RGBA{92, 198, 232, 255})
		}
	} else {
		fillRectBlend(dst, kx, sl.y, 18, 18, color.RGBA{92, 198, 232, 255})
	}
	s.textRuns = append(s.textRuns, core.TextRun{
		Text:    fmt.Sprintf("%d%%", int(math.Round(val*100))),
		X:       int32(sl.x + trackW + 14),
		Y:       int32(sl.y + 17),
		Size:    18,
		Color:   0xFF28222C,
		Outline: 0,
	})
}

func (s *Session) renderConfigTextShirabe(dst *image.RGBA) {
	s.bgMoviePath = ""
	if cp1, _ := s.assets.loadPNA("sys_config_P1.pna"); cp1 != nil {
		drawPNALayer(dst, cp1, 231, 0, 0)
	}
	cp2, _ := s.assets.loadPNA("sys_config_P2.pna")
	if cp2 != nil {
		drawPNALayer(dst, cp2, 1, 0, 0)
		drawPNALayer(dst, cp2, 2, 0, 0)
		// Skip toggles: すべて (L23/25), 既読のみ (L29/31)
		if s.skipAll {
			drawPNALayer(dst, cp2, 23, 0, 0)
			drawPNALayer(dst, cp2, 31, 0, 0)
		} else {
			drawPNALayer(dst, cp2, 25, 0, 0)
			drawPNALayer(dst, cp2, 29, 0, 0)
		}
		// Checkboxes: ceaseSkipOnChoice (L36 checked / L35 unchecked), ceaseAutoOnChoice (L51/50)
		if s.ceaseSkipOnChoice {
			drawPNALayer(dst, cp2, 36, 0, 0)
		} else {
			drawPNALayer(dst, cp2, 35, 0, 0)
		}
		if s.ceaseAutoOnChoice {
			drawPNALayer(dst, cp2, 51, 0, 0)
		} else {
			drawPNALayer(dst, cp2, 50, 0, 0)
		}
		// Read message color: 変える (L58/60), 変えない (L64/66)
		if s.readMsgColor {
			drawPNALayer(dst, cp2, 58, 0, 0)
			drawPNALayer(dst, cp2, 66, 0, 0)
		} else {
			drawPNALayer(dst, cp2, 60, 0, 0)
			drawPNALayer(dst, cp2, 64, 0, 0)
		}
		// Live message sample preview box (L90 blue bg + L89 frame)
		drawPNALayerAlpha(dst, cp2, 90, 0, 0, s.msgOpacity)
		drawPNALayerAlpha(dst, cp2, 89, 0, 0, math.Max(0.35, s.msgOpacity))
	}
	s.renderConfigBaseShirabe(dst, 1)
	for _, sl := range shirabeTextSliders {
		s.drawShirabeSlider(dst, cp2, 5, sl)
	}
	col := uint32(0xFFFFFFFF)
	if s.readMsgColor {
		col = 0xFFFFF2C8
	}
	s.textRuns = append(s.textRuns, core.TextRun{
		Text:    "【预览文本】拖动滑条即时调节对话框透明度与速度。",
		X:       228,
		Y:       572,
		Size:    26,
		Color:   col,
		Outline: 0xEB000000,
		Shadow:  2,
		Width:   594,
	})
}

func (s *Session) renderConfigSoundShirabe(dst *image.RGBA) {
	s.bgMoviePath = ""
	cp3, _ := s.assets.loadPNA("sys_config_P3.pna")
	if cp3 != nil {
		drawPNALayer(dst, cp3, 247, 0, 0)
		drawPNALayer(dst, cp3, 1, 0, 0)
	}
	s.renderConfigBaseShirabe(dst, 2)
	for _, sl := range shirabeSoundSliders {
		s.drawShirabeSlider(dst, cp3, 4, sl)
	}
	fillRectBlend(dst, 556, 426, 316, 46, color.RGBA{58, 44, 72, 235})
	s.addCenteredText("打开 KizunaEngine 引擎设置", 714, 457, 22, 0xFFFFF0D0, 0xEB000000, 1, true)
	s.addCenteredText("左侧依次为：总音量 / BGM / SE / 系统SE / 视频 / 语音 / 系统语音 / BGV", 686, 516, 17, 0xFF3A3038, 0, 0, false)
}

func (s *Session) renderConfigShortcutShirabe(dst *image.RGBA) {
	s.bgMoviePath = ""
	if cp1, _ := s.assets.loadPNA("sys_config_P1.pna"); cp1 != nil {
		drawPNALayer(dst, cp1, 231, 0, 0)
	}
	if cp6, _ := s.assets.loadPNA("sys_config_P6.pna"); cp6 != nil {
		drawPNALayer(dst, cp6, 0, 0, 0)
	}
	s.renderConfigBaseShirabe(dst, 3)
}

func saveShirabeSlotRect(i int) (int, int, int, int) {
	col, row := i%5, i/5
	return 128 + col*154, 153 + row*218, 153, 191
}

func (s *Session) renderConfigSaveLoadShirabe(dst *image.RGBA) {
	s.bgMoviePath = ""
	activeTab := 4
	if s.uiMode == uiLoad {
		activeTab = 5
	}
	cp4, _ := s.assets.loadPNA("sys_config_P4.pna")
	if cp4 != nil {
		drawPNALayer(dst, cp4, 699, 0, 0)
		if s.uiMode == uiSave {
			drawPNALayer(dst, cp4, 13, 0, 0) // セーブ
		} else {
			drawPNALayer(dst, cp4, 464, 0, 0) // ロード
		}
		drawPNALayer(dst, cp4, 631, 0, 0) // ページ
		for p := 0; p < 10; p++ {
			base := 633 + p*6
			if p == s.savePage {
				drawPNALayer(dst, cp4, base, 0, 0) // red circle active
			} else {
				drawPNALayer(dst, cp4, base+2, 0, 0) // normal number
			}
		}
	}
	s.renderConfigBaseShirabe(dst, activeTab)

	slots := s.Slots()
	start := s.savePage * 10
	for i := 0; i < 10; i++ {
		idx := start + i
		if idx >= len(slots) {
			break
		}
		x, y, w, h := saveShirabeSlotRect(i)
		if cp4 != nil {
			if i == s.uiHover {
				if s.uiMode == uiSave {
					drawPNALayer(dst, cp4, 439+i, 0, 0) // red save hover
				} else {
					drawPNALayer(dst, cp4, 618+i, 0, 0) // green load hover
				}
			} else {
				drawPNALayer(dst, cp4, 451+i, 0, 0) // soft gray card
			}
		} else {
			fillRectBlend(dst, x, y, w, h, color.RGBA{235, 230, 224, 240})
		}

		sl := slots[idx]
		header := fmt.Sprintf("NO.%02d", idx+1)
		s.textRuns = append(s.textRuns, core.TextRun{
			Text: header, X: int32(x + 10), Y: int32(y + 23), Size: 18, Color: 0xFF3A2830, Bold: true,
		})
		if sl.Exists {
			fillRectBlend(dst, x+10, y+30, 133, 72, color.RGBA{42, 34, 52, 225})
			s.textRuns = append(s.textRuns, core.TextRun{
				Text: sl.Title, X: int32(x + 14), Y: int32(y + 53), Size: 17, Color: 0xFFFFE096, Width: 125, Bold: true,
			})
			dateStr := sl.SavedAt
			if len(dateStr) > 16 {
				dateStr = dateStr[5:16]
			}
			s.textRuns = append(s.textRuns, core.TextRun{
				Text: dateStr, X: int32(x + 14), Y: int32(y + 84), Size: 15, Color: 0xFFDAD4E0, Width: 125,
			})
			lines := wrapLinesCJK(sl.Summary, 7)
			if len(lines) > 3 {
				lines = lines[:3]
			}
			for li, ln := range lines {
				s.textRuns = append(s.textRuns, core.TextRun{
					Text: ln, X: int32(x + 10), Y: int32(y + 124 + li*22), Size: 17, Color: 0xFF28222C, Width: 133,
				})
			}
		} else {
			s.addCenteredText("NO DATA", x+w/2, y+h/2+6, 18, 0xFF8C8490, 0, 0, false)
		}
	}
}

// --- CastOff live refresh helper ---

func (s *Session) applyCastOffState(st int) {
	s.castoffState = st
	s.vars[200] = float32(st)
	s.saveConfig()
	if !s.inTitle && len(s.stack) > 0 && s.assets != nil && s.assets.hasScript("CastOffCall") {
		if sc, err := s.getScript("CastOffCall"); err == nil {
			baseDepth := len(s.stack)
			s.stack = append(s.stack, callFrame{script: sc, pc: 0})
			for steps := 0; steps < 24576 && len(s.stack) > baseDepth; steps++ {
				fr := &s.stack[len(s.stack)-1]
				if fr.pc >= len(fr.script.Code) {
					s.stack = s.stack[:len(s.stack)-1]
					continue
				}
				ins := fr.script.Code[fr.pc]
				fr.pc++
				if ins.Op == 0x05 || ins.Op == 0xFF {
					s.stack = s.stack[:len(s.stack)-1]
					continue
				}
				_, _ = s.execInstr(ins)
			}
			if len(s.stack) > baseDepth {
				s.stack = s.stack[:baseDepth]
			}
		}
	}
	s.dirty = true
}

// --- Pointer Hover / Drag / Click Dispatch for Shirabe 1024 ---

func (s *Session) handleShirabeSliderAt(px, py int, list []shirabeSliderSpec) bool {
	for _, sl := range list {
		if px >= sl.x-16 && px <= sl.x+190 && py >= sl.y-12 && py <= sl.y+30 {
			v := clamp01(float64(px-sl.x) / 174.0)
			sl.set(s, v)
			s.dirty = true
			return true
		}
	}
	return false
}

func (s *Session) updateUIHoverShirabe(px, py int, playHover bool) {
	hov := -1
	switch s.uiMode {
	case uiGalleryCG, uiGalleryReplay:
		for slot := 0; slot < 16; slot++ {
			tx, ty := s.shirabeCGSlotXY(slot)
			if px >= tx-15 && px < tx+185 && py >= ty-4 && py < ty+130 {
				hov = slot
				break
			}
		}
	case uiGalleryBGM:
		for i := 0; i < 19; i++ {
			x, y, w, h := shirabeBGMBtnRect(i)
			if px >= x && px < x+w && py >= y && py < y+h {
				hov = i
				break
			}
		}
	case uiSave, uiLoad:
		for i := 0; i < 10; i++ {
			x, y, w, h := saveShirabeSlotRect(i)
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

func (s *Session) handleUIClickShirabe(px, py int) (core.Step, error) {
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

	// 2. Gallery screens (CG / Replay / BGM)
	if s.uiMode == uiGalleryCG || s.uiMode == uiGalleryReplay || s.uiMode == uiGalleryBGM {
		// Top bar tabs (y=0..42)
		if py >= 0 && py <= 44 {
			if px >= 25 && px < 129 {
				s.playUIOkSE()
				s.uiMode = uiGalleryReplay
				s.galleryPage = 0
				s.dirty = true
				return s.step, nil
			}
			if px >= 129 && px < 230 {
				s.playUIOkSE()
				s.uiMode = uiGalleryCG
				s.galleryPage = 0
				s.dirty = true
				return s.step, nil
			}
			if px >= 230 && px < 333 {
				s.playUIOkSE()
				s.uiMode = uiGalleryReplay
				s.galleryPage = 0
				s.dirty = true
				return s.step, nil
			}
			if px >= 333 && px < 435 {
				s.playUIOkSE()
				s.uiMode = uiGalleryBGM
				s.dirty = true
				return s.step, nil
			}
			if px >= 906 && px < 960 {
				s.playUICancelSE()
				s.closeUI()
				return s.step, nil
			}
			if px >= 960 && px <= 1024 {
				s.stopAudioAll()
				s.requestHost("exit")
				return s.step, nil
			}
		}
		switch s.uiMode {
		case uiGalleryCG:
			if py >= 660 && py <= 702 {
				for p := 0; p < 6; p++ {
					bx := 419 + p*32
					if px >= bx-2 && px < bx+30 {
						s.playUIOkSE()
						s.galleryPage = p
						s.dirty = true
						return s.step, nil
					}
				}
				if px >= 611 && px <= 729 {
					s.playUIOkSE()
					s.galleryPage = 6
					s.dirty = true
					return s.step, nil
				}
				if px >= 735 && px <= 853 {
					s.playUIOkSE()
					s.galleryPage = 7
					s.dirty = true
					return s.step, nil
				}
			}
			idxs, _, _ := s.shirabeCGPageBounds(s.galleryPage)
			for slot, gi := range idxs {
				tx, ty := s.shirabeCGSlotXY(slot)
				if px >= tx-15 && px < tx+185 && py >= ty-4 && py < ty+130 {
					s.playUIOkSE()
					s.galleryGroupIdx = gi
					s.galleryVarIdx = 0
					s.uiMode = uiGalleryCGView
					s.syncGalleryCGMovie()
					s.dirty = true
					return s.step, nil
				}
			}
		case uiGalleryReplay:
			if py >= 660 && py <= 702 {
				for p := 0; p < 4; p++ {
					bx := 419 + p*32
					if px >= bx-2 && px < bx+30 {
						s.playUIOkSE()
						s.galleryPage = p
						s.dirty = true
						return s.step, nil
					}
				}
				if px >= 547 && px <= 665 {
					s.playUIOkSE()
					s.galleryPage = 4
					s.dirty = true
					return s.step, nil
				}
				if px >= 671 && px <= 789 {
					s.playUIOkSE()
					s.galleryPage = 5
					s.dirty = true
					return s.step, nil
				}
			}
			idxs, _, _ := s.shirabeReplayPageBounds(s.galleryPage)
			for slot, ri := range idxs {
				tx, ty := s.shirabeCGSlotXY(slot)
				if px >= tx-15 && px < tx+185 && py >= ty-4 && py < ty+130 {
					return s.startReplay(ri)
				}
			}
		case uiGalleryBGM:
			for i := 0; i < 19; i++ {
				x, y, w, h := shirabeBGMBtnRect(i)
				if px >= x-4 && px < x+w+4 && py >= y-4 && py < y+h+4 {
					s.playBGM(shirabeBGMFiles[i])
					s.dirty = true
					return s.step, nil
				}
			}
			if px >= 474 && px <= 550 && py >= 668 && py <= 722 {
				s.playUICancelSE()
				s.stopBGM("*")
				s.dirty = true
				return s.step, nil
			}
		}
		return s.step, nil
	}

	// 3. Multi-page config top tabs & icons (y=0..44)
	if py >= 0 && py <= 44 {
		switch {
		case px >= 25 && px < 129:
			s.playUIOkSE()
			s.uiMode = uiConfigSystem
			s.dirty = true
			return s.step, nil
		case px >= 129 && px < 230:
			s.playUIOkSE()
			s.uiMode = uiConfigText
			s.dirty = true
			return s.step, nil
		case px >= 230 && px < 333:
			s.playUIOkSE()
			s.uiMode = uiConfigSound
			s.dirty = true
			return s.step, nil
		case px >= 333 && px < 435:
			s.playUIOkSE()
			s.uiMode = uiConfigShortcut
			s.dirty = true
			return s.step, nil
		case px >= 538 && px < 639:
			if s.uiReturnToTitle {
				s.playUICancelSE()
				return s.step, nil
			}
			s.playUIOkSE()
			s.uiMode = uiSave
			s.dirty = true
			return s.step, nil
		case px >= 639 && px < 743:
			s.playUIOkSE()
			s.uiMode = uiLoad
			s.dirty = true
			return s.step, nil
		case px >= 804 && px < 858: // Default
			s.masterVol = 1.0
			s.bgmVol = 0.85
			s.seVol = 0.90
			s.voiceVol = 0.95
			s.msgSpeed = 0.85
			s.msgOpacity = 0.92
			s.autoSpeed = 0.50
			s.readMsgColor = true
			s.skipAll = true
			s.ceaseSkipOnChoice = true
			s.ceaseAutoOnChoice = false
			s.applyAudioVolumes()
			s.applyCastOffState(0)
			s.playUICancelSE()
			return s.step, nil
		case px >= 858 && px < 908: // Return
			s.playUICancelSE()
			s.closeUI()
			return s.step, nil
		case px >= 908 && px < 960: // D.C. Title
			s.saveConfig()
			s.enterTitle()
			return s.step, nil
		case px >= 960 && px <= 1024: // Fine Quit
			s.stopAudioAll()
			s.requestHost("exit")
			return s.step, nil
		}
	}

	switch s.uiMode {
	case uiConfigSystem:
		if px >= 344 && px <= 412 {
			if py >= 148 && py <= 184 {
				s.playUIOkSE()
				s.showMessageFrame = true
				s.dirty = true
				return s.step, nil
			}
			if py >= 252 && py <= 288 && !s.autoMode {
				s.playUIOkSE()
				s.requestHost("auto")
				return s.step, nil
			}
			if py >= 392 && py <= 428 {
				s.playUIOkSE()
				s.fullUnlock = true
				s.dirty = true
				return s.step, nil
			}
		}
		if px >= 418 && px <= 486 {
			if py >= 148 && py <= 184 {
				s.playUIOkSE()
				s.showMessageFrame = false
				s.dirty = true
				return s.step, nil
			}
			if py >= 252 && py <= 288 && s.autoMode {
				s.playUIOkSE()
				s.requestHost("auto")
				return s.step, nil
			}
			if py >= 392 && py <= 428 {
				s.playUIOkSE()
				s.fullUnlock = false
				s.dirty = true
				return s.step, nil
			}
		}
		if px >= 154 && px <= 478 && py >= 510 && py <= 556 {
			s.playUIOkSE()
			s.saveConfig()
			s.requestHost("settings")
			return s.step, nil
		}
		// 着衣切り替え buttons (y=608..646): 着衣 (0), 下着 (2), 裸 (1)
		if py >= 608 && py <= 646 {
			if px >= 560 && px < 668 {
				s.playUIOkSE()
				s.applyCastOffState(0)
				return s.step, nil
			}
			if px >= 668 && px < 778 {
				s.playUIOkSE()
				s.applyCastOffState(2)
				return s.step, nil
			}
			if px >= 778 && px < 890 {
				s.playUIOkSE()
				s.applyCastOffState(1)
				return s.step, nil
			}
		}
	case uiConfigText:
		if s.handleShirabeSliderAt(px, py, shirabeTextSliders) {
			s.playUIOkSE()
			return s.step, nil
		}
		if py >= 142 && py <= 180 {
			if px >= 610 && px <= 746 {
				s.playUIOkSE()
				s.skipAll = true
				s.dirty = true
				return s.step, nil
			}
			if px >= 752 && px <= 888 {
				s.playUIOkSE()
				s.skipAll = false
				s.dirty = true
				return s.step, nil
			}
		}
		if px >= 640 && px <= 850 && py >= 182 && py <= 218 {
			s.playUIOkSE()
			s.ceaseSkipOnChoice = !s.ceaseSkipOnChoice
			s.dirty = true
			return s.step, nil
		}
		if px >= 640 && px <= 850 && py >= 316 && py <= 352 {
			s.playUIOkSE()
			s.ceaseAutoOnChoice = !s.ceaseAutoOnChoice
			s.dirty = true
			return s.step, nil
		}
		if py >= 412 && py <= 450 {
			if px >= 610 && px <= 746 {
				s.playUIOkSE()
				s.readMsgColor = true
				s.dirty = true
				return s.step, nil
			}
			if px >= 752 && px <= 888 {
				s.playUIOkSE()
				s.readMsgColor = false
				s.dirty = true
				return s.step, nil
			}
		}
	case uiConfigSound:
		if s.handleShirabeSliderAt(px, py, shirabeSoundSliders) {
			s.playUIOkSE()
			return s.step, nil
		}
		if px >= 556 && px <= 872 && py >= 426 && py <= 472 {
			s.playUIOkSE()
			s.saveConfig()
			s.requestHost("settings")
			return s.step, nil
		}
	case uiSave, uiLoad:
		if py >= 608 && py <= 646 {
			for p := 0; p < 10; p++ {
				bx := 353 + p*32
				if px >= bx-2 && px < bx+30 {
					s.playUIOkSE()
					s.savePage = p
					s.dirty = true
					return s.step, nil
				}
			}
		}
		for i := 0; i < 10; i++ {
			x, y, w, h := saveShirabeSlotRect(i)
			if px >= x && px < x+w && py >= y && py < y+h {
				slot := uint32(s.savePage*10 + i)
				if s.uiMode == uiSave {
					_ = s.Save(slot, "")
					s.playUIOkSE()
					s.closeUI()
					return s.step, nil
				}
				if step, err := s.Load(slot); err == nil {
					s.playUIOkSE()
					return step, nil
				}
				s.playUICancelSE()
				return s.step, nil
			}
		}
	}
	return s.step, nil
}

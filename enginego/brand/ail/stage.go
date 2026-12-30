package ail

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"time"
	"unicode"
	"unsafe"

	"kizuna/enginego/core"
)

const (
	screenWidth  = 800
	screenHeight = 600
	maxButtons   = 128
)

type bgSpec struct {
	Solid    bool `json:"solid"`
	ColorIdx int  `json:"color_idx"` // 0=black, 1=white
	GallID   int  `json:"gall_id"`
	Valid    bool `json:"valid"`
}

type spriteObj struct {
	Layer  int `json:"layer"`
	PallID int `json:"pall_id"`
	PosID  int `json:"pos_id"`
	// CustomX/Y are used during slide animations (CMD_de).
	Sliding bool    `json:"-"`
	FromX   float64 `json:"-"`
	FromY   float64 `json:"-"`
	ToX     float64 `json:"-"`
	ToY     float64 `json:"-"`
	Prog    float64 `json:"-"`
	DurMs   float64 `json:"-"`
}

type buttonKind int

const (
	btnNormal buttonKind = iota
	btnToggle
	btnLabel
)

type buttonCols struct {
	Normal   int
	Hover    int
	Disabled int
	Selected int
	DrawMode int
}

type menuButton struct {
	Active     bool
	Kind       buttonKind
	Enabled    bool
	Selected   bool
	Tip        string
	HitX, HitY int
	HitW, HitH int
	DstX, DstY int
	SrcX, SrcY int
	W, H       int
	LabelParam int
}

func (b *menuButton) hitTest(px, py int) bool {
	if !b.Active || !b.Enabled || b.Kind == btnLabel || b.HitW <= 0 || b.HitH <= 0 {
		return false
	}
	return px >= b.HitX && py >= b.HitY && px < b.HitX+b.HitW && py < b.HitY+b.HitH
}

// spritePos computes AIL's exact 48-position sprite coordinates matching Majutai.exe (0x43d250).
func spritePos(posID, w, h int) (int, int) {
	var x int
	switch {
	case posID == 0 || posID == 7 || posID == 14:
		x = 200 - w/2
	case posID == 1 || posID == 8 || posID == 15:
		x = (screenWidth - w) / 2
	case posID == 2 || posID == 9 || posID == 16:
		x = 600 - w/2
	case posID == 3 || posID == 10 || posID == 17:
		x = 0
	case posID == 4 || posID == 11 || posID == 18:
		x = screenWidth - w
	case posID == 5 || posID == 12 || posID == 19:
		x = -w
	case posID == 6 || posID == 13 || posID == 20:
		x = screenWidth
	case posID >= 21 && posID <= 47:
		col := (posID - 21) % 9
		x = col*100 - w/2
	default:
		x = (screenWidth - w) / 2
	}

	var y int
	switch {
	case posID < 7 || (posID >= 21 && posID < 30):
		y = screenHeight - h
	case (posID >= 7 && posID < 14) || (posID >= 30 && posID < 39):
		y = screenHeight
	case (posID >= 14 && posID < 21) || (posID >= 39 && posID < 48):
		y = -h
	default:
		y = screenHeight - h
	}
	return x, y
}

// ComposeWritesBGRA declares that Compose outputs RGBA8888 directly without needing capi's R/B swap.
func (s *Session) ComposeWritesBGRA() bool { return true }

func (s *Session) setBackBG(gallID int) {
	s.backBG = bgSpec{Solid: false, GallID: gallID, Valid: true}
}

func (s *Session) clearBackSprites() {
	s.backSprites = s.backSprites[:0]
}

func (s *Session) setBackSprite(layer, pallID, posID int) {
	for i := range s.backSprites {
		if s.backSprites[i].Layer == layer {
			s.backSprites[i].PallID = pallID
			s.backSprites[i].PosID = posID
			s.backSprites[i].Sliding = false
			return
		}
	}
	s.backSprites = append(s.backSprites, spriteObj{Layer: layer, PallID: pallID, PosID: posID})
}

func (s *Session) swapBackSprite(layer, pallID int) {
	for i := range s.backSprites {
		if s.backSprites[i].Layer == layer {
			s.backSprites[i].PallID = pallID
			return
		}
	}
	s.backSprites = append(s.backSprites, spriteObj{Layer: layer, PallID: pallID, PosID: 1})
}

func (s *Session) removeBackSprite(layer int) {
	dst := s.backSprites[:0]
	for _, sp := range s.backSprites {
		if sp.Layer != layer {
			dst = append(dst, sp)
		}
	}
	s.backSprites = dst
}

func (s *Session) addOverlay(pallID int) {
	for _, id := range s.overlays {
		if id == pallID {
			return
		}
	}
	s.overlays = append(s.overlays, pallID)
}

func (s *Session) removeOverlay(pallID int) {
	if pallID == 0 {
		s.overlays = s.overlays[:0]
		return
	}
	dst := s.overlays[:0]
	for _, id := range s.overlays {
		if id != pallID {
			dst = append(dst, id)
		}
	}
	s.overlays = dst
}

func (s *Session) clearButtons() {
	for i := range s.buttons {
		s.buttons[i] = menuButton{}
	}
	s.menuHover = -1
}

func (s *Session) startSpriteSlide(layer, pallID, fromPos, toPos, speed int) {
	s.setBackSprite(layer, pallID, toPos)
	var w, h int
	if s.assets != nil {
		if ci, err := s.assets.loadImage(true, pallID); err == nil && ci != nil {
			w = ci.img.Bounds().Dx()
			h = ci.img.Bounds().Dy()
		}
	}
	fx, fy := spritePos(fromPos, w, h)
	tx, ty := spritePos(toPos, w, h)
	dur := float64(speed) * 80.0
	if dur < 140 {
		dur = 180
	}
	if dur > 900 {
		dur = 900
	}
	if s.skipMode {
		dur = 0
	}
	// Apply directly to front sprites as well so slide is visible immediately.
	found := false
	for i := range s.frontSprites {
		if s.frontSprites[i].Layer == layer {
			s.frontSprites[i] = spriteObj{
				Layer: layer, PallID: pallID, PosID: toPos,
				Sliding: dur > 0, FromX: float64(fx), FromY: float64(fy),
				ToX: float64(tx), ToY: float64(ty), Prog: 0, DurMs: dur,
			}
			found = true
			break
		}
	}
	if !found {
		s.frontSprites = append(s.frontSprites, spriteObj{
			Layer: layer, PallID: pallID, PosID: toPos,
			Sliding: dur > 0, FromX: float64(fx), FromY: float64(fy),
			ToX: float64(tx), ToY: float64(ty), Prog: 0, DurMs: dur,
		})
	}
	s.lastAnimTick = time.Now()
	s.dirty = true
}

func (s *Session) commitStage(durMs float64) {
	if durMs > 0 && !s.skipMode && s.frontFrameValid {
		// Snapshot current rendered scene into prevScene for smooth crossfade.
		if s.prevScene == nil {
			s.prevScene = image.NewRGBA(image.Rect(0, 0, screenWidth, screenHeight))
		}
		s.renderSceneOnly(s.prevScene)
		s.transActive = true
		s.transProg = 0
		s.transDurMs = durMs
		s.lastAnimTick = time.Now()
	} else {
		s.transActive = false
	}
	s.frontBG = s.backBG
	s.frontSprites = append(s.frontSprites[:0], s.backSprites...)
	s.frontFrameValid = true
	s.dirty = true
}

func (s *Session) startShake(dir, amp int, durMs float64) {
	if s.skipMode {
		return
	}
	if amp <= 0 {
		amp = 8
	}
	if amp > 24 {
		amp = 24
	}
	s.shakeActive = true
	s.shakeDir = dir
	s.shakeAmp = float64(amp)
	s.shakeElapsedMs = 0
	s.shakeDurMs = durMs
	s.lastAnimTick = time.Now()
	s.dirty = true
}

func (s *Session) startFlash(durMs float64) {
	if s.skipMode {
		return
	}
	s.flashActive = true
	s.flashElapsedMs = 0
	s.flashDurMs = durMs
	s.lastAnimTick = time.Now()
	s.dirty = true
}

func (s *Session) clearAnimations() {
	s.transActive = false
	s.shakeActive = false
	s.flashActive = false
	s.waitTimerMs = 0
	for i := range s.frontSprites {
		s.frontSprites[i].Sliding = false
	}
}

func (s *Session) animating() bool {
	if s.transActive || s.shakeActive || s.flashActive || s.waitTimerMs > 0 {
		return true
	}
	for i := range s.frontSprites {
		if s.frontSprites[i].Sliding {
			return true
		}
	}
	return false
}

func (s *Session) tickAnimations() bool {
	if !s.animating() {
		return false
	}
	now := time.Now()
	if s.lastAnimTick.IsZero() {
		s.lastAnimTick = now
	}
	dt := float64(now.Sub(s.lastAnimTick).Microseconds()) / 1000.0
	s.lastAnimTick = now
	if dt < 0 {
		dt = 0
	}
	if dt > 100 {
		dt = 100 // clamp wall-clock step per KizunaEngine rule
	}
	if dt == 0 {
		dt = 16
	}

	if s.transActive {
		if s.transDurMs <= 0 {
			s.transActive = false
		} else {
			s.transProg += dt / s.transDurMs
			if s.transProg >= 1 {
				s.transProg = 1
				s.transActive = false
			}
		}
		s.dirty = true
	}
	if s.shakeActive {
		s.shakeElapsedMs += dt
		if s.shakeElapsedMs >= s.shakeDurMs {
			s.shakeActive = false
		}
		s.dirty = true
	}
	if s.flashActive {
		s.flashElapsedMs += dt
		if s.flashElapsedMs >= s.flashDurMs {
			s.flashActive = false
		}
		s.dirty = true
	}
	for i := range s.frontSprites {
		sp := &s.frontSprites[i]
		if sp.Sliding {
			if sp.DurMs <= 0 {
				sp.Sliding = false
			} else {
				sp.Prog += dt / sp.DurMs
				if sp.Prog >= 1 {
					sp.Prog = 1
					sp.Sliding = false
				}
			}
			s.dirty = true
		}
	}
	if s.waitTimerMs > 0 {
		s.waitTimerMs -= dt
		if s.waitTimerMs <= 0 {
			s.waitTimerMs = 0
		}
	}
	return s.animating()
}

func (s *Session) renderSceneOnly(dst *image.RGBA) {
	fillRGBA(dst, color.RGBA{0, 0, 0, 255})
	if s.frontBG.Solid {
		if s.frontBG.ColorIdx == 1 {
			fillRGBA(dst, color.RGBA{255, 255, 255, 255})
		}
	} else if s.frontBG.Valid && s.assets != nil {
		if ci, err := s.assets.loadImage(false, s.frontBG.GallID); err == nil && ci != nil {
			blitImage(dst, ci.img, ci.opaque, 0, 0, 0, 0, ci.img.Bounds().Dx(), ci.img.Bounds().Dy())
		}
	}
	// Draw character sprites ordered by layer.
	for layer := 0; layer < 16; layer++ {
		for i := range s.frontSprites {
			sp := &s.frontSprites[i]
			if sp.Layer != layer || s.assets == nil {
				continue
			}
			ci, err := s.assets.loadImage(true, sp.PallID)
			if err != nil || ci == nil {
				continue
			}
			w, h := ci.img.Bounds().Dx(), ci.img.Bounds().Dy()
			x, y := spritePos(sp.PosID, w, h)
			if sp.Sliding {
				t := clamp01(sp.Prog)
				x = int(math.Round(sp.FromX + (sp.ToX-sp.FromX)*t))
				y = int(math.Round(sp.FromY + (sp.ToY-sp.FromY)*t))
			}
			blitImage(dst, ci.img, ci.opaque, x, y, 0, 0, w, h)
		}
	}
	// Draw overlays (Pall[id]).
	for _, ovID := range s.overlays {
		if s.assets == nil {
			continue
		}
		if ci, err := s.assets.loadImage(true, ovID); err == nil && ci != nil {
			blitImage(dst, ci.img, ci.opaque, 0, 0, 0, 0, ci.img.Bounds().Dx(), ci.img.Bounds().Dy())
		}
	}
}

func (s *Session) renderFrame() {
	s.textRuns = s.textRuns[:0]
	if s.sceneBuf == nil {
		s.sceneBuf = image.NewRGBA(image.Rect(0, 0, screenWidth, screenHeight))
	}
	s.renderSceneOnly(s.sceneBuf)

	// Crossfade transition if active.
	if s.transActive && s.prevScene != nil {
		alpha := int(math.Round(clamp01(s.transProg) * 255.0))
		blendFrames(s.frame, s.prevScene, s.sceneBuf, alpha)
	} else {
		copy(s.frame.Pix, s.sceneBuf.Pix)
	}

	// Screen shake offset.
	if s.shakeActive {
		decay := 1.0 - clamp01(s.shakeElapsedMs/math.Max(1, s.shakeDurMs))
		wave := math.Sin(s.shakeElapsedMs * 0.085)
		off := int(math.Round(wave * s.shakeAmp * decay))
		ox, oy := off, 0
		if s.shakeDir == 1 {
			ox, oy = 0, off
		} else if s.shakeDir == 2 {
			ox, oy = off, off/2
		}
		shiftFrame(s.frame, ox, oy)
	}

	// White screen flash overlay.
	if s.flashActive {
		p := clamp01(s.flashElapsedMs / math.Max(1, s.flashDurMs))
		a := uint8(math.Round((1.0 - p) * 220.0))
		fillRectAlpha(s.frame, 0, 0, screenWidth, screenHeight, color.RGBA{255, 255, 255, a})
	}

	// Native menu buttons (Title, Omake, Save, Load, Config, CG, Replay, Music).
	if s.menuActive {
		s.renderNativeMenu()
	}

	// Native choice menu.
	if s.choiceActive && len(s.choices) > 0 {
		s.renderChoices()
	}

	// Native dialogue box + KizunaVN TextRuns.
	if s.msgVisible && s.showMessageFrame && !s.hideMsgBox && !s.menuActive && !s.choiceActive {
		s.renderDialogueBox()
	}

	s.dirty = false
}

func (s *Session) renderNativeMenu() {
	var sheet *cachedImage
	if s.assets != nil && s.menuSheetID > 0 {
		sheet, _ = s.assets.loadImage(false, s.menuSheetID)
	}

	for i := 0; i < maxButtons; i++ {
		b := &s.buttons[i]
		if !b.Active {
			continue
		}
		if b.Kind == btnLabel {
			s.renderSaveLabel(i, b)
			continue
		}
		if b.W <= 0 || b.H <= 0 || sheet == nil {
			continue
		}
		col := s.btnCols.Normal
		if !b.Enabled {
			col = s.btnCols.Disabled
		} else if i == s.menuHover {
			col = s.btnCols.Hover
		} else if b.Selected && s.btnCols.Selected > 0 {
			col = s.btnCols.Selected
		}
		if col < 1 {
			col = 1
		}
		sx := b.SrcX + (col-1)*b.W
		sy := b.SrcY
		blitImage(s.frame, sheet.img, false, b.DstX, b.DstY, sx, sy, b.W, b.H)
	}

	// Draw subtle bottom tip banner on submenus (not Title screen) when hovering or showing CG count.
	if s.curScriptID() != 0 {
		tip := ""
		if s.menuHover >= 0 && s.menuHover < maxButtons && s.buttons[s.menuHover].Active {
			tip = strings.TrimSpace(s.buttons[s.menuHover].Tip)
		}
		if tip == "" {
			tip = strings.TrimSpace(s.menuHeaderTip)
		}
		if tip != "" {
			fillRectAlpha(s.frame, 20, 560, 760, 30, color.RGBA{18, 10, 26, 175})
			s.textRuns = append(s.textRuns, core.TextRun{
				Text:    tip,
				X:       36,
				Y:       582,
				Size:    18,
				Color:   0xFFFFEEF8,
				Outline: 0xE0140A1C,
				Shadow:  1,
				Width:   728,
			})
		}
	}
}

func (s *Session) renderSaveLabel(idx int, b *menuButton) {
	// In sall[2] (Load) and sall[3] (Save), CMD_d3 registers 20 labels (2 per slot for 10 slots/page):
	// even idx = timestamp + slot number, odd idx = chapter / dialogue summary.
	slotIdx := uint32(s.savePage*10 + idx/2)
	if slotIdx >= saveSlotCount {
		return
	}
	snap, ok := s.readSlotMeta(slotIdx)
	var txt string
	var col uint32
	if idx%2 == 0 {
		if ok {
			txt = fmt.Sprintf("No.%02d  %s", slotIdx+1, snap.SavedAt)
			col = 0xFFFFE6F5
		} else {
			txt = fmt.Sprintf("No.%02d  ----/--/-- --:--", slotIdx+1)
			col = 0xFFA89EB4
		}
	} else {
		if ok {
			txt = strings.TrimSpace(snap.Chapter)
			if txt == "" {
				txt = strings.TrimSpace(snap.Summary)
			}
			runes := []rune(txt)
			if len(runes) > 16 {
				txt = string(runes[:16]) + "…"
			}
			col = 0xFFFFFFFF
		} else {
			txt = "NO DATA"
			col = 0xFF8C8298
		}
	}
	s.textRuns = append(s.textRuns, core.TextRun{
		Text:    txt,
		X:       int32(b.DstX),
		Y:       int32(b.DstY + 17),
		Size:    17,
		Color:   col,
		Outline: 0xE8160C20,
		Shadow:  1,
		Width:   290,
	})
}

func (s *Session) choiceRowRect(idx int) (x, y, w, h int) {
	n := len(s.choices)
	rowH := 42
	gap := 8
	totalH := n*rowH + (n-1)*gap
	startY := 380 + (220-totalH)/2
	if startY < 394 {
		startY = 394
	}
	return 84, startY + idx*(rowH+gap), 632, rowH
}

func (s *Session) renderChoices() {
	// Blit original AIL dialogue frame Pall0[0] at (0, 380).
	if s.assets != nil {
		if box, err := s.assets.loadImage(true, 0); err == nil && box != nil {
			blitImage(s.frame, box.img, false, 0, 380, 0, 0, box.img.Bounds().Dx(), box.img.Bounds().Dy())
		}
	}
	for i, ch := range s.choices {
		x, y, w, h := s.choiceRowRect(i)
		hovered := i == s.choiceHover
		if hovered {
			fillRectAlpha(s.frame, x, y, w, h, color.RGBA{186, 108, 168, 130})
			drawRectBorder(s.frame, x, y, w, h, color.RGBA{255, 214, 240, 215})
		} else {
			fillRectAlpha(s.frame, x, y, w, h, color.RGBA{28, 16, 40, 110})
			drawRectBorder(s.frame, x, y, w, h, color.RGBA{165, 130, 180, 120})
		}
		pl := parseInlineTags(ch)
		txt := strings.TrimSpace(pl.text)
		fontSize := int32(23)
		approxW := measureTextWidth(txt, int(fontSize))
		tx := int32(x + (w-approxW)/2)
		if tx < int32(x+14) {
			tx = int32(x + 14)
		}
		col := uint32(0xFFE6DCEB)
		if hovered {
			col = 0xFFFFFFFF
		}
		s.textRuns = append(s.textRuns, core.TextRun{
			Text:    txt,
			X:       tx,
			Y:       int32(y + h/2 + 8),
			Size:    fontSize,
			Color:   col,
			Outline: 0xEB180C20,
			Shadow:  1,
			Width:   int32(w - 24),
			Bold:    hovered,
		})
	}
}

func (s *Session) renderDialogueBox() {
	// Original AIL dialogue box Pall0[0] at (0, 380).
	if s.assets != nil {
		if box, err := s.assets.loadImage(true, 0); err == nil && box != nil {
			blitImage(s.frame, box.img, false, 0, 380, 0, 0, box.img.Bounds().Dx(), box.img.Bounds().Dy())
		}
	}
	const (
		leftX   = 52
		maxW    = 696
		spkBase = 421 + 17
		bodyY0  = 464 + 20
		lineH   = 33
	)
	if s.curSpeaker != "" {
		s.textRuns = append(s.textRuns, core.TextRun{
			Text:    "【" + s.curSpeaker + "】",
			X:       leftX,
			Y:       spkBase,
			Size:    20,
			Color:   0xFFFFE6F5,
			Outline: 0xE81E0E24,
			Shadow:  1,
			Width:   maxW,
			Bold:    true,
		})
	}

	curY := bodyY0
	for _, rawLine := range s.curBodyLines {
		pl := parseInlineTags(rawLine)
		txt := pl.text
		if txt == "" {
			continue
		}
		fontSize := 23
		stepY := lineH
		if pl.scale == 1 {
			fontSize = 31
			stepY = 38
		} else if pl.scale == 2 {
			fontSize = 38
			stepY = 44
		}
		wrapped := wrapText(txt, fontSize, maxW)
		for _, wl := range wrapped {
			if curY > 588 {
				break
			}
			tx := leftX
			if pl.centered {
				approxW := measureTextWidth(wl, fontSize)
				tx = (screenWidth - approxW) / 2
				if tx < leftX {
					tx = leftX
				}
			}
			s.textRuns = append(s.textRuns, core.TextRun{
				Text:    wl,
				X:       int32(tx),
				Y:       int32(curY),
				Size:    int32(fontSize),
				Color:   0xFFFFFFFF,
				Outline: 0xEB180C20,
				Shadow:  1,
				Width:   maxW,
			})
			curY += stepY
		}
	}
}

func measureTextWidth(s string, fontSize int) int {
	w := 0
	for _, r := range s {
		if r < 128 {
			w += (fontSize * 55) / 100
		} else {
			w += fontSize
		}
	}
	return w
}

func wrapText(s string, fontSize, maxW int) []string {
	if s == "" {
		return nil
	}
	if measureTextWidth(s, fontSize) <= maxW {
		return []string{s}
	}
	var lines []string
	var cur strings.Builder
	curW := 0
	for _, r := range s {
		if r == '\n' {
			lines = append(lines, cur.String())
			cur.Reset()
			curW = 0
			continue
		}
		rw := fontSize
		if r < 128 && !unicode.Is(unicode.Han, r) {
			rw = (fontSize * 55) / 100
		}
		if curW+rw > maxW && cur.Len() > 0 {
			lines = append(lines, cur.String())
			cur.Reset()
			curW = 0
		}
		cur.WriteRune(r)
		curW += rw
	}
	if cur.Len() > 0 {
		lines = append(lines, cur.String())
	}
	return lines
}

// Compose copies the current 800x600 RGBA frame into dst.
func (s *Session) Compose(dst unsafe.Pointer, n int) (bool, error) {
	need := screenWidth * screenHeight * 4
	if dst == nil || n < need {
		return false, fmt.Errorf("ail: compose buffer too small (%d < %d)", n, need)
	}
	if s.dirty || s.animating() {
		s.renderFrame()
	}
	out := unsafe.Slice((*byte)(dst), need)
	copy(out, s.frame.Pix[:need])
	return true, nil
}

// rgbaToGalleryFrame converts an RGBA image to a core.Frame with R/B pre-swapped,
// because capi.go:frameResponse() unconditionally calls swapRB on GalleryComposer frames.
func rgbaToGalleryFrame(src *image.RGBA) core.Frame {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	pix := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		srow := src.Pix[y*src.Stride : y*src.Stride+w*4]
		drow := pix[y*w*4 : (y+1)*w*4]
		for x := 0; x < w*4; x += 4 {
			drow[x] = srow[x+2]   // B -> R slot (capi swaps back to R)
			drow[x+1] = srow[x+1] // G
			drow[x+2] = srow[x]   // R -> B slot (capi swaps back to B)
			drow[x+3] = srow[x+3] // A
		}
	}
	return core.Frame{Width: w, Height: h, Pixels: pix}
}

// --- Low-level pixel utilities ---

func fillRGBA(dst *image.RGBA, c color.RGBA) {
	pix := dst.Pix
	for i := 0; i < len(pix); i += 4 {
		pix[i] = c.R
		pix[i+1] = c.G
		pix[i+2] = c.B
		pix[i+3] = c.A
	}
}

func fillRectAlpha(dst *image.RGBA, x, y, w, h int, c color.RGBA) {
	if c.A == 0 || w <= 0 || h <= 0 {
		return
	}
	x0, y0 := x, y
	x1, y1 := x+w, y+h
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > screenWidth {
		x1 = screenWidth
	}
	if y1 > screenHeight {
		y1 = screenHeight
	}
	sa := uint32(c.A)
	inv := 255 - sa
	sr := uint32(c.R) * sa
	sg := uint32(c.G) * sa
	sb := uint32(c.B) * sa
	for py := y0; py < y1; py++ {
		off := py*dst.Stride + x0*4
		for px := x0; px < x1; px++ {
			dst.Pix[off] = uint8((sr + uint32(dst.Pix[off])*inv + 127) / 255)
			dst.Pix[off+1] = uint8((sg + uint32(dst.Pix[off+1])*inv + 127) / 255)
			dst.Pix[off+2] = uint8((sb + uint32(dst.Pix[off+2])*inv + 127) / 255)
			dst.Pix[off+3] = 255
			off += 4
		}
	}
}

func drawRectBorder(dst *image.RGBA, x, y, w, h int, c color.RGBA) {
	fillRectAlpha(dst, x, y, w, 1, c)
	fillRectAlpha(dst, x, y+h-1, w, 1, c)
	fillRectAlpha(dst, x, y, 1, h, c)
	fillRectAlpha(dst, x+w-1, y, 1, h, c)
}

func blitImage(dst, src *image.RGBA, opaque bool, dx, dy, sx, sy, w, h int) {
	if src == nil || w <= 0 || h <= 0 {
		return
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sx < 0 {
		dx -= sx
		w += sx
		sx = 0
	}
	if sy < 0 {
		dy -= sy
		h += sy
		sy = 0
	}
	if sx+w > sw {
		w = sw - sx
	}
	if sy+h > sh {
		h = sh - sy
	}
	if dx < 0 {
		sx -= dx
		w += dx
		dx = 0
	}
	if dy < 0 {
		sy -= dy
		h += dy
		dy = 0
	}
	if dx+w > screenWidth {
		w = screenWidth - dx
	}
	if dy+h > screenHeight {
		h = screenHeight - dy
	}
	if w <= 0 || h <= 0 {
		return
	}

	if opaque {
		rowBytes := w * 4
		for row := 0; row < h; row++ {
			sOff := (sy+row)*src.Stride + sx*4
			dOff := (dy+row)*dst.Stride + dx*4
			copy(dst.Pix[dOff:dOff+rowBytes], src.Pix[sOff:sOff+rowBytes])
		}
		return
	}

	for row := 0; row < h; row++ {
		sOff := (sy+row)*src.Stride + sx*4
		dOff := (dy+row)*dst.Stride + dx*4
		for col := 0; col < w; col++ {
			sa := uint32(src.Pix[sOff+3])
			if sa == 255 {
				dst.Pix[dOff] = src.Pix[sOff]
				dst.Pix[dOff+1] = src.Pix[sOff+1]
				dst.Pix[dOff+2] = src.Pix[sOff+2]
				dst.Pix[dOff+3] = 255
			} else if sa > 0 {
				inv := 255 - sa
				dst.Pix[dOff] = uint8((uint32(src.Pix[sOff])*sa + uint32(dst.Pix[dOff])*inv + 127) / 255)
				dst.Pix[dOff+1] = uint8((uint32(src.Pix[sOff+1])*sa + uint32(dst.Pix[dOff+1])*inv + 127) / 255)
				dst.Pix[dOff+2] = uint8((uint32(src.Pix[sOff+2])*sa + uint32(dst.Pix[dOff+2])*inv + 127) / 255)
				dst.Pix[dOff+3] = 255
			}
			sOff += 4
			dOff += 4
		}
	}
}

func blendFrames(dst, a, b *image.RGBA, alpha int) {
	if alpha <= 0 {
		copy(dst.Pix, a.Pix)
		return
	}
	if alpha >= 255 {
		copy(dst.Pix, b.Pix)
		return
	}
	ua := uint32(alpha)
	inv := 255 - ua
	n := len(dst.Pix)
	for i := 0; i < n; i += 4 {
		dst.Pix[i] = uint8((uint32(a.Pix[i])*inv + uint32(b.Pix[i])*ua + 127) / 255)
		dst.Pix[i+1] = uint8((uint32(a.Pix[i+1])*inv + uint32(b.Pix[i+1])*ua + 127) / 255)
		dst.Pix[i+2] = uint8((uint32(a.Pix[i+2])*inv + uint32(b.Pix[i+2])*ua + 127) / 255)
		dst.Pix[i+3] = 255
	}
}

func shiftFrame(dst *image.RGBA, ox, oy int) {
	if ox == 0 && oy == 0 {
		return
	}
	tmp := make([]byte, len(dst.Pix))
	for y := 0; y < screenHeight; y++ {
		sy := y - oy
		if sy < 0 {
			sy = 0
		} else if sy >= screenHeight {
			sy = screenHeight - 1
		}
		for x := 0; x < screenWidth; x++ {
			sx := x - ox
			if sx < 0 {
				sx = 0
			} else if sx >= screenWidth {
				sx = screenWidth - 1
			}
			sOff := sy*dst.Stride + sx*4
			dOff := y*dst.Stride + x*4
			tmp[dOff] = dst.Pix[sOff]
			tmp[dOff+1] = dst.Pix[sOff+1]
			tmp[dOff+2] = dst.Pix[sOff+2]
			tmp[dOff+3] = 255
		}
	}
	copy(dst.Pix, tmp)
}

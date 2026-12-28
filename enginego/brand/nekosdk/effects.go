package nekosdk

import (
	"math"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"time"
)

const effectFPS = 60.0

// =========================================================================
// op=19 / op=20: Sprite Keyframe Animation ([画像情報変更アニメ開始/終了])
// =========================================================================

type animEasing int

const (
	animEaseLinear animEasing = iota
	animEaseQuadratic
	animEaseBezier
)

type animKeySeg struct {
	start  float64
	dur    float64
	from   float64
	to     float64
	easing animEasing
}

type spriteAnim struct {
	xSegs       []animKeySeg
	ySegs       []animKeySeg
	cycleFrames float64
	elapsed     float64
	loop        bool
	done        bool
}

func parseAnimEasing(raw string) animEasing {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "quadratic", "quad":
		return animEaseQuadratic
	case "bezier", "smooth", "smoothstep":
		return animEaseBezier
	default:
		// Handles "linear", script typo "liner", and empty string.
		return animEaseLinear
	}
}

func evalAnimEase(u float64, e animEasing) float64 {
	if u <= 0 {
		return 0
	}
	if u >= 1 {
		return 1
	}
	switch e {
	case animEaseQuadratic:
		// Smooth ease-in-out quadratic curve for reciprocating motion.
		if u < 0.5 {
			return 2 * u * u
		}
		v := -2*u + 2
		return 1 - (v*v)/2
	case animEaseBezier:
		return u * u * (3 - 2*u)
	default:
		return u
	}
}

// parseSpriteAnimScript parses rinjin.exe op=19 Strs[0] keyframe lines:
//   relative_pos_x,-20,0,15,linear
//   relative_pos_y,-6,0,15,linear
// Tolerates script typos such as "relative_pos_x-10,0,70,liner" and empty delta
// "relative_pos_y,,100,15,linear" observed in rinjin scr.pak.
func parseSpriteAnimScript(raw string, loop bool) *spriteAnim {
	var xRaw, yRaw []struct {
		delta  float64
		start  float64
		dur    float64
		easing animEasing
	}

	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		parts := strings.Split(line, ",")
		if len(parts) < 4 {
			continue
		}
		prop := strings.TrimSpace(parts[0])
		var deltaStr, startStr, durStr, easeStr string

		// Handle missing comma typo like "relative_pos_x-10,0,70,liner".
		if strings.HasPrefix(prop, "relative_pos_x") && len(prop) > len("relative_pos_x") {
			deltaStr = prop[len("relative_pos_x"):]
			prop = "relative_pos_x"
			startStr = parts[1]
			durStr = parts[2]
			if len(parts) >= 4 {
				easeStr = parts[3]
			}
		} else if strings.HasPrefix(prop, "relative_pos_y") && len(prop) > len("relative_pos_y") {
			deltaStr = prop[len("relative_pos_y"):]
			prop = "relative_pos_y"
			startStr = parts[1]
			durStr = parts[2]
			if len(parts) >= 4 {
				easeStr = parts[3]
			}
		} else {
			if len(parts) < 4 {
				continue
			}
			deltaStr = strings.TrimSpace(parts[1])
			startStr = strings.TrimSpace(parts[2])
			durStr = strings.TrimSpace(parts[3])
			if len(parts) >= 5 {
				easeStr = strings.TrimSpace(parts[4])
			}
		}

		delta := 0.0
		if deltaStr != "" {
			v, err := strconv.ParseFloat(deltaStr, 64)
			if err != nil {
				continue
			}
			delta = v
		}
		startF, err := strconv.ParseFloat(startStr, 64)
		if err != nil {
			continue
		}
		durF, err := strconv.ParseFloat(durStr, 64)
		if err != nil {
			continue
		}
		if startF < 0 {
			startF = 0
		}
		if durF < 0 {
			durF = 0
		}
		item := struct {
			delta  float64
			start  float64
			dur    float64
			easing animEasing
		}{
			delta:  delta,
			start:  startF,
			dur:    durF,
			easing: parseAnimEasing(easeStr),
		}
		switch prop {
		case "relative_pos_x", "pos_x":
			xRaw = append(xRaw, item)
		case "relative_pos_y", "pos_y":
			yRaw = append(yRaw, item)
		}
	}

	if len(xRaw) == 0 && len(yRaw) == 0 {
		return nil
	}

	buildTrack := func(items []struct {
		delta  float64
		start  float64
		dur    float64
		easing animEasing
	}) ([]animKeySeg, float64) {
		sort.SliceStable(items, func(i, j int) bool {
			return items[i].start < items[j].start
		})
		segs := make([]animKeySeg, 0, len(items))
		cur := 0.0
		maxEnd := 0.0
		for _, it := range items {
			next := cur + it.delta
			segs = append(segs, animKeySeg{
				start:  it.start,
				dur:    it.dur,
				from:   cur,
				to:     next,
				easing: it.easing,
			})
			cur = next
			if end := it.start + it.dur; end > maxEnd {
				maxEnd = end
			}
		}
		return segs, maxEnd
	}

	xSegs, xEnd := buildTrack(xRaw)
	ySegs, yEnd := buildTrack(yRaw)
	cycle := xEnd
	if yEnd > cycle {
		cycle = yEnd
	}
	return &spriteAnim{
		xSegs:       xSegs,
		ySegs:       ySegs,
		cycleFrames: cycle,
		loop:        loop,
	}
}

func evalAnimTrack(segs []animKeySeg, t float64) float64 {
	val := 0.0
	for _, seg := range segs {
		if t < seg.start {
			break
		}
		if seg.dur <= 0 || t >= seg.start+seg.dur {
			val = seg.to
			continue
		}
		u := (t - seg.start) / seg.dur
		return seg.from + (seg.to-seg.from)*evalAnimEase(u, seg.easing)
	}
	return val
}

func (a *spriteAnim) advance(dtFrames float64) {
	if a == nil || a.done || dtFrames <= 0 {
		return
	}
	a.elapsed += dtFrames
	if a.cycleFrames <= 0 {
		if !a.loop {
			a.done = true
		}
		return
	}
	if a.loop {
		a.elapsed = math.Mod(a.elapsed, a.cycleFrames)
	} else if a.elapsed >= a.cycleFrames {
		a.elapsed = a.cycleFrames
		a.done = true
	}
}

func (a *spriteAnim) offset() (int, int) {
	if a == nil {
		return 0, 0
	}
	t := a.elapsed
	if a.loop && a.cycleFrames > 0 {
		t = math.Mod(t, a.cycleFrames)
	}
	dx := evalAnimTrack(a.xSegs, t)
	dy := evalAnimTrack(a.ySegs, t)
	return int(math.Round(dx)), int(math.Round(dy))
}

// =========================================================================
// op=25 / op=26: Timed Sprite Tween ([画像情報変更EX / 中断])
// =========================================================================

type spriteTweenSeg struct {
	startFrame float64
	durFrames  float64
	elapsed    float64
	easingMode int  // 0=linear, 1=quadratic, 2=bezier
	easeOut    bool // ints[29] < 0

	hasPos       bool
	fromX, fromY float64
	toX, toY     float64

	hasScale       bool
	fromSX, fromSY float64
	toSX, toSY     float64

	hasAlpha         bool
	fromA, toA       float64
}

func (seg *spriteTweenSeg) progress() float64 {
	if seg.elapsed <= seg.startFrame {
		return 0
	}
	if seg.durFrames <= 0 {
		return 1
	}
	u := (seg.elapsed - seg.startFrame) / seg.durFrames
	if u >= 1 {
		return 1
	}
	switch seg.easingMode {
	case 1: // quadratic
		if seg.easeOut {
			inv := 1 - u
			return 1 - inv*inv
		}
		return u * u
	case 2: // bezier / smoothstep
		return u * u * (3 - 2*u)
	default:
		return u
	}
}

func (seg *spriteTweenSeg) finished() bool {
	return seg.elapsed >= seg.startFrame+seg.durFrames
}

func applySpriteTweens(sp spriteObj, segs []*spriteTweenSeg) spriteObj {
	if len(segs) == 0 {
		return sp
	}
	gotPos, gotScale, gotAlpha := false, false, false
	for _, seg := range segs {
		u := seg.progress()
		if seg.hasPos && !gotPos {
			sp.X = int(math.Round(seg.fromX + (seg.toX-seg.fromX)*u))
			sp.Y = int(math.Round(seg.fromY + (seg.toY-seg.fromY)*u))
			gotPos = true
		}
		if seg.hasScale && !gotScale {
			sp.ScaleX = int(math.Round(seg.fromSX + (seg.toSX-seg.fromSX)*u))
			sp.ScaleY = int(math.Round(seg.fromSY + (seg.toSY-seg.fromSY)*u))
			gotScale = true
		}
		if seg.hasAlpha && !gotAlpha {
			a := int(math.Round(seg.fromA + (seg.toA-seg.fromA)*u))
			if a < 0 {
				a = 0
			}
			if a > 256 {
				a = 256
			}
			sp.Alpha = a
			gotAlpha = true
		}
		if gotPos && gotScale && gotAlpha {
			break
		}
	}
	return sp
}

// =========================================================================
// op=53 / 54 / 55 / 115 / 140 / 141: Screen Shake (1:1 rinjin.exe)
// =========================================================================

type screenShake struct {
	active    bool
	kind      int
	amp       float64
	tick      float64
	lastTickI int

	// Type 9 (op=55 [画面揺らし_手ブレ])
	ampX, ampY       float64
	curAmpX, curAmpY float64
	periodX, periodY float64
	phaseX, phaseY   float64
	randX, randY     bool

	// Type 10 (op=115 [画面揺らしEX])
	x1, y1, s1, w1 float64
	x2, y2, s2, w2 float64
	exPhase        int
	exCounter      float64

	// op=54 decay stop
	decayTotal   float64
	decayElapsed float64

	// Current evaluated pixel offset
	offX float64
	offY float64
}

func defaultShakeAmp(kind int) float64 {
	switch kind {
	case 0, 1:
		return 2.0
	case 2, 3:
		return 32.0
	case 4, 5, 7, 8:
		return 30.0
	case 6:
		return 3.0
	default:
		return 16.0
	}
}

func (sh *screenShake) startStandard(kind int, amp float64, rng *rand.Rand) {
	if amp <= 0 {
		amp = defaultShakeAmp(kind)
	}
	*sh = screenShake{
		active:    true,
		kind:      kind,
		amp:       amp,
		lastTickI: -1,
	}
	sh.evalStep(0, rng)
}

func (sh *screenShake) startHandheld(ampX, periodX, ampY, periodY float64, randX, randY bool, rng *rand.Rand) {
	if periodX < 1 {
		periodX = 1
	}
	if periodY < 1 {
		periodY = 1
	}
	*sh = screenShake{
		active:    true,
		kind:      9,
		ampX:      ampX,
		ampY:      ampY,
		curAmpX:   ampX,
		curAmpY:   ampY,
		periodX:   periodX,
		periodY:   periodY,
		randX:     randX,
		randY:     randY,
		lastTickI: -1,
	}
	sh.evalStep(0, rng)
}

func (sh *screenShake) startEx(x1, y1, s1, w1, x2, y2, s2, w2 float64) {
	if s1 < 1 {
		s1 = 1
	}
	if s2 < 1 {
		s2 = 1
	}
	if w1 < 0 {
		w1 = 0
	}
	if w2 < 0 {
		w2 = 0
	}
	*sh = screenShake{
		active:    true,
		kind:      10,
		x1:        x1,
		y1:        y1,
		s1:        s1,
		w1:        w1,
		x2:        x2,
		y2:        y2,
		s2:        s2,
		w2:        w2,
		lastTickI: -1,
	}
}

func (sh *screenShake) stop(decayFrames int) {
	if !sh.active {
		return
	}
	if decayFrames <= 0 {
		*sh = screenShake{}
		return
	}
	sh.decayTotal = float64(decayFrames)
	sh.decayElapsed = 0
}

func (sh *screenShake) evalStep(dtFrames float64, rng *rand.Rand) {
	if !sh.active {
		return
	}
	sh.tick += dtFrames

	if sh.decayTotal > 0 {
		sh.decayElapsed += dtFrames
		if sh.decayElapsed >= sh.decayTotal {
			*sh = screenShake{}
			return
		}
	}

	tickI := int(math.Floor(sh.tick))
	var dx, dy float64

	switch sh.kind {
	case 0, 2: // continuous horizontal
		dx = sh.amp * math.Sin((sh.tick+1)*math.Pi/2.0)
	case 1, 3: // continuous vertical
		dy = sh.amp * math.Sin((sh.tick+1)*math.Pi/2.0)
	case 4, 5: // decaying horizontal (4) / vertical (5)
		dec := math.Max(1.0, sh.tick*3.0)
		rem := sh.amp - dec
		if rem <= 0 {
			*sh = screenShake{}
			return
		}
		v := rem * math.Sin((sh.tick+1)*math.Pi/2.0)
		if sh.kind == 4 {
			dx = v
		} else {
			dy = v
		}
	case 6, 7: // continuous random tremor (6) / quake (7)
		if tickI != sh.lastTickI {
			sh.lastTickI = tickI
			sh.offX = (rng.Float64()*2 - 1) * sh.amp
			sh.offY = (rng.Float64()*2 - 1) * sh.amp
		}
		dx, dy = sh.offX, sh.offY
	case 8: // decaying impact quake (rinjin.exe: span = 2*amp - tick*4)
		rem := sh.amp - sh.tick*2.0
		if rem <= 0 {
			*sh = screenShake{}
			return
		}
		if tickI != sh.lastTickI {
			sh.lastTickI = tickI
			sh.offX = (rng.Float64()*2 - 1) * rem
			sh.offY = (rng.Float64()*2 - 1) * rem
		}
		dx, dy = sh.offX, sh.offY
	case 9: // op=55 [画面揺らし_手ブレ]
		if sh.periodX <= 1.5 {
			if tickI != sh.lastTickI {
				sh.offX = (rng.Float64()*2 - 1) * sh.ampX
			}
			dx = sh.offX
		} else {
			sh.phaseX += dtFrames * (512.0 / sh.periodX)
			if sh.phaseX >= 512.0 {
				sh.phaseX = math.Mod(sh.phaseX, 512.0)
				if sh.randX {
					sh.curAmpX = (rng.Float64()*2 - 1) * sh.ampX
				}
			}
			dx = sh.curAmpX * math.Sin(sh.phaseX*2*math.Pi/512.0)
		}
		if sh.periodY <= 1.5 {
			if tickI != sh.lastTickI {
				sh.offY = (rng.Float64()*2 - 1) * sh.ampY
			}
			dy = sh.offY
		} else {
			sh.phaseY += dtFrames * (512.0 / sh.periodY)
			if sh.phaseY >= 512.0 {
				sh.phaseY = math.Mod(sh.phaseY, 512.0)
				if sh.randY {
					sh.curAmpY = (rng.Float64()*2 - 1) * sh.ampY
				}
			}
			dy = sh.curAmpY * math.Sin(sh.phaseY*2*math.Pi/512.0)
		}
		if tickI != sh.lastTickI {
			sh.lastTickI = tickI
		}
	case 10: // op=115 [画面揺らしEX] 4-phase wave loop (0x4f260f..0x4f275e)
		remDT := dtFrames
		for guard := 0; guard < 8 && remDT > 0; guard++ {
			switch sh.exPhase {
			case 0:
				step := sh.s1 * remDT
				if sh.exCounter+step >= 360.0 {
					used := (360.0 - sh.exCounter) / sh.s1
					remDT -= used
					sh.exCounter = 0
					sh.exPhase = 1
				} else {
					sh.exCounter += step
					remDT = 0
				}
			case 1:
				if sh.w1 <= 0 || sh.exCounter+remDT >= sh.w1 {
					used := math.Max(0, sh.w1-sh.exCounter)
					remDT -= used
					sh.exCounter = 0
					sh.exPhase = 2
				} else {
					sh.exCounter += remDT
					remDT = 0
				}
			case 2:
				step := sh.s2 * remDT
				if sh.exCounter+step >= 360.0 {
					used := (360.0 - sh.exCounter) / sh.s2
					remDT -= used
					sh.exCounter = 0
					sh.exPhase = 3
				} else {
					sh.exCounter += step
					remDT = 0
				}
			case 3:
				if sh.w2 <= 0 || sh.exCounter+remDT >= sh.w2 {
					used := math.Max(0, sh.w2-sh.exCounter)
					remDT -= used
					sh.exCounter = 0
					sh.exPhase = 0
				} else {
					sh.exCounter += remDT
					remDT = 0
				}
			}
		}
		switch sh.exPhase {
		case 0:
			rad := sh.exCounter * math.Pi / 180.0
			dx = sh.x1 * math.Sin(rad)
			dy = sh.y1 * math.Sin(rad)
		case 2:
			rad := sh.exCounter * math.Pi / 180.0
			dx = sh.x2 * math.Sin(rad)
			dy = sh.y2 * math.Sin(rad)
		default:
			dx, dy = 0, 0
		}
	}

	if sh.decayTotal > 0 {
		scale := 1.0 - sh.decayElapsed/sh.decayTotal
		if scale < 0 {
			scale = 0
		}
		dx *= scale
		dy *= scale
	}

	if sh.kind != 6 && sh.kind != 7 && sh.kind != 8 {
		sh.offX = dx
		sh.offY = dy
	}
}

func (sh *screenShake) offset() (int, int) {
	if !sh.active {
		return 0, 0
	}
	scale := 1.0
	if sh.decayTotal > 0 {
		scale = 1.0 - sh.decayElapsed/sh.decayTotal
		if scale < 0 {
			scale = 0
		}
	}
	if sh.kind == 6 || sh.kind == 7 || sh.kind == 8 {
		return int(math.Round(sh.offX * scale)), int(math.Round(sh.offY * scale))
	}
	return int(math.Round(sh.offX)), int(math.Round(sh.offY))
}

// =========================================================================
// op=50: Screen Flash ([フラッシュ])
// =========================================================================

type screenFlash struct {
	active    bool
	r, g, b   uint8
	fadeInMs  float64
	holdMs    float64
	fadeOutMs float64
	elapsedMs float64
}

func (f *screenFlash) start(r, g, b int, fadeInMs, holdMs, fadeOutMs int) {
	if fadeInMs < 0 {
		fadeInMs = 0
	}
	if holdMs < 0 {
		holdMs = 0
	}
	if fadeOutMs < 0 {
		fadeOutMs = 0
	}
	if fadeInMs+holdMs+fadeOutMs <= 0 {
		*f = screenFlash{}
		return
	}
	*f = screenFlash{
		active:    true,
		r:         uint8(clampInt(r, 0, 255)),
		g:         uint8(clampInt(g, 0, 255)),
		b:         uint8(clampInt(b, 0, 255)),
		fadeInMs:  float64(fadeInMs),
		holdMs:    float64(holdMs),
		fadeOutMs: float64(fadeOutMs),
	}
}

func (f *screenFlash) advance(dtMs float64) {
	if !f.active {
		return
	}
	f.elapsedMs += dtMs
	if f.elapsedMs >= f.fadeInMs+f.holdMs+f.fadeOutMs {
		*f = screenFlash{}
	}
}

func (f *screenFlash) alpha() uint8 {
	if !f.active {
		return 0
	}
	t := f.elapsedMs
	if f.fadeInMs > 0 && t < f.fadeInMs {
		return uint8(clampInt(int(math.Round(255.0*t/f.fadeInMs)), 0, 255))
	}
	t -= f.fadeInMs
	if t < f.holdMs {
		return 255
	}
	t -= f.holdMs
	if f.fadeOutMs > 0 && t < f.fadeOutMs {
		return uint8(clampInt(int(math.Round(255.0*(1.0-t/f.fadeOutMs))), 0, 255))
	}
	return 0
}

// =========================================================================
// Session Effect Lifecycle Helpers
// =========================================================================

func (s *Session) hasActiveEffects() bool {
	for _, a := range s.spriteAnims {
		if a != nil && !a.done {
			return true
		}
	}
	for _, segs := range s.spriteTweens {
		if len(segs) > 0 {
			return true
		}
	}
	if s.shake.active || s.flash.active {
		return true
	}
	return false
}

func (s *Session) clearAllEffects() {
	s.spriteAnims = make(map[int]*spriteAnim)
	s.spriteTweens = make(map[int][]*spriteTweenSeg)
	s.shake = screenShake{}
	s.shakeLockedSlots = make(map[int]bool)
	s.flash = screenFlash{}
	s.lastEffectAt = time.Time{}
}

func (s *Session) advanceEffects(now time.Time) {
	if s.lastEffectAt.IsZero() {
		s.lastEffectAt = now
		return
	}
	dt := now.Sub(s.lastEffectAt)
	s.lastEffectAt = now
	if dt <= 0 {
		return
	}
	// Cap per-tick delta so background/menu pauses never cause huge visual jumps.
	if dt > 100*time.Millisecond {
		dt = 100 * time.Millisecond
	}
	s.advanceEffectsBy(dt)
}

func (s *Session) advanceEffectsBy(dt time.Duration) {
	if dt <= 0 {
		return
	}
	dtMs := float64(dt) / float64(time.Millisecond)
	dtFrames := dtMs * effectFPS / 1000.0

	for _, a := range s.spriteAnims {
		if a != nil && !a.done {
			a.advance(dtFrames)
		}
	}
	for slot, segs := range s.spriteTweens {
		kept := segs[:0]
		for _, seg := range segs {
			seg.elapsed += dtFrames
			if !seg.finished() {
				kept = append(kept, seg)
			}
		}
		if len(kept) == 0 {
			delete(s.spriteTweens, slot)
		} else {
			s.spriteTweens[slot] = kept
		}
	}
	if s.shake.active {
		if s.effectRand == nil {
			s.effectRand = rand.New(rand.NewSource(1))
		}
		s.shake.evalStep(dtFrames, s.effectRand)
	}
	if s.flash.active {
		s.flash.advance(dtMs)
	}
}

func (s *Session) interruptSpriteTween(slot int) {
	bakeSlot := func(sl int) {
		segs := s.spriteTweens[sl]
		if len(segs) == 0 {
			return
		}
		if sp, ok := s.pendingSprites[sl]; ok {
			s.pendingSprites[sl] = applySpriteTweens(sp, segs)
		}
		if sp, ok := s.activeSprites[sl]; ok {
			s.activeSprites[sl] = applySpriteTweens(sp, segs)
		}
		delete(s.spriteTweens, sl)
	}
	if slot == 0 {
		for sl := range s.spriteTweens {
			bakeSlot(sl)
		}
		return
	}
	bakeSlot(slot)
}

func parseSlotList(raw string) []int {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\r' || r == '\n'
	})
	out := make([]int, 0, len(fields))
	for _, f := range fields {
		if v, err := strconv.Atoi(strings.TrimSpace(f)); err == nil {
			out = append(out, v)
		}
	}
	return out
}

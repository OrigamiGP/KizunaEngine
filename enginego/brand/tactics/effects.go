package tactics

import (
	"math"
	"time"
)

const tacticsEffectFPS = 60.0

// =========================================================================
// Tactics Real-Time Layer Tweens (op=93 color/alpha, op=95 pos, op=97 scale)
// & Camera Shake (op=58) + Frame Wait Timing (op=61/62 + YIELD retCode=2)
// =========================================================================

type layerColorTween struct {
	active                 bool
	fromR, fromG, fromB, fromA float64
	toR, toG, toB, toA     float64
	elapsed                float64
	durFrames              float64
}

type layerPosTween struct {
	active       bool
	fromX, fromY float64
	toX, toY     float64
	elapsed      float64
	durFrames    float64
}

type layerScaleTween struct {
	active         bool
	fromSX, fromSY float64
	toSX, toSY     float64
	elapsed        float64
	durFrames      float64
}

type layerTweens struct {
	color layerColorTween
	pos   layerPosTween
	scale layerScaleTween
}

func lerpFloat(a, b, u float64) float64 {
	if u <= 0 {
		return a
	}
	if u >= 1 {
		return b
	}
	return a + (b-a)*u
}

func lerpByte(a, b, u float64) uint8 {
	v := int(math.Round(lerpFloat(a, b, u)))
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

func (s *Session) hasActiveEffects() bool {
	for i := range s.tweens {
		tw := &s.tweens[i]
		if tw.color.active || tw.pos.active || tw.scale.active {
			return true
		}
	}
	return false
}

func (s *Session) clearAllEffects() {
	s.tweens = [20]layerTweens{}
	s.camOffsetX = 0
	s.camOffsetY = 0
	s.waitFrames = 0
	s.waitMode = 0
	s.waitMs = 0
	s.waitRemainingMs = 0
	s.lastEffectAt = time.Time{}
}

func (s *Session) finishAllTweens() {
	s.tweens = [20]layerTweens{}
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
	// Cap per-tick delta so background/menu pauses never cause huge jumps.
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
	dtFrames := dtMs * tacticsEffectFPS / 1000.0

	if s.waitRemainingMs > 0 {
		s.waitRemainingMs -= dtMs
		if s.waitRemainingMs < 0 {
			s.waitRemainingMs = 0
		}
	}

	for i := range s.tweens {
		tw := &s.tweens[i]
		if tw.color.active {
			tw.color.elapsed += dtFrames
			if tw.color.elapsed >= tw.color.durFrames {
				tw.color = layerColorTween{}
			}
		}
		if tw.pos.active {
			tw.pos.elapsed += dtFrames
			if tw.pos.elapsed >= tw.pos.durFrames {
				tw.pos = layerPosTween{}
			}
		}
		if tw.scale.active {
			tw.scale.elapsed += dtFrames
			if tw.scale.elapsed >= tw.scale.durFrames {
				tw.scale = layerScaleTween{}
			}
		}
	}
}

func (s *Session) effectiveLayer(id int) (layerObj, bool) {
	l := s.layers[id]
	tw := &s.tweens[id]
	hasColorTween := false
	if tw.color.active && tw.color.durFrames > 0 {
		u := tw.color.elapsed / tw.color.durFrames
		l.R = lerpByte(tw.color.fromR, tw.color.toR, u)
		l.G = lerpByte(tw.color.fromG, tw.color.toG, u)
		l.B = lerpByte(tw.color.fromB, tw.color.toB, u)
		l.A = lerpByte(tw.color.fromA, tw.color.toA, u)
		l.Visible = l.A > 0
		hasColorTween = true
	}
	if tw.pos.active && tw.pos.durFrames > 0 {
		u := tw.pos.elapsed / tw.pos.durFrames
		l.X = float32(lerpFloat(tw.pos.fromX, tw.pos.toX, u))
		l.Y = float32(lerpFloat(tw.pos.fromY, tw.pos.toY, u))
	}
	if tw.scale.active && tw.scale.durFrames > 0 {
		u := tw.scale.elapsed / tw.scale.durFrames
		l.ScaleX = float32(lerpFloat(tw.scale.fromSX, tw.scale.toSX, u))
		l.ScaleY = float32(lerpFloat(tw.scale.fromSY, tw.scale.toSY, u))
	}
	return l, hasColorTween
}

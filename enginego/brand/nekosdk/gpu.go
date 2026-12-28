package nekosdk

import (
	"image"
	"math"
	"sort"
	"time"
	"unsafe"

	"kizuna/enginego/core"
)

const (
	// Reserved dynamic texture ID for static menu pages (ui != uiNone),
	// uploaded via glTexSubImage2D only when the menu actually changes.
	gpuUiTexID         uint32 = 1
	gpuFirstAssetTexID uint32 = 16
)

type gpuTexAsset struct {
	key    string
	isMask bool
}

var _ core.GpuSceneReporter = (*Session)(nil)

func (s *Session) SupportsGPU() bool {
	return s.gpuEnabled
}

// ComposeGPU emits a compact KZDL v1 Display List plus texture upload/eviction
// deltas for libkizunagpu.so.
//
//   - Gameplay (ui == uiNone): 100% native GPU pipeline (layers, op=18 Ints[24]
//     2-pass Gaussian blur, all 6 op=9 transitions incl. Zoom3/BitmapFade/Blur3/Zyami,
//     3-pass hardware ping-pong MotionBlur, op=50 flash, op=51/52 noise, and
//     native message window/button/choice sprite-sheet quads). Zero CPU pixel work.
//   - Menus (ui != uiNone): renders pixel-identical native UI into s.frame and
//     uploads the single dynamic texture gpuUiTexID (glTexSubImage2D) only when
//     dirty, guaranteeing zero menu regressions and flicker-free switching.
func (s *Session) ComposeGPU(gpuEpoch uint32, _, _ int) (core.GpuComposeResult, error) {
	if !s.gpuEnabled {
		return core.GpuComposeResult{
			CanvasWidth:    s.width,
			CanvasHeight:   s.height,
			UseCPUFallback: true,
		}, nil
	}
	if s.gpuEnc == nil {
		s.gpuEnc = core.NewGpuEncoder()
	}
	if s.gpuTracker == nil {
		s.gpuTracker = core.NewGpuTextureTracker(core.DefaultGpuTextureBudgetBytes)
	}
	if s.gpuNextTexID < gpuFirstAssetTexID {
		s.gpuNextTexID = gpuFirstAssetTexID
	}
	if s.gpuTexByKey == nil {
		s.gpuTexByKey = make(map[string]uint32, 64)
		s.gpuTexMeta = make(map[uint32]gpuTexAsset, 64)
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

	epochChanged := s.gpuTracker.BeginFrame(gpuEpoch)
	if epochChanged {
		s.gpuMotionValid = false
		s.gpuNeedResetMB = true
	}

	if !s.dirty && !epochChanged {
		return core.GpuComposeResult{
			Dirty:        false,
			CanvasWidth:  s.width,
			CanvasHeight: s.height,
		}, nil
	}

	var uploads []core.GpuTextureDesc
	var evictions []uint32
	touch := func(desc core.GpuTextureDesc) {
		up, ev := s.gpuTracker.Touch(desc)
		if up {
			uploads = append(uploads, desc)
		}
		if len(ev) > 0 {
			evictions = append(evictions, ev...)
		}
	}

	var frameFlags uint16
	if s.gpuNeedResetMB || epochChanged {
		frameFlags |= core.GpuFrameFlagResetMotionBlur
		s.gpuNeedResetMB = false
	}

	s.gpuEnc.Begin(uint32(s.width), uint32(s.height), frameFlags)

	if s.ui != uiNone {
		// Static menu screen: keep proven pixel-identical UI renderer and update
		// single dynamic texture gpuUiTexID only when s.dirty was true.
		s.gpuMotionValid = false
		if s.dirty {
			s.render()
			s.gpuUiTexGen++
			if s.gpuUiTexGen == 0 {
				s.gpuUiTexGen = 1
			}
		} else if s.gpuUiTexGen == 0 {
			s.render()
			s.gpuUiTexGen = 1
		}
		touch(core.GpuTextureDesc{
			ID:       gpuUiTexID,
			Gen:      s.gpuUiTexGen,
			Width:    uint32(s.width),
			Height:   uint32(s.height),
			Format:   core.GpuPixelFormatRGBA8,
			ByteSize: uint32(s.width * s.height * 4),
		})
		s.gpuEnc.BeginPass(core.GpuPassScreen)
		q := core.NewFullQuad(gpuUiTexID, 0, 0, float32(s.width), float32(s.height))
		q.BlendMode = core.GpuBlendCopy
		s.gpuEnc.DrawQuad(q)
		s.gpuEnc.EndPass()
	} else {
		s.renderGameplayGPU(epochChanged, touch)
	}

	s.dirty = false
	dl := append([]byte(nil), s.gpuEnc.Finish()...)
	return core.GpuComposeResult{
		Dirty:        true,
		CanvasWidth:  s.width,
		CanvasHeight: s.height,
		DisplayList:  dl,
		Uploads:      uploads,
		Evictions:    evictions,
	}, nil
}

// ReadGPUTexture copies decoded RGBA8 or R8 pixels directly into the host's C
// staging buffer with zero extra intermediate copies.
func (s *Session) ReadGPUTexture(id uint32, dst unsafe.Pointer, n int) int {
	if id == 0 || dst == nil || n <= 0 {
		return 0
	}
	if id == gpuUiTexID {
		if s.frame == nil || len(s.frame.Pix) == 0 {
			return 0
		}
		need := s.width * s.height * 4
		if need > len(s.frame.Pix) {
			need = len(s.frame.Pix)
		}
		if n < need {
			return 0
		}
		return copy(unsafe.Slice((*byte)(dst), need), s.frame.Pix[:need])
	}

	meta, ok := s.gpuTexMeta[id]
	if !ok || meta.key == "" {
		return 0
	}
	img := s.loadImageRaw(meta.key)
	if img == nil {
		return 0
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return 0
	}
	if meta.isMask {
		need := w * h
		if n < need {
			return 0
		}
		out := unsafe.Slice((*byte)(dst), need)
		src := img.Pix
		// Extract red/grayscale channel into 1-byte R8 texture (4x less VRAM/bandwidth).
		for i := 0; i < need; i++ {
			out[i] = src[i*4]
		}
		return need
	}
	need := w * h * 4
	if n < need || len(img.Pix) < need {
		return 0
	}
	return copy(unsafe.Slice((*byte)(dst), need), img.Pix[:need])
}

func (s *Session) gpuEnsureTexture(rel string, asMask bool, touch func(core.GpuTextureDesc)) (uint32, *image.RGBA) {
	if rel == "" {
		return 0, nil
	}
	resolved := s.resolveTexturePath(rel)
	key := resolved
	img := s.loadImageRaw(resolved)
	if img == nil {
		orig := normalizeNekoPath(rel)
		if orig != resolved {
			img = s.loadImageRaw(orig)
			key = orig
		}
	}
	if img == nil {
		return 0, nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return 0, nil
	}

	mapKey := "rgba:" + key
	fmtKind := core.GpuPixelFormatRGBA8
	if asMask {
		mapKey = "mask:" + key
		fmtKind = core.GpuPixelFormatR8
	}
	texID, ok := s.gpuTexByKey[mapKey]
	if !ok {
		texID = s.gpuNextTexID
		s.gpuNextTexID++
		s.gpuTexByKey[mapKey] = texID
		s.gpuTexMeta[texID] = gpuTexAsset{key: key, isMask: asMask}
	}

	touch(core.GpuTextureDesc{
		ID:       texID,
		Gen:      1,
		Width:    uint32(w),
		Height:   uint32(h),
		Format:   fmtKind,
		ByteSize: uint32(w * h * int(fmtKind.BytesPerPixel())),
	})
	return texID, img
}

func (s *Session) renderGameplayGPU(epochChanged bool, touch func(core.GpuTextureDesc)) {
	s.textRuns = s.textRuns[:0]

	// 1. Stage / Transition rendering into GpuPassStage.
	if s.transition.active && s.transPrevSprites != nil && s.userCfg.EffectOn {
		s.emitSpriteMapGPU(core.GpuPassTransPrev, s.transPrevSprites, s.transGen, touch)
		s.emitSpriteMapGPU(core.GpuPassStage, s.activeSprites, 0, touch)

		transType := mapTransitionType(s.transition.kind)
		var maskTexID uint32
		param0 := float32(0)
		param1 := float32(0)
		switch transType {
		case core.GpuTransBitmapFade:
			if s.transition.maskPath != "" {
				maskTexID, _ = s.gpuEnsureTexture(s.transition.maskPath, true, touch)
			}
			if maskTexID == 0 {
				transType = core.GpuTransFade
			} else {
				param0 = 0.15
			}
		case core.GpuTransBlur3:
			param0 = 24.0
		case core.GpuTransZoom3:
			param0 = 0.5
		case core.GpuTransZyami:
			param0 = 2.0
			param1 = s.noiseSeed
		}
		s.gpuEnc.Transition(core.GpuTransitionCmd{
			Type:       transType,
			PrevTarget: core.GpuPassTransPrev,
			CurTarget:  core.GpuPassStage,
			DstTarget:  core.GpuPassStage,
			MaskTexID:  maskTexID,
			Progress:   float32(s.transition.progress()),
			Param0:     param0,
			Param1:     param1,
		})
	} else {
		s.emitSpriteMapGPU(core.GpuPassStage, s.activeSprites, 0, touch)
	}

	// 2. 1:1 rinjin.exe CMotionBlur3D (0x5bca59..0x5bcb6b): runs on stage before
	// message window so dialogue/buttons never smear.
	if s.motionBlur && s.userCfg.EffectOn {
		dtFrames := s.lastEffectDtFrames
		if dtFrames <= 0 {
			dtFrames = 1.0
		} else if dtFrames < 0.25 {
			dtFrames = 0.25
		} else if dtFrames > 4.0 {
			dtFrames = 4.0
		}
		persistence := core.GpuMotionBlurPersistence(int(math.Round(s.motionBlurParam)), dtFrames)
		flags := core.GpuMotionBlurFlagActive
		if !s.gpuMotionValid || epochChanged {
			flags |= core.GpuMotionBlurFlagReset
			s.gpuMotionValid = true
		}
		s.gpuEnc.MotionBlur(core.GpuMotionBlurCmd{
			Flags:       flags,
			SrcTarget:   core.GpuPassStage,
			DstTarget:   core.GpuPassStage,
			Persistence: persistence,
			Passes:      1,
		})
	} else {
		s.gpuMotionValid = false
	}

	// 3. op=50 Screen Flash & op=51/52 Screen Noise on GpuPassStage.
	if fa := s.flash.alpha(); fa > 0 && s.userCfg.EffectOn {
		s.gpuEnc.BeginPass(core.GpuPassStage)
		s.gpuEnc.SolidOverlay(core.GpuSolidOverlayCmd{
			BlendMode: core.GpuBlendNormal,
			DstX:      0,
			DstY:      0,
			DstW:      float32(s.width),
			DstH:      float32(s.height),
			R:         float32(s.flash.r) / 255.0,
			G:         float32(s.flash.g) / 255.0,
			B:         float32(s.flash.b) / 255.0,
			A:         float32(fa) / 255.0,
		})
		s.gpuEnc.EndPass()
	}
	if s.noiseActive && s.userCfg.EffectOn {
		s.gpuEnc.BeginPass(core.GpuPassStage)
		s.gpuEnc.SolidOverlay(core.GpuSolidOverlayCmd{
			Flags:         core.GpuOverlayFlagNoise,
			BlendMode:     core.GpuBlendNormal,
			DstX:          0,
			DstY:          0,
			DstW:          float32(s.width),
			DstH:          float32(s.height),
			R:             0.5,
			G:             0.5,
			B:             0.5,
			A:             0.22,
			NoiseStrength: 0.85,
			Seed:          s.noiseSeed,
		})
		s.gpuEnc.EndPass()
	}

	// 4. Present composited stage to Screen, then draw crisp native message box
	// and choice UI directly over Screen (zero motion-blur bleed).
	s.gpuEnc.CopyPass(core.GpuPassStage, core.GpuPassScreen)
	s.gpuEnc.BeginPass(core.GpuPassScreen)
	s.emitGameplayUIGPU(touch)
	s.gpuEnc.EndPass()
}

func mapTransitionType(kind int) core.GpuTransitionType {
	switch kind {
	case 0:
		return core.GpuTransNone
	case 1:
		return core.GpuTransFade
	case 2:
		return core.GpuTransBitmapFade
	case 40:
		return core.GpuTransBlur3
	case 53:
		return core.GpuTransZoom3
	case 54:
		return core.GpuTransZyami
	default:
		return core.GpuTransFade
	}
}

func (s *Session) emitSpriteMapGPU(target core.GpuPassTarget, sprites map[int]spriteObj, maxTransGen uint64, touch func(core.GpuTextureDesc)) {
	slots := make([]int, 0, len(sprites))
	for k := range sprites {
		slots = append(slots, k)
	}
	sort.Ints(slots)

	shakeX, shakeY := 0, 0
	if s.userCfg.EffectOn {
		shakeX, shakeY = s.shake.offset()
	}

	s.gpuEnc.BeginPass(target)
	s.gpuEnc.Clear(core.GpuClearCmd{R: 0, G: 0, B: 0, A: 1})

	for _, slot := range slots {
		sp := sprites[slot]
		if segs := s.spriteTweens[slot]; len(segs) > 0 {
			sp = applySpriteTweensBefore(sp, segs, maxTransGen)
		}
		if !sp.Visible || sp.Alpha <= 0 || sp.Path == "" {
			continue
		}
		texID, img := s.gpuEnsureTexture(sp.Path, false, touch)
		if texID == 0 || img == nil {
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

		// Exact rinjin.exe CTransLoadSprite (0x4e3b1a..0x4e3cb0) anchor math.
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

		pivX := float32(imgW) * 0.5
		if sp.CustomPivotX {
			pivX = float32(sp.ScalePivotX)
		}
		pivY := float32(imgH) * 0.5
		if sp.CustomPivotY {
			pivY = float32(sp.ScalePivotY)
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

		alpha := float32(clampInt(sp.Alpha, 0, 255)) / 255.0
		rotRad := float32(float64(sp.RotDeg%360) * math.Pi / 180.0)

		quad := core.GpuDrawQuadCmd{
			TexID:     texID,
			BlendMode: core.GpuBlendNormal,
			SrcU0:     0, SrcV0: 0, SrcU1: 1, SrcV1: 1,
			DstX:     float32(baseX + animDX + shDX),
			DstY:     float32(baseY + animDY + shDY),
			DstW:     float32(imgW),
			DstH:     float32(imgH),
			PivotX:   pivX,
			PivotY:   pivY,
			ScaleX:   float32(sx) / 1000.0,
			ScaleY:   float32(sy) / 1000.0,
			RotRad:   rotRad,
			Alpha:    alpha,
			TintRGBA: 0xFFFFFFFF,
		}

		// op=18 Ints[25]!=0 -> Ints[24]: Per-sprite Gaussian defocus blur (305x in rinjin).
		if sp.Blur > 0 && s.userCfg.EffectOn {
			blurQuad := quad
			blurQuad.BlendMode = core.GpuBlendCopy
			radius := float32(sp.Blur) * 0.8
			if radius > 48.0 {
				radius = 48.0
			}
			s.gpuEnc.BeginPass(core.GpuPassScratchA)
			s.gpuEnc.Clear(core.GpuClearCmd{R: 0, G: 0, B: 0, A: 0})
			s.gpuEnc.DrawQuad(blurQuad)
			s.gpuEnc.BlurPass(core.GpuBlurPassCmd{
				SrcTarget: core.GpuPassScratchA,
				DstTarget: core.GpuPassScratchA,
				Radius:    radius,
				Sigma:     0,
			})
			s.gpuEnc.BeginPass(target)
			comp := core.NewFullQuad(uint32(core.GpuPassScratchA), 0, 0, float32(s.width), float32(s.height))
			comp.Flags = core.GpuQuadFlagSourcePass
			comp.BlendMode = core.GpuBlendNormal
			s.gpuEnc.DrawQuad(comp)
		} else {
			s.gpuEnc.DrawQuad(quad)
		}
	}

	s.gpuEnc.EndPass()
}

func (s *Session) emitCellGPU(rel string, cols, rows, col, row, dx, dy int, touch func(core.GpuTextureDesc)) {
	texID, img := s.gpuEnsureTexture(rel, false, touch)
	if texID == 0 || img == nil || cols <= 0 || rows <= 0 {
		return
	}
	b := img.Bounds()
	cw := float32(b.Dx()) / float32(cols)
	ch := float32(b.Dy()) / float32(rows)
	u0 := float32(col) / float32(cols)
	u1 := float32(col+1) / float32(cols)
	v0 := float32(row) / float32(rows)
	v1 := float32(row+1) / float32(rows)
	s.gpuEnc.DrawQuad(core.GpuDrawQuadCmd{
		TexID:     texID,
		BlendMode: core.GpuBlendNormal,
		SrcU0:     u0, SrcV0: v0, SrcU1: u1, SrcV1: v1,
		DstX:     float32(dx),
		DstY:     float32(dy),
		DstW:     cw,
		DstH:     ch,
		PivotX:   cw * 0.5,
		PivotY:   ch * 0.5,
		ScaleX:   1,
		ScaleY:   1,
		Alpha:    1,
		TintRGBA: 0xFFFFFFFF,
	})
}

func (s *Session) emitGameplayUIGPU(touch func(core.GpuTextureDesc)) {
	// 1:1 native message window matching renderGameplay() in session.go.
	if s.showMessageFrame && s.msgVisible && !s.hideMsgBox && (s.curText != "" || s.curSpeaker != "") {
		if texID, win := s.gpuEnsureTexture("obj/l000_000.bmp", false, touch); texID != 0 && win != nil {
			b := win.Bounds()
			q := core.NewFullQuad(texID, 0, 479, float32(b.Dx()), float32(b.Dy()))
			q.Alpha = float32(clampInt(s.userCfg.MsgOpacity, 0, 100)) / 100.0
			s.gpuEnc.DrawQuad(q)
		}

		var tutImg string
		var tutRows, tutRow, tutX, tutY int

		// Right 3 buttons (obj/l001_000.bmp 3x5)
		for i := 0; i < 3; i++ {
			row := 0
			disabled := i == 1 && s.lastVoice == "" && s.lastVoiceRel == ""
			if disabled {
				row = 4
			} else if s.isHovered(msgRightBtnRects[i]) {
				row = 1
				tutImg, tutRows, tutRow, tutX, tutY = "obj/l004_000.bmp", 10, i, 932, 523
			}
			s.emitCellGPU("obj/l001_000.bmp", 3, 5, i, row, msgRightBtnRects[i].x, msgRightBtnRects[i].y, touch)
		}

		// Bottom-left 9 buttons (obj/l002_000.bmp 9x5 + replay obj/k000_000.bmp 1x5)
		for i := 0; i < 9; i++ {
			r := msgBottomBtnRect(i)
			hov := s.isHovered(r)
			if i == 8 && s.inReplay {
				kRow := 0
				if hov {
					kRow = 1
					tutImg, tutRows, tutRow, tutX, tutY = "obj/k001_000.bmp", 1, 0, 932, 523
				}
				s.emitCellGPU("obj/k000_000.bmp", 1, 5, 0, kRow, r.x, r.y, touch)
				continue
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
			s.emitCellGPU("obj/l002_000.bmp", 9, 5, i, row, r.x, r.y, touch)
		}

		// Bottom-right 4 buttons (obj/l008_000.bmp 3x5 + obj/l008_001.bmp 1x5)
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
		s.emitCellGPU("obj/l008_000.bmp", 3, 5, 0, expRow, msgExpressRect.x, msgExpressRect.y, touch)

		if s.isHovered(msgEjacRect) {
			tutImg, tutRows, tutRow, tutX, tutY = "obj/l009_000.bmp", 3, 1, 807, 523
		}
		s.emitCellGPU("obj/l008_000.bmp", 3, 5, 1, 4, msgEjacRect.x, msgEjacRect.y, touch)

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
		s.emitCellGPU("obj/l008_000.bmp", 3, 5, 2, extRow, msgExtRect.x, msgExtRect.y, touch)

		gtRow := 2
		if s.gtMode {
			gtRow = 0
		}
		if s.isHovered(msgGTRect) {
			gtRow++
			tutImg, tutRows, tutRow, tutX, tutY = "obj/l009_001.bmp", 1, 0, 893, 523
		}
		s.emitCellGPU("obj/l008_001.bmp", 1, 5, 0, gtRow, msgGTRect.x, msgGTRect.y, touch)

		if tutImg != "" && s.userCfg.CheckFlags[5] {
			s.emitCellGPU(tutImg, 1, tutRows, 0, tutRow, tutX, tutY, touch)
		}

		if s.step == core.StepAwaitInput {
			if texID, wm := s.gpuEnsureTexture("obj/l003_000.bmp", false, touch); texID != 0 && wm != nil {
				b := wm.Bounds()
				s.gpuEnc.DrawQuad(core.NewFullQuad(texID, 1048, 637, float32(b.Dx()), float32(b.Dy())))
			}
		}

		// Speaker & dialogue TextRuns for Flutter's transparent FramePainter (KizunaVN.ttf).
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

	// Native choice overlay (n000_000 + n001_*)
	if s.step == core.StepAwaitChoice && len(s.choices) > 0 && s.showMessageFrame {
		s.gpuEnc.SolidOverlay(core.GpuSolidOverlayCmd{
			BlendMode: core.GpuBlendNormal,
			DstX:      0,
			DstY:      0,
			DstW:      float32(s.width),
			DstH:      float32(s.height),
			R:         8.0 / 255.0,
			G:         8.0 / 255.0,
			B:         18.0 / 255.0,
			A:         125.0 / 255.0,
		})
		if texID, hdr := s.gpuEnsureTexture("obj/n000_000.bmp", false, touch); texID != 0 && hdr != nil {
			b := hdr.Bounds()
			s.gpuEnc.DrawQuad(core.NewFullQuad(texID, 483, 107, float32(b.Dx()), float32(b.Dy())))
		}
		if s.choiceImg != "" {
			for i := 0; i < 2 && i < len(s.choices); i++ {
				row := 0
				if s.isHovered(choiceBtnRects[i]) {
					row = 1
				}
				s.emitCellGPU(s.choiceImg, 2, 5, i, row, choiceBtnRects[i].x, choiceBtnRects[i].y, touch)
			}
		}
	}
}

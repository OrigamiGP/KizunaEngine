package nekosdk

import (
	"image"
	"image/color"
	"testing"
	"unsafe"

	"kizuna/enginego/core"
)

func makeSolidRGBA(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func TestNekoGpuZoom3WithoutPendingDirtyAndBlurPass(t *testing.T) {
	s := New()
	s.ui = uiNone
	s.imgCache["cg/c001.bmp"] = makeSolidRGBA(1280, 720, color.RGBA{200, 100, 50, 255})
	s.imgCache["cg/fg110.bmp"] = makeSolidRGBA(1280, 720, color.RGBA{10, 200, 250, 180})
	s.imgCache["effect/mask01.bmp"] = makeSolidRGBA(1280, 720, color.RGBA{128, 128, 128, 255})

	// 1. Place slots 102 (blurred base CG via op=18 Ints[25]=1 Ints[24]=10) and 110 (foreground overlay).
	s.pendingSprites[102] = spriteObj{Path: "cg/c001.bmp", Anchor: 0, ScaleX: 1100, ScaleY: 1100, Blur: 10, Alpha: 256, Visible: true}
	s.pendingSprites[110] = spriteObj{Path: "cg/fg110.bmp", Anchor: 0, ScaleX: 1200, ScaleY: 1200, Alpha: 200, Visible: true}
	s.pendingDirty = true
	s.commitPendingSprites()
	if s.pendingDirty {
		t.Fatalf("pendingDirty should be false right after commitPendingSprites")
	}

	// 2. Trigger op=9 type=53 (CTrans3DZoom3) with pendingDirty==false (matches Replay #1 [449]/[458]/[460]),
	// immediately followed by op=25 camera pullback + op=5 dialogue to verify non-blocking overlap!
	var ints9 [53]int32
	ints9[0] = 10
	ints9[3] = 9
	ints9[4] = 53
	ints9[5] = 1000
	ints9[36] = 11
	var ints25 [53]int32
	ints25[0] = 11
	ints25[3] = 25
	ints25[7] = 102
	ints25[8] = 1500
	ints25[9] = 1500
	ints25[21] = 1
	ints25[29] = 60
	ints25[32] = 1
	ints25[36] = 12
	var ints5 [53]int32
	ints5[0] = 12
	ints5[3] = 5
	ints5[36] = 0
	var strs5 [32][]byte
	strs5[0] = []byte("桃華")
	strs5[1] = []byte("测试 GPU 管线演出")
	s.scriptCache["scr/zoom3.txt"] = &AdvScript{
		StartID: 10,
		ByID:    map[int32]int{10: 0, 11: 1, 12: 2},
		Nodes: []AdvNode{
			{ID: 10, Op: 9, Ints: ints9},
			{ID: 11, Op: 25, Ints: ints25},
			{ID: 12, Op: 5, Ints: ints5, Strs: strs5},
		},
	}
	s.scrScript = "scr/zoom3.txt"
	s.scrNodeID = 10
	st, err := s.Run(16)
	if err != nil || st != core.StepAwaitInput {
		t.Fatalf("non-blocking op=9 type=53 must continue through op=25 into op=5 StepAwaitInput: st=%v err=%v", st, err)
	}
	if !s.transition.active || s.transition.kind != 53 {
		t.Fatalf("Zoom3 transition must remain active concurrently with op=25 & op=5: %+v", s.transition)
	}
	if len(s.spriteTweens[102]) == 0 {
		t.Fatalf("post-op=9 op=25 tween must run concurrently with Zoom3")
	}
	// Verify transGen isolation: pre-transition snapshot must NOT be altered by post-op=9 tween.
	if spPrev := applySpriteTweensBefore(s.transPrevSprites[102], s.spriteTweens[102], s.transGen); spPrev.ScaleX != 1100 {
		t.Fatalf("transPrevSprites must keep pre-transition scale 1100, got %d", spPrev.ScaleX)
	}

	// Enable MotionBlur (param=200) and op=50 Flash + op=51 Noise simultaneously.
	s.motionBlur = true
	s.motionBlurParam = 200
	s.flash.start(255, 240, 220, 0, 500, 500)
	s.noiseActive = true

	// 3. ComposeGPU on epoch 1 -> verifies DisplayList, uploads, BlurPass, Zoom3, MotionBlur, Flash, Noise, TextRuns.
	res, err := s.ComposeGPU(1, 1280, 720)
	if err != nil {
		t.Fatalf("ComposeGPU failed: %v", err)
	}
	if !res.Dirty || res.UseCPUFallback {
		t.Fatalf("expected Dirty=true UseCPUFallback=false, got %+v", res)
	}
	if len(res.Uploads) < 2 {
		t.Fatalf("expected >=2 texture uploads on epoch 1, got %d", len(res.Uploads))
	}

	dl, err := core.DecodeGpuDisplayList(res.DisplayList)
	if err != nil {
		t.Fatalf("DecodeGpuDisplayList failed: %v", err)
	}
	var hasBlur, hasZoom3, hasMotionBlur, hasFlash, hasNoise bool
	var drawQuadCount int
	for _, cmd := range dl.Commands {
		switch cmd.Op {
		case core.GpuCmdBlurPass:
			hasBlur = true
			if cmd.BlurPass.Radius <= 0 {
				t.Fatalf("expected positive blur radius, got %v", cmd.BlurPass.Radius)
			}
		case core.GpuCmdTransition:
			if cmd.Transition.Type == core.GpuTransZoom3 {
				hasZoom3 = true
			}
		case core.GpuCmdMotionBlur:
			hasMotionBlur = true
			if (cmd.MotionBlur.Flags & core.GpuMotionBlurFlagReset) == 0 {
				t.Fatalf("first GPU motion blur frame must set Reset flag")
			}
		case core.GpuCmdSolidOverlay:
			if (cmd.Overlay.Flags & core.GpuOverlayFlagNoise) != 0 {
				hasNoise = true
			} else {
				hasFlash = true
			}
		case core.GpuCmdDrawQuad:
			drawQuadCount++
		}
	}
	if !hasBlur || !hasZoom3 || !hasMotionBlur || !hasFlash || !hasNoise || drawQuadCount < 4 {
		t.Fatalf("missing GPU primitives: blur=%v zoom3=%v mb=%v flash=%v noise=%v quads=%d",
			hasBlur, hasZoom3, hasMotionBlur, hasFlash, hasNoise, drawQuadCount)
	}
	if len(s.TextRuns()) < 2 {
		t.Fatalf("expected speaker + dialogue TextRuns, got %d", len(s.TextRuns()))
	}

	// 4. Verify ReadGPUTexture returns exact RGBA8 pixels for uploaded textures.
	u0 := res.Uploads[0]
	buf := make([]byte, u0.ByteSize)
	written := s.ReadGPUTexture(u0.ID, unsafe.Pointer(&buf[0]), len(buf))
	if uint32(written) != u0.ByteSize {
		t.Fatalf("ReadGPUTexture wrote %d, want %d", written, u0.ByteSize)
	}

	// 5. Second frame on same epoch -> zero redundant texture uploads, MotionBlur Reset cleared.
	s.dirty = true
	res2, err := s.ComposeGPU(1, 1280, 720)
	if err != nil {
		t.Fatalf("ComposeGPU frame 2 failed: %v", err)
	}
	if len(res2.Uploads) != 0 {
		t.Fatalf("expected 0 uploads on cached frame 2, got %d", len(res2.Uploads))
	}
	dl2, err := core.DecodeGpuDisplayList(res2.DisplayList)
	if err != nil {
		t.Fatalf("DecodeGpuDisplayList frame 2 failed: %v", err)
	}
	for _, cmd := range dl2.Commands {
		if cmd.Op == core.GpuCmdMotionBlur && (cmd.MotionBlur.Flags&core.GpuMotionBlurFlagReset) != 0 {
			t.Fatalf("steady frame 2 should not reset motion blur")
		}
	}

	// 6. Epoch bump (1 -> 2, EGL surface recreated) -> forces full re-upload + motion blur reset!
	res3, err := s.ComposeGPU(2, 1280, 720)
	if err != nil {
		t.Fatalf("ComposeGPU epoch 2 failed: %v", err)
	}
	if !res3.Dirty || len(res3.Uploads) < 2 {
		t.Fatalf("epoch bump must force re-upload of active textures, got dirty=%v uploads=%d", res3.Dirty, len(res3.Uploads))
	}
}

func TestOp50FlashWaitModeAndOp74GpuContinuity(t *testing.T) {
	mkNode := func(id, op int32, fields map[int]int32, s0 string) AdvNode {
		var ints [53]int32
		ints[0] = id
		ints[3] = op
		for k, v := range fields {
			ints[k] = v
		}
		var strs [32][]byte
		if s0 != "" {
			strs[0] = []byte(s0)
		}
		return AdvNode{ID: id, Op: op, Ints: ints, Strs: strs}
	}
	s := New()
	s.ui = uiNone
	s.imgCache["cg/a.bmp"] = makeSolidRGBA(1280, 720, color.RGBA{100, 120, 140, 255})
	s.activeSprites[102] = spriteObj{Path: "cg/a.bmp", ScaleX: 1000, ScaleY: 1000, Alpha: 256, Visible: true}

	// Verify op=50 Ints[12]=1 (wait fadeInMs=200ms) yields StepWait with WaitMs=200
	// before executing the subsequent op=5 dialogue, and re-issuing op=74 while
	// gpuMotionValid==true does NOT wipe gpuNeedResetMB.
	s.scriptCache["scr/flash_mb.txt"] = &AdvScript{
		StartID: 1,
		ByID:    map[int32]int{1: 0, 2: 1, 3: 2, 4: 3},
		Nodes: []AdvNode{
			mkNode(1, 74, map[int]int32{4: 200, 36: 2}, ""),
			mkNode(2, 50, map[int]int32{4: 100, 5: 255, 6: 255, 7: 255, 9: 200, 11: 200, 12: 1, 36: 3}, ""),
			mkNode(3, 74, map[int]int32{4: 300, 36: 4}, ""),
			mkNode(4, 5, map[int]int32{36: 0}, ""),
		},
	}
	s.scrScript = "scr/flash_mb.txt"
	s.scrNodeID = 1

	st, err := s.Run(16)
	if err != nil || st != core.StepWait || s.State().WaitMs != 200 || !s.flash.active {
		t.Fatalf("op=50 Ints[12]=1 must wait fadeInMs=200ms: st=%v waitMs=%d flash=%v err=%v", st, s.State().WaitMs, s.flash.active, err)
	}
	// Render one GPU frame to seed gpuMotionValid=true.
	if _, err := s.ComposeGPU(1, 1280, 720); err != nil {
		t.Fatalf("ComposeGPU failed: %v", err)
	}
	if !s.gpuMotionValid || s.gpuNeedResetMB {
		t.Fatalf("expected gpuMotionValid=true gpuNeedResetMB=false after first GPU motion blur frame")
	}

	// Finish op=50 wait -> runs node 3 (op=74 param=300) and stops on node 4 (op=5).
	st, err = s.Advance()
	if err != nil || st != core.StepAwaitInput {
		t.Fatalf("expected StepAwaitInput after op=50 wait, got st=%v err=%v", st, err)
	}
	if s.gpuNeedResetMB {
		t.Fatalf("re-issuing op=74 while gpuMotionValid==true must preserve GPU motion blur trail")
	}
	if s.motionBlurParam != 300 {
		t.Fatalf("expected motionBlurParam=300, got %v", s.motionBlurParam)
	}
}

func TestNekoGpuBitmapFadeR8MaskAndMenuDynamicTex(t *testing.T) {
	s := New()
	s.ui = uiNone
	s.imgCache["cg/bg1.bmp"] = makeSolidRGBA(1280, 720, color.RGBA{40, 80, 120, 255})
	s.imgCache["effect/rule.bmp"] = makeSolidRGBA(64, 32, color.RGBA{0x77, 0x77, 0x77, 255})
	s.activeSprites[100] = spriteObj{Path: "cg/bg1.bmp", ScaleX: 1000, ScaleY: 1000, Alpha: 256, Visible: true}
	s.transPrevSprites = map[int]spriteObj{100: s.activeSprites[100]}
	s.transition.start(2, 500, "effect/rule.bmp")
	s.dirty = true

	res, err := s.ComposeGPU(1, 1280, 720)
	if err != nil {
		t.Fatalf("ComposeGPU BitmapFade failed: %v", err)
	}
	var maskUpload *core.GpuTextureDesc
	for i := range res.Uploads {
		if res.Uploads[i].Format == core.GpuPixelFormatR8 {
			maskUpload = &res.Uploads[i]
			break
		}
	}
	if maskUpload == nil || maskUpload.ByteSize != 64*32 {
		t.Fatalf("expected R8 64x32 mask upload, got %+v", res.Uploads)
	}
	r8 := make([]byte, maskUpload.ByteSize)
	if n := s.ReadGPUTexture(maskUpload.ID, unsafe.Pointer(&r8[0]), len(r8)); uint32(n) != maskUpload.ByteSize || r8[0] != 0x77 {
		t.Fatalf("ReadGPUTexture R8 failed: n=%d r8[0]=0x%x", n, r8[0])
	}

	// Switch to static menu (uiTitle) -> emits gpuUiTexID dynamic upload and 1 quad to Screen.
	s.ui = uiTitle
	s.dirty = true
	menuRes, err := s.ComposeGPU(1, 1280, 720)
	if err != nil || !menuRes.Dirty {
		t.Fatalf("ComposeGPU menu failed: err=%v dirty=%v", err, menuRes.Dirty)
	}
	if len(menuRes.Uploads) != 1 || menuRes.Uploads[0].ID != gpuUiTexID {
		t.Fatalf("expected single gpuUiTexID upload for menu, got %+v", menuRes.Uploads)
	}

	// Disable GPU via option toggle -> reports SupportsGPU()=false & UseCPUFallback=true.
	s.SetOption(optGpuCompositing, false)
	if s.SupportsGPU() {
		t.Fatalf("SupportsGPU should be false after SetOption(optGpuCompositing, false)")
	}
	fbRes, err := s.ComposeGPU(1, 1280, 720)
	if err != nil || !fbRes.UseCPUFallback {
		t.Fatalf("expected UseCPUFallback=true when GPU disabled, got err=%v fb=%v", err, fbRes.UseCPUFallback)
	}
}

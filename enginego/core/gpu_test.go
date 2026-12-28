package core

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"
)

func almostEqual32(a, b, eps float32) bool {
	return float32(math.Abs(float64(a-b))) <= eps
}

func TestGpuDisplayListRoundTripAllCommands(t *testing.T) {
	enc := NewGpuEncoder()
	enc.Begin(1280, 720, GpuFrameFlagResetMotionBlur)

	enc.Clear(GpuClearCmd{R: 0.1, G: 0.2, B: 0.3, A: 1.0})
	enc.BeginPass(GpuPassScratchA)

	q := NewFullQuad(42, 100, 50, 640, 480)
	q.Flags = GpuQuadFlagNearest
	q.BlendMode = GpuBlendAdd
	q.SrcU0, q.SrcV0, q.SrcU1, q.SrcV1 = 0.1, 0.2, 0.9, 0.8
	q.PivotX, q.PivotY = 123, 77
	q.ScaleX, q.ScaleY = 1.75, -1.25
	q.RotRad = 0.5235988 // 30 deg
	q.Alpha = 0.65
	q.TintRGBA = 0xFFEEDD88
	enc.DrawQuad(q)

	enc.BlurPass(GpuBlurPassCmd{
		SrcTarget: GpuPassScratchA,
		DstTarget: GpuPassScratchA,
		Radius:    10.0,
		Sigma:     4.0,
	})
	enc.EndPass()

	enc.CopyPass(GpuPassStage, GpuPassTransPrev)

	enc.BeginPass(GpuPassStage)
	enc.DrawQuad(GpuDrawQuadCmd{
		Flags:     GpuQuadFlagSourcePass,
		TexID:     uint32(GpuPassScratchA),
		BlendMode: GpuBlendNormal,
		SrcU0:     0, SrcV0: 0, SrcU1: 1, SrcV1: 1,
		DstX: 0, DstY: 0, DstW: 1280, DstH: 720,
		PivotX: 640, PivotY: 360,
		ScaleX: 1, ScaleY: 1,
		Alpha:    1,
		TintRGBA: 0xFFFFFFFF,
	})
	enc.EndPass()

	// All 6 audited op=9 transition types.
	transTypes := []GpuTransitionType{
		GpuTransNone,
		GpuTransFade,
		GpuTransBitmapFade,
		GpuTransBlur3,
		GpuTransZoom3,
		GpuTransZyami,
	}
	for i, tt := range transTypes {
		enc.Transition(GpuTransitionCmd{
			Type:       tt,
			PrevTarget: GpuPassTransPrev,
			CurTarget:  GpuPassStage,
			DstTarget:  GpuPassStage,
			MaskTexID:  uint32(100 + i),
			Progress:   float32(i) * 0.2,
			Param0:     24.0,
			Param1:     float32(i * 17),
		})
	}

	enc.MotionBlur(GpuMotionBlurCmd{
		Flags:       GpuMotionBlurFlagActive | GpuMotionBlurFlagReset,
		SrcTarget:   GpuPassStage,
		DstTarget:   GpuPassScreen,
		Persistence: 0.7753,
		Passes:      3,
		PassAlpha:   100.0 / 255.0,
	})

	enc.SolidOverlay(GpuSolidOverlayCmd{
		Flags:         GpuOverlayFlagNoise,
		BlendMode:     GpuBlendMultiply,
		DstX:          10,
		DstY:          20,
		DstW:          1260,
		DstH:          700,
		R:             1.0,
		G:             0.8,
		B:             0.6,
		A:             0.4,
		NoiseStrength: 0.35,
		Seed:          99.5,
	})

	raw := enc.Finish()
	if enc.CommandCount() != 17 {
		t.Fatalf("expected 17 commands, got %d", enc.CommandCount())
	}

	dl, err := DecodeGpuDisplayList(raw)
	if err != nil {
		t.Fatalf("DecodeGpuDisplayList failed: %v", err)
	}
	if dl.Version != GpuDisplayListVersion {
		t.Fatalf("version mismatch: %d", dl.Version)
	}
	if dl.Flags != GpuFrameFlagResetMotionBlur {
		t.Fatalf("flags mismatch: %d", dl.Flags)
	}
	if dl.CanvasWidth != 1280 || dl.CanvasHeight != 720 {
		t.Fatalf("canvas mismatch: %dx%d", dl.CanvasWidth, dl.CanvasHeight)
	}
	if len(dl.Commands) != 17 {
		t.Fatalf("decoded cmd count mismatch: %d", len(dl.Commands))
	}

	if dl.Commands[0].Op != GpuCmdClear || !almostEqual32(dl.Commands[0].Clear.B, 0.3, 1e-6) {
		t.Fatalf("Clear cmd mismatch: %+v", dl.Commands[0])
	}
	if dl.Commands[1].Op != GpuCmdBeginPass || dl.Commands[1].BeginPass.Target != GpuPassScratchA {
		t.Fatalf("BeginPass mismatch: %+v", dl.Commands[1])
	}
	gotQ := dl.Commands[2].DrawQuad
	if dl.Commands[2].Op != GpuCmdDrawQuad || gotQ != q {
		t.Fatalf("DrawQuad mismatch:\ngot  %+v\nwant %+v", gotQ, q)
	}
	if dl.Commands[3].Op != GpuCmdBlurPass || dl.Commands[3].BlurPass.Radius != 10.0 || dl.Commands[3].BlurPass.Sigma != 4.0 {
		t.Fatalf("BlurPass mismatch: %+v", dl.Commands[3])
	}
	if dl.Commands[4].Op != GpuCmdEndPass {
		t.Fatalf("EndPass mismatch: %+v", dl.Commands[4])
	}
	if dl.Commands[5].Op != GpuCmdCopyPass || dl.Commands[5].CopyPass.SrcTarget != GpuPassStage || dl.Commands[5].CopyPass.DstTarget != GpuPassTransPrev {
		t.Fatalf("CopyPass mismatch: %+v", dl.Commands[5])
	}
	if dl.Commands[7].DrawQuad.Flags != GpuQuadFlagSourcePass || dl.Commands[7].DrawQuad.TexID != uint32(GpuPassScratchA) {
		t.Fatalf("SourcePass quad mismatch: %+v", dl.Commands[7])
	}
	for i, tt := range transTypes {
		tr := dl.Commands[9+i].Transition
		if dl.Commands[9+i].Op != GpuCmdTransition || tr.Type != tt || tr.MaskTexID != uint32(100+i) {
			t.Fatalf("Transition[%d] mismatch: %+v", i, dl.Commands[9+i])
		}
	}
	mb := dl.Commands[15].MotionBlur
	if dl.Commands[15].Op != GpuCmdMotionBlur || mb.Flags != (GpuMotionBlurFlagActive|GpuMotionBlurFlagReset) || mb.Passes != 3 || !almostEqual32(mb.Persistence, 0.7753, 1e-6) {
		t.Fatalf("MotionBlur mismatch: %+v", dl.Commands[15])
	}
	ov := dl.Commands[16].Overlay
	if dl.Commands[16].Op != GpuCmdSolidOverlay || ov.Flags != GpuOverlayFlagNoise || ov.BlendMode != GpuBlendMultiply || !almostEqual32(ov.NoiseStrength, 0.35, 1e-6) || !almostEqual32(ov.Seed, 99.5, 1e-6) {
		t.Fatalf("SolidOverlay mismatch: %+v", dl.Commands[16])
	}
}

func TestGpuEncoderReuseZeroStaleData(t *testing.T) {
	enc := NewGpuEncoder()

	enc.Begin(1280, 720, 0)
	enc.Clear(GpuClearCmd{A: 1})
	enc.DrawQuad(NewFullQuad(1, 0, 0, 1280, 720))
	frame1 := append([]byte(nil), enc.Finish()...)

	// Second frame has fewer commands; verify header count and exact length reset.
	enc.Begin(800, 600, GpuFrameFlagResetMotionBlur)
	enc.Clear(GpuClearCmd{R: 1, A: 1})
	frame2 := append([]byte(nil), enc.Finish()...)

	dl1, err := DecodeGpuDisplayList(frame1)
	if err != nil || len(dl1.Commands) != 2 || dl1.CanvasWidth != 1280 {
		t.Fatalf("frame1 bad: err=%v dl=%+v", err, dl1)
	}
	dl2, err := DecodeGpuDisplayList(frame2)
	if err != nil || len(dl2.Commands) != 1 || dl2.CanvasWidth != 800 || dl2.Flags != GpuFrameFlagResetMotionBlur {
		t.Fatalf("frame2 bad: err=%v dl=%+v", err, dl2)
	}
}

func TestDecodeGpuDisplayListErrorCases(t *testing.T) {
	enc := NewGpuEncoder()
	enc.Begin(1280, 720, 0)
	enc.Clear(GpuClearCmd{A: 1})
	valid := append([]byte(nil), enc.Finish()...)

	cases := []struct {
		name string
		mutate func([]byte) []byte
		want error
	}{
		{
			name: "short header",
			mutate: func(b []byte) []byte { return b[:10] },
			want: ErrGpuShortStream,
		},
		{
			name: "bad magic",
			mutate: func(b []byte) []byte {
				c := append([]byte(nil), b...)
				c[0] = 'X'
				return c
			},
			want: ErrGpuBadMagic,
		},
		{
			name: "unsupported version",
			mutate: func(b []byte) []byte {
				c := append([]byte(nil), b...)
				binary.LittleEndian.PutUint16(c[4:6], 99)
				return c
			},
			want: ErrGpuUnsupportedVer,
		},
		{
			name: "zero canvas dimensions",
			mutate: func(b []byte) []byte {
				c := append([]byte(nil), b...)
				binary.LittleEndian.PutUint32(c[8:12], 0)
				return c
			},
			want: ErrGpuInvalidDimensions,
		},
		{
			name: "truncated payload",
			mutate: func(b []byte) []byte { return b[:len(b)-3] },
			want: ErrGpuTruncatedCmd,
		},
		{
			name: "wrong payload size",
			mutate: func(b []byte) []byte {
				c := append([]byte(nil), b...)
				binary.LittleEndian.PutUint32(c[GpuDisplayListHeaderSize+4:GpuDisplayListHeaderSize+8], 12)
				return c[:len(c)-4]
			},
			want: ErrGpuBadPayloadLen,
		},
		{
			name: "unknown opcode",
			mutate: func(b []byte) []byte {
				c := append([]byte(nil), b...)
				binary.LittleEndian.PutUint16(c[GpuDisplayListHeaderSize:GpuDisplayListHeaderSize+2], 999)
				return c
			},
			want: ErrGpuUnknownOp,
		},
		{
			name: "trailing bytes",
			mutate: func(b []byte) []byte {
				return append(append([]byte(nil), b...), 0xDE, 0xAD)
			},
			want: ErrGpuTrailingBytes,
		},
		{
			name: "inflated cmd count",
			mutate: func(b []byte) []byte {
				c := append([]byte(nil), b...)
				binary.LittleEndian.PutUint32(c[16:20], 100000)
				return c
			},
			want: ErrGpuTruncatedCmd,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeGpuDisplayList(tc.mutate(valid))
			if !errors.Is(err, tc.want) {
				t.Fatalf("got err=%v, want %v", err, tc.want)
			}
		})
	}
}

func TestGpuQuadMatrix2DAndPivot(t *testing.T) {
	// 1. Identity quad: local (0,0) -> (100,50), (200,100) -> (300,150).
	q := NewFullQuad(1, 100, 50, 200, 100)
	x0, y0 := GpuQuadTransformPoint(q, 0, 0)
	x1, y1 := GpuQuadTransformPoint(q, 200, 100)
	if !almostEqual32(x0, 100, 1e-4) || !almostEqual32(y0, 50, 1e-4) ||
		!almostEqual32(x1, 300, 1e-4) || !almostEqual32(y1, 150, 1e-4) {
		t.Fatalf("identity transform failed: (%v,%v) (%v,%v)", x0, y0, x1, y1)
	}

	// 2. Center scale 2x keeps center fixed at (200, 100).
	q.ScaleX, q.ScaleY = 2, 2
	cx, cy := GpuQuadTransformPoint(q, 100, 50)
	tlx, tly := GpuQuadTransformPoint(q, 0, 0)
	if !almostEqual32(cx, 200, 1e-4) || !almostEqual32(cy, 100, 1e-4) ||
		!almostEqual32(tlx, 0, 1e-4) || !almostEqual32(tly, 0, 1e-4) {
		t.Fatalf("center 2x scale failed: center=(%v,%v) tl=(%v,%v)", cx, cy, tlx, tly)
	}

	// 3. Custom op=15 pivot (20, 10) with 90-degree clockwise rotation (Y-down).
	// In Y-down screen coords, rotating (+10, 0) by +90 deg CW yields (0, +10).
	qRot := NewFullQuad(1, 100, 50, 200, 100)
	qRot.PivotX, qRot.PivotY = 20, 10
	qRot.RotRad = float32(math.Pi / 2)
	px, py := GpuQuadTransformPoint(qRot, 20, 10)
	if !almostEqual32(px, 120, 1e-4) || !almostEqual32(py, 60, 1e-4) {
		t.Fatalf("pivot must remain fixed: got (%v,%v) want (120,60)", px, py)
	}
	rx, ry := GpuQuadTransformPoint(qRot, 30, 10) // +10 along local +X -> +10 along world +Y
	if !almostEqual32(rx, 120, 1e-4) || !almostEqual32(ry, 70, 1e-4) {
		t.Fatalf("90deg CW rotation failed: got (%v,%v) want (120,70)", rx, ry)
	}

	// 4. Negative ScaleX flips horizontally around center pivot.
	qFlip := NewFullQuad(1, 100, 50, 200, 100)
	qFlip.ScaleX = -1
	fx, fy := GpuQuadTransformPoint(qFlip, 0, 0)
	if !almostEqual32(fx, 300, 1e-4) || !almostEqual32(fy, 50, 1e-4) {
		t.Fatalf("horizontal flip failed: got (%v,%v) want (300,50)", fx, fy)
	}
}

func TestGpuRinjinFormulas(t *testing.T) {
	// CTrans3DZoom3 exact curve: prev 1.0->1.5, cur 1.5->1.0.
	p0, c0 := GpuZoom3Scales(0)
	if !almostEqual32(p0, 1.0, 1e-6) || !almostEqual32(c0, 1.5, 1e-6) {
		t.Fatalf("Zoom3(0) = (%v,%v), want (1.0,1.5)", p0, c0)
	}
	pHalf, cHalf := GpuZoom3Scales(0.5)
	wantDelta := float32(0.5 * math.Sin(math.Pi/4))
	if !almostEqual32(pHalf, 1.0+wantDelta, 1e-5) || !almostEqual32(cHalf, 1.5-wantDelta, 1e-5) {
		t.Fatalf("Zoom3(0.5) = (%v,%v)", pHalf, cHalf)
	}
	p1, c1 := GpuZoom3Scales(1)
	if !almostEqual32(p1, 1.5, 1e-6) || !almostEqual32(c1, 1.0, 1e-6) {
		t.Fatalf("Zoom3(1) = (%v,%v), want (1.5,1.0)", p1, c1)
	}

	// CMotionBlur3D 3-pass persistence at 60fps:
	// param=200 -> a=100/255 -> 1-(155/255)^3 = 0.7754182...
	k200 := GpuMotionBlurPersistence(200, 1.0)
	want200 := float32(1.0 - math.Pow(155.0/255.0, 3))
	if !almostEqual32(k200, want200, 1e-5) {
		t.Fatalf("MotionBlur(200, 1f) = %v, want %v", k200, want200)
	}
	// param=300 -> a=150/255 -> 1-(105/255)^3 = 0.9301851...
	k300 := GpuMotionBlurPersistence(300, 1.0)
	want300 := float32(1.0 - math.Pow(105.0/255.0, 3))
	if !almostEqual32(k300, want300, 1e-5) {
		t.Fatalf("MotionBlur(300, 1f) = %v, want %v", k300, want300)
	}
	// Frame-rate independence: 2 frames at 60fps = k60^2.
	k200TwoFrames := GpuMotionBlurPersistence(200, 2.0)
	if !almostEqual32(k200TwoFrames, k200*k200, 1e-4) {
		t.Fatalf("MotionBlur(200, 2f) = %v, want %v", k200TwoFrames, k200*k200)
	}
	if GpuMotionBlurPersistence(0, 1.0) != 0 {
		t.Fatalf("MotionBlur(0) must be 0")
	}
}

func TestGpuTextureTrackerLRUAndEpochInvalidation(t *testing.T) {
	// Budget = 1024 bytes (holds two 16x8 RGBA8 textures of 512 bytes each).
	tr := NewGpuTextureTracker(1024)

	// Frame 1 (epoch 1): touch tex 1 and tex 2 -> both require upload.
	if !tr.BeginFrame(1) {
		t.Fatalf("initial BeginFrame(1) should report epochChanged=true")
	}
	t1 := GpuTextureDesc{ID: 1, Gen: 1, Width: 16, Height: 8, Format: GpuPixelFormatRGBA8} // 512B
	t2 := GpuTextureDesc{ID: 2, Gen: 1, Width: 16, Height: 8, Format: GpuPixelFormatRGBA8} // 512B
	t3 := GpuTextureDesc{ID: 3, Gen: 1, Width: 16, Height: 8, Format: GpuPixelFormatRGBA8} // 512B

	up, ev := tr.Touch(t1)
	if !up || len(ev) != 0 {
		t.Fatalf("t1 first touch: up=%v ev=%v", up, ev)
	}
	up, ev = tr.Touch(t2)
	if !up || len(ev) != 0 {
		t.Fatalf("t2 first touch: up=%v ev=%v", up, ev)
	}
	if cnt, used := tr.Stats(); cnt != 2 || used != 1024 {
		t.Fatalf("stats mismatch: cnt=%d used=%d", cnt, used)
	}

	// Frame 2 (same epoch 1): touch t1 first (makes t1 MRU, t2 LRU), then t3 -> must evict t2!
	if tr.BeginFrame(1) {
		t.Fatalf("same epoch should not report epochChanged")
	}
	up, ev = tr.Touch(t1)
	if up || len(ev) != 0 {
		t.Fatalf("t1 cache hit expected: up=%v ev=%v", up, ev)
	}
	up, ev = tr.Touch(t3)
	if !up || len(ev) != 1 || ev[0] != 2 {
		t.Fatalf("t3 should upload and evict LRU t2: up=%v ev=%v", up, ev)
	}
	if cnt, used := tr.Stats(); cnt != 2 || used != 1024 {
		t.Fatalf("post-eviction stats mismatch: cnt=%d used=%d", cnt, used)
	}

	// Frame 3 (same epoch 1): dynamic texture t1 bumps Gen 1 -> 2 -> triggers re-upload without leaking bytes.
	tr.BeginFrame(1)
	t1v2 := t1
	t1v2.Gen = 2
	up, ev = tr.Touch(t1v2)
	if !up || len(ev) != 0 {
		t.Fatalf("dynamic Gen bump should re-upload without eviction: up=%v ev=%v", up, ev)
	}
	if cnt, used := tr.Stats(); cnt != 2 || used != 1024 {
		t.Fatalf("post-Gen-bump stats mismatch: cnt=%d used=%d", cnt, used)
	}

	// Frame 4 (same epoch 1): same-frame pin protects t1v2 and t3 when t2 is also touched in same frame.
	tr.BeginFrame(1)
	tr.Touch(t1v2)
	tr.Touch(t3)
	up, ev = tr.Touch(t2)
	if !up || len(ev) != 0 {
		t.Fatalf("same-frame pinned textures must not be evicted mid-frame: up=%v ev=%v", up, ev)
	}

	// Frame 5 (epoch 2, simulated EGL surface recreate): all resident entries cleared -> t1v2 must re-upload!
	if !tr.BeginFrame(2) {
		t.Fatalf("epoch 1->2 must report epochChanged=true")
	}
	if cnt, used := tr.Stats(); cnt != 0 || used != 0 {
		t.Fatalf("epoch bump must clear tracker: cnt=%d used=%d", cnt, used)
	}
	up, ev = tr.Touch(t1v2)
	if !up || len(ev) != 0 {
		t.Fatalf("post-epoch-bump touch must request re-upload: up=%v ev=%v", up, ev)
	}
}

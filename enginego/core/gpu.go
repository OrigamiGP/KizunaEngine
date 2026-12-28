package core

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"unsafe"
)

// GpuDisplayListMagic is the 4-byte file/stream signature ("KZDL") for the
// KizunaEngine GPU Display List binary protocol shared between Go (enginego)
// and C++ (libkizunagpu.so).
var GpuDisplayListMagic = [4]byte{'K', 'Z', 'D', 'L'}

const (
	// GpuDisplayListVersion is the binary wire version for KZDL streams.
	GpuDisplayListVersion uint16 = 1

	// GpuDisplayListHeaderSize is the fixed KZDL header size in bytes.
	GpuDisplayListHeaderSize = 24

	// GpuCmdHeaderSize is the fixed prefix size (op + flags + payloadBytes)
	// before every command payload.
	GpuCmdHeaderSize = 8

	// DefaultGpuTextureBudgetBytes is the default VRAM LRU budget (256 MiB).
	DefaultGpuTextureBudgetBytes uint64 = 256 << 20
)

// Display List header flags.
const (
	GpuFrameFlagResetMotionBlur uint16 = 1 << 0
)

// GpuPixelFormat defines the pixel layout of uploaded GPU textures.
// Only formats guaranteed in core OpenGL ES 3.0 without extensions are used.
type GpuPixelFormat uint32

const (
	// GpuPixelFormatRGBA8 is 4 bytes/pixel (R, G, B, A), straight alpha, top-down.
	GpuPixelFormatRGBA8 GpuPixelFormat = 0
	// GpuPixelFormatR8 is 1 byte/pixel single-channel grayscale (e.g. rule masks).
	GpuPixelFormatR8 GpuPixelFormat = 1
)

// BytesPerPixel returns the byte stride per pixel for the texture format.
func (f GpuPixelFormat) BytesPerPixel() uint32 {
	switch f {
	case GpuPixelFormatR8:
		return 1
	default:
		return 4
	}
}

// GpuBlendMode defines the hardware OpenGL ES blend state for quad and overlay draws.
type GpuBlendMode uint32

const (
	GpuBlendNormal   GpuBlendMode = 0 // SRC_ALPHA, ONE_MINUS_SRC_ALPHA
	GpuBlendAdd      GpuBlendMode = 1 // SRC_ALPHA, ONE
	GpuBlendMultiply GpuBlendMode = 2 // DST_COLOR, ONE_MINUS_SRC_ALPHA
	GpuBlendCopy     GpuBlendMode = 3 // ONE, ZERO
	GpuBlendPremul   GpuBlendMode = 4 // ONE, ONE_MINUS_SRC_ALPHA
)

// GpuPassTarget identifies an offscreen FBO or the default screen framebuffer.
type GpuPassTarget uint32

const (
	GpuPassStage     GpuPassTarget = 0
	GpuPassTransPrev GpuPassTarget = 1
	GpuPassScreen    GpuPassTarget = 2
	GpuPassScratchA  GpuPassTarget = 3
	GpuPassScratchB  GpuPassTarget = 4
)

// GpuTransitionType identifies transition shader modes. Values intentionally
// align with NekoSDK4th op=9 transition types audited in Phase 0.
type GpuTransitionType uint32

const (
	GpuTransNone       GpuTransitionType = 0  // CTrans3DNone (instant cut)
	GpuTransFade       GpuTransitionType = 1  // CTrans3DFade (linear crossfade)
	GpuTransBitmapFade GpuTransitionType = 2  // CTrans3DBitmapFade (grayscale rule mask)
	GpuTransBlur3      GpuTransitionType = 40 // CTrans3DBlur3 (dual Gaussian blur + crossfade)
	GpuTransZoom3      GpuTransitionType = 53 // CTrans3DZoom3 (1.0->1.5 prev + 1.5->1.0 cur)
	GpuTransZyami      GpuTransitionType = 54 // CTrans3DZyamiZyami1 (TV-static noise dissolve)
)

// GpuCmdOp identifies each binary command in a KZDL stream.
type GpuCmdOp uint16

const (
	GpuCmdClear        GpuCmdOp = 1
	GpuCmdBeginPass    GpuCmdOp = 2
	GpuCmdEndPass      GpuCmdOp = 3
	GpuCmdCopyPass     GpuCmdOp = 4
	GpuCmdDrawQuad     GpuCmdOp = 5
	GpuCmdBlurPass     GpuCmdOp = 6
	GpuCmdTransition   GpuCmdOp = 7
	GpuCmdMotionBlur   GpuCmdOp = 8
	GpuCmdSolidOverlay GpuCmdOp = 9
)

// Per-command payload sizes in bytes (all 4-byte aligned).
const (
	gpuPayloadClear        = 16
	gpuPayloadBeginPass    = 8
	gpuPayloadEndPass      = 0
	gpuPayloadCopyPass     = 8
	gpuPayloadDrawQuad     = 68
	gpuPayloadBlurPass     = 16
	gpuPayloadTransition   = 36
	gpuPayloadMotionBlur   = 20
	gpuPayloadSolidOverlay = 44
)

// Flags for GpuCmdDrawQuad.
const (
	// GpuQuadFlagSourcePass indicates TexID holds a GpuPassTarget ID instead of
	// an uploaded texture ID from the texture pool.
	GpuQuadFlagSourcePass uint16 = 1 << 0
	// GpuQuadFlagNearest requests nearest-neighbor sampling instead of GL_LINEAR.
	GpuQuadFlagNearest uint16 = 1 << 1
)

// Flags for GpuCmdMotionBlur.
const (
	GpuMotionBlurFlagReset  uint16 = 1 << 0
	GpuMotionBlurFlagActive uint16 = 1 << 1
)

// Flags for GpuCmdSolidOverlay.
const (
	GpuOverlayFlagNoise uint16 = 1 << 0
)

// Command payload structs.

type GpuClearCmd struct {
	R, G, B, A float32
}

type GpuBeginPassCmd struct {
	Target GpuPassTarget
}

type GpuCopyPassCmd struct {
	SrcTarget GpuPassTarget
	DstTarget GpuPassTarget
}

// GpuDrawQuadCmd represents a textured quad with normalized UV crop and a 2D
// affine transform around a local pivot (PivotX, PivotY) relative to (DstX, DstY).
type GpuDrawQuadCmd struct {
	Flags     uint16
	TexID     uint32
	BlendMode GpuBlendMode
	// Normalized source UV rectangle in [0, 1]. Default full texture is (0, 0, 1, 1).
	SrcU0, SrcV0, SrcU1, SrcV1 float32
	// Logical canvas unscaled destination rectangle (top-left origin, Y-down).
	DstX, DstY, DstW, DstH float32
	// Local pivot relative to (DstX, DstY), e.g. (DstW/2, DstH/2) for center pivot.
	PivotX, PivotY float32
	// Scale factors around pivot (negative values flip along that axis).
	ScaleX, ScaleY float32
	// Clockwise rotation in radians (Y-down screen space).
	RotRad float32
	// Opacity in [0, 1].
	Alpha float32
	// Packed 0xRRGGBBAA multiplicative tint (0xFFFFFFFF = neutral white).
	TintRGBA uint32
}

// NewFullQuad creates a neutral-tinted, full-UV, center-pivoted DrawQuad command.
func NewFullQuad(texID uint32, dstX, dstY, dstW, dstH float32) GpuDrawQuadCmd {
	return GpuDrawQuadCmd{
		TexID:     texID,
		BlendMode: GpuBlendNormal,
		SrcU0:     0,
		SrcV0:     0,
		SrcU1:     1,
		SrcV1:     1,
		DstX:      dstX,
		DstY:      dstY,
		DstW:      dstW,
		DstH:      dstH,
		PivotX:    dstW * 0.5,
		PivotY:    dstH * 0.5,
		ScaleX:    1,
		ScaleY:    1,
		RotRad:    0,
		Alpha:     1,
		TintRGBA:  0xFFFFFFFF,
	}
}

type GpuBlurPassCmd struct {
	SrcTarget GpuPassTarget
	DstTarget GpuPassTarget
	Radius    float32
	Sigma     float32
}

type GpuTransitionCmd struct {
	Type       GpuTransitionType
	PrevTarget GpuPassTarget
	CurTarget  GpuPassTarget
	DstTarget  GpuPassTarget
	MaskTexID  uint32
	Progress   float32
	Param0     float32
	Param1     float32
}

type GpuMotionBlurCmd struct {
	Flags       uint16
	SrcTarget   GpuPassTarget
	DstTarget   GpuPassTarget
	Persistence float32
	Passes      uint32
	PassAlpha   float32
}

type GpuSolidOverlayCmd struct {
	Flags         uint16
	BlendMode     GpuBlendMode
	DstX, DstY    float32
	DstW, DstH    float32
	R, G, B, A    float32
	NoiseStrength float32
	Seed          float32
}

// GpuCommand is a tagged decoded command returned by DecodeGpuDisplayList.
type GpuCommand struct {
	Op         GpuCmdOp
	Flags      uint16
	Clear      GpuClearCmd
	BeginPass  GpuBeginPassCmd
	CopyPass   GpuCopyPassCmd
	DrawQuad   GpuDrawQuadCmd
	BlurPass   GpuBlurPassCmd
	Transition GpuTransitionCmd
	MotionBlur GpuMotionBlurCmd
	Overlay    GpuSolidOverlayCmd
}

// GpuDisplayList is the decoded representation of a KZDL binary stream.
type GpuDisplayList struct {
	Version      uint16
	Flags        uint16
	CanvasWidth  uint32
	CanvasHeight uint32
	Commands     []GpuCommand
}

// GpuEncoder encodes a frame's GPU commands into a reusable KZDL byte buffer
// with zero heap allocations in steady state.
type GpuEncoder struct {
	buf      []byte
	cmdCount uint32
	begun    bool
}

// NewGpuEncoder allocates a reusable Display List encoder.
func NewGpuEncoder() *GpuEncoder {
	return &GpuEncoder{buf: make([]byte, 0, 1024)}
}

// Begin resets the encoder and writes the placeholder KZDL header.
func (e *GpuEncoder) Begin(canvasWidth, canvasHeight uint32, flags uint16) {
	e.buf = e.buf[:0]
	e.cmdCount = 0
	e.begun = true
	var hdr [GpuDisplayListHeaderSize]byte
	copy(hdr[0:4], GpuDisplayListMagic[:])
	binary.LittleEndian.PutUint16(hdr[4:6], GpuDisplayListVersion)
	binary.LittleEndian.PutUint16(hdr[6:8], flags)
	binary.LittleEndian.PutUint32(hdr[8:12], canvasWidth)
	binary.LittleEndian.PutUint32(hdr[12:16], canvasHeight)
	// CommandCount at [16:20] is patched in Finish().
	e.buf = append(e.buf, hdr[:]...)
}

// CommandCount returns the number of commands encoded since Begin.
func (e *GpuEncoder) CommandCount() uint32 {
	return e.cmdCount
}

// Finish patches the header command count and returns the encoded byte slice
// (aliased to the encoder's internal buffer until the next Begin).
func (e *GpuEncoder) Finish() []byte {
	if !e.begun || len(e.buf) < GpuDisplayListHeaderSize {
		return nil
	}
	binary.LittleEndian.PutUint32(e.buf[16:20], e.cmdCount)
	e.begun = false
	return e.buf
}

func (e *GpuEncoder) writeCmdHeader(op GpuCmdOp, flags uint16, payloadBytes uint32) {
	var h [GpuCmdHeaderSize]byte
	binary.LittleEndian.PutUint16(h[0:2], uint16(op))
	binary.LittleEndian.PutUint16(h[2:4], flags)
	binary.LittleEndian.PutUint32(h[4:8], payloadBytes)
	e.buf = append(e.buf, h[:]...)
	e.cmdCount++
}

func (e *GpuEncoder) appendU32(v uint32) {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	e.buf = append(e.buf, b[:]...)
}

func (e *GpuEncoder) appendF32(v float32) {
	e.appendU32(math.Float32bits(v))
}

func (e *GpuEncoder) Clear(cmd GpuClearCmd) {
	e.writeCmdHeader(GpuCmdClear, 0, gpuPayloadClear)
	e.appendF32(cmd.R)
	e.appendF32(cmd.G)
	e.appendF32(cmd.B)
	e.appendF32(cmd.A)
}

func (e *GpuEncoder) BeginPass(target GpuPassTarget) {
	e.writeCmdHeader(GpuCmdBeginPass, 0, gpuPayloadBeginPass)
	e.appendU32(uint32(target))
	e.appendU32(0)
}

func (e *GpuEncoder) EndPass() {
	e.writeCmdHeader(GpuCmdEndPass, 0, gpuPayloadEndPass)
}

func (e *GpuEncoder) CopyPass(src, dst GpuPassTarget) {
	e.writeCmdHeader(GpuCmdCopyPass, 0, gpuPayloadCopyPass)
	e.appendU32(uint32(src))
	e.appendU32(uint32(dst))
}

func (e *GpuEncoder) DrawQuad(cmd GpuDrawQuadCmd) {
	e.writeCmdHeader(GpuCmdDrawQuad, cmd.Flags, gpuPayloadDrawQuad)
	e.appendU32(cmd.TexID)
	e.appendU32(uint32(cmd.BlendMode))
	e.appendF32(cmd.SrcU0)
	e.appendF32(cmd.SrcV0)
	e.appendF32(cmd.SrcU1)
	e.appendF32(cmd.SrcV1)
	e.appendF32(cmd.DstX)
	e.appendF32(cmd.DstY)
	e.appendF32(cmd.DstW)
	e.appendF32(cmd.DstH)
	e.appendF32(cmd.PivotX)
	e.appendF32(cmd.PivotY)
	e.appendF32(cmd.ScaleX)
	e.appendF32(cmd.ScaleY)
	e.appendF32(cmd.RotRad)
	e.appendF32(cmd.Alpha)
	e.appendU32(cmd.TintRGBA)
}

func (e *GpuEncoder) BlurPass(cmd GpuBlurPassCmd) {
	e.writeCmdHeader(GpuCmdBlurPass, 0, gpuPayloadBlurPass)
	e.appendU32(uint32(cmd.SrcTarget))
	e.appendU32(uint32(cmd.DstTarget))
	e.appendF32(cmd.Radius)
	e.appendF32(cmd.Sigma)
}

func (e *GpuEncoder) Transition(cmd GpuTransitionCmd) {
	e.writeCmdHeader(GpuCmdTransition, 0, gpuPayloadTransition)
	e.appendU32(uint32(cmd.Type))
	e.appendU32(uint32(cmd.PrevTarget))
	e.appendU32(uint32(cmd.CurTarget))
	e.appendU32(uint32(cmd.DstTarget))
	e.appendU32(cmd.MaskTexID)
	e.appendF32(cmd.Progress)
	e.appendF32(cmd.Param0)
	e.appendF32(cmd.Param1)
	e.appendU32(0)
}

func (e *GpuEncoder) MotionBlur(cmd GpuMotionBlurCmd) {
	e.writeCmdHeader(GpuCmdMotionBlur, cmd.Flags, gpuPayloadMotionBlur)
	e.appendU32(uint32(cmd.SrcTarget))
	e.appendU32(uint32(cmd.DstTarget))
	e.appendF32(cmd.Persistence)
	e.appendU32(cmd.Passes)
	e.appendF32(cmd.PassAlpha)
}

func (e *GpuEncoder) SolidOverlay(cmd GpuSolidOverlayCmd) {
	e.writeCmdHeader(GpuCmdSolidOverlay, cmd.Flags, gpuPayloadSolidOverlay)
	e.appendU32(uint32(cmd.BlendMode))
	e.appendF32(cmd.DstX)
	e.appendF32(cmd.DstY)
	e.appendF32(cmd.DstW)
	e.appendF32(cmd.DstH)
	e.appendF32(cmd.R)
	e.appendF32(cmd.G)
	e.appendF32(cmd.B)
	e.appendF32(cmd.A)
	e.appendF32(cmd.NoiseStrength)
	e.appendF32(cmd.Seed)
}

var (
	ErrGpuShortStream       = errors.New("gpu: display list too short")
	ErrGpuBadMagic          = errors.New("gpu: bad display list magic")
	ErrGpuUnsupportedVer    = errors.New("gpu: unsupported display list version")
	ErrGpuInvalidDimensions = errors.New("gpu: invalid canvas dimensions")
	ErrGpuTruncatedCmd      = errors.New("gpu: truncated command")
	ErrGpuBadPayloadLen     = errors.New("gpu: unexpected command payload length")
	ErrGpuUnknownOp         = errors.New("gpu: unknown command opcode")
	ErrGpuTrailingBytes     = errors.New("gpu: trailing bytes after command list")
)

// DecodeGpuDisplayList strictly validates and decodes a KZDL binary stream.
func DecodeGpuDisplayList(data []byte) (GpuDisplayList, error) {
	var dl GpuDisplayList
	if len(data) < GpuDisplayListHeaderSize {
		return dl, ErrGpuShortStream
	}
	if data[0] != GpuDisplayListMagic[0] ||
		data[1] != GpuDisplayListMagic[1] ||
		data[2] != GpuDisplayListMagic[2] ||
		data[3] != GpuDisplayListMagic[3] {
		return dl, ErrGpuBadMagic
	}
	dl.Version = binary.LittleEndian.Uint16(data[4:6])
	if dl.Version != GpuDisplayListVersion {
		return dl, fmt.Errorf("%w: %d", ErrGpuUnsupportedVer, dl.Version)
	}
	dl.Flags = binary.LittleEndian.Uint16(data[6:8])
	dl.CanvasWidth = binary.LittleEndian.Uint32(data[8:12])
	dl.CanvasHeight = binary.LittleEndian.Uint32(data[12:16])
	if dl.CanvasWidth == 0 || dl.CanvasHeight == 0 {
		return dl, ErrGpuInvalidDimensions
	}
	cmdCount := binary.LittleEndian.Uint32(data[16:20])
	// Guard against absurd count allocations on malicious input.
	maxPossible := uint32((len(data) - GpuDisplayListHeaderSize) / GpuCmdHeaderSize)
	if cmdCount > maxPossible {
		return dl, ErrGpuTruncatedCmd
	}
	dl.Commands = make([]GpuCommand, 0, cmdCount)
	off := GpuDisplayListHeaderSize
	readU32 := func(p []byte, pos int) uint32 {
		return binary.LittleEndian.Uint32(p[pos : pos+4])
	}
	readF32 := func(p []byte, pos int) float32 {
		return math.Float32frombits(binary.LittleEndian.Uint32(p[pos : pos+4]))
	}
	for i := uint32(0); i < cmdCount; i++ {
		if off+GpuCmdHeaderSize > len(data) {
			return dl, ErrGpuTruncatedCmd
		}
		op := GpuCmdOp(binary.LittleEndian.Uint16(data[off : off+2]))
		flags := binary.LittleEndian.Uint16(data[off+2 : off+4])
		payloadLen := binary.LittleEndian.Uint32(data[off+4 : off+8])
		off += GpuCmdHeaderSize
		if uint64(payloadLen) > uint64(len(data)-off) {
			return dl, ErrGpuTruncatedCmd
		}
		p := data[off : off+int(payloadLen)]
		off += int(payloadLen)

		cmd := GpuCommand{Op: op, Flags: flags}
		switch op {
		case GpuCmdClear:
			if payloadLen != gpuPayloadClear {
				return dl, ErrGpuBadPayloadLen
			}
			cmd.Clear = GpuClearCmd{
				R: readF32(p, 0), G: readF32(p, 4), B: readF32(p, 8), A: readF32(p, 12),
			}
		case GpuCmdBeginPass:
			if payloadLen != gpuPayloadBeginPass {
				return dl, ErrGpuBadPayloadLen
			}
			cmd.BeginPass = GpuBeginPassCmd{Target: GpuPassTarget(readU32(p, 0))}
		case GpuCmdEndPass:
			if payloadLen != gpuPayloadEndPass {
				return dl, ErrGpuBadPayloadLen
			}
		case GpuCmdCopyPass:
			if payloadLen != gpuPayloadCopyPass {
				return dl, ErrGpuBadPayloadLen
			}
			cmd.CopyPass = GpuCopyPassCmd{
				SrcTarget: GpuPassTarget(readU32(p, 0)),
				DstTarget: GpuPassTarget(readU32(p, 4)),
			}
		case GpuCmdDrawQuad:
			if payloadLen != gpuPayloadDrawQuad {
				return dl, ErrGpuBadPayloadLen
			}
			cmd.DrawQuad = GpuDrawQuadCmd{
				Flags:     flags,
				TexID:     readU32(p, 0),
				BlendMode: GpuBlendMode(readU32(p, 4)),
				SrcU0:     readF32(p, 8),
				SrcV0:     readF32(p, 12),
				SrcU1:     readF32(p, 16),
				SrcV1:     readF32(p, 20),
				DstX:      readF32(p, 24),
				DstY:      readF32(p, 28),
				DstW:      readF32(p, 32),
				DstH:      readF32(p, 36),
				PivotX:    readF32(p, 40),
				PivotY:    readF32(p, 44),
				ScaleX:    readF32(p, 48),
				ScaleY:    readF32(p, 52),
				RotRad:    readF32(p, 56),
				Alpha:     readF32(p, 60),
				TintRGBA:  readU32(p, 64),
			}
		case GpuCmdBlurPass:
			if payloadLen != gpuPayloadBlurPass {
				return dl, ErrGpuBadPayloadLen
			}
			cmd.BlurPass = GpuBlurPassCmd{
				SrcTarget: GpuPassTarget(readU32(p, 0)),
				DstTarget: GpuPassTarget(readU32(p, 4)),
				Radius:    readF32(p, 8),
				Sigma:     readF32(p, 12),
			}
		case GpuCmdTransition:
			if payloadLen != gpuPayloadTransition {
				return dl, ErrGpuBadPayloadLen
			}
			cmd.Transition = GpuTransitionCmd{
				Type:       GpuTransitionType(readU32(p, 0)),
				PrevTarget: GpuPassTarget(readU32(p, 4)),
				CurTarget:  GpuPassTarget(readU32(p, 8)),
				DstTarget:  GpuPassTarget(readU32(p, 12)),
				MaskTexID:  readU32(p, 16),
				Progress:   readF32(p, 20),
				Param0:     readF32(p, 24),
				Param1:     readF32(p, 28),
			}
		case GpuCmdMotionBlur:
			if payloadLen != gpuPayloadMotionBlur {
				return dl, ErrGpuBadPayloadLen
			}
			cmd.MotionBlur = GpuMotionBlurCmd{
				Flags:       flags,
				SrcTarget:   GpuPassTarget(readU32(p, 0)),
				DstTarget:   GpuPassTarget(readU32(p, 4)),
				Persistence: readF32(p, 8),
				Passes:      readU32(p, 12),
				PassAlpha:   readF32(p, 16),
			}
		case GpuCmdSolidOverlay:
			if payloadLen != gpuPayloadSolidOverlay {
				return dl, ErrGpuBadPayloadLen
			}
			cmd.Overlay = GpuSolidOverlayCmd{
				Flags:         flags,
				BlendMode:     GpuBlendMode(readU32(p, 0)),
				DstX:          readF32(p, 4),
				DstY:          readF32(p, 8),
				DstW:          readF32(p, 12),
				DstH:          readF32(p, 16),
				R:             readF32(p, 20),
				G:             readF32(p, 24),
				B:             readF32(p, 28),
				A:             readF32(p, 32),
				NoiseStrength: readF32(p, 36),
				Seed:          readF32(p, 40),
			}
		default:
			return dl, fmt.Errorf("%w: %d", ErrGpuUnknownOp, op)
		}
		dl.Commands = append(dl.Commands, cmd)
	}
	if off != len(data) {
		return dl, ErrGpuTrailingBytes
	}
	return dl, nil
}

// -----------------------------------------------------------------------------
// Math helpers (single source of truth matching Phase 0 rinjin.exe audit)
// -----------------------------------------------------------------------------

// GpuQuadMatrix2D returns the 2x3 row-major affine matrix [a, b, tx, c, d, ty]
// mapping a local quad point (lx, ly) in [0..DstW]x[0..DstH] to logical canvas
// coordinates (top-left origin, Y-down, clockwise RotRad):
//
//	worldX = a*lx + b*ly + tx
//	worldY = c*lx + d*ly + ty
func GpuQuadMatrix2D(cmd GpuDrawQuadCmd) [6]float32 {
	cosR := float32(math.Cos(float64(cmd.RotRad)))
	sinR := float32(math.Sin(float64(cmd.RotRad)))
	a := cosR * cmd.ScaleX
	b := -sinR * cmd.ScaleY
	c := sinR * cmd.ScaleX
	d := cosR * cmd.ScaleY
	// Translate(-Pivot) -> Scale -> Rotate -> Translate(Dst + Pivot)
	tx := cmd.DstX + cmd.PivotX - (a*cmd.PivotX + b*cmd.PivotY)
	ty := cmd.DstY + cmd.PivotY - (c*cmd.PivotX + d*cmd.PivotY)
	return [6]float32{a, b, tx, c, d, ty}
}

// GpuQuadTransformPoint transforms a local quad coordinate using GpuQuadMatrix2D.
func GpuQuadTransformPoint(cmd GpuDrawQuadCmd, lx, ly float32) (wx, wy float32) {
	m := GpuQuadMatrix2D(cmd)
	return m[0]*lx + m[1]*ly + m[2], m[3]*lx + m[4]*ly + m[5]
}

// GpuZoom3Scales computes the exact CTrans3DZoom3 (rinjin.exe 0x50e645/0x5cf976)
// center zoom scales for outgoing (prev) and incoming (cur) frames at progress u in [0, 1].
func GpuZoom3Scales(u float32) (prevScale, curScale float32) {
	if u < 0 {
		u = 0
	} else if u > 1 {
		u = 1
	}
	s := float32(math.Sin(float64(u) * math.Pi * 0.5))
	return 1.0 + 0.5*s, 1.5 - 0.5*s
}

// GpuMotionBlurPersistence computes the frame-rate-normalized persistence k in [0, 1)
// matching CMotionBlur3D (rinjin.exe 0x5bca59 / 0x5005e8):
//   - param >= 128: 3 passes of alpha = (param >> 1) / 255 -> k60 = 1 - (1 - a)^3
//   - 0 < param < 128: 1 pass of alpha = param / 255 -> k60 = a
//   - dtFrames = deltaSeconds * 60.0 (1.0 at native 60fps).
func GpuMotionBlurPersistence(param int, dtFrames float64) float32 {
	if param <= 0 || dtFrames <= 0 {
		return 0
	}
	var k60 float64
	if param >= 128 {
		a := float64(param>>1) / 255.0
		if a > 0.999 {
			a = 0.999
		}
		oneMinus := 1.0 - a
		k60 = 1.0 - oneMinus*oneMinus*oneMinus
	} else {
		k60 = float64(param) / 255.0
	}
	if k60 <= 0 {
		return 0
	}
	if k60 >= 0.999 {
		k60 = 0.999
	}
	k := math.Pow(k60, dtFrames)
	if k < 0 {
		return 0
	}
	if k > 0.999 {
		return 0.999
	}
	return float32(k)
}

// -----------------------------------------------------------------------------
// Texture Residency & LRU Tracker (with gpuEpoch invalidation)
// -----------------------------------------------------------------------------

// GpuTextureDesc describes a texture that needs to be uploaded to libkizunagpu.
type GpuTextureDesc struct {
	ID       uint32
	Gen      uint32
	Width    uint32
	Height   uint32
	Format   GpuPixelFormat
	ByteSize uint32
}

type gpuTexNode struct {
	desc GpuTextureDesc
	prev *gpuTexNode
	next *gpuTexNode
}

// GpuTextureTracker tracks which textures are currently resident on the GPU
// for a given gpuEpoch, enforces a byte-budget LRU eviction policy, and
// guarantees textures touched in the current frame are never evicted mid-frame.
type GpuTextureTracker struct {
	budgetBytes uint64
	usedBytes   uint64
	epoch       uint32
	nodes       map[uint32]*gpuTexNode
	head        *gpuTexNode // MRU
	tail        *gpuTexNode // LRU
	framePin    map[uint32]struct{}
}

// NewGpuTextureTracker creates a tracker with the given VRAM budget in bytes
// (defaults to DefaultGpuTextureBudgetBytes when budgetBytes == 0).
func NewGpuTextureTracker(budgetBytes uint64) *GpuTextureTracker {
	if budgetBytes == 0 {
		budgetBytes = DefaultGpuTextureBudgetBytes
	}
	return &GpuTextureTracker{
		budgetBytes: budgetBytes,
		nodes:       make(map[uint32]*gpuTexNode, 64),
		framePin:    make(map[uint32]struct{}, 32),
	}
}

// Reset clears all tracked resident textures and resets the epoch to 0.
func (t *GpuTextureTracker) Reset() {
	clear(t.nodes)
	clear(t.framePin)
	t.head = nil
	t.tail = nil
	t.usedBytes = 0
	t.epoch = 0
}

// BeginFrame resets the per-frame pin set and synchronizes the GPU epoch.
// If epoch changed (e.g. EGL surface recreated), all resident entries are
// invalidated so subsequent Touch calls automatically request re-upload.
func (t *GpuTextureTracker) BeginFrame(epoch uint32) (epochChanged bool) {
	clear(t.framePin)
	if epoch != t.epoch {
		clear(t.nodes)
		t.head = nil
		t.tail = nil
		t.usedBytes = 0
		t.epoch = epoch
		return true
	}
	return false
}

// Epoch returns the last synced GPU epoch.
func (t *GpuTextureTracker) Epoch() uint32 { return t.epoch }

// Stats returns the current resident texture count and total tracked VRAM bytes.
func (t *GpuTextureTracker) Stats() (count int, usedBytes uint64) {
	return len(t.nodes), t.usedBytes
}

// Touch marks desc as used in the current frame. It returns needsUpload=true
// when the texture is not yet resident for the current epoch or its Gen/size
// changed, plus any LRU texture IDs evicted to stay within budgetBytes.
func (t *GpuTextureTracker) Touch(desc GpuTextureDesc) (needsUpload bool, evicted []uint32) {
	if desc.ID == 0 || desc.Width == 0 || desc.Height == 0 {
		return false, nil
	}
	if desc.ByteSize == 0 {
		desc.ByteSize = desc.Width * desc.Height * desc.Format.BytesPerPixel()
	}
	t.framePin[desc.ID] = struct{}{}

	if node, ok := t.nodes[desc.ID]; ok {
		t.moveToFront(node)
		if node.desc.Gen == desc.Gen &&
			node.desc.Width == desc.Width &&
			node.desc.Height == desc.Height &&
			node.desc.Format == desc.Format &&
			node.desc.ByteSize == desc.ByteSize {
			return false, nil
		}
		// Dynamic texture content/dimensions updated: adjust byte usage and re-upload.
		t.usedBytes -= uint64(node.desc.ByteSize)
		node.desc = desc
		t.usedBytes += uint64(desc.ByteSize)
		evicted = t.evictOverBudget()
		return true, evicted
	}

	node := &gpuTexNode{desc: desc}
	t.nodes[desc.ID] = node
	t.pushFront(node)
	t.usedBytes += uint64(desc.ByteSize)
	evicted = t.evictOverBudget()
	return true, evicted
}

// MarkEvicted removes a texture ID from resident tracking (e.g. if explicitly
// discarded by the engine).
func (t *GpuTextureTracker) MarkEvicted(id uint32) {
	node, ok := t.nodes[id]
	if !ok {
		return
	}
	t.removeNode(node)
	delete(t.nodes, id)
	t.usedBytes -= uint64(node.desc.ByteSize)
}

func (t *GpuTextureTracker) evictOverBudget() []uint32 {
	var evicted []uint32
	for cur := t.tail; cur != nil && t.usedBytes > t.budgetBytes; {
		prev := cur.prev
		if _, pinned := t.framePin[cur.desc.ID]; !pinned {
			t.removeNode(cur)
			delete(t.nodes, cur.desc.ID)
			t.usedBytes -= uint64(cur.desc.ByteSize)
			evicted = append(evicted, cur.desc.ID)
		}
		cur = prev
	}
	return evicted
}

func (t *GpuTextureTracker) pushFront(n *gpuTexNode) {
	n.prev = nil
	n.next = t.head
	if t.head != nil {
		t.head.prev = n
	} else {
		t.tail = n
	}
	t.head = n
}

func (t *GpuTextureTracker) removeNode(n *gpuTexNode) {
	if n.prev != nil {
		n.prev.next = n.next
	} else {
		t.head = n.next
	}
	if n.next != nil {
		n.next.prev = n.prev
	} else {
		t.tail = n.prev
	}
	n.prev = nil
	n.next = nil
}

func (t *GpuTextureTracker) moveToFront(n *gpuTexNode) {
	if t.head == n {
		return
	}
	t.removeNode(n)
	t.pushFront(n)
}

// -----------------------------------------------------------------------------
// Optional Engine Interface for GPU Compositing
// -----------------------------------------------------------------------------

// GpuComposeResult is returned by GpuSceneReporter.ComposeGPU.
type GpuComposeResult struct {
	// Dirty indicates whether the GPU display list or texture set changed.
	Dirty bool
	// CanvasWidth and CanvasHeight are the logical engine dimensions.
	CanvasWidth  int
	CanvasHeight int
	// DisplayList is the encoded KZDL binary stream (may be empty when !Dirty
	// or when UseCPUFallback is true).
	DisplayList []byte
	// Uploads lists textures that must be fetched via ReadGPUTexture and
	// uploaded to libkizunagpu before submitting DisplayList.
	Uploads []GpuTextureDesc
	// Evictions lists texture IDs evicted from LRU that libkizunagpu can free.
	Evictions []uint32
	// UseCPUFallback requests that the host fall back to CPU Compose() for
	// this frame/mode.
	UseCPUFallback bool
}

// GpuSceneReporter is an optional interface implemented by engines that support
// native GPU layer compositing via libkizunagpu.so. Engines that do not
// implement it automatically continue using the CPU Compose() path.
type GpuSceneReporter interface {
	// SupportsGPU reports whether this engine instance currently has GPU
	// compositing enabled.
	SupportsGPU() bool
	// ComposeGPU produces the current frame's Display List and texture upload
	// delta for the active gpuEpoch and surface dimensions.
	ComposeGPU(gpuEpoch uint32, surfaceW, surfaceH int) (GpuComposeResult, error)
	// ReadGPUTexture copies the decoded pixel bytes (RGBA8 or R8 matching
	// GpuTextureDesc.Format) of texture id directly into dst (up to n bytes)
	// and returns the number of bytes written (0 if missing or buffer too small).
	ReadGPUTexture(id uint32, dst unsafe.Pointer, n int) int
}

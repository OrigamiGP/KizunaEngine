package capi

import (
	"bytes"
	"encoding/binary"
	"sync"
	"testing"
	"unsafe"

	"kizuna/enginego/core"
	"kizuna/enginego/wire"
)

// mockLegacyEngine implements core.Engine only (no core.GpuSceneReporter) to
// verify 100% backward-compatible CPU fallback for existing game drivers.
type mockLegacyEngine struct {
	info core.Info
}

var _ core.Engine = (*mockLegacyEngine)(nil)

func (m *mockLegacyEngine) Open(dir string) (core.Info, error)        { return m.info, nil }
func (m *mockLegacyEngine) Info() core.Info                           { return m.info }
func (m *mockLegacyEngine) Start(entry uint32) (core.Step, error)     { return core.StepContinue, nil }
func (m *mockLegacyEngine) Run(budget uint32) (core.Step, error)      { return core.StepAwaitInput, nil }
func (m *mockLegacyEngine) Advance() (core.Step, error)               { return core.StepAwaitInput, nil }
func (m *mockLegacyEngine) Choose(index uint32) (core.Step, error)    { return core.StepAwaitInput, nil }
func (m *mockLegacyEngine) Pointer(op uint32, x, y int32) (core.Step, error) {
	return core.StepAwaitInput, nil
}
func (m *mockLegacyEngine) Compose(dst unsafe.Pointer, n int) (bool, error) {
	if dst != nil && n >= 4 {
		b := unsafe.Slice((*byte)(dst), 4)
		b[0], b[1], b[2], b[3] = 0x11, 0x22, 0x33, 0xFF
	}
	return true, nil
}
func (m *mockLegacyEngine) Scenes() []core.Scene                   { return nil }
func (m *mockLegacyEngine) Slots() []core.Slot                     { return nil }
func (m *mockLegacyEngine) Save(slot uint32, title string) error   { return nil }
func (m *mockLegacyEngine) Load(slot uint32) (core.Step, error)    { return core.StepAwaitInput, nil }
func (m *mockLegacyEngine) AssetSize(path string) int              { return 0 }
func (m *mockLegacyEngine) ReadAsset(path string, dst unsafe.Pointer, n int) int { return 0 }
func (m *mockLegacyEngine) Audio() []core.AudioEvent               { return nil }
func (m *mockLegacyEngine) Text() core.TextState                   { return core.TextState{} }
func (m *mockLegacyEngine) Choices() []core.Choice                 { return nil }
func (m *mockLegacyEngine) State() core.State                      { return core.State{} }
func (m *mockLegacyEngine) TextList() []core.TextUnit              { return nil }
func (m *mockLegacyEngine) LastError() string                      { return "" }

// mockGpuEngine implements core.Engine + core.GpuSceneReporter + core.TextRunReporter.
type mockGpuEngine struct {
	mockLegacyEngine
	gpuEnabled     bool
	useCPUFallback bool
	visualDirty    bool
	tracker        *core.GpuTextureTracker
	enc            *core.GpuEncoder
	textures       map[uint32][]byte
	textRuns       []core.TextRun
}

var (
	_ core.Engine           = (*mockGpuEngine)(nil)
	_ core.GpuSceneReporter = (*mockGpuEngine)(nil)
	_ core.TextRunReporter  = (*mockGpuEngine)(nil)
)

func newMockGpuEngine() *mockGpuEngine {
	rgba := []byte{
		0xAA, 0xBB, 0xCC, 0xFF, 0x10, 0x20, 0x30, 0xFF,
		0x40, 0x50, 0x60, 0xFF, 0x70, 0x80, 0x90, 0xFF,
	}
	return &mockGpuEngine{
		mockLegacyEngine: mockLegacyEngine{info: core.Info{Width: 1280, Height: 720, Title: "MockGPU"}},
		gpuEnabled:       true,
		visualDirty:      true,
		tracker:          core.NewGpuTextureTracker(1024),
		enc:              core.NewGpuEncoder(),
		textures: map[uint32][]byte{
			7: rgba,
		},
	}
}

func (m *mockGpuEngine) SupportsGPU() bool         { return m.gpuEnabled }
func (m *mockGpuEngine) TextRuns() []core.TextRun  { return m.textRuns }

func (m *mockGpuEngine) ComposeGPU(gpuEpoch uint32, surfaceW, surfaceH int) (core.GpuComposeResult, error) {
	if m.useCPUFallback {
		return core.GpuComposeResult{
			CanvasWidth:    m.info.Width,
			CanvasHeight:   m.info.Height,
			UseCPUFallback: true,
		}, nil
	}
	epochChanged := m.tracker.BeginFrame(gpuEpoch)
	if !m.visualDirty && !epochChanged {
		return core.GpuComposeResult{
			Dirty:        false,
			CanvasWidth:  m.info.Width,
			CanvasHeight: m.info.Height,
		}, nil
	}
	m.visualDirty = false

	desc := core.GpuTextureDesc{
		ID:       7,
		Gen:      1,
		Width:    2,
		Height:   2,
		Format:   core.GpuPixelFormatRGBA8,
		ByteSize: uint32(len(m.textures[7])),
	}
	var uploads []core.GpuTextureDesc
	needsUpload, evicted := m.tracker.Touch(desc)
	if needsUpload {
		uploads = append(uploads, desc)
	}

	m.enc.Begin(uint32(m.info.Width), uint32(m.info.Height), 0)
	m.enc.BeginPass(core.GpuPassStage)
	m.enc.Clear(core.GpuClearCmd{A: 1})
	m.enc.DrawQuad(core.NewFullQuad(7, 0, 0, 1280, 720))
	m.enc.EndPass()
	m.enc.CopyPass(core.GpuPassStage, core.GpuPassScreen)
	dl := append([]byte(nil), m.enc.Finish()...)

	return core.GpuComposeResult{
		Dirty:        true,
		CanvasWidth:  m.info.Width,
		CanvasHeight: m.info.Height,
		DisplayList:  dl,
		Uploads:      uploads,
		Evictions:    evicted,
	}, nil
}

func (m *mockGpuEngine) ReadGPUTexture(id uint32, dst unsafe.Pointer, n int) int {
	pix, ok := m.textures[id]
	if !ok || dst == nil || n < len(pix) {
		return 0
	}
	out := unsafe.Slice((*byte)(dst), len(pix))
	return copy(out, pix)
}

func attachTestEngine(t *testing.T, e core.Engine) unsafe.Pointer {
	t.Helper()
	h := Create()
	if h == nil {
		t.Fatal("Create() returned nil")
	}
	handlesMu.Lock()
	handles[uintptr(h)].engine = e
	handlesMu.Unlock()
	t.Cleanup(func() { Destroy(h) })
	return h
}

func invokeTest(t *testing.T, h unsafe.Pointer, op uint16, seq uint32, payload []byte) (uint16, *wire.Reader) {
	t.Helper()
	req := wire.BuildRequest(op, seq, payload)
	resp := Invoke(h, req)
	status, gotSeq, r, err := wire.ParseResponse(resp)
	if err != nil {
		t.Fatalf("ParseResponse(op=%d) failed: %v", op, err)
	}
	if gotSeq != seq {
		t.Fatalf("seq mismatch: got %d want %d", gotSeq, seq)
	}
	return status, r
}

func TestGpuProtocolLegacyEngineFallback(t *testing.T) {
	legacy := &mockLegacyEngine{info: core.Info{Width: 800, Height: 600, Title: "Legacy"}}
	h := attachTestEngine(t, legacy)

	// 1. OpGpuCaps must report supported=false cleanly.
	status, r := invokeTest(t, h, wire.OpGpuCaps, 1, nil)
	if status != wire.StatusOK || r.Bool(1) || r.U32(115) != 800 || r.U32(116) != 600 {
		t.Fatalf("unexpected OpGpuCaps for legacy engine: status=%d sup=%v w=%d h=%d",
			status, r.Bool(1), r.U32(115), r.U32(116))
	}

	// 2. OpGpuCompose must cleanly signal fallbackCpu=true (f121) without error.
	w := wire.NewWriter()
	w.U32(120, 1)
	w.U32(113, 800)
	w.U32(114, 600)
	status, r = invokeTest(t, h, wire.OpGpuCompose, 2, w.Bytes())
	if status != wire.StatusOK || !r.Bool(121) || r.Bool(17) {
		t.Fatalf("legacy engine must return fallbackCpu=true: status=%d fallback=%v dirty=%v",
			status, r.Bool(121), r.Bool(17))
	}

	// 3. CPU OpCompose continues to work identically.
	buf := allocCBytes(800 * 600 * 4)
	defer freeCBytes(buf)
	cw := wire.NewWriter()
	cw.U64(15, uint64(uintptr(buf)))
	cw.U32(16, 800*600*4)
	status, r = invokeTest(t, h, wire.OpCompose, 3, cw.Bytes())
	if status != wire.StatusOK || !r.Bool(17) {
		t.Fatalf("CPU OpCompose failed: status=%d dirty=%v", status, r.Bool(17))
	}
}

func TestGpuProtocolBeforeOpen(t *testing.T) {
	h := Create()
	defer Destroy(h)

	status, r := invokeTest(t, h, wire.OpGpuCaps, 10, nil)
	if status != wire.StatusOK || r.Bool(1) {
		t.Fatalf("pre-open OpGpuCaps should return OK supported=false: status=%d sup=%v", status, r.Bool(1))
	}
	status, _ = invokeTest(t, h, wire.OpGpuCompose, 11, nil)
	if status != wire.StatusError {
		t.Fatalf("pre-open OpGpuCompose should return StatusError, got %d", status)
	}
}

func TestGpuProtocolFullLifecycleAndEpochReupload(t *testing.T) {
	eng := newMockGpuEngine()
	eng.textRuns = []core.TextRun{{Text: "Hello", X: 100, Y: 600, Size: 28, Color: 0xFFFFFFFF}}
	h := attachTestEngine(t, eng)

	// 1. OpGpuCaps
	status, r := invokeTest(t, h, wire.OpGpuCaps, 1, nil)
	if status != wire.StatusOK || !r.Bool(1) || r.U32(119) != uint32(core.GpuDisplayListVersion) {
		t.Fatalf("OpGpuCaps failed: status=%d sup=%v ver=%d", status, r.Bool(1), r.U32(119))
	}

	composeGPU := func(seq, epoch uint32) (uint16, *wire.Reader) {
		w := wire.NewWriter()
		w.U32(120, epoch)
		w.U32(113, 1280)
		w.U32(114, 720)
		return invokeTest(t, h, wire.OpGpuCompose, seq, w.Bytes())
	}

	// 2. Detached surface (epoch == 0) -> fallbackCpu=true.
	status, r = composeGPU(2, 0)
	if status != wire.StatusOK || !r.Bool(121) {
		t.Fatalf("epoch=0 must fallback to CPU: status=%d fallback=%v", status, r.Bool(121))
	}

	// 3. Frame 1 (epoch 1): returns dirty=true, valid KZDL, upload for tex 7, and TextRuns.
	status, r = composeGPU(3, 1)
	if status != wire.StatusOK || !r.Bool(17) || r.Bool(121) {
		t.Fatalf("Frame 1 failed: status=%d dirty=%v fallback=%v", status, r.Bool(17), r.Bool(121))
	}
	dlBytes := r.Raw(122)
	dl, err := core.DecodeGpuDisplayList(dlBytes)
	if err != nil || len(dl.Commands) != 5 {
		t.Fatalf("Frame 1 KZDL decode failed: err=%v cmds=%d", err, len(dl.Commands))
	}
	var uploadIDs []uint32
	var uploadSize uint32
	r.Each(123, func(item *wire.Reader) {
		uploadIDs = append(uploadIDs, item.U32(124))
		uploadSize = item.U32(25)
	})
	if len(uploadIDs) != 1 || uploadIDs[0] != 7 || uploadSize != 16 {
		t.Fatalf("Frame 1 uploads mismatch: ids=%v size=%d", uploadIDs, uploadSize)
	}

	// 4. OpGpuReadTexture copies exact RGBA bytes into C-heap buffer.
	cBuf := allocCBytes(int(uploadSize))
	defer freeCBytes(cBuf)
	rw := wire.NewWriter()
	rw.U32(124, 7)
	rw.U64(15, uint64(uintptr(cBuf)))
	rw.U32(16, uploadSize)
	status, r = invokeTest(t, h, wire.OpGpuReadTexture, 4, rw.Bytes())
	if status != wire.StatusOK || r.U32(25) != uploadSize {
		t.Fatalf("OpGpuReadTexture failed: status=%d written=%d", status, r.U32(25))
	}
	gotPixels := unsafe.Slice((*byte)(cBuf), int(uploadSize))
	if !bytes.Equal(gotPixels, eng.textures[7]) {
		t.Fatalf("OpGpuReadTexture pixels mismatch: got %x want %x", gotPixels, eng.textures[7])
	}

	// 5. Frame 2 (epoch 1, unchanged visual & text): dirty=false, no uploads.
	status, r = composeGPU(5, 1)
	if status != wire.StatusOK || r.Bool(17) || len(r.Raw(122)) != 0 {
		t.Fatalf("Frame 2 should be clean: status=%d dirty=%v dlLen=%d", status, r.Bool(17), len(r.Raw(122)))
	}

	// 6. Frame 3 (epoch 1, text-only change): TextRunSignature promotes dirty=true!
	eng.textRuns = []core.TextRun{{Text: "Hello!", X: 100, Y: 600, Size: 28, Color: 0xFFFFFFFF}}
	status, r = composeGPU(6, 1)
	if status != wire.StatusOK || !r.Bool(17) || len(r.Raw(122)) != 0 {
		t.Fatalf("Frame 3 text-only change should promote dirty=true with empty DL: status=%d dirty=%v dlLen=%d",
			status, r.Bool(17), len(r.Raw(122)))
	}
	var gotText string
	r.Each(104, func(item *wire.Reader) { gotText = item.Str(105) })
	if gotText != "Hello!" {
		t.Fatalf("Frame 3 textRuns mismatch: got %q", gotText)
	}

	// 7. Frame 4 (epoch 2, EGL surface recreated): automatically forces re-upload of tex 7!
	status, r = composeGPU(7, 2)
	if status != wire.StatusOK || !r.Bool(17) || len(r.Raw(122)) == 0 {
		t.Fatalf("Frame 4 epoch change must force dirty + DL: status=%d dirty=%v", status, r.Bool(17))
	}
	uploadIDs = nil
	r.Each(123, func(item *wire.Reader) { uploadIDs = append(uploadIDs, item.U32(124)) })
	if len(uploadIDs) != 1 || uploadIDs[0] != 7 {
		t.Fatalf("Frame 4 epoch change must re-emit upload for tex 7, got %v", uploadIDs)
	}
}

func TestGpuProtocolEvictionsEncoding(t *testing.T) {
	// Verify packed uint32 eviction field (f127) round-trips cleanly.
	eng := newMockGpuEngine()
	eng.tracker = core.NewGpuTextureTracker(16) // holds 1 texture of 16 bytes
	eng.textures[8] = make([]byte, 16)
	h := attachTestEngine(t, eng)

	// Touch tex 7 directly in tracker on epoch 1, then ComposeGPU will evict or keep cleanly.
	eng.tracker.BeginFrame(1)
	eng.tracker.Touch(core.GpuTextureDesc{ID: 8, Gen: 1, Width: 2, Height: 2, Format: core.GpuPixelFormatRGBA8, ByteSize: 16})

	w := wire.NewWriter()
	w.U32(120, 1)
	w.U32(113, 1280)
	w.U32(114, 720)
	status, r := invokeTest(t, h, wire.OpGpuCompose, 1, w.Bytes())
	if status != wire.StatusOK {
		t.Fatalf("OpGpuCompose failed: status=%d", status)
	}
	evRaw := r.Raw(127)
	if len(evRaw) != 4 || binary.LittleEndian.Uint32(evRaw) != 8 {
		t.Fatalf("expected eviction of tex 8, got raw=%x", evRaw)
	}
}

func TestGpuProtocolConcurrentRaceSafety(t *testing.T) {
	eng := newMockGpuEngine()
	h := attachTestEngine(t, eng)
	cBuf := allocCBytes(64)
	defer freeCBytes(cBuf)

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				cw := wire.NewWriter()
				cw.U32(120, uint32(1+(i%3)))
				cw.U32(113, 1280)
				cw.U32(114, 720)
				resp := Invoke(h, wire.BuildRequest(wire.OpGpuCompose, uint32(i), cw.Bytes()))
				if status, _, _, err := wire.ParseResponse(resp); err != nil || status != wire.StatusOK {
					t.Errorf("goroutine %d OpGpuCompose failed: err=%v status=%d", id, err, status)
					return
				}
				rw := wire.NewWriter()
				rw.U32(124, 7)
				rw.U64(15, uint64(uintptr(cBuf)))
				rw.U32(16, 64)
				resp = Invoke(h, wire.BuildRequest(wire.OpGpuReadTexture, uint32(i), rw.Bytes()))
				if status, _, _, err := wire.ParseResponse(resp); err != nil || status != wire.StatusOK {
					t.Errorf("goroutine %d OpGpuReadTexture failed: err=%v status=%d", id, err, status)
					return
				}
				resp = Invoke(h, wire.BuildRequest(wire.OpFrame, uint32(i), nil))
				if status, _, _, err := wire.ParseResponse(resp); err != nil || status != wire.StatusOK {
					t.Errorf("goroutine %d OpFrame failed: err=%v status=%d", id, err, status)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

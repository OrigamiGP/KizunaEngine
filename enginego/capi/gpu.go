package capi

/* #include <stdlib.h> */
import "C"

import (
	"encoding/binary"
	"unsafe"

	"kizuna/enginego/core"
	"kizuna/enginego/wire"
)

// GPU wire field IDs (synchronized with app/lib/core/bridge/protocol_consts.dart):
//   f113: surfaceWidth (request)
//   f114: surfaceHeight (request)
//   f115: canvasWidth (response)
//   f116: canvasHeight (response)
//   f119: gpuProtocolVersion (response)
//   f120: gpuEpoch (request)
//   f121: gpuFallbackCpu (response)
//   f122: gpuDisplayList (response raw KZDL bytes)
//   f123: gpuUploads (response list of texture descriptors)
//   f124: gpuTexId (request & upload item)
//   f125: gpuTexGen (upload item)
//   f126: gpuTexFormat (upload item)
//   f127: gpuEvictions (response raw packed little-endian uint32 IDs)

func opGpuCaps(e core.Engine, seq uint32) []byte {
	w := wire.NewWriter()
	if e == nil {
		w.Bool(1, false)
		w.U32(115, 0)
		w.U32(116, 0)
		w.U32(119, uint32(core.GpuDisplayListVersion))
		return wire.BuildResponse(wire.StatusOK, seq, w.Bytes())
	}
	info := e.Info()
	supported := false
	if reporter, ok := e.(core.GpuSceneReporter); ok && reporter != nil {
		supported = reporter.SupportsGPU()
	}
	w.Bool(1, supported)
	w.U32(115, uint32(max(info.Width, 0)))
	w.U32(116, uint32(max(info.Height, 0)))
	w.U32(119, uint32(core.GpuDisplayListVersion))
	return wire.BuildResponse(wire.StatusOK, seq, w.Bytes())
}

// dispatchComposeGPU acquires composeMu -> mu (matching dispatchCompose and
// Destroy) before generating a GPU Display List.
func dispatchComposeGPU(h *handle, seq uint32, r *wire.Reader) []byte {
	h.composeMu.Lock()
	defer h.composeMu.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.engine == nil {
		return respondError(seq, wire.StatusError, "engine: not open")
	}
	return opComposeGPU(h, seq, r)
}

func opComposeGPU(h *handle, seq uint32, r *wire.Reader) []byte {
	e := h.engine
	info := e.Info()
	gpuEpoch := r.U32(120)
	surfW := int(r.U32(113))
	surfH := int(r.U32(114))

	reporter, ok := e.(core.GpuSceneReporter)
	if !ok || reporter == nil || !reporter.SupportsGPU() || gpuEpoch == 0 {
		w := wire.NewWriter()
		w.Bool(17, false)
		w.U32(115, uint32(max(info.Width, 0)))
		w.U32(116, uint32(max(info.Height, 0)))
		w.Bool(121, true)
		return wire.BuildResponse(wire.StatusOK, seq, w.Bytes())
	}

	res, err := reporter.ComposeGPU(gpuEpoch, surfW, surfH)
	if err != nil {
		return respondError(seq, wire.StatusError, err.Error())
	}

	canvasW := res.CanvasWidth
	canvasH := res.CanvasHeight
	if canvasW <= 0 {
		canvasW = info.Width
	}
	if canvasH <= 0 {
		canvasH = info.Height
	}

	if res.UseCPUFallback {
		w := wire.NewWriter()
		w.Bool(17, false)
		w.U32(115, uint32(max(canvasW, 0)))
		w.U32(116, uint32(max(canvasH, 0)))
		w.Bool(121, true)
		return wire.BuildResponse(wire.StatusOK, seq, w.Bytes())
	}

	dirty := res.Dirty
	// Keep text overlay signature parity with opCompose: typewriter text or
	// hover highlight changes must still prompt the host to repaint TextRuns.
	if textReporter, ok := e.(core.TextRunReporter); ok && textReporter != nil {
		sig := core.TextRunSignature(textReporter.TextRuns())
		if !h.runSigSet || sig != h.lastRunSig {
			h.lastRunSig = sig
			h.runSigSet = true
			dirty = true
		}
	}

	w := wire.NewWriter()
	w.Bool(17, dirty)
	w.U32(115, uint32(max(canvasW, 0)))
	w.U32(116, uint32(max(canvasH, 0)))
	w.Bool(121, false)
	if len(res.DisplayList) > 0 {
		w.Raw(122, res.DisplayList)
	}
	if len(res.Uploads) > 0 {
		w.List(123, func(sub *wire.Writer) {
			for i := range res.Uploads {
				u := &res.Uploads[i]
				sub.List(0, func(item *wire.Writer) {
					item.U32(124, u.ID)
					item.U32(125, u.Gen)
					item.U32(2, u.Width)
					item.U32(3, u.Height)
					item.U32(126, uint32(u.Format))
					item.U32(25, u.ByteSize)
				})
			}
		})
	}
	if len(res.Evictions) > 0 {
		packed := make([]byte, len(res.Evictions)*4)
		for i, id := range res.Evictions {
			binary.LittleEndian.PutUint32(packed[i*4:i*4+4], id)
		}
		w.Raw(127, packed)
	}
	writeTextRuns(w, e)
	return wire.BuildResponse(wire.StatusOK, seq, w.Bytes())
}

// dispatchReadGPUTexture acquires composeMu -> mu so engine destruction or
// concurrent ComposeGPU cannot race with texture pixel reads.
func dispatchReadGPUTexture(h *handle, seq uint32, r *wire.Reader) []byte {
	h.composeMu.Lock()
	defer h.composeMu.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.engine == nil {
		return respondError(seq, wire.StatusError, "engine: not open")
	}
	texID := r.U32(124)
	p := r.U64(15)
	n := r.U32(16)
	written := 0
	if reporter, ok := h.engine.(core.GpuSceneReporter); ok && reporter != nil && texID != 0 && p != 0 && n > 0 {
		dst := unsafe.Add(unsafe.Pointer(nil), p)
		written = reporter.ReadGPUTexture(texID, dst, int(n))
		if written < 0 {
			written = 0
		}
	}
	w := wire.NewWriter()
	w.U32(25, uint32(written))
	return wire.BuildResponse(wire.StatusOK, seq, w.Bytes())
}

// allocCBytes and freeCBytes exist for unit tests in package capi (Go forbids
// import "C" inside *_test.go files) so OpGpuReadTexture can be verified with
// real C-heap pointers under `go test -race` without tripping checkptr.
func allocCBytes(n int) unsafe.Pointer {
	if n <= 0 {
		return nil
	}
	return C.calloc(C.size_t(n), 1)
}

func freeCBytes(p unsafe.Pointer) {
	if p != nil {
		C.free(p)
	}
}

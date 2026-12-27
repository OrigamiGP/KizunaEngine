package nekosdk

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/text/encoding/japanese"
)

type pakEntry struct {
	Offset uint32
	Size   uint32
}

// NekoArchive reads NEKOPACK4A archives (Waffle / NekoSDK).
type NekoArchive struct {
	mu      sync.Mutex
	f       *os.File
	entries map[string]pakEntry
	order   []string
}

func nekoNameHash(raw []byte) uint32 {
	var h int32
	for _, b := range raw {
		h += int32(int8(b))
	}
	return uint32(h)
}

func decodeNekoPayload(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	buf := make([]byte, len(raw))
	copy(buf, raw)
	key := byte((len(buf) >> 3) + 0x22)
	for i := 0; i < 4 && i < len(buf); i++ {
		buf[i] ^= key
		key <<= 3
	}
	zr, err := zlib.NewReader(bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(zr)
}

func decodeSJISBytes(raw []byte) string {
	dec := japanese.ShiftJIS.NewDecoder()
	out, err := dec.Bytes(raw)
	if err != nil {
		return string(raw)
	}
	return string(out)
}

func normalizeNekoPath(p string) string {
	s := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	s = strings.TrimPrefix(s, "./")
	s = strings.TrimPrefix(s, "/")
	return strings.ToLower(s)
}

func OpenNekoArchive(path string) (*NekoArchive, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	var hdr [14]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		_ = f.Close()
		return nil, err
	}
	if string(hdr[:10]) != "NEKOPACK4A" {
		_ = f.Close()
		return nil, fmt.Errorf("nekosdk: bad magic in %s", path)
	}
	idxSize := binary.LittleEndian.Uint32(hdr[10:14])
	idx := make([]byte, idxSize)
	if _, err := io.ReadFull(f, idx); err != nil {
		_ = f.Close()
		return nil, err
	}

	arc := &NekoArchive{
		f:       f,
		entries: make(map[string]pakEntry),
	}
	pos := 0
	for pos+4 <= len(idx) {
		nlen := int(binary.LittleEndian.Uint32(idx[pos : pos+4]))
		pos += 4
		if nlen == 0 {
			break
		}
		if pos+nlen+8 > len(idx) {
			break
		}
		rawName := bytes.TrimRight(idx[pos:pos+nlen], "\x00")
		pos += nlen
		h := nekoNameHash(rawName)
		off := binary.LittleEndian.Uint32(idx[pos:pos+4]) ^ h
		sz := binary.LittleEndian.Uint32(idx[pos+4:pos+8]) ^ h
		pos += 8

		key := normalizeNekoPath(decodeSJISBytes(rawName))
		arc.entries[key] = pakEntry{Offset: off, Size: sz}
		arc.order = append(arc.order, key)
	}
	return arc, nil
}

func (a *NekoArchive) Close() error {
	if a == nil || a.f == nil {
		return nil
	}
	err := a.f.Close()
	a.f = nil
	return err
}

func (a *NekoArchive) Has(name string) bool {
	if a == nil {
		return false
	}
	_, ok := a.entries[normalizeNekoPath(name)]
	return ok
}

func (a *NekoArchive) Read(name string) ([]byte, error) {
	if a == nil || a.f == nil {
		return nil, os.ErrNotExist
	}
	e, ok := a.entries[normalizeNekoPath(name)]
	if !ok {
		return nil, os.ErrNotExist
	}
	a.mu.Lock()
	raw := make([]byte, e.Size)
	_, err := a.f.ReadAt(raw, int64(e.Offset))
	a.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return decodeNekoPayload(raw)
}

// ReadNekoPack4S reads a single-entry NEKOPACK4S patch archive.
func ReadNekoPack4S(path string) (string, []byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	if len(raw) < 22 || string(raw[:10]) != "NEKOPACK4S" {
		return "", nil, errors.New("nekosdk: invalid NEKOPACK4S header")
	}
	nlen := int(binary.LittleEndian.Uint32(raw[10:14]))
	if 14+nlen+8 > len(raw) {
		return "", nil, errors.New("nekosdk: truncated NEKOPACK4S header")
	}
	rawName := bytes.TrimRight(raw[14:14+nlen], "\x00")
	name := normalizeNekoPath(decodeSJISBytes(rawName))
	payload, err := decodeNekoPayload(raw[14+nlen+8:])
	if err != nil {
		return "", nil, err
	}
	return name, payload, nil
}

type pakMount struct {
	prefix string // e.g. "bg/", "sys_1/cg/"
	arc    *NekoArchive
}

// AssetStore unifies root .pak archives, DLC sys_*/.pak archives, and loose overrides.
type AssetStore struct {
	root        string
	mounts      []pakMount
	looseFiles  map[string]string // normalized logical path -> disk path (plain file)
	loosePak4S  map[string]string // normalized logical path -> disk path (NEKOPACK4S)
}

func OpenAssetStore(root string) (*AssetStore, error) {
	st := &AssetStore{
		root:       root,
		looseFiles: make(map[string]string),
		loosePak4S: make(map[string]string),
	}

	mountDir := func(dir, dirPrefix string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".pak") {
				continue
			}
			full := filepath.Join(dir, e.Name())
			arc, err := OpenNekoArchive(full)
			if err != nil {
				continue
			}
			stem := strings.ToLower(strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())))
			pref := stem + "/"
			if dirPrefix != "" {
				pref = dirPrefix + "/" + stem + "/"
			}
			st.mounts = append(st.mounts, pakMount{prefix: pref, arc: arc})
		}
	}

	mountDir(root, "")
	if topEntries, err := os.ReadDir(root); err == nil {
		for _, e := range topEntries {
			if !e.IsDir() {
				continue
			}
			low := strings.ToLower(e.Name())
			if strings.HasPrefix(low, "sys_") {
				mountDir(filepath.Join(root, e.Name()), low)
			}
		}
	}

	// Scan loose override directories (e.g. scr/*.txt, sys_1/scr/*.txt, sc/*.pak, obj/*.pak, voice/*.pak)
	scanLoose := func(subRel string) {
		base := filepath.Join(root, subRel)
		if _, err := os.Stat(base); err != nil {
			return
		}
		_ = filepath.Walk(base, func(path string, info os.FileInfo, err error) error {
			if err != nil || info == nil || info.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return nil
			}
			norm := normalizeNekoPath(rel)
			if strings.HasSuffix(norm, ".pak") {
				// Peek NEKOPACK4S internal name
				f, err := os.Open(path)
				if err != nil {
					return nil
				}
				var hdr [14]byte
				_, rerr := io.ReadFull(f, hdr[:])
				if rerr == nil && string(hdr[:10]) == "NEKOPACK4S" {
					nlen := int(binary.LittleEndian.Uint32(hdr[10:14]))
					if nlen > 0 && nlen < 512 {
						nb := make([]byte, nlen)
						if _, rerr2 := io.ReadFull(f, nb); rerr2 == nil {
							iname := normalizeNekoPath(decodeSJISBytes(bytes.TrimRight(nb, "\x00")))
							relDir := normalizeNekoPath(filepath.Dir(rel))
							key := iname
							if relDir != "" && relDir != "." {
								key = relDir + "/" + iname
							}
							st.loosePak4S[key] = path
						}
					}
				}
				_ = f.Close()
				return nil
			}
			st.looseFiles[norm] = path
			return nil
		})
	}

	for _, sub := range []string{"scr", "sc", "obj", "voice", "cg", "bg", "flow", "cfg"} {
		scanLoose(sub)
	}
	if topEntries, err := os.ReadDir(root); err == nil {
		for _, e := range topEntries {
			if e.IsDir() && strings.HasPrefix(strings.ToLower(e.Name()), "sys_") {
				scanLoose(filepath.Join(e.Name(), "scr"))
				scanLoose(filepath.Join(e.Name(), "sc"))
				scanLoose(filepath.Join(e.Name(), "obj"))
				scanLoose(filepath.Join(e.Name(), "voice"))
			}
		}
	}

	if len(st.mounts) == 0 {
		return nil, errors.New("nekosdk: no NEKOPACK4A archives found")
	}
	return st, nil
}

func (st *AssetStore) Close() error {
	for _, m := range st.mounts {
		_ = m.arc.Close()
	}
	st.mounts = nil
	return nil
}

func (st *AssetStore) Has(relPath string) bool {
	key := normalizeNekoPath(relPath)
	if _, ok := st.looseFiles[key]; ok {
		return true
	}
	if _, ok := st.loosePak4S[key]; ok {
		return true
	}
	for _, m := range st.mounts {
		if strings.HasPrefix(key, m.prefix) {
			inner := key[len(m.prefix):]
			if m.arc.Has(inner) {
				return true
			}
		}
	}
	return false
}

func (st *AssetStore) Read(relPath string) ([]byte, error) {
	key := normalizeNekoPath(relPath)
	// Priority 1: plain loose file (e.g. Chinese GPT4 scripts in scr/*.txt)
	if disk, ok := st.looseFiles[key]; ok {
		return os.ReadFile(disk)
	}
	// Priority 2: loose NEKOPACK4S override (e.g. DLC2 sc/*.pak, voice/*.pak)
	if disk, ok := st.loosePak4S[key]; ok {
		_, data, err := ReadNekoPack4S(disk)
		if err == nil {
			return data, nil
		}
	}
	// Priority 3: mounted NEKOPACK4A archive matching prefix
	for _, m := range st.mounts {
		if strings.HasPrefix(key, m.prefix) {
			inner := key[len(m.prefix):]
			if m.arc.Has(inner) {
				return m.arc.Read(inner)
			}
		}
	}
	return nil, fmt.Errorf("nekosdk: asset not found: %s", relPath)
}

// DecodeImage decodes BMP(+optional .alp), PNG, or JPEG stored inside AssetStore into image.RGBA.
func (st *AssetStore) DecodeImage(relPath string) (*image.RGBA, error) {
	raw, err := st.Read(relPath)
	if err != nil {
		return nil, err
	}
	if len(raw) < 8 {
		return nil, errors.New("nekosdk: image data too short")
	}
	// PNG (lossless RGBA/RGB)
	if bytes.HasPrefix(raw, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}) {
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		return toRGBA(img), nil
	}
	// JPEG (high quality 4:4:4 opaque CG/BG)
	if raw[0] == 0xFF && raw[1] == 0xD8 && raw[2] == 0xFF {
		img, err := jpeg.Decode(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		return toRGBA(img), nil
	}
	// Native Windows BMP (+ optional top-down 8-bit .alp)
	if raw[0] == 'B' && raw[1] == 'M' {
		rgba, err := decodeBMP(raw)
		if err != nil {
			return nil, err
		}
		norm := normalizeNekoPath(relPath)
		if strings.HasSuffix(norm, ".bmp") {
			alpPath := strings.TrimSuffix(norm, ".bmp") + ".alp"
			if alp, err := st.Read(alpPath); err == nil {
				applyAlphaMask(rgba, alp)
			}
		}
		return rgba, nil
	}
	return nil, fmt.Errorf("nekosdk: unsupported image format for %s", relPath)
}

func toRGBA(src image.Image) *image.RGBA {
	if r, ok := src.(*image.RGBA); ok && r.Rect.Min.X == 0 && r.Rect.Min.Y == 0 {
		return r
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

// decodeBMP decodes uncompressed 24-bit and 32-bit Windows BMPs directly into image.RGBA ([R,G,B,A]).
func decodeBMP(data []byte) (*image.RGBA, error) {
	if len(data) < 54 || data[0] != 'B' || data[1] != 'M' {
		return nil, errors.New("nekosdk: invalid BMP header")
	}
	pixOff := int(binary.LittleEndian.Uint32(data[10:14]))
	w := int(int32(binary.LittleEndian.Uint32(data[18:22])))
	hSigned := int(int32(binary.LittleEndian.Uint32(data[22:26])))
	bpp := int(binary.LittleEndian.Uint16(data[28:30]))
	comp := binary.LittleEndian.Uint32(data[30:34])
	if w <= 0 || hSigned == 0 || comp != 0 || (bpp != 24 && bpp != 32) {
		return nil, fmt.Errorf("nekosdk: unsupported BMP w=%d h=%d bpp=%d comp=%d", w, hSigned, bpp, comp)
	}
	topDown := hSigned < 0
	h := hSigned
	if h < 0 {
		h = -h
	}
	bytesPerPixel := bpp / 8
	rowStride := ((w*bytesPerPixel + 3) / 4) * 4
	if pixOff+rowStride*h > len(data) {
		return nil, errors.New("nekosdk: truncated BMP pixel data")
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		srcRow := h - 1 - y
		if topDown {
			srcRow = y
		}
		sBase := pixOff + srcRow*rowStride
		dBase := y * out.Stride
		if bytesPerPixel == 3 {
			for x := 0; x < w; x++ {
				si := sBase + x*3
				di := dBase + x*4
				out.Pix[di+0] = data[si+2] // R
				out.Pix[di+1] = data[si+1] // G
				out.Pix[di+2] = data[si+0] // B
				out.Pix[di+3] = 255
			}
		} else {
			for x := 0; x < w; x++ {
				si := sBase + x*4
				di := dBase + x*4
				out.Pix[di+0] = data[si+2]
				out.Pix[di+1] = data[si+1]
				out.Pix[di+2] = data[si+0]
				out.Pix[di+3] = data[si+3]
			}
		}
	}
	return out, nil
}

func applyAlphaMask(rgba *image.RGBA, alp []byte) {
	b := rgba.Bounds()
	w, h := b.Dx(), b.Dy()
	if len(alp) < w*h {
		return
	}
	for y := 0; y < h; y++ {
		sBase := y * w
		dBase := y * rgba.Stride
		for x := 0; x < w; x++ {
			rgba.Pix[dBase+x*4+3] = alp[sBase+x]
		}
	}
}

package tactics

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

const tacticsMagic = "TACTICS_ARC_FILE"

type arcEntry struct {
	name     string
	offset   int64
	packed   uint32
	unpacked uint32
}

// TacticsArchive reads Nexton / Tactics TACTICS_ARC_FILE containers (bin.arc, res.arc, v.arc, comnArc.arc).
type TacticsArchive struct {
	path      string
	file      *os.File
	mu        sync.Mutex
	key       []byte
	dataStart int64
	byName    map[string]arcEntry
	byBase    map[string]arcEntry
	order     []arcEntry
}

func normalizeArcName(name string) string {
	s := strings.ReplaceAll(strings.TrimSpace(name), "\\", "/")
	s = strings.TrimLeft(s, "/")
	return strings.ToLower(s)
}

func unpackTacticsLZSS(src []byte, outSize int) []byte {
	if outSize <= 0 {
		return nil
	}
	out := make([]byte, 0, outSize)
	var ring [0x1000]byte
	rpos := 0xFEE
	pos := 0
	n := len(src)
	for len(out) < outSize && pos < n {
		flags := src[pos]
		pos++
		for bit := 0; bit < 8; bit++ {
			if len(out) >= outSize || pos >= n {
				break
			}
			if (flags & (1 << uint(bit))) != 0 {
				c := src[pos]
				pos++
				out = append(out, c)
				ring[rpos] = c
				rpos = (rpos + 1) & 0xFFF
			} else {
				if pos+1 >= n {
					break
				}
				lo := int(src[pos])
				hi := int(src[pos+1])
				pos += 2
				off := lo | ((hi & 0xF0) << 4)
				ln := (hi & 0x0F) + 3
				for k := 0; k < ln && len(out) < outSize; k++ {
					c := ring[off]
					off = (off + 1) & 0xFFF
					out = append(out, c)
					ring[rpos] = c
					rpos = (rpos + 1) & 0xFFF
				}
			}
		}
	}
	return out
}

func OpenTacticsArchive(path string) (*TacticsArchive, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	var hdr [32]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		_ = f.Close()
		return nil, err
	}
	if string(hdr[:16]) != tacticsMagic {
		_ = f.Close()
		return nil, errors.New("tactics: invalid archive magic")
	}
	packedSz := binary.LittleEndian.Uint32(hdr[16:20])
	unpackedSz := binary.LittleEndian.Uint32(hdr[20:24])
	count := int(binary.LittleEndian.Uint32(hdr[24:28]))
	if count < 0 || count > 200000 || packedSz == 0 || unpackedSz < 9 {
		_ = f.Close()
		return nil, errors.New("tactics: corrupt archive header")
	}
	idxPacked := make([]byte, packedSz)
	if _, err := io.ReadFull(f, idxPacked); err != nil {
		_ = f.Close()
		return nil, err
	}
	for i := range idxPacked {
		idxPacked[i] ^= 0xFF
	}
	idx := unpackTacticsLZSS(idxPacked, int(unpackedSz))
	if len(idx) < 9 {
		_ = f.Close()
		return nil, errors.New("tactics: failed to unpack index")
	}
	// First NUL-terminated ASCII string in index is the XOR key (e.g. "Zkengh75\0").
	keyEnd := bytes.IndexByte(idx, 0)
	if keyEnd <= 0 || keyEnd > 32 {
		keyEnd = 8
	}
	key := make([]byte, keyEnd)
	copy(key, idx[:keyEnd])

	arc := &TacticsArchive{
		path:      path,
		file:      f,
		key:       key,
		dataStart: 32 + int64(packedSz),
		byName:    make(map[string]arcEntry, count),
		byBase:    make(map[string]arcEntry, count),
		order:     make([]arcEntry, 0, count),
	}

	p := keyEnd + 1
	for i := 0; i < count && p+16 <= len(idx); i++ {
		off := int64(binary.LittleEndian.Uint32(idx[p : p+4]))
		pk := binary.LittleEndian.Uint32(idx[p+4 : p+8])
		upk := binary.LittleEndian.Uint32(idx[p+8 : p+12])
		nlen := int(binary.LittleEndian.Uint32(idx[p+12 : p+16]))
		p += 16
		if nlen < 0 || p+nlen > len(idx) {
			break
		}
		name := decodeShiftJIS(idx[p : p+nlen])
		p += nlen
		ent := arcEntry{
			name:     name,
			offset:   off,
			packed:   pk,
			unpacked: upk,
		}
		norm := normalizeArcName(name)
		arc.byName[norm] = ent
		base := strings.ToLower(filepath.Base(strings.ReplaceAll(name, "\\", "/")))
		if _, exists := arc.byBase[base]; !exists {
			arc.byBase[base] = ent
		}
		arc.order = append(arc.order, ent)
	}
	return arc, nil
}

func (a *TacticsArchive) Close() error {
	if a == nil || a.file == nil {
		return nil
	}
	err := a.file.Close()
	a.file = nil
	return err
}

func (a *TacticsArchive) Names() []string {
	if a == nil {
		return nil
	}
	out := make([]string, len(a.order))
	for i, e := range a.order {
		out[i] = e.name
	}
	return out
}

func (a *TacticsArchive) lookup(name string) (arcEntry, bool) {
	if a == nil {
		return arcEntry{}, false
	}
	norm := normalizeArcName(name)
	if e, ok := a.byName[norm]; ok {
		return e, true
	}
	base := strings.ToLower(filepath.Base(norm))
	if e, ok := a.byBase[base]; ok {
		return e, true
	}
	return arcEntry{}, false
}

func (a *TacticsArchive) Has(name string) bool {
	_, ok := a.lookup(name)
	return ok
}

func (a *TacticsArchive) Read(name string) ([]byte, error) {
	ent, ok := a.lookup(name)
	if !ok {
		return nil, os.ErrNotExist
	}
	raw := make([]byte, ent.packed)
	a.mu.Lock()
	_, err := a.file.ReadAt(raw, a.dataStart+ent.offset)
	a.mu.Unlock()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(a.key) > 0 {
		kl := len(a.key)
		for i := range raw {
			raw[i] ^= a.key[i%kl]
		}
	}
	if ent.unpacked > 0 {
		return unpackTacticsLZSS(raw, int(ent.unpacked)), nil
	}
	return raw, nil
}

// decodeDDS32 decodes an uncompressed 32-bit BGRA DirectDraw Surface (DDS) into RGBA.
func decodeDDS32(raw []byte) (*image.RGBA, error) {
	if len(raw) < 128 || string(raw[:4]) != "DDS " {
		return nil, errors.New("tactics: invalid DDS header")
	}
	h := int(binary.LittleEndian.Uint32(raw[12:16]))
	w := int(binary.LittleEndian.Uint32(raw[16:20]))
	bpp := int(binary.LittleEndian.Uint32(raw[88:92]))
	if w <= 0 || h <= 0 || w > 4096 || h > 4096 || bpp != 32 {
		return nil, errors.New("tactics: unsupported DDS format")
	}
	need := 128 + w*h*4
	if len(raw) < need {
		return nil, errors.New("tactics: truncated DDS pixel data")
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	src := raw[128:need]
	dst := img.Pix
	for i := 0; i < len(dst); i += 4 {
		// DDS A8R8G8B8 in little-endian memory is B, G, R, A -> RGBA
		dst[i+0] = src[i+2]
		dst[i+1] = src[i+1]
		dst[i+2] = src[i+0]
		dst[i+3] = src[i+3]
	}
	return img, nil
}

func decodeShiftJIS(raw []byte) string {
	out, err := io.ReadAll(transform.NewReader(bytes.NewReader(raw), japanese.ShiftJIS.NewDecoder()))
	if err != nil {
		return string(raw)
	}
	return string(out)
}

func decodeGBK(raw []byte) string {
	out, err := io.ReadAll(transform.NewReader(bytes.NewReader(raw), simplifiedchinese.GBK.NewDecoder()))
	if err != nil {
		return decodeShiftJIS(raw)
	}
	return string(out)
}

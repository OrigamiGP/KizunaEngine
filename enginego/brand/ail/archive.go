package ail

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"
)

type arcEntry struct {
	offset int64
	size   uint32
}

type ailArchive struct {
	path    string
	entries []arcEntry
}

func openArchive(path string) (*ailArchive, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var count uint32
	if err := binary.Read(f, binary.LittleEndian, &count); err != nil {
		return nil, fmt.Errorf("ail archive %s count: %w", path, err)
	}
	if count > 100000 {
		return nil, fmt.Errorf("ail archive %s invalid count %d", path, count)
	}
	sizes := make([]uint32, count)
	if err := binary.Read(f, binary.LittleEndian, sizes); err != nil {
		return nil, fmt.Errorf("ail archive %s sizes: %w", path, err)
	}
	entries := make([]arcEntry, count)
	off := int64(4) + int64(count)*4
	for i, sz := range sizes {
		entries[i] = arcEntry{offset: off, size: sz}
		off += int64(sz)
	}
	return &ailArchive{path: path, entries: entries}, nil
}

func (a *ailArchive) Count() int {
	if a == nil {
		return 0
	}
	return len(a.entries)
}

func (a *ailArchive) Has(idx int) bool {
	return a != nil && idx >= 0 && idx < len(a.entries) && a.entries[idx].size > 6
}

func (a *ailArchive) ReadRaw(idx int) (uint16, uint32, []byte, error) {
	if a == nil || idx < 0 || idx >= len(a.entries) {
		return 0, 0, nil, fmt.Errorf("ail archive index %d out of range", idx)
	}
	ent := a.entries[idx]
	if ent.size < 6 {
		return 0, 0, nil, fmt.Errorf("ail archive entry %d empty", idx)
	}
	f, err := os.Open(a.path)
	if err != nil {
		return 0, 0, nil, err
	}
	defer f.Close()

	buf := make([]byte, ent.size)
	if _, err := f.ReadAt(buf, ent.offset); err != nil {
		return 0, 0, nil, err
	}
	flags := binary.LittleEndian.Uint16(buf[0:2])
	unpackedSize := binary.LittleEndian.Uint32(buf[2:6])
	return flags, unpackedSize, buf[6:], nil
}

func (a *ailArchive) ReadEntry(idx int) ([]byte, uint16, error) {
	flags, unpackedSize, payload, err := a.ReadRaw(idx)
	if err != nil {
		return nil, 0, err
	}
	if flags == 1 {
		return decompressLZSS(payload, int(unpackedSize)), flags, nil
	}
	return payload, flags, nil
}

// decompressLZSS implements AIL's 4096-byte ring-buffer LZSS decoder (init pos 0xFEE,
// flag bit 0 = literal byte, bit 1 = 12-bit offset + (low nibble + 3) match).
func decompressLZSS(src []byte, unpackedSize int) []byte {
	if unpackedSize <= 0 {
		return nil
	}
	var ring [4096]byte
	pos := 0xFEE
	out := make([]byte, 0, unpackedSize)
	i := 0
	n := len(src)
	for len(out) < unpackedSize && i < n {
		flags := src[i]
		i++
		for bit := uint(0); bit < 8 && len(out) < unpackedSize && i < n; bit++ {
			if (flags & (1 << bit)) == 0 {
				b := src[i]
				i++
				out = append(out, b)
				ring[pos] = b
				pos = (pos + 1) & 0xFFF
			} else {
				if i+1 >= n {
					break
				}
				b1 := int(src[i])
				b2 := int(src[i+1])
				i += 2
				off := b1 | ((b2 & 0xF0) << 4)
				length := (b2 & 0x0F) + 3
				for k := 0; k < length && len(out) < unpackedSize; k++ {
					b := ring[off]
					out = append(out, b)
					ring[pos] = b
					off = (off + 1) & 0xFFF
					pos = (pos + 1) & 0xFFF
				}
			}
		}
	}
	return out
}

// routeResourceID maps AIL global IDs to (volume, entryIndex) matching Majutai.exe:
//
//	id < 1000       -> vol 0, idx id
//	1000 <= id < 2000 -> vol 1, idx id - 1000
//	id >= 2000      -> vol 2 + (id-2000)/512, idx (id-2000)%512
func routeResourceID(id int) (vol int, idx int) {
	if id < 0 {
		return -1, -1
	}
	if id < 1000 {
		return 0, id
	}
	if id < 2000 {
		return 1, id - 1000
	}
	rel := id - 2000
	return 2 + rel/512, rel % 512
}

type cachedImage struct {
	img    *image.RGBA
	opaque bool
}

type assetStore struct {
	dir     string
	fileMap map[string]string // lowercase filename -> actual path
	gall    map[int]*ailArchive
	pall    map[int]*ailArchive
	vall    map[int]*ailArchive
	sall    *ailArchive

	imgCache   map[uint32]*cachedImage
	imgOrder   []uint32
	maxCached  int
	audioCache map[int]string // vallID -> materialized file path
	cacheDir   string
}

func newAssetStore(dir, cacheDir string) (*assetStore, error) {
	st := &assetStore{
		dir:        dir,
		fileMap:    make(map[string]string),
		gall:       make(map[int]*ailArchive),
		pall:       make(map[int]*ailArchive),
		vall:       make(map[int]*ailArchive),
		imgCache:   make(map[uint32]*cachedImage),
		maxCached:  48,
		audioCache: make(map[int]string),
		cacheDir:   cacheDir,
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() {
			st.fileMap[strings.ToLower(e.Name())] = filepath.Join(dir, e.Name())
		}
	}
	sallPath, ok := st.fileMap["sall.snl"]
	if !ok {
		return nil, fmt.Errorf("ail: sall.snl not found in %s", dir)
	}
	st.sall, err = openArchive(sallPath)
	if err != nil {
		return nil, err
	}
	for i := 0; i < 16; i++ {
		if p, ok := st.fileMap[fmt.Sprintf("gall%d.dat", i)]; ok {
			if a, err := openArchive(p); err == nil {
				st.gall[i] = a
			}
		}
		if p, ok := st.fileMap[fmt.Sprintf("pall%d.dat", i)]; ok {
			if a, err := openArchive(p); err == nil {
				st.pall[i] = a
			}
		}
		if p, ok := st.fileMap[fmt.Sprintf("vall%02d.dat", i)]; ok {
			if a, err := openArchive(p); err == nil {
				st.vall[i] = a
			}
		}
	}
	return st, nil
}

func (s *assetStore) findFile(name string) (string, bool) {
	p, ok := s.fileMap[strings.ToLower(name)]
	return p, ok
}

func (s *assetStore) loadImage(isPall bool, id int) (*cachedImage, error) {
	key := uint32(id & 0x7FFFFFFF)
	if isPall {
		key |= 0x80000000
	}
	if c, ok := s.imgCache[key]; ok {
		return c, nil
	}
	vol, idx := routeResourceID(id)
	var arc *ailArchive
	if isPall {
		arc = s.pall[vol]
	} else {
		arc = s.gall[vol]
	}
	if arc == nil || !arc.Has(idx) {
		return nil, fmt.Errorf("ail image not found: pall=%v id=%d (vol=%d idx=%d)", isPall, id, vol, idx)
	}
	raw, _, err := arc.ReadEntry(idx)
	if err != nil {
		return nil, err
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	b := decoded.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), decoded, b.Min, draw.Src)

	opaque := true
	for i := 3; i < len(rgba.Pix); i += 4 {
		if rgba.Pix[i] != 0xFF {
			opaque = false
			break
		}
	}
	ci := &cachedImage{img: rgba, opaque: opaque}
	if len(s.imgOrder) >= s.maxCached {
		evict := s.imgOrder[0]
		s.imgOrder = s.imgOrder[1:]
		delete(s.imgCache, evict)
	}
	s.imgCache[key] = ci
	s.imgOrder = append(s.imgOrder, key)
	return ci, nil
}

// extractAudioData converts AIL vall entries (mostly RIFF-wrapped MP3 fmt_tag=0x0055,
// plus PCM WAV fmt_tag=1) into a clean playable byte stream and extension (.mp3 or .wav).
func extractAudioData(raw []byte) (data []byte, ext string) {
	if len(raw) >= 44 && string(raw[0:4]) == "RIFF" && string(raw[8:12]) == "WAVE" {
		var fmtTag uint16
		var dataChunk []byte
		pos := 12
		for pos+8 <= len(raw) {
			cid := string(raw[pos : pos+4])
			csz := int(binary.LittleEndian.Uint32(raw[pos+4 : pos+8]))
			bodyStart := pos + 8
			bodyEnd := bodyStart + csz
			if bodyEnd > len(raw) {
				bodyEnd = len(raw)
			}
			if cid == "fmt " && bodyEnd-bodyStart >= 2 {
				fmtTag = binary.LittleEndian.Uint16(raw[bodyStart : bodyStart+2])
			} else if cid == "data" {
				dataChunk = raw[bodyStart:bodyEnd]
			}
			pos = bodyStart + csz
			if csz&1 == 1 {
				pos++
			}
		}
		if fmtTag == 0x0055 && len(dataChunk) > 0 {
			return dataChunk, ".mp3"
		}
		return raw, ".wav"
	}
	if len(raw) >= 4 && string(raw[0:4]) == "OggS" {
		return raw, ".ogg"
	}
	return raw, ".mp3"
}

func (s *assetStore) materializeAudio(id int) (string, error) {
	if p, ok := s.audioCache[id]; ok {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	vol, idx := routeResourceID(id)
	arc := s.vall[vol]
	if arc == nil || !arc.Has(idx) {
		return "", fmt.Errorf("ail audio %d not found (vol=%d idx=%d)", id, vol, idx)
	}
	raw, _, err := arc.ReadEntry(idx)
	if err != nil {
		return "", err
	}
	payload, ext := extractAudioData(raw)
	dir := s.cacheDir
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "kizuna_ail_audio")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	outPath := filepath.Join(dir, fmt.Sprintf("vall_%05d%s", id, ext))
	if err := os.WriteFile(outPath, payload, 0o644); err != nil {
		return "", err
	}
	s.audioCache[id] = outPath
	return outPath, nil
}

func (s *assetStore) bgmPath(bgmID int) (string, bool) {
	// bgmID 0 -> M01.mp3 .. 12 -> M13.mp3
	return s.findFile(fmt.Sprintf("m%02d.mp3", bgmID+1))
}

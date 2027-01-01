package advhd

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/image/webp"

	"kizuna/enginego/core/textcodec"
)

type arcEntry struct {
	arcPath string
	name    string
	offset  int64
	size    uint32
}

type pnaLayerMeta struct {
	Index   int
	Kind    int32 // 0 = real image layer, 1/2 = group sentinel
	LayerID int32
	X       int32
	Y       int32
	W       int32
	H       int32
	Opacity float64
	DataOff int
	DataLen int
}

type pnaAsset struct {
	Width  int
	Height int
	Layers []pnaLayerMeta
	Raw    []byte
	Cache  map[int]*cachedImg
}

type cachedImg struct {
	img    *image.RGBA
	opaque bool
}

type assetStore struct {
	dir      string
	cacheDir string

	scripts  map[string]arcEntry // lower filename (and stem) -> entry
	graphics map[string]arcEntry // lower filename -> entry
	audio    map[string]arcEntry // lower filename -> entry
	luas     map[string]arcEntry // lower filename -> entry
	videos   map[string]string   // lower stem -> absolute path on disk

	imgCache   map[string]*cachedImg
	pnaCache   map[string]*pnaAsset
	audioPaths map[string]string
}

func newAssetStore(dir, cacheDir string) (*assetStore, error) {
	st := &assetStore{
		dir:        dir,
		cacheDir:   cacheDir,
		scripts:    make(map[string]arcEntry),
		graphics:   make(map[string]arcEntry),
		audio:      make(map[string]arcEntry),
		luas:       make(map[string]arcEntry),
		videos:     make(map[string]string),
		imgCache:   make(map[string]*cachedImg),
		pnaCache:   make(map[string]*pnaAsset),
		audioPaths: make(map[string]string),
	}
	if err := st.scanDir(dir); err != nil {
		return nil, err
	}
	if len(st.scripts) == 0 {
		return nil, fmt.Errorf("advhd: no .ws2 scripts found in %s", dir)
	}
	return st, nil
}

// arcPriority determines mount order (lower mounts first, higher overrides).
// Base arcs (0) < Patch P*.arc (10) < advhd.arc Chinese patch (100).
func arcPriority(name string) int {
	low := strings.ToLower(name)
	if low == "advhd.arc" {
		return 100
	}
	if strings.HasPrefix(low, "p") && (strings.HasPrefix(low, "prio") ||
		strings.HasPrefix(low, "pchip") ||
		strings.HasPrefix(low, "psys") ||
		strings.HasPrefix(low, "pvoice") ||
		strings.HasPrefix(low, "pse")) {
		return 10
	}
	return 0
}

func (st *assetStore) scanDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	type arcFile struct {
		name string
		path string
		prio int
	}
	var arcs []arcFile
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		low := strings.ToLower(name)
		full := filepath.Join(dir, name)
		switch {
		case strings.HasSuffix(low, ".arc"):
			arcs = append(arcs, arcFile{name: name, path: full, prio: arcPriority(name)})
		case strings.HasSuffix(low, ".mp4"):
			stem := strings.TrimSuffix(low, ".mp4")
			st.videos[stem] = full
		case strings.HasSuffix(low, ".dat"):
			stem := strings.TrimSuffix(low, ".dat")
			// Prefer transcoded .mp4 over raw WMV3 .dat if both exist.
			if _, exists := st.videos[stem]; !exists {
				st.videos[stem] = full
			}
		}
	}
	sort.Slice(arcs, func(i, j int) bool {
		if arcs[i].prio != arcs[j].prio {
			return arcs[i].prio < arcs[j].prio
		}
		return strings.ToLower(arcs[i].name) < strings.ToLower(arcs[j].name)
	})

	for _, af := range arcs {
		if err := st.indexArc(af.path); err != nil {
			// Skip non-standard or empty arcs gracefully.
			continue
		}
	}
	return nil
}

func (st *assetStore) indexArc(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	var hdr [8]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return err
	}
	count := binary.LittleEndian.Uint32(hdr[0:4])
	indexSize := binary.LittleEndian.Uint32(hdr[4:8])
	if count == 0 || count > 200000 || indexSize == 0 || indexSize > 64*1024*1024 {
		return fmt.Errorf("invalid arc header in %s", path)
	}
	idx := make([]byte, indexSize)
	if _, err := io.ReadFull(f, idx); err != nil {
		return err
	}
	dataBase := int64(8) + int64(indexSize)
	pos := 0
	for i := uint32(0); i < count; i++ {
		if pos+8 > len(idx) {
			break
		}
		sz := binary.LittleEndian.Uint32(idx[pos : pos+4])
		off := binary.LittleEndian.Uint32(idx[pos+4 : pos+8])
		pos += 8
		end := pos
		for end+1 < len(idx) && (idx[end] != 0 || idx[end+1] != 0) {
			end += 2
		}
		if end+1 >= len(idx) {
			break
		}
		name := decodeUTF16LEBytes(idx[pos:end])
		pos = end + 2
		if name == "" {
			continue
		}
		ent := arcEntry{
			arcPath: path,
			name:    name,
			offset:  dataBase + int64(off),
			size:    sz,
		}
		low := strings.ToLower(name)
		ext := filepath.Ext(low)
		switch ext {
		case ".ws2":
			st.scripts[low] = ent
			st.scripts[strings.TrimSuffix(low, ".ws2")] = ent
		case ".png", ".pna", ".mos", ".bmp", ".jpg":
			st.graphics[low] = ent
		case ".ogg", ".wav", ".mp3":
			st.audio[low] = ent
			st.audio[strings.TrimSuffix(low, ext)] = ent
		case ".lua":
			st.luas[low] = ent
		}
	}
	return nil
}

func decodeUTF16LEBytes(b []byte) string {
	if len(b) < 2 {
		return ""
	}
	u16 := make([]uint16, len(b)/2)
	for i := range u16 {
		u16[i] = binary.LittleEndian.Uint16(b[i*2 : i*2+2])
	}
	return string(utf16.Decode(u16))
}

func normalizeAssetKey(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "\\", "/")
	if idx := strings.LastIndexByte(name, '/'); idx >= 0 {
		name = name[idx+1:]
	}
	return strings.ToLower(name)
}

func readArcEntry(ent arcEntry) ([]byte, error) {
	f, err := os.Open(ent.arcPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, ent.size)
	if _, err := f.ReadAt(buf, ent.offset); err != nil {
		return nil, err
	}
	return buf, nil
}

func (st *assetStore) hasScript(name string) bool {
	key := normalizeAssetKey(name)
	if _, ok := st.scripts[key]; ok {
		return true
	}
	_, ok := st.scripts[strings.TrimSuffix(key, ".ws2")]
	return ok
}

func (st *assetStore) readScript(name string) ([]byte, error) {
	key := normalizeAssetKey(name)
	ent, ok := st.scripts[key]
	if !ok {
		ent, ok = st.scripts[strings.TrimSuffix(key, ".ws2")]
	}
	if !ok {
		return nil, fmt.Errorf("advhd: script not found: %s", name)
	}
	return readArcEntry(ent)
}

func (st *assetStore) hasGraphic(name string) bool {
	key := normalizeAssetKey(name)
	if _, ok := st.graphics[key]; ok {
		return true
	}
	if _, ok := st.graphics[key+".png"]; ok {
		return true
	}
	_, ok := st.graphics[key+".pna"]
	return ok
}

func (st *assetStore) readGraphic(name string) ([]byte, error) {
	key := normalizeAssetKey(name)
	ent, ok := st.graphics[key]
	if !ok {
		// Try appending .png or .pna if omitted.
		if e2, ok2 := st.graphics[key+".png"]; ok2 {
			ent, ok = e2, true
		} else if e3, ok3 := st.graphics[key+".pna"]; ok3 {
			ent, ok = e3, true
		}
	}
	if !ok {
		return nil, fmt.Errorf("advhd: graphic not found: %s", name)
	}
	return readArcEntry(ent)
}

func (st *assetStore) resolveVideo(name string) string {
	key := normalizeAssetKey(name)
	stem := strings.TrimSuffix(key, filepath.Ext(key))
	if p, ok := st.videos[stem]; ok {
		return p
	}
	return ""
}

// detectScreenSize inspects Sys_title.pna dimensions (e.g. 1024x768 vs 1280x720).
func (st *assetStore) detectScreenSize() (int, int) {
	if pa, err := st.loadPNA("SYS_Title.pna"); err == nil && pa != nil {
		if pa.Width >= 640 && pa.Width <= 1920 && pa.Height >= 480 && pa.Height <= 1080 {
			return pa.Width, pa.Height
		}
	}
	return screenWidth, screenHeight
}

// scoreWS2Parse returns (ok, penalty) where lower penalty indicates a cleaner opcode-table fit
// (penalizing invalid jump targets and control bytes inside opcode strings such as "\x12Wait01"
// produced when v1.3 misreads a v2 0x11 trailing u8 byte).
func scoreWS2Parse(name string, raw []byte, sigTable map[byte]string) (bool, int) {
	sc, err := parseWS2WithSigs(name, raw, sigTable)
	if err != nil {
		return false, 10000
	}
	penalty := 0
	for _, ins := range sc.Code {
		for _, s := range ins.S {
			for i := 0; i < len(s); i++ {
				if s[i] < 0x20 && s[i] != '\t' && s[i] != '\n' && s[i] != '\r' {
					penalty += 10
				}
			}
		}
		if ins.Op == 0x01 {
			for _, tgt := range ins.U32[:2] {
				if tgt != 0 {
					if _, ok := sc.OffsetToPC[tgt]; !ok {
						penalty += 100
					}
				}
			}
		} else if ins.Op == 0x02 || ins.Op == 0x06 {
			if tgt := ins.U32[0]; tgt != 0 {
				if _, ok := sc.OffsetToPC[tgt]; !ok {
					penalty += 100
				}
			}
		}
	}
	return true, penalty
}

// detectWS2V13 checks whether this title uses AdvHD v1.3 narrow WS2 opcodes
// (where 0x11, 0x14, 0x15 omit the trailing v2 u8 byte).
// NOTE: Some standard v2-opcode titles (e.g. Toriko no Shirabe The Motion) also
// carry 1.3 in VersionInfo.lua, so probe real scripts with both tables first.
func (st *assetStore) detectWS2V13() bool {
	var totalV2, totalV13 int
	probed := 0
	for _, probe := range []string{"start", "mainmenu", "sa0001", "sa0010", "a001", "cg_page", "cg_page01", "replay_exe"} {
		raw, err := st.readScript(probe)
		if err != nil {
			continue
		}
		probed++
		_, pV2 := scoreWS2Parse(probe, raw, ws2Sigs)
		_, pV13 := scoreWS2Parse(probe, raw, ws2SigsV13)
		totalV2 += pV2
		totalV13 += pV13
	}
	if probed > 0 && totalV2 != totalV13 {
		return totalV13 < totalV2
	}
	if ent, ok := st.luas["versioninfo.lua"]; ok {
		if raw, err := readArcEntry(ent); err == nil {
			// Lua 5.1 number constant (type 0x03) for 1.3 (0x3ff4cccccccccccc LE).
			v13Const := []byte{0x03, 0xcd, 0xcc, 0xcc, 0xcc, 0xcc, 0xcc, 0xf4, 0x3f}
			if bytes.Contains(raw, v13Const) {
				return true
			}
		}
	}
	return st.hasScript("cg_page01") && !st.hasScript("cg_page")
}

// advhdUIProfile explicitly isolates each 1:1 ported AdvHD title's UI layout
// so sibling titles can never misroute into another title's hardcoded PNA layers.
type advhdUIProfile int

const (
	uiProfileGeneric advhdUIProfile = iota
	uiProfileKizuna1280
	uiProfileChigiri1024
	uiProfileShirabe1024
)

// hasFullscreenTitleLayer reports whether SYS_Title.pna has a non-mask fullscreen layer at idx.
func (st *assetStore) hasFullscreenTitleLayer(idx, w, h int) bool {
	pa, err := st.loadPNA("SYS_Title.pna")
	if err != nil || pa == nil || idx < 0 || idx >= len(pa.Layers) {
		return false
	}
	m := pa.Layers[idx]
	if m.DataLen == 0 || int(m.W) != w || int(m.H) != h {
		return false
	}
	ci, _, ok := pa.decodeLayer(idx)
	return ok && ci != nil && !isHitboxMask(ci.img)
}

// detectUIProfile selects the explicit 1:1 UI profile by GameInfo.lua product ID + resolution
// first, falling back only to resolution-locked title-layer checks and uiProfileGeneric
// (anti-black-screen fallback) for unported AdvHD titles.
func (st *assetStore) detectUIProfile(w, h int) advhdUIProfile {
	// 1. Exact GameInfo.lua product ID + resolution (100% collision-free across sibling titles).
	if ent, ok := st.luas["gameinfo.lua"]; ok {
		if raw, err := readArcEntry(ent); err == nil {
			switch {
			case bytes.Contains(raw, []byte("TorikoNoKizuna")) && w == 1280 && h == 720:
				return uiProfileKizuna1280
			case bytes.Contains(raw, []byte("TorikoTheMotion")) && w == 1024 && h == 768:
				return uiProfileChigiri1024
			case bytes.Contains(raw, []byte("torikonosirabe_motion")) && w == 1024 && h == 768:
				return uiProfileShirabe1024
			}
		}
	}

	// 2. Resolution-locked structural verification (never use loose CastOffCall/sys_config_P2
	// heuristics that collide across 1280x720 and 1024x768 sibling titles).
	hasTitlePNA := st.hasGraphic("SYS_Title.pna")
	if w == 1024 && h == 768 {
		if st.hasGraphic("SYS_GalleryTHCG1.pna") && (!hasTitlePNA || st.hasFullscreenTitleLayer(66, 1024, 768)) {
			return uiProfileShirabe1024
		}
		if !st.hasGraphic("sys_config_P2.pna") && (!hasTitlePNA || st.hasFullscreenTitleLayer(63, 1024, 768)) {
			return uiProfileChigiri1024
		}
		return uiProfileGeneric
	}
	if w == 1280 && h == 720 {
		if !hasTitlePNA || st.hasFullscreenTitleLayer(85, 1280, 720) || st.hasScript("S00_001") || st.hasAudio("kizuna18.ogg") {
			return uiProfileKizuna1280
		}
		return uiProfileGeneric
	}
	return uiProfileGeneric
}

// detectGameTitle inspects GameInfo.lua for known AdvHD titles.
func (st *assetStore) detectGameTitle() string {
	if ent, ok := st.luas["gameinfo.lua"]; ok {
		if raw, err := readArcEntry(ent); err == nil {
			if bytes.Contains(raw, []byte("TorikoNoKizuna")) {
				return "虜ノ絆 ～奪われた学園に響く処女の喘ぎ～"
			}
			if bytes.Contains(raw, []byte("TorikoTheMotion")) {
				return "虜ノ契 The Motion"
			}
			if bytes.Contains(raw, []byte("torikonosirabe_motion")) {
				return "虜ノ旋律～淫らに喘ぐ処女セクステット～The Motion"
			}
		}
	}
	return ""
}

// detectTitleBGM extracts the native title BGM filename from LegacyGame.lua's BgmPlay/systembgm
// bytecode block (e.g. "kizuna18.ogg" or "BGM18.ogg"), supporting sibling AdvHD titles automatically.
func (st *assetStore) detectTitleBGM() string {
	if ent, ok := st.luas["legacygame.lua"]; ok {
		if raw, err := readArcEntry(ent); err == nil {
			marker := []byte("systembgm")
			for off := 0; off < len(raw); {
				rel := bytes.Index(raw[off:], marker)
				if rel < 0 {
					break
				}
				pos := off + rel
				end := pos + 160
				if end > len(raw) {
					end = len(raw)
				}
				win := raw[pos:end]
				lowWin := bytes.ToLower(win)
				for search := 0; search < len(lowWin); {
					oggRel := bytes.Index(lowWin[search:], []byte(".ogg"))
					if oggRel < 0 {
						break
					}
					oggIdx := search + oggRel
					start := oggIdx
					for start > 0 {
						c := win[start-1]
						if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
							start--
						} else {
							break
						}
					}
					if cand := string(win[start : oggIdx+4]); len(cand) > 4 {
						if _, exists := st.audio[strings.ToLower(cand)]; exists {
							return cand
						}
					}
					search = oggIdx + 4
				}
				off = pos + len(marker)
			}
		}
	}
	if _, ok := st.audio["kizuna18.ogg"]; ok {
		return "kizuna18.ogg"
	}
	return ""
}

func (st *assetStore) materializeAudio(name string) (string, error) {
	key := normalizeAssetKey(name)
	if p, ok := st.audioPaths[key]; ok {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	ent, ok := st.audio[key]
	if !ok {
		stem := strings.TrimSuffix(key, filepath.Ext(key))
		ent, ok = st.audio[stem]
	}
	if !ok {
		return "", fmt.Errorf("advhd: audio not found: %s", name)
	}
	if err := os.MkdirAll(st.cacheDir, 0o755); err != nil {
		return "", err
	}
	safeName := strings.ReplaceAll(strings.ToLower(ent.name), "/", "_")
	dst := filepath.Join(st.cacheDir, safeName)
	if info, err := os.Stat(dst); err == nil && info.Size() == int64(ent.size) {
		st.audioPaths[key] = dst
		return dst, nil
	}
	raw, err := readArcEntry(ent)
	if err != nil {
		return "", err
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.WriteFile(dst, raw, 0o644)
		_ = os.Remove(tmp)
	}
	st.audioPaths[key] = dst
	return dst, nil
}

func (st *assetStore) loadPNG(name string) (*cachedImg, error) {
	key := normalizeAssetKey(name)
	if ci, ok := st.imgCache[key]; ok {
		return ci, nil
	}
	raw, err := st.readGraphic(name)
	if err != nil {
		return nil, err
	}
	img, err := decodePNGToRGBA(raw)
	if err != nil {
		return nil, err
	}
	ci := &cachedImg{img: img, opaque: isImageOpaque(img)}
	if len(st.imgCache) > 96 {
		clear(st.imgCache)
	}
	st.imgCache[key] = ci
	return ci, nil
}

func (st *assetStore) loadPNA(name string) (*pnaAsset, error) {
	key := normalizeAssetKey(name)
	if pa, ok := st.pnaCache[key]; ok {
		return pa, nil
	}
	raw, err := st.readGraphic(name)
	if err != nil {
		return nil, err
	}
	pa, err := parsePNA(raw)
	if err != nil {
		return nil, err
	}
	if len(st.pnaCache) > 40 {
		clear(st.pnaCache)
	}
	st.pnaCache[key] = pa
	return pa, nil
}

func parsePNA(raw []byte) (*pnaAsset, error) {
	if len(raw) < 20 {
		return nil, fmt.Errorf("advhd: truncated PNA header")
	}
	magic := string(raw[0:4])
	if magic != "PNAP" && magic != "WPAP" && magic != "PNAS" {
		return nil, fmt.Errorf("advhd: invalid PNA magic %q", magic)
	}
	w := int(int32(binary.LittleEndian.Uint32(raw[8:12])))
	h := int(int32(binary.LittleEndian.Uint32(raw[12:16])))
	count := int(int32(binary.LittleEndian.Uint32(raw[16:20])))
	if count < 0 || 20+count*40 > len(raw) {
		return nil, fmt.Errorf("advhd: truncated PNA header (count=%d)", count)
	}
	layers := make([]pnaLayerMeta, count)
	dataPos := 20 + count*40
	for i := 0; i < count; i++ {
		off := 20 + i*40
		kind := int32(binary.LittleEndian.Uint32(raw[off : off+4]))
		lid := int32(binary.LittleEndian.Uint32(raw[off+4 : off+8]))
		lx := int32(binary.LittleEndian.Uint32(raw[off+8 : off+12]))
		ly := int32(binary.LittleEndian.Uint32(raw[off+12 : off+16]))
		lw := int32(binary.LittleEndian.Uint32(raw[off+16 : off+20]))
		lh := int32(binary.LittleEndian.Uint32(raw[off+20 : off+24]))
		opBits := binary.LittleEndian.Uint64(raw[off+28 : off+36])
		opacity := math.Float64frombits(opBits)
		if math.IsNaN(opacity) || opacity < 0 {
			opacity = 0
		} else if opacity > 1 {
			opacity = 1
		}
		dlen := int(binary.LittleEndian.Uint32(raw[off+36 : off+40]))
		dOff := dataPos
		if dlen > 0 {
			if dataPos+dlen > len(raw) {
				dlen = 0
			} else {
				dataPos += dlen
			}
		}
		layers[i] = pnaLayerMeta{
			Index:   i,
			Kind:    kind,
			LayerID: lid,
			X:       lx,
			Y:       ly,
			W:       lw,
			H:       lh,
			Opacity: opacity,
			DataOff: dOff,
			DataLen: dlen,
		}
	}
	return &pnaAsset{
		Width:  w,
		Height: h,
		Layers: layers,
		Raw:    raw,
		Cache:  make(map[int]*cachedImg),
	}, nil
}

func (pa *pnaAsset) decodeLayer(index int) (*cachedImg, pnaLayerMeta, bool) {
	if index < 0 || index >= len(pa.Layers) {
		return nil, pnaLayerMeta{}, false
	}
	meta := pa.Layers[index]
	if meta.DataLen <= 0 || meta.DataOff+meta.DataLen > len(pa.Raw) {
		return nil, meta, false
	}
	if ci, ok := pa.Cache[index]; ok {
		return ci, meta, true
	}
	img, err := decodePNGToRGBA(pa.Raw[meta.DataOff : meta.DataOff+meta.DataLen])
	if err != nil {
		return nil, meta, false
	}
	ci := &cachedImg{img: img, opaque: isImageOpaque(img)}
	pa.Cache[index] = ci
	return ci, meta, true
}

func decodePNGToRGBA(raw []byte) (*image.RGBA, error) {
	var (
		decoded image.Image
		err     error
	)
	if len(raw) >= 12 && string(raw[0:4]) == "RIFF" && string(raw[8:12]) == "WEBP" {
		decoded, err = webp.Decode(bytes.NewReader(raw))
	} else {
		decoded, err = png.Decode(bytes.NewReader(raw))
	}
	if err != nil {
		return nil, err
	}
	b := decoded.Bounds()
	// Preserve straight-alpha RGBA pixel layout expected by blitRGBA without premultiplication darkening.
	if nrgba, ok := decoded.(*image.NRGBA); ok && b.Min.X == 0 && b.Min.Y == 0 {
		return &image.RGBA{Pix: nrgba.Pix, Stride: nrgba.Stride, Rect: b}, nil
	}
	if rgba, ok := decoded.(*image.RGBA); ok && b.Min.X == 0 && b.Min.Y == 0 {
		return rgba, nil
	}
	nrgba := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(nrgba, nrgba.Bounds(), decoded, b.Min, draw.Src)
	return &image.RGBA{Pix: nrgba.Pix, Stride: nrgba.Stride, Rect: nrgba.Rect}, nil
}

func isImageOpaque(img *image.RGBA) bool {
	pix := img.Pix
	for i := 3; i < len(pix); i += 4 {
		if pix[i] != 0xFF {
			return false
		}
	}
	return true
}

// isGreenMask checks if a UI PNA layer is a pure #00FF00 button hitbox mask layer.
func isGreenMask(img *image.RGBA) bool {
	pix := img.Pix
	if len(pix) < 4 {
		return false
	}
	checked := 0
	green := 0
	step := len(pix) / 4 / 64
	if step < 1 {
		step = 1
	}
	for i := 0; i+3 < len(pix); i += step * 4 {
		if pix[i+3] > 200 {
			checked++
			if pix[i] < 15 && pix[i+1] > 240 && pix[i+2] < 15 {
				green++
			}
		}
	}
	return checked > 0 && green*100/checked >= 85
}

// isRedMask checks if a UI PNA layer is a pure #FF0000 slider hitbox mask layer.
func isRedMask(img *image.RGBA) bool {
	pix := img.Pix
	if len(pix) < 4 {
		return false
	}
	checked := 0
	red := 0
	step := len(pix) / 4 / 64
	if step < 1 {
		step = 1
	}
	for i := 0; i+3 < len(pix); i += step * 4 {
		if pix[i+3] > 200 {
			checked++
			if pix[i] > 240 && pix[i+1] < 15 && pix[i+2] < 15 {
				red++
			}
		}
	}
	return checked > 0 && red*100/checked >= 85
}

func isHitboxMask(img *image.RGBA) bool {
	return isGreenMask(img) || isRedMask(img)
}

func (st *assetStore) hasAudio(name string) bool {
	if st == nil || name == "" {
		return false
	}
	key := normalizeAssetKey(name)
	if _, ok := st.audio[key]; ok {
		return true
	}
	stem := strings.TrimSuffix(key, filepath.Ext(key))
	_, ok := st.audio[stem]
	return ok
}

// detectSystemAudio resolves UI button feedback SEs (matching LegacyGame.lua g_SysSEName:
// ok=SYS01.ogg, cancel/error=SYS02.ogg, cursor/qsave/qload=SYS03.ogg) and optional
// SysVoice.arc greetings (title_a..g.ogg, config_a..g.ogg).
func (st *assetStore) detectSystemAudio() (okSE, cancelSE, cursorSE, quickSE string, titleVoices, configVoices []string) {
	pickFirst := func(cands ...string) string {
		for _, c := range cands {
			if st.hasAudio(c) {
				return c
			}
		}
		return ""
	}
	okSE = pickFirst("SYS01.ogg", "sys_ok.ogg", "se_sys_ok.ogg")
	cancelSE = pickFirst("SYS02.ogg", "sys_cancel.ogg", "se_sys_cancel.ogg")
	cursorSE = pickFirst("SYS03.ogg", "sys_cursor.ogg", "se_sys_cursor.ogg")
	quickSE = pickFirst("SYS03.ogg", "SYS01.ogg", "sys_ok.ogg")
	for _, suf := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		tn := "title_" + suf + ".ogg"
		if st.hasAudio(tn) {
			titleVoices = append(titleVoices, tn)
		}
		cn := "config_" + suf + ".ogg"
		if st.hasAudio(cn) {
			configVoices = append(configVoices, cn)
		}
	}
	return
}

func decodeAdvString(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if utf8.Valid(b) {
		return string(b)
	}
	return textcodec.DecodeCP932(b)
}

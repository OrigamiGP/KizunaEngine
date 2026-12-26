package flyingshine

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type pdEntry struct {
	name   string
	offset int64
	size   int64
	xorKey byte
}

// PdArchive reads both legacy 2002 FlyingShine .pd archives (24B header +
// 284B slot table, used by GuiltyN / Yumi) and newer PackOnly/PackPlus .pd
// containers.
type PdArchive struct {
	path   string
	file   *os.File
	mu     sync.Mutex
	byName map[string]pdEntry
	byStem map[string]pdEntry
	order  []pdEntry
	legacy bool
}

func OpenPdArchive(path string) (*PdArchive, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	fsize := info.Size()
	if fsize < 0x18 {
		_ = f.Close()
		return nil, errors.New("flyingshine: pd file too small")
	}
	var hdr [0x34]byte
	n, _ := f.ReadAt(hdr[:], 0)
	if n < 0x18 {
		_ = f.Close()
		return nil, errors.New("flyingshine: truncated pd header")
	}

	arc := &PdArchive{
		path:   path,
		file:   f,
		byName: make(map[string]pdEntry),
		byStem: make(map[string]pdEntry),
	}

	magic := string(hdr[:8])
	if (magic == "PackOnly" || magic == "PackPlus") && n >= 0x34 {
		xorKey := byte(0)
		if magic == "PackPlus" {
			xorKey = 0x0a
		}
		if err := arc.parsePack(hdr[:], fsize, xorKey); err != nil {
			_ = f.Close()
			return nil, err
		}
		return arc, nil
	}

	arc.legacy = true
	if err := arc.parseLegacy(hdr[:0x18], fsize); err != nil {
		_ = f.Close()
		return nil, err
	}
	return arc, nil
}

func (a *PdArchive) parsePack(hdr []byte, fsize int64, xorKey byte) error {
	count := int(binary.LittleEndian.Uint32(hdr[0x2c:0x30]))
	idxOff := int64(binary.LittleEndian.Uint32(hdr[0x30:0x34]))
	if count < 0 || count > 200000 || idxOff < 0x34 || idxOff+int64(count)*0x30 > fsize {
		return errors.New("flyingshine: corrupt PackOnly/PackPlus index")
	}
	table := make([]byte, count*0x30)
	if _, err := a.file.ReadAt(table, idxOff); err != nil {
		return err
	}
	for i := 0; i < count; i++ {
		rec := table[i*0x30 : (i+1)*0x30]
		name := readCString(rec[:0x24])
		if name == "" {
			continue
		}
		mask := int64(int8(rec[0x24]))
		rawOff := int64(binary.LittleEndian.Uint32(rec[0x28:0x2c]))
		rawSize := int64(binary.LittleEndian.Uint32(rec[0x2c:0x30]))
		off := rawOff - mask
		sz := rawSize - mask
		if off < 0 || sz < 0 || off+sz > fsize {
			continue
		}
		a.addEntry(pdEntry{name: name, offset: off, size: sz, xorKey: xorKey})
	}
	return nil
}

func (a *PdArchive) parseLegacy(hdr []byte, fsize int64) error {
	capSlots := int(binary.LittleEndian.Uint32(hdr[0:4]))
	dataSize := int64(binary.LittleEndian.Uint32(hdr[12:16]))
	const slotSize = 0x11c
	dataBase := int64(0x18) + int64(capSlots)*slotSize
	if capSlots <= 0 || capSlots > 200000 || dataBase > fsize || dataSize < 0 || dataBase+dataSize > fsize {
		return errors.New("flyingshine: corrupt legacy pd header")
	}
	table := make([]byte, capSlots*slotSize)
	if _, err := a.file.ReadAt(table, 0x18); err != nil {
		return err
	}
	for i := 0; i < capSlots; i++ {
		slot := table[i*slotSize : (i+1)*slotSize]
		name := readCString(slot[:0x100])
		if name == "" {
			continue
		}
		sz := int64(binary.LittleEndian.Uint32(slot[0x108:0x10c]))
		relOff := int64(binary.LittleEndian.Uint32(slot[0x10c:0x110]))
		off := dataBase + relOff
		if off < dataBase || sz < 0 || off+sz > fsize {
			continue
		}
		a.addEntry(pdEntry{name: name, offset: off, size: sz})
	}
	return nil
}

func (a *PdArchive) addEntry(e pdEntry) {
	a.order = append(a.order, e)
	low := strings.ToLower(e.name)
	a.byName[low] = e
	stem := strings.ToLower(strings.TrimSuffix(e.name, filepath.Ext(e.name)))
	if _, exists := a.byStem[stem]; !exists {
		a.byStem[stem] = e
	}
}

func (a *PdArchive) Names() []string {
	if a == nil {
		return nil
	}
	out := make([]string, len(a.order))
	for i, e := range a.order {
		out[i] = e.name
	}
	return out
}

func (a *PdArchive) Read(name string) ([]byte, string, bool) {
	if a == nil || name == "" {
		return nil, "", false
	}
	low := strings.ToLower(strings.TrimSpace(name))
	e, ok := a.byName[low]
	if !ok {
		stem := strings.ToLower(strings.TrimSuffix(low, filepath.Ext(low)))
		e, ok = a.byStem[stem]
		if !ok {
			return nil, "", false
		}
	}
	buf := make([]byte, e.size)
	a.mu.Lock()
	_, err := a.file.ReadAt(buf, e.offset)
	a.mu.Unlock()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, "", false
	}
	if e.xorKey != 0 {
		for i := range buf {
			buf[i] ^= e.xorKey
		}
	}
	return buf, e.name, true
}

func (a *PdArchive) Close() error {
	if a == nil || a.file == nil {
		return nil
	}
	err := a.file.Close()
	a.file = nil
	return err
}

func readCString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// swapNibbles reverses the 4-bit nibble swap used by legacy FlyingShine .dsf/.def files.
func swapNibbles(data []byte) []byte {
	out := make([]byte, len(data))
	for i, b := range data {
		out[i] = (b << 4) | (b >> 4)
	}
	return out
}

// maybeDecodeScriptBytes automatically detects plain UTF-8/ASCII script bytes
// (such as pre-converted Chinese UTF-8 archives) vs legacy 4-bit nibble-swapped bytes.
func maybeDecodeScriptBytes(raw []byte, legacy bool) []byte {
	if len(raw) == 0 {
		return raw
	}
	// Strip UTF-8 BOM if present -> definitely plain text.
	if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		return raw[3:]
	}
	if !legacy {
		return raw
	}
	// Heuristic: check if raw already contains common ASCII script newlines (\r\n or \n)
	// and recognizable keywords vs nibble-swapped.
	rawScore := scriptPlainScore(raw)
	swapped := swapNibbles(raw)
	swapScore := scriptPlainScore(swapped)
	if swapScore > rawScore {
		return swapped
	}
	return raw
}

func scriptPlainScore(b []byte) int {
	limit := len(b)
	if limit > 512 {
		limit = 512
	}
	score := 0
	for i := 0; i < limit; i++ {
		c := b[i]
		if c == '\n' || c == '\r' || c == ' ' || c == '$' || c == ':' {
			score += 2
		} else if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			score++
		}
	}
	return score
}

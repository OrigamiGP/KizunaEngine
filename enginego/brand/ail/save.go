package ail

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"kizuna/enginego/core"
)

const (
	saveSlotCount    = 100
	save00VarsBytes  = (0x100 - 0x64) * 2 // 312 bytes: vars[0x64..0xFF]
	save00ReadBytes  = 0x40000            // 256 KB read-text bitmap
	save00MinSize    = save00VarsBytes
	save00FullSize   = 262548 // Exact PC SAVE00.DAT size (0x40194)
)

type slotSnapshot struct {
	SavedAt       string      `json:"saved_at"`
	Chapter       string      `json:"chapter"`
	Summary       string      `json:"summary"`
	ScriptID      int         `json:"script_id"`
	PC            int         `json:"pc"`
	CallStack     []callFrame `json:"call_stack,omitempty"`
	Vars          [256]uint16 `json:"vars"`
	FrontBG       bgSpec      `json:"front_bg"`
	FrontSprites  []spriteObj `json:"front_sprites,omitempty"`
	Overlays      []int       `json:"overlays,omitempty"`
	BGMID         int         `json:"bgm_id"`
	PlayingBGM    bool        `json:"playing_bgm"`
	LoopSEID      int         `json:"loop_se_id"`
	PlayingLoopSE bool        `json:"playing_loop_se"`
	Speaker       string      `json:"speaker"`
	BodyLines     []string    `json:"body_lines,omitempty"`
	MsgVisible    bool        `json:"msg_visible"`
	Choices       []string    `json:"choices,omitempty"`
	ChoiceActive  bool        `json:"choice_active"`
	PendingAssign pendingAssign `json:"pending_assign"`
	InReplay      bool        `json:"in_replay"`
}

func (s *Session) saveDir() string {
	return filepath.Join(s.dir, "savedata")
}

func (s *Session) slotPath(slot uint32) string {
	return filepath.Join(s.saveDir(), fmt.Sprintf("slot_%02d.json", slot))
}

func (s *Session) loadGlobalFile() {
	// Prefer savedata/SAVE00.DAT, fallback to <dir>/SAVE00.DAT.
	candidates := []string{
		filepath.Join(s.saveDir(), "SAVE00.DAT"),
		filepath.Join(s.dir, "SAVE00.DAT"),
	}
	var raw []byte
	for _, p := range candidates {
		if data, err := os.ReadFile(p); err == nil && len(data) >= save00MinSize {
			raw = data
			break
		}
	}
	if len(raw) >= save00MinSize {
		for i := 0x64; i < 0x100; i++ {
			off := (i - 0x64) * 2
			s.vars[i] = binary.LittleEndian.Uint16(raw[off : off+2])
		}
		if len(raw) > save00VarsBytes {
			n := len(raw) - save00VarsBytes
			if n > len(s.readBitmap) {
				n = len(s.readBitmap)
			}
			copy(s.readBitmap[:n], raw[save00VarsBytes:save00VarsBytes+n])
		}
	}
	s.refreshContinueFlag()
}

func (s *Session) saveGlobalFile() {
	if !s.globalDirty || s.dir == "" {
		return
	}
	if err := os.MkdirAll(s.saveDir(), 0o755); err != nil {
		return
	}
	buf := make([]byte, save00FullSize)
	for i := 0x64; i < 0x100; i++ {
		off := (i - 0x64) * 2
		binary.LittleEndian.PutUint16(buf[off:off+2], s.vars[i])
	}
	n := len(s.readBitmap)
	if save00VarsBytes+n > len(buf) {
		n = len(buf) - save00VarsBytes
	}
	copy(buf[save00VarsBytes:save00VarsBytes+n], s.readBitmap[:n])
	if err := os.WriteFile(filepath.Join(s.saveDir(), "SAVE00.DAT"), buf, 0o644); err == nil {
		s.globalDirty = false
	}
}

func (s *Session) refreshContinueFlag() {
	hasAny := false
	for i := uint32(0); i < saveSlotCount; i++ {
		if _, err := os.Stat(s.slotPath(i)); err == nil {
			hasAny = true
			break
		}
	}
	if hasAny {
		s.vars[0xF7] |= 0x4000
	} else {
		s.vars[0xF7] &^= 0x4000
	}
}

func (s *Session) slotExistsBitmask(page int) uint16 {
	var mask uint16
	base := page * 10
	for i := 0; i < 10; i++ {
		slot := base + i
		if slot < 0 || slot >= saveSlotCount {
			continue
		}
		if _, err := os.Stat(s.slotPath(uint32(slot))); err == nil {
			mask |= 1 << uint(i)
		}
	}
	return mask
}

func (s *Session) readSlotMeta(slot uint32) (slotSnapshot, bool) {
	raw, err := os.ReadFile(s.slotPath(slot))
	if err != nil {
		return slotSnapshot{}, false
	}
	var snap slotSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return slotSnapshot{}, false
	}
	return snap, true
}

func (s *Session) Slots() []core.Slot {
	out := make([]core.Slot, saveSlotCount)
	for i := uint32(0); i < saveSlotCount; i++ {
		snap, ok := s.readSlotMeta(i)
		if !ok {
			out[i] = core.Slot{Index: i, Exists: false}
			continue
		}
		title := strings.TrimSpace(snap.Chapter)
		summary := strings.TrimSpace(snap.Summary)
		if title == "" {
			title = fmt.Sprintf("存档 %02d", i+1)
		}
		// Never duplicate Title into Summary (KizunaEngine UI contract).
		if summary == title {
			summary = ""
		}
		out[i] = core.Slot{
			Index:   i,
			Title:   title,
			SavedAt: snap.SavedAt,
			Summary: summary,
			Exists:  true,
		}
	}
	return out
}

func (s *Session) Save(slot uint32, title string) error {
	return s.saveSlotInternal(slot, title)
}

func (s *Session) saveSlotInternal(slot uint32, customTitle string) error {
	if slot >= saveSlotCount {
		return fmt.Errorf("ail: save slot %d out of range", slot)
	}
	if err := os.MkdirAll(s.saveDir(), 0o755); err != nil {
		return err
	}
	// If currently inside the native Save screen (script 3), save the caller's gameplay state!
	saveScriptID := s.curScriptID()
	savePC := s.pc
	saveStack := append([]callFrame(nil), s.callStack...)
	if (saveScriptID == 3 || saveScriptID == 2) && s.lastPlaySnap != nil {
		snap := *s.lastPlaySnap
		snap.SavedAt = time.Now().Format("2006/01/02 15:04")
		if strings.TrimSpace(customTitle) != "" {
			snap.Chapter = strings.TrimSpace(customTitle)
		}
		data, err := json.MarshalIndent(snap, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(s.slotPath(slot), data, 0o644); err != nil {
			return err
		}
		s.saveGlobalFile()
		s.refreshContinueFlag()
		return nil
	}

	chapter := strings.TrimSpace(customTitle)
	if chapter == "" {
		chapter = strings.TrimSpace(s.chapterTitle)
	}
	if chapter == "" {
		chapter = fmt.Sprintf("第 %d 节", saveScriptID)
	}
	summary := s.makeDialogueSummary()

	snap := slotSnapshot{
		SavedAt:       time.Now().Format("2006/01/02 15:04"),
		Chapter:       chapter,
		Summary:       summary,
		ScriptID:      saveScriptID,
		PC:            savePC,
		CallStack:     saveStack,
		Vars:          s.vars,
		FrontBG:       s.frontBG,
		FrontSprites:  append([]spriteObj(nil), s.frontSprites...),
		Overlays:      append([]int(nil), s.overlays...),
		BGMID:         s.bgmID,
		PlayingBGM:    s.playingBGM,
		LoopSEID:      s.loopSEID,
		PlayingLoopSE: s.playingLoopSE,
		Speaker:       s.curSpeaker,
		BodyLines:     append([]string(nil), s.curBodyLines...),
		MsgVisible:    s.msgVisible,
		Choices:       append([]string(nil), s.choices...),
		ChoiceActive:  s.choiceActive,
		PendingAssign: s.pendingAssign,
		InReplay:      s.inReplay,
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.slotPath(slot), data, 0o644); err != nil {
		return err
	}
	s.saveGlobalFile()
	s.refreshContinueFlag()
	return nil
}

func (s *Session) capturePlaySnapshot() {
	sid := s.curScriptID()
	if sid < 10 {
		return
	}
	snap := slotSnapshot{
		Chapter:       s.chapterTitle,
		Summary:       s.makeDialogueSummary(),
		ScriptID:      sid,
		PC:            s.pc,
		CallStack:     append([]callFrame(nil), s.callStack...),
		Vars:          s.vars,
		FrontBG:       s.frontBG,
		FrontSprites:  append([]spriteObj(nil), s.frontSprites...),
		Overlays:      append([]int(nil), s.overlays...),
		BGMID:         s.bgmID,
		PlayingBGM:    s.playingBGM,
		LoopSEID:      s.loopSEID,
		PlayingLoopSE: s.playingLoopSE,
		Speaker:       s.curSpeaker,
		BodyLines:     append([]string(nil), s.curBodyLines...),
		MsgVisible:    s.msgVisible,
		Choices:       append([]string(nil), s.choices...),
		ChoiceActive:  s.choiceActive,
		PendingAssign: s.pendingAssign,
		InReplay:      s.inReplay,
	}
	s.lastPlaySnap = &snap
}

func (s *Session) makeDialogueSummary() string {
	var parts []string
	if s.curSpeaker != "" {
		parts = append(parts, "【"+s.curSpeaker+"】")
	}
	for _, l := range s.curBodyLines {
		pl := parseInlineTags(l)
		t := strings.TrimSpace(pl.text)
		if t != "" {
			parts = append(parts, t)
		}
	}
	joined := strings.Join(parts, "")
	runes := []rune(joined)
	if len(runes) > 40 {
		return string(runes[:40]) + "…"
	}
	return joined
}

func (s *Session) Load(slot uint32) (core.Step, error) {
	if err := s.loadSlotInternal(slot); err != nil {
		return core.StepFaulted, err
	}
	return s.step, nil
}

func (s *Session) loadSlotInternal(slot uint32) error {
	snap, ok := s.readSlotMeta(slot)
	if !ok {
		return fmt.Errorf("ail: save slot %d empty", slot)
	}
	if err := s.loadScript(snap.ScriptID); err != nil {
		return err
	}
	// Preserve global unlock vars[0x64..0xFF] (OR-merge CG/Scene unlocks so loading an older save never loses unlocks).
	var oldGlobal [256]uint16
	copy(oldGlobal[:], s.vars[:])
	s.vars = snap.Vars
	for i := 0x64; i < 0xE8; i++ {
		s.vars[i] |= oldGlobal[i]
	}
	s.pc = snap.PC
	s.callStack = append([]callFrame(nil), snap.CallStack...)
	s.chapterTitle = snap.Chapter
	s.frontBG = snap.FrontBG
	s.backBG = snap.FrontBG
	s.frontSprites = append([]spriteObj(nil), snap.FrontSprites...)
	s.backSprites = append([]spriteObj(nil), snap.FrontSprites...)
	s.overlays = append([]int(nil), snap.Overlays...)
	s.curSpeaker = snap.Speaker
	s.curBodyLines = append([]string(nil), snap.BodyLines...)
	s.msgVisible = snap.MsgVisible
	s.choices = append([]string(nil), snap.Choices...)
	s.choiceActive = snap.ChoiceActive
	s.pendingAssign = snap.PendingAssign
	s.inReplay = snap.InReplay
	s.menuActive = false
	s.staging = false
	s.cgViewerWait = false
	s.promptActive = false
	s.clearAnimations()

	// Restore audio cleanly.
	s.stopAudioAll()
	if snap.PlayingBGM {
		s.playBGM(snap.BGMID)
	}
	if snap.PlayingLoopSE {
		s.playSE(snap.LoopSEID, true)
	}

	s.dirty = true
	if s.choiceActive {
		s.step = core.StepAwaitChoice
	} else if s.msgVisible {
		s.step = core.StepAwaitInput
	} else {
		s.step = core.StepContinue
	}
	return nil
}

func (s *Session) readBitIndex() (int, byte) {
	id := s.curScriptID()
	if id < 0 {
		return -1, 0
	}
	bit := (id*1024 + (s.pc & 1023)) % (len(s.readBitmap) * 8)
	return bit >> 3, 1 << uint(bit&7)
}

func (s *Session) checkAndMarkRead() (unread bool) {
	byteIdx, bitMask := s.readBitIndex()
	if byteIdx < 0 || byteIdx >= len(s.readBitmap) {
		return true
	}
	unread = (s.readBitmap[byteIdx] & bitMask) == 0
	if unread {
		s.readBitmap[byteIdx] |= bitMask
		s.globalDirty = true
	}
	return unread
}

// Config helpers for native sall[4] (Config screen).
func (s *Session) syncConfigToVars() {
	s.vars[0x25] &^= 0x400 // clear dirty flag
}

func (s *Session) applyConfigFromVars() {
	s.globalDirty = true
	s.saveGlobalFile()
}

func (s *Session) setConfigVolume(ch int, val int) {
	if val < 0 {
		val = 0
	}
	if val > 100 {
		val = 100
	}
	vol := float64(val) / 100.0
	switch ch {
	case 0:
		s.bgmVol = vol
		s.pushAudio(core.AudioEvent{Kind: audioKindVolume, Channel: audioChBGM, Group: audioNoTarget, Volume: vol})
	case 1:
		s.seVol = vol
		s.pushAudio(core.AudioEvent{Kind: audioKindVolume, Channel: audioChSELoop, Group: audioNoTarget, Volume: vol})
	case 2:
		s.voiceVol = vol
		s.pushAudio(core.AudioEvent{Kind: audioKindVolume, Channel: audioChVoice, Group: audioNoTarget, Volume: vol})
	}
}

package advhd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"kizuna/enginego/core"
)

const (
	maxSaveSlots   = 100
	globalFlagBase = 1000
)

type savedLayer struct {
	Name         string          `json:"name"`
	Image        string          `json:"image"`
	Movie        string          `json:"movie,omitempty"`
	Visible      bool            `json:"visible"`
	X            float64         `json:"x"`
	Y            float64         `json:"y"`
	SX           float64         `json:"sx"`
	SY           float64         `json:"sy"`
	Alpha        float64         `json:"alpha"`
	Frames       []uint16        `json:"frames,omitempty"`
	FrameEnabled map[uint16]bool `json:"frame_enabled,omitempty"`
}

type savedCallFrame struct {
	Script string `json:"script"`
	PC     int    `json:"pc"`
}

type slotData struct {
	Version    int               `json:"version"`
	Title      string            `json:"title"`
	SavedAt    string            `json:"saved_at"`
	Summary    string            `json:"summary"`
	Speaker    string            `json:"speaker"`
	Text       string            `json:"text"`
	Stack      []savedCallFrame  `json:"stack"`
	Vars       map[int]float32   `json:"vars"`
	Flags      map[uint16]bool   `json:"flags"`
	Tokens     map[string]string `json:"tokens,omitempty"`
	LayerOrder []string          `json:"layer_order"`
	Layers     []savedLayer      `json:"layers"`
	BGM        string            `json:"bgm,omitempty"`
	LoopSEs    map[string]string `json:"loop_ses,omitempty"`
	BgMovie    string            `json:"bg_movie,omitempty"`
	AtChoice   bool              `json:"at_choice,omitempty"`
}

type globalSaveData struct {
	UnlockedFlags []uint16 `json:"unlocked_flags"`
}

type configSaveData struct {
	MasterVol         float64 `json:"master_vol"`
	BgmVol            float64 `json:"bgm_vol"`
	SeVol             float64 `json:"se_vol"`
	VoiceVol          float64 `json:"voice_vol"`
	MsgSpeed          float64 `json:"msg_speed"`
	MsgOpacity        float64 `json:"msg_opacity"`
	AutoSpeed         float64 `json:"auto_speed"`
	ReadMsgColor      bool    `json:"read_msg_color"`
	SkipAll           bool    `json:"skip_all"`
	CeaseSkipOnChoice bool    `json:"cease_skip_on_choice"`
	CeaseAutoOnChoice bool    `json:"cease_auto_on_choice"`
	CastoffState      int     `json:"castoff_state,omitempty"`
}

func (s *Session) loadConfig() {
	if s.dir == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(s.saveDir(), "config.json"))
	if err != nil {
		return
	}
	var cfg configSaveData
	if json.Unmarshal(raw, &cfg) != nil {
		return
	}
	s.masterVol = clamp01(cfg.MasterVol)
	s.bgmVol = clamp01(cfg.BgmVol)
	s.seVol = clamp01(cfg.SeVol)
	s.voiceVol = clamp01(cfg.VoiceVol)
	s.msgSpeed = clamp01(cfg.MsgSpeed)
	s.msgOpacity = clamp01(cfg.MsgOpacity)
	s.autoSpeed = clamp01(cfg.AutoSpeed)
	s.readMsgColor = cfg.ReadMsgColor
	s.skipAll = cfg.SkipAll
	s.ceaseSkipOnChoice = cfg.CeaseSkipOnChoice
	s.ceaseAutoOnChoice = cfg.CeaseAutoOnChoice
	if cfg.CastoffState == 0 || cfg.CastoffState == 1 || cfg.CastoffState == 2 {
		s.castoffState = cfg.CastoffState
		s.vars[200] = float32(s.castoffState)
	}
}

func (s *Session) saveConfig() {
	if s.dir == "" {
		return
	}
	if err := os.MkdirAll(s.saveDir(), 0o755); err != nil {
		return
	}
	raw, err := json.Marshal(configSaveData{
		MasterVol:         s.masterVol,
		BgmVol:            s.bgmVol,
		SeVol:             s.seVol,
		VoiceVol:          s.voiceVol,
		MsgSpeed:          s.msgSpeed,
		MsgOpacity:        s.msgOpacity,
		AutoSpeed:         s.autoSpeed,
		ReadMsgColor:      s.readMsgColor,
		SkipAll:           s.skipAll,
		CeaseSkipOnChoice: s.ceaseSkipOnChoice,
		CeaseAutoOnChoice: s.ceaseAutoOnChoice,
		CastoffState:      s.castoffState,
	})
	if err != nil {
		return
	}
	path := filepath.Join(s.saveDir(), "config.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err == nil {
		if err := os.Rename(tmp, path); err != nil {
			_ = os.WriteFile(path, raw, 0o644)
			_ = os.Remove(tmp)
		}
	}
}

func (s *Session) saveDir() string {
	return filepath.Join(s.dir, "savedata")
}

func (s *Session) slotPath(slot uint32) string {
	return filepath.Join(s.saveDir(), fmt.Sprintf("slot_%03d.json", slot))
}

func (s *Session) loadGlobalState() {
	// 1. Load original Save000 global flag bitmap if present (e.g. full-CG unlock save).
	for _, candidate := range []string{
		filepath.Join(s.saveDir(), "Save000"),
		filepath.Join(s.dir, "Save000"),
	} {
		raw, err := os.ReadFile(candidate)
		if err != nil || len(raw) == 0 {
			continue
		}
		// Count populated bits; original Save000 stores global flags starting at flag 1000.
		setCount := 0
		for byteIdx, b := range raw {
			if b == 0 {
				continue
			}
			for bit := 0; bit < 8; bit++ {
				if (b & (1 << uint(bit))) != 0 {
					setCount++
					fid := uint16(globalFlagBase + byteIdx*8 + bit)
					s.globalFlags[fid] = true
				}
			}
		}
		if setCount >= 100 {
			// Full-CG save detected: unlock all CG/Replay flags cleanly.
			s.fullUnlock = true
		}
		break
	}

	// 2. Load KizunaEngine JSON global unlocks.
	gpath := filepath.Join(s.saveDir(), "global.json")
	if raw, err := os.ReadFile(gpath); err == nil {
		var g globalSaveData
		if json.Unmarshal(raw, &g) == nil {
			for _, f := range g.UnlockedFlags {
				s.globalFlags[f] = true
			}
		}
	}
}

func (s *Session) saveGlobalState() {
	if !s.globalDirty {
		return
	}
	if err := os.MkdirAll(s.saveDir(), 0o755); err != nil {
		return
	}
	flags := make([]uint16, 0, len(s.globalFlags))
	for k, v := range s.globalFlags {
		if v {
			flags = append(flags, k)
		}
	}
	raw, err := json.Marshal(globalSaveData{UnlockedFlags: flags})
	if err != nil {
		return
	}
	gpath := filepath.Join(s.saveDir(), "global.json")
	tmp := gpath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err == nil {
		if err := os.Rename(tmp, gpath); err != nil {
			_ = os.WriteFile(gpath, raw, 0o644)
			_ = os.Remove(tmp)
		}
		s.globalDirty = false
	}
}

func (s *Session) Slots() []core.Slot {
	out := make([]core.Slot, maxSaveSlots)
	for i := 0; i < maxSaveSlots; i++ {
		idx := uint32(i)
		out[i] = core.Slot{Index: idx}
		raw, err := os.ReadFile(s.slotPath(idx))
		if err != nil {
			continue
		}
		var sd slotData
		if json.Unmarshal(raw, &sd) != nil {
			continue
		}
		out[i] = core.Slot{
			Index:   idx,
			Title:   sd.Title,
			SavedAt: sd.SavedAt,
			Summary: sd.Summary,
			Exists:  true,
		}
	}
	return out
}

func (s *Session) Save(slot uint32, title string) error {
	if len(s.stack) == 0 {
		return fmt.Errorf("advhd: no active script to save")
	}
	if err := os.MkdirAll(s.saveDir(), 0o755); err != nil {
		return err
	}
	curScript := s.stack[len(s.stack)-1].script.Name
	if strings.TrimSpace(title) == "" {
		title = strings.TrimSuffix(curScript, ".ws2")
	}
	summary := strings.ReplaceAll(s.curText, "\n", " ")
	if runes := []rune(summary); len(runes) > 36 {
		summary = string(runes[:36]) + "…"
	}
	if s.curSpeaker != "" {
		summary = "【" + s.curSpeaker + "】" + summary
	}
	if summary == "" {
		summary = title
	}

	sd := slotData{
		Version:    1,
		Title:      title,
		SavedAt:    time.Now().Format("2006-01-02 15:04:05"),
		Summary:    summary,
		Speaker:    s.curSpeaker,
		Text:       s.curText,
		Vars:       make(map[int]float32, len(s.vars)),
		Flags:      make(map[uint16]bool, len(s.flags)),
		Tokens:     make(map[string]string, len(s.tokens)),
		LayerOrder: append([]string(nil), s.layerOrder...),
		BGM:        s.bgmFile,
		LoopSEs:    make(map[string]string, len(s.loopSEs)),
		BgMovie:    s.bgMovieName,
		AtChoice:   s.step == core.StepAwaitChoice,
	}
	for i, fr := range s.stack {
		pc := fr.pc
		if sd.AtChoice && i == len(s.stack)-1 && pc > 0 && pc-1 < len(fr.script.Code) && fr.script.Code[pc-1].Op == 0x0F {
			pc--
		}
		sd.Stack = append(sd.Stack, savedCallFrame{Script: fr.script.Name, PC: pc})
	}
	for k, v := range s.vars {
		if v != 0 {
			sd.Vars[k] = v
		}
	}
	for k, v := range s.flags {
		if v {
			sd.Flags[k] = true
		}
	}
	for k, v := range s.tokens {
		sd.Tokens[k] = v
	}
	for k, v := range s.loopSEs {
		sd.LoopSEs[k] = v
	}
	for _, L := range s.layers {
		if !L.Visible && L.Image == "" && L.Movie == "" {
			continue
		}
		sl := savedLayer{
			Name:    L.Name,
			Image:   L.Image,
			Movie:   L.Movie,
			Visible: L.Visible,
			X:       L.X,
			Y:       L.Y,
			SX:      L.SX,
			SY:      L.SY,
			Alpha:   L.Alpha,
			Frames:  append([]uint16(nil), L.Frames...),
		}
		if len(L.FrameEnabled) > 0 {
			sl.FrameEnabled = make(map[uint16]bool, len(L.FrameEnabled))
			for k, v := range L.FrameEnabled {
				sl.FrameEnabled[k] = v
			}
		}
		sd.Layers = append(sd.Layers, sl)
	}

	raw, err := json.Marshal(sd)
	if err != nil {
		return err
	}
	path := s.slotPath(slot)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		if err2 := os.WriteFile(path, raw, 0o644); err2 != nil {
			return err2
		}
		_ = os.Remove(tmp)
	}
	s.saveGlobalState()
	return nil
}

func (s *Session) Load(slot uint32) (core.Step, error) {
	raw, err := os.ReadFile(s.slotPath(slot))
	if err != nil {
		return s.step, err
	}
	var sd slotData
	if err := json.Unmarshal(raw, &sd); err != nil {
		return s.step, err
	}
	s.stopAudioAll()
	s.clearAnimations()
	s.clearLayers()
	s.stack = nil
	s.choices = nil
	s.choiceHover = -1
	s.inTitle = false
	s.titleSubmenu = false
	s.inReplay = false
	s.uiMode = uiNone
	s.hideMsgBox = false
	s.bgMovieName = ""
	s.bgMoviePath = ""

	clear(s.vars)
	for k, v := range sd.Vars {
		s.vars[k] = v
	}
	clear(s.flags)
	for k, v := range sd.Flags {
		s.flags[k] = v
	}
	clear(s.tokens)
	for k, v := range sd.Tokens {
		s.tokens[k] = v
	}

	for _, sf := range sd.Stack {
		sc, err := s.getScript(sf.Script)
		if err != nil {
			return s.fault(err)
		}
		pc := sf.PC
		if pc < 0 {
			pc = 0
		}
		if pc > len(sc.Code) {
			pc = len(sc.Code)
		}
		s.stack = append(s.stack, callFrame{script: sc, pc: pc})
	}

	s.layerOrder = append([]string(nil), sd.LayerOrder...)
	for _, sl := range sd.Layers {
		L := s.ensureLayer(sl.Name)
		L.Image = sl.Image
		L.Movie = sl.Movie
		L.Visible = sl.Visible
		L.X = sl.X
		L.Y = sl.Y
		L.SX = sl.SX
		L.SY = sl.SY
		if L.SX == 0 {
			L.SX = 1
		}
		if L.SY == 0 {
			L.SY = 1
		}
		L.Alpha = sl.Alpha
		L.Frames = append([]uint16(nil), sl.Frames...)
		if len(sl.FrameEnabled) > 0 {
			L.FrameEnabled = make(map[uint16]bool, len(sl.FrameEnabled))
			for k, v := range sl.FrameEnabled {
				L.FrameEnabled[k] = v
			}
		}
	}

	if sd.BGM != "" {
		s.playBGM(sd.BGM)
	}
	for slotName, fn := range sd.LoopSEs {
		s.playSE(slotName, fn, true)
	}
	if sd.BgMovie != "" {
		if p := s.assets.resolveVideo(sd.BgMovie); p != "" {
			s.bgMovieName = sd.BgMovie
			s.bgMoviePath = p
		}
	}

	s.curSpeaker = sd.Speaker
	s.curText = sd.Text
	s.msgVisible = sd.Text != "" && !sd.AtChoice
	s.dirty = true

	if sd.AtChoice {
		s.step = core.StepContinue
		return s.stepVM(512)
	}
	s.step = core.StepAwaitInput
	return s.step, nil
}

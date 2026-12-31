package advhd

import (
	"fmt"
	"math"
	"strings"
	"time"

	"kizuna/enginego/core"
)

type callFrame struct {
	script *ws2Script
	pc     int
}

type animChannel struct {
	prop    int
	easing  int
	delta   [4]float64
	durMs   float64
	delayMs float64
	rep     int // 0 = play once, k > 0 = play k+1 times, -1 = infinite
	elapsed float64
	lastT   float64
	done    bool
}

type layerAnim struct {
	name     string
	channels []animChannel
	autoDel  bool
}

type layerState struct {
	Name         string
	Image        string
	Movie        string
	Visible      bool
	X, Y, Z      float64
	SX, SY       float64
	Rot          float64
	Alpha        float64
	RGBA         [4]float64
	Frames       []uint16
	FrameEnabled map[uint16]bool
	Drafts       map[string][]animChannel
	Anims        []layerAnim
}

type cgVariantMeta struct {
	pna    string
	frames []uint16
	movie  string
	flagID uint16
}

type cgGroupMeta struct {
	groupID  int
	name     string
	variants []cgVariantMeta
}

type replayMeta struct {
	id     int
	page   int
	slot   int
	script string
	title  string
}

func (s *Session) getScript(name string) (*ws2Script, error) {
	key := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), ".ws2"))
	if sc, ok := s.scriptCache[key]; ok {
		return sc, nil
	}
	raw, err := s.assets.readScript(name)
	if err != nil {
		return nil, err
	}
	sc, err := parseWS2Version(key, raw, s.ws2V13)
	if err != nil {
		return nil, err
	}
	s.scriptCache[key] = sc
	return sc, nil
}

func (s *Session) resolveToken(name string) string {
	if strings.HasPrefix(name, "@") {
		if v, ok := s.tokens[name]; ok {
			return v
		}
	}
	return name
}

func (s *Session) ensureLayer(name string) *layerState {
	key := strings.ToLower(s.resolveToken(name))
	if L, ok := s.layers[key]; ok {
		return L
	}
	L := &layerState{
		Name:   key,
		SX:     1,
		SY:     1,
		Alpha:  1,
		RGBA:   [4]float64{1, 1, 1, 1},
		Drafts: make(map[string][]animChannel),
	}
	s.layers[key] = L
	return L
}

func (s *Session) clearLayers() {
	clear(s.layers)
	s.bgMovieName = ""
	s.bgMoviePath = ""
	s.maskImage = ""
	s.maskPending = false
}

func (s *Session) getVar(id int) float32 {
	if v, ok := s.vars[id]; ok {
		return v
	}
	if s.getFlag(uint16(id)) {
		return 1
	}
	return 0
}

func (s *Session) getFlag(id uint16) bool {
	if v, ok := s.flags[id]; ok {
		return v
	}
	if id >= globalFlagBase {
		if s.globalFlags[id] {
			return true
		}
		if s.fullUnlock && id >= 1200 {
			return true
		}
	}
	return false
}

func (s *Session) setFlag(id uint16, val bool) {
	s.flags[id] = val
	if id >= globalFlagBase && val {
		if !s.globalFlags[id] {
			s.globalFlags[id] = true
			s.globalDirty = true
		}
	}
}

func (s *Session) jumpTo(off uint32) {
	if len(s.stack) == 0 {
		return
	}
	fr := &s.stack[len(s.stack)-1]
	fr.pc = fr.script.indexOf(off)
}

func (s *Session) switchScript(name string) error {
	sc, err := s.getScript(name)
	if err != nil {
		return err
	}
	fr := callFrame{script: sc, pc: 0}
	if len(s.stack) == 0 {
		s.stack = append(s.stack, fr)
	} else {
		s.stack[len(s.stack)-1] = fr
	}
	return nil
}

func (s *Session) stepVM(budget int) (core.Step, error) {
	if s.inTitle {
		s.step = core.StepAwaitTitle
		return s.step, nil
	}
	if s.uiMode != uiNone {
		s.step = core.StepAwaitInput
		return s.step, nil
	}
	if s.step == core.StepAwaitMovie {
		return s.step, nil
	}
	if s.step == core.StepAwaitChoice || s.step == core.StepAwaitInput {
		return s.step, nil
	}
	if s.waitTimerMs > 0 || (s.transActive && s.transBlocking) {
		s.step = core.StepWait
		return s.step, nil
	}

	if budget <= 0 {
		budget = 4096
	}
	for steps := 0; steps < budget; steps++ {
		if len(s.stack) == 0 {
			s.returnToTitle()
			return s.step, nil
		}
		fr := &s.stack[len(s.stack)-1]
		if fr.pc >= len(fr.script.Code) {
			s.stack = s.stack[:len(s.stack)-1]
			continue
		}
		ins := fr.script.Code[fr.pc]
		fr.pc++
		yield, err := s.execInstr(ins)
		if err != nil {
			return s.fault(err)
		}
		if yield {
			return s.step, nil
		}
	}
	s.step = core.StepContinue
	return s.step, nil
}

func (s *Session) execInstr(in ws2Instr) (bool, error) {
	switch in.Op {
	// ---- Control Flow ----
	case 0x01: // Condition
		cond := true
		m := in.Mode
		gid := int(int16(in.U16[0]))
		var left float32
		if (m & 0x80) != 0 {
			left = s.getVar(gid)
		} else {
			if s.getFlag(uint16(gid)) {
				left = 1
			}
		}
		right := in.F[0]
		if (m & 0x40) != 0 {
			right = s.getVar(int(right))
		}
		switch m & 0x3F {
		case 0:
			cond = left >= right
		case 1:
			cond = left <= right
		case 2:
			cond = left == right
		case 3:
			cond = left != right
		case 4:
			cond = left > right
		case 5:
			cond = left < right
		}
		if !cond {
			if in.U32[0] != 0 {
				s.jumpTo(in.U32[0])
			} else if in.U32[1] != 0 {
				s.jumpTo(in.U32[1])
			}
		}

	case 0x02, 0x06: // Jump2 / Jump
		s.jumpTo(in.U32[0])

	case 0x04: // RunFile (sub call)
		if len(s.stack) < 32 {
			if sc, err := s.getScript(in.S[0]); err == nil {
				s.stack = append(s.stack, callFrame{script: sc, pc: 0})
			}
		}

	case 0x05, 0xFF: // Return / FileEnd
		if len(s.stack) > 0 {
			s.stack = s.stack[:len(s.stack)-1]
		}

	case 0x07: // NextFile
		target := strings.ToUpper(strings.TrimSpace(in.S[0]))
		if target == "MAINMENU" || target == "TITLE" {
			s.returnToTitle()
			return true, nil
		}
		if err := s.switchScript(in.S[0]); err != nil {
			// If NMSSCN or missing bonus target, return to title cleanly.
			s.returnToTitle()
			return true, nil
		}

	case 0x08: // Exit
		if in.B[0] == 0 {
			s.returnToTitle()
			return true, nil
		}

	// ---- Variables & Flags ----
	case 0x09: // Float variable arithmetic
		mode := in.Mode & 0x7F
		id := int(int16(in.U16[0]))
		v := in.F[0]
		if (in.Mode & 0x80) != 0 {
			v = s.getVar(int(v))
		}
		cur := s.vars[id]
		switch mode {
		case 0:
			cur = v
		case 1:
			cur += v
		case 2:
			cur -= v
		case 3:
			cur *= v
		case 4:
			if v != 0 {
				cur /= v
			}
		default:
			cur = v
		}
		s.vars[id] = cur

	case 0x0B: // SetFlag
		s.setFlag(in.U16[0], in.B[0] != 0)

	case 0x0D: // Clear/Set range of float vars: u16 start, u16 count, f32 val
		start := int(in.U16[0])
		cnt := int(in.U16[1])
		for i := 0; i < cnt && i < 2048; i++ {
			s.vars[start+i] = in.F[0]
		}

	case 0x0E: // Clear/Set range of flags: u16 start, u16 count, u8 val
		start := int(in.U16[0])
		cnt := int(in.U16[1])
		val := in.B[0] != 0
		for i := 0; i < cnt && i < 4096; i++ {
			s.setFlag(uint16(start+i), val)
		}

	case 0x6E, 0x75: // Token assign/copy (@STKEYNAME <- "st03")
		s.tokens[in.S[0]] = s.resolveToken(in.S[1])

	case 0x6F: // Clear token variable
		delete(s.tokens, in.S[0])

	case 0x73: // Flag = (layer S0 currently shows graphic S1)
		key := strings.ToLower(s.resolveToken(in.S[0]))
		want := strings.ToUpper(in.S[1])
		match := false
		if L, ok := s.layers[key]; ok {
			match = strings.ToUpper(L.Image) == want
		} else {
			match = want == ""
		}
		fid := in.U16[0]
		if fid == 0 {
			fid = 5
		}
		s.setFlag(fid, match)

	case 0x5B: // CastOff clothing frame enable toggle
		L := s.ensureLayer(in.S[0])
		if L.FrameEnabled == nil {
			L.FrameEnabled = make(map[uint16]bool)
		}
		L.FrameEnabled[in.U16[0]] = in.B[0] != 0
		s.dirty = true

	// ---- Dialogue & Choices ----
	case 0x15: // SetDisplayName
		s.pendingSpeaker = cleanWS2Speaker(in.S[0])

	case 0x14: // DisplayMessage
		msg := cleanWS2Message(in.S[1])
		if msg == "" {
			s.msgVisible = false
			s.dirty = true
			return false, nil
		}
		s.curSpeaker = s.pendingSpeaker
		s.curText = msg
		s.msgVisible = true
		s.hideMsgBox = false
		s.dirty = true
		s.appendBacklog(s.curSpeaker, s.curText)
		s.step = core.StepAwaitInput
		return true, nil

	case 0x16: // Message window block open/close
		if in.B[0] == 0 {
			s.msgVisible = false
			s.dirty = true
		}

	case 0x0F: // ShowChoice
		if len(in.Choices) == 0 {
			return false, nil
		}
		s.choices = make([]ws2Choice, len(in.Choices))
		for i, c := range in.Choices {
			c.Text = cleanWS2Message(c.Text)
			s.choices[i] = c
		}
		s.choiceHover = -1
		s.msgVisible = false
		s.dirty = true
		s.step = core.StepAwaitChoice
		return true, nil

	// ---- Layers & Graphics ----
	case 0x33, 0x34: // SetBackground (PNG) / UsePnaPackage (PNA)
		L := s.ensureLayer(in.S[0])
		L.Image = strings.ToUpper(in.S[1])
		L.Movie = ""
		L.Visible = in.B[0] != 0
		L.X, L.Y, L.Z = 0, 0, 0
		L.SX, L.SY = 1, 1
		L.Rot = 0
		L.Alpha = 1
		L.RGBA = [4]float64{1, 1, 1, 1}
		L.Frames = nil
		L.FrameEnabled = nil
		L.Anims = nil
		clear(L.Drafts)
		// If this slot previously held the looping bgMovie, clear it.
		if s.bgMovieSlot == L.Name {
			s.bgMovieSlot = ""
			s.bgMovieName = ""
			s.bgMoviePath = ""
		}
		s.dirty = true

	case 0x35: // PlayMovie (binds movie to slot; playback mode decided by 0x3a)
		L := s.ensureLayer(in.S[0])
		L.Image = ""
		L.Movie = strings.ToUpper(in.S[1])
		L.Visible = in.B[0] != 0
		L.X, L.Y, L.Z = 0, 0, 0
		L.SX, L.SY = 1, 1
		L.Alpha = 1
		L.RGBA = [4]float64{1, 1, 1, 1}
		s.dirty = true

	case 0x3A: // Movie playback control: [slot, mode, wait]
		// mode == 0 -> blocking fullscreen cutscene (ED.DAT)
		// mode == 1 -> looping background dynamic CG layer (P*MEV_*.DAT)
		L := s.ensureLayer(in.S[0])
		if L.Movie != "" {
			resolved := s.assets.resolveVideo(L.Movie)
			if in.B[0] == 0 {
				// Fullscreen cutscene (ED)
				if resolved != "" && !s.skipMode {
					s.stopAudioAll()
					s.bgMovieSlot = ""
					s.bgMovieName = ""
					s.bgMoviePath = ""
					s.currentMovie = resolved
					s.movieSerial++
					s.msgVisible = false
					s.dirty = true
					s.step = core.StepAwaitMovie
					return true, nil
				}
			} else {
				// Looping background CG video layer
				if resolved != "" {
					s.bgMovieSlot = L.Name
					s.bgMovieName = L.Movie
					s.bgMoviePath = resolved
					s.dirty = true
				}
			}
		}

	case 0x37: // ClearLayer
		if in.S[0] == "*" {
			s.clearLayers()
		} else {
			key := strings.ToLower(s.resolveToken(in.S[0]))
			delete(s.layers, key)
			if s.bgMovieSlot == key {
				s.bgMovieSlot = ""
				s.bgMovieName = ""
				s.bgMoviePath = ""
			}
		}
		s.dirty = true

	case 0x39: // DisplayCharacterImage (select PNA sublayers)
		L := s.ensureLayer(in.S[0])
		if in.B[0] != 0 {
			L.Frames = append([]uint16(nil), in.Frames...)
			s.dirty = true
		}

	case 0x3F: // LAYER_ORDER
		order := make([]string, len(in.Names))
		for i, n := range in.Names {
			order[i] = strings.ToLower(n)
		}
		s.layerOrder = order
		s.dirty = true

	case 0x45: // Read layer properties into float vars
		L := s.ensureLayer(in.S[0])
		prop := int(in.U16[0])
		i0, i1, i2, i3 := int(in.F[0]), int(in.F[1]), int(in.F[2]), int(in.F[3])
		switch prop {
		case 0:
			s.vars[i0] = float32(L.X)
			s.vars[i1] = float32(L.Y)
			s.vars[i2] = float32(L.Z)
		case 1:
			s.vars[i0] = 0
			s.vars[i1] = 0
			s.vars[i2] = float32(L.Rot)
		case 2:
			s.vars[i0] = float32(L.SX)
			s.vars[i1] = float32(L.SY)
			s.vars[i2] = 0
		case 6:
			s.vars[i0] = float32(L.RGBA[0])
			s.vars[i1] = float32(L.RGBA[1])
			s.vars[i2] = float32(L.RGBA[2])
			s.vars[i3] = float32(L.RGBA[3])
		}

	case 0x46: // Set layer transform properties
		L := s.ensureLayer(in.S[0])
		prop := int(in.U16[0])
		mask := in.B[0]
		fv := [4]float64{float64(in.F[0]), float64(in.F[1]), float64(in.F[2]), float64(in.F[3])}
		for i := 0; i < 4; i++ {
			if (mask & (0x80 >> uint(i))) != 0 {
				fv[i] = float64(s.getVar(int(fv[i])))
			}
		}
		switch prop {
		case 0:
			L.X, L.Y, L.Z = fv[0], fv[1], fv[2]
		case 1:
			L.Rot = fv[2]
		case 2:
			L.SX, L.SY = fv[0], fv[1]
		case 6:
			for i := 0; i < 4; i++ {
				L.RGBA[i] = clamp01(fv[i])
			}
			L.Alpha = L.RGBA[3]
		}
		s.dirty = true

	case 0x47: // Effect1: draft keyframe channel
		L := s.ensureLayer(in.S[0])
		animName := in.S[1]
		prop := int(int16(in.U16[0]))
		easing := int(in.B[0])
		mask := in.B[1]
		fv := [6]float64{
			float64(in.F[0]), float64(in.F[1]), float64(in.F[2]),
			float64(in.F[3]), float64(in.F[4]), float64(in.F[5]),
		}
		for i := 0; i < 6; i++ {
			if (mask & (0x80 >> uint(i))) != 0 {
				fv[i] = float64(s.getVar(int(fv[i])))
			}
		}
		ch := animChannel{
			prop:    prop,
			easing:  easing,
			delta:   [4]float64{fv[0], fv[1], fv[2], fv[3]},
			durMs:   fv[4] * 1000.0,
			delayMs: fv[5] * 1000.0,
			rep:     int(int16(in.U16[1])),
		}
		L.Drafts[animName] = append(L.Drafts[animName], ch)

	case 0x48: // Effect2: start drafted animation group
		L := s.ensureLayer(in.S[0])
		animName := in.S[1]
		waitMode := in.B[0]
		autoDel := strings.EqualFold(in.S[2], "AUTOREMOVE")
		channels, ok := L.Drafts[animName]
		if ok {
			delete(L.Drafts, animName)
			// Replace existing animation with same name.
			filtered := L.Anims[:0]
			for _, a := range L.Anims {
				if a.name != animName {
					filtered = append(filtered, a)
				}
			}
			L.Anims = append(filtered, layerAnim{
				name:     animName,
				channels: channels,
				autoDel:  autoDel,
			})
			s.lastAnimTick = time.Now()
			s.dirty = true
			if (waitMode == 1 || waitMode == 2) && !s.skipMode {
				var totalMs float64
				for _, ch := range channels {
					d := ch.delayMs + ch.durMs
					if d > totalMs {
						totalMs = d
					}
				}
				if totalMs > 10 {
					s.waitTimerMs = totalMs
					s.waitSkippable = waitMode == 2
					s.step = core.StepWait
					return true, nil
				}
			}
		}

	case 0x58: // Stop named animation
		L := s.ensureLayer(in.S[0])
		animName := in.S[1]
		filtered := L.Anims[:0]
		for _, a := range L.Anims {
			if a.name != animName {
				filtered = append(filtered, a)
			}
		}
		L.Anims = filtered

	// ---- Transitions & Screen Shake ----
	case 0x64: // Capture screen before batch
		s.msgVisible = false
		if s.frontValid && !s.skipMode && s.bgMoviePath == "" {
			s.capturePrevScene()
			s.captured = true
		}
		s.dirty = true

	case 0x66: // Mask transition texture
		s.maskImage = strings.ToUpper(in.S[0])
		s.maskPending = true

	case 0x65: // Commit transition
		durMs := float64(in.F[0]) * 1000.0
		waitMode := in.B[1]
		if durMs > 16 && !s.skipMode && s.captured && s.bgMoviePath == "" {
			s.transActive = true
			s.transProg = 0
			s.transDurMs = durMs
			s.transBlocking = waitMode == 1 || waitMode == 2
			s.waitSkippable = waitMode != 1
			s.lastAnimTick = time.Now()
			if !s.maskPending {
				s.maskImage = ""
			}
			s.maskPending = false
			s.captured = false
			s.frontValid = true
			s.dirty = true
			if s.transBlocking {
				s.step = core.StepWait
				return true, nil
			}
		} else {
			s.transActive = false
			s.transBlocking = false
			s.maskPending = false
			s.maskImage = ""
			s.captured = false
			s.frontValid = true
			s.dirty = true
		}

	case 0x67: // Screen shake
		durMs := float64(in.F[0]) * 1000.0
		ampX := float64(in.F[1])
		ampY := float64(in.F[2])
		if !s.skipMode && durMs > 16 {
			s.shakeActive = true
			s.shakeElapsedMs = 0
			s.shakeDurMs = durMs
			s.shakeAmpX = math.Min(ampX, 32)
			s.shakeAmpY = math.Min(ampY, 32)
			s.lastAnimTick = time.Now()
			s.dirty = true
		}

	case 0x68: // Stop screen shake
		s.shakeActive = false
		s.dirty = true

	// ---- Timers ----
	case 0x11: // SetTimer
		s.timers[in.S[0]] = float64(in.F[0]) * 1000.0

	case 0x12: // StartTimer (wait)
		durMs := s.timers[in.S[0]]
		if durMs > 16 && !s.skipMode {
			s.waitTimerMs = durMs
			s.waitSkippable = true
			s.lastAnimTick = time.Now()
			s.step = core.StepWait
			return true, nil
		}

	// ---- Audio ----
	case 0x1E: // PlayMusic (BGM)
		s.playBGM(in.S[1])

	case 0x1F: // StopMusic
		s.stopBGM(in.S[0])

	case 0x28: // SoundEffect / Voice
		slot := strings.ToLower(in.S[0])
		file := in.S[1]
		if strings.HasPrefix(slot, "char") || strings.HasPrefix(slot, "bgv") {
			s.playVoice(file)
		} else {
			// B[1] (loop flag in 0x28 tail: 68A8551101105 -> U16[0]/B[0]/B[1])
			// In Toriko no Kizuna: SEX005.OGG / SEX007.OGG have B[1] == 1 for loop!
			loop := in.B[1] != 0
			s.playSE(slot, file, loop)
		}

	case 0x29: // StopSound
		s.stopSoundSlot(in.S[0])

	// ---- Title & System Functions ----
	case 0x1A: // OpenTitle
		s.returnToTitle()
		return true, nil

	case 0x1B: // System menu
		if s.vars[99] == 101 {
			s.openUI(uiLoad, s.inTitle)
		} else {
			s.openUI(uiConfigSound, s.inTitle)
		}
		return true, nil

	case 0x1C: // ExecuteFunction
		fn := in.S[0]
		switch fn {
		case "ArcGraphicOpenTest":
			// PatchCheck.ws2 probes whether PChip0..9 / PRio0..9 patch archives exist.
			// Return 1 in var[100] / flag[1020+idx] if the probed archive or asset exists.
			if s.assets.hasScript(fmt.Sprintf("P%d", in.U16[0])) {
				s.vars[99] = 1
				s.setFlag(uint16(1020+in.U16[0]), true)
			} else {
				s.vars[99] = 0
			}
		case "GetMsgSkip":
			if s.skipMode {
				s.vars[99] = 1
			} else {
				s.vars[99] = 0
			}
		case "openGalleryTitle", "openGallery":
			s.openUI(uiGalleryCG, true)
			return true, nil
		}
	}
	return false, nil
}

// buildCatalogs dynamically parses CG_PAGE.ws2 (or cg_page01..09.ws2) and REPLAY_EXE.ws2 at Open() time.
func (s *Session) buildCatalogs() {
	// 1. Parse CG_PAGE.ws2 (single-file) or cg_page01..09.ws2 (multi-page) for CG groups & variants.
	var cgScripts []string
	if s.assets.hasScript("CG_PAGE") {
		cgScripts = []string{"CG_PAGE"}
	} else {
		for p := 1; p <= 9; p++ {
			name := fmt.Sprintf("cg_page%02d", p)
			if s.assets.hasScript(name) {
				cgScripts = append(cgScripts, name)
			}
		}
	}

	if len(cgScripts) > 0 {
		groupMap := make(map[int]*cgGroupMeta)
		var groupOrder []int
		seqNum := 0

		for pageIdx, scName := range cgScripts {
			sc, err := s.getScript(scName)
			if err != nil {
				continue
			}
			var curGroup *cgGroupMeta
			var curFlag uint16
			var pendingFrames []uint16

			for _, ins := range sc.Code {
				switch ins.Op {
				case 0x01:
					gid := int(int16(ins.U16[0]))
					if (ins.Mode&0x80) != 0 && gid == 105 {
						grID := pageIdx*100 + int(ins.F[0])
						g, ok := groupMap[grID]
						if !ok {
							seqNum++
							g = &cgGroupMeta{groupID: grID, name: fmt.Sprintf("CG %02d", seqNum)}
							groupMap[grID] = g
							groupOrder = append(groupOrder, grID)
						}
						curGroup = g
					} else if (ins.Mode&0x80) == 0 && gid >= 1000 {
						curFlag = uint16(gid)
					}
				case 0x1C:
					switch ins.S[0] {
					case "InitPnaCgBrowser":
						if ins.U16[0] == 65535 {
							pendingFrames = nil
						} else {
							pendingFrames = append(pendingFrames, ins.U16[0])
						}
					case "openCgBrowser":
						if curGroup != nil && ins.S[1] != "" && s.assets.hasGraphic(ins.S[1]) {
							curGroup.variants = append(curGroup.variants, cgVariantMeta{
								pna:    strings.ToUpper(ins.S[1]),
								frames: append([]uint16(nil), pendingFrames...),
								flagID: curFlag,
							})
						}
						pendingFrames = nil
					case "openMoveBrowser":
						if curGroup != nil && ins.S[1] != "" && s.assets.resolveVideo(ins.S[1]) != "" {
							curGroup.variants = append(curGroup.variants, cgVariantMeta{
								movie:  strings.ToUpper(ins.S[1]),
								flagID: curFlag,
							})
						}
						pendingFrames = nil
					}
				}
			}
		}

		for _, gid := range groupOrder {
			g := groupMap[gid]
			if len(g.variants) == 0 {
				continue
			}
			s.cgMetas = append(s.cgMetas, *g)
			var variants [][]string
			for _, v := range g.variants {
				if v.pna != "" {
					variants = append(variants, []string{encodeCGKey(v.pna, v.frames)})
				}
			}
			if len(variants) > 0 {
				s.cgGroups = append(s.cgGroups, core.CgGroup{
					Name:     g.name,
					Variants: variants,
				})
			}
		}
	}

	// 2. Parse REPLAY_EXE.ws2 for scene replays (handles both flat var[110] and paged var[101]+var[110]).
	if sc, err := s.getScript("REPLAY_EXE"); err == nil {
		curPage := 0
		curSlot := 0
		assignedID := 0
		seen := make(map[int]bool)
		for _, ins := range sc.Code {
			if ins.Op == 0x01 && (ins.Mode&0x80) != 0 {
				vid := int(int16(ins.U16[0]))
				if vid == 101 {
					curPage = int(ins.F[0])
					curSlot = 0
					assignedID = 0
				} else if vid == 110 {
					curSlot = int(ins.F[0])
					assignedID = 0
				}
			} else if ins.Op == 0x09 && int(int16(ins.U16[0])) == 110 {
				assignedID = int(ins.F[0])
			} else if ins.Op == 0x07 {
				repID := assignedID
				if repID <= 0 {
					repID = curSlot
				}
				if repID <= 0 || seen[repID] {
					continue
				}
				tgt := strings.ToUpper(strings.TrimSpace(ins.S[0]))
				if tgt == "TITLE" || tgt == "MAINMENU" {
					continue
				}
				seen[repID] = true
				dispID := repID
				// P9.ws2 in Toriko no Kizuna checks var[110]==59 under flag[127], while REPLAY_EXE assigns 69.
				if tgt == "P9" && repID == 69 {
					repID = 59
				}
				s.replays = append(s.replays, replayMeta{
					id:     repID,
					page:   curPage,
					slot:   curSlot,
					script: tgt,
					title:  fmt.Sprintf("回想 %02d (%s)", dispID, tgt),
				})
			}
		}
	}
}

func encodeCGKey(pna string, frames []uint16) string {
	if len(frames) == 0 {
		return pna
	}
	var sb strings.Builder
	sb.WriteString(pna)
	sb.WriteByte('#')
	for i, f := range frames {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(fmt.Sprintf("%d", f))
	}
	return sb.String()
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

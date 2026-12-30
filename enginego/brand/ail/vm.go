package ail

import (
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strings"

	"kizuna/enginego/core"
)

type argKind uint8

const (
	argExpr argKind = iota + 1
	argVal
	argU16
	argU8
)

// cmdSigs maps every defined AIL subcommand opcode (0x00..0xF2) to its exact
// argument signature extracted from Majutai.exe's dispatch table (0x4305cc).
// Keeping the full table guarantees bytecode PC never drifts even on rarely used opcodes.
var cmdSigs = map[byte][]argKind{
	0x00: {argU16},
	0x01: {argU16},
	0x02: {argExpr},
	0x03: {},
	0x04: {},
	0x05: {},
	0x06: {},
	0x07: {},
	0x08: {argExpr, argExpr, argExpr, argExpr, argU16},
	0x09: {argExpr, argExpr, argExpr, argExpr, argU16},
	0x0a: {},
	0x0b: {},
	0x0c: {argExpr},
	0x10: {argExpr},
	0x11: {},
	0x12: {argExpr},
	0x13: {},
	0x14: {},
	0x15: {argExpr},
	0x16: {argExpr, argExpr},
	0x17: {argExpr},
	0x18: {argExpr},
	0x19: {argExpr, argExpr, argExpr},
	0x1a: {argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr},
	0x1b: {argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr},
	0x1c: {argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr},
	0x1d: {argExpr, argExpr, argExpr, argExpr, argExpr},
	0x1e: {argExpr, argExpr, argExpr},
	0x1f: {argExpr, argExpr},
	0x20: {argExpr, argExpr, argExpr, argExpr},
	0x21: {argExpr, argExpr, argExpr, argExpr},
	0x22: {argExpr, argExpr, argExpr},
	0x23: {argExpr, argExpr, argExpr, argExpr, argExpr},
	0x24: {argExpr, argExpr, argExpr, argExpr, argExpr},
	0x25: {argExpr, argExpr, argExpr, argExpr},
	0x26: {argExpr, argExpr, argExpr, argExpr, argExpr},
	0x27: {argExpr, argExpr, argExpr, argExpr, argExpr},
	0x28: {argExpr, argExpr},
	0x29: {argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr},
	0x2a: {argExpr, argExpr},
	0x2b: {argExpr},
	0x2c: {argExpr},
	0x2d: {argExpr},
	0x2e: {argExpr},
	0x2f: {},
	0x30: {argExpr, argExpr},
	0x31: {argExpr, argExpr},
	0x32: {argExpr},
	0x33: {argExpr},
	0x34: {argExpr},
	0x35: {argExpr},
	0x36: {argExpr},
	0x37: {argExpr},
	0x38: {argExpr, argExpr},
	0x39: {argExpr, argExpr},
	0x3a: {argExpr, argExpr},
	0x3b: {argExpr, argExpr},
	0x3c: {argExpr},
	0x3d: {argExpr},
	0x3e: {argExpr},
	0x3f: {argExpr},
	0x40: {argExpr, argExpr},
	0x41: {argExpr},
	0x42: {},
	0x43: {},
	0x44: {argExpr, argExpr},
	0x45: {argExpr},
	0x46: {argExpr, argExpr, argExpr},
	0x47: {argExpr},
	0x48: {argExpr, argExpr},
	0x49: {argExpr, argExpr},
	0x4a: {},
	0x4b: {},
	0x4c: {argExpr},
	0x4d: {argExpr},
	0x4e: {argExpr},
	0x4f: {argExpr},
	0x50: {argExpr, argExpr},
	0x51: {argExpr, argExpr, argExpr, argExpr, argExpr, argExpr},
	0x52: {argExpr, argExpr, argExpr},
	0x53: {argExpr, argExpr, argExpr},
	0x54: {},
	0x55: {argExpr},
	0x56: {argExpr, argExpr},
	0x57: {argExpr},
	0x58: {argExpr},
	0x59: {},
	0x5a: {argExpr},
	0x5b: {argExpr},
	0x5c: {},
	0x5d: {argExpr},
	0x5e: {argExpr},
	0x5f: {argExpr, argExpr},
	0x60: {argExpr, argExpr},
	0x61: {argExpr},
	0x62: {argExpr},
	0x63: {argExpr, argExpr},
	0x64: {argExpr, argExpr},
	0x65: {argExpr, argExpr},
	0x66: {argExpr, argExpr},
	0x67: {argExpr, argExpr, argExpr},
	0x68: {argExpr, argExpr, argExpr},
	0x69: {argExpr},
	0x6a: {argExpr},
	0x6b: {argExpr, argExpr, argExpr, argExpr},
	0x6c: {argExpr, argExpr, argExpr, argExpr, argU16},
	0x6d: {argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr},
	0x6e: {argU16, argExpr},
	0x6f: {argExpr, argExpr, argExpr, argExpr, argExpr},
	0x70: {argExpr},
	0x71: {argExpr},
	0x72: {argExpr},
	0x73: {argExpr, argExpr},
	0x74: {argExpr, argExpr, argExpr, argExpr},
	0x75: {},
	0x76: {},
	0x77: {argExpr},
	0x78: {argExpr},
	0x79: {argExpr},
	0x7a: {argExpr, argExpr},
	0x7b: {},
	0x7c: {},
	0x7e: {argExpr, argExpr, argExpr, argExpr, argU16},
	0x7f: {argExpr},
	0x80: {argExpr, argExpr},
	0x81: {argExpr, argExpr, argExpr, argExpr},
	0x82: {argExpr},
	0x83: {argExpr, argU16},
	0x84: {argExpr},
	0x85: {argExpr},
	0x86: {argExpr},
	0x87: {argExpr, argExpr, argExpr},
	0x88: {argExpr, argExpr, argExpr},
	0x89: {argExpr, argExpr},
	0x8a: {argU16},
	0x8b: {argExpr},
	0x8c: {argExpr},
	0x8d: {argExpr},
	0x8e: {argExpr},
	0x8f: {argExpr, argExpr},
	0x90: {argExpr, argExpr, argExpr, argExpr, argExpr},
	0x91: {argExpr, argExpr},
	0x92: {},
	0x93: {},
	0x94: {argExpr, argU16},
	0x95: {argExpr, argExpr},
	0x96: {argExpr},
	0x97: {argExpr, argExpr},
	0x98: {argExpr, argExpr},
	0x99: {argExpr, argExpr, argExpr},
	0x9a: {argExpr},
	0x9b: {argExpr, argExpr, argExpr, argExpr, argExpr},
	0x9c: {argExpr, argExpr, argExpr, argExpr, argExpr},
	0x9d: {argExpr, argExpr, argExpr, argExpr, argU16},
	0x9e: {argExpr},
	0x9f: {argExpr, argExpr, argExpr},
	0xa0: {argExpr, argExpr, argExpr, argExpr, argExpr, argU16},
	0xa1: {argExpr, argExpr},
	0xa2: {argExpr},
	0xa3: {},
	0xa4: {argExpr, argExpr, argExpr, argExpr, argExpr},
	0xa5: {argExpr, argExpr, argExpr, argExpr},
	0xa6: {},
	0xa7: {},
	0xa8: {},
	0xa9: {argExpr},
	0xaa: {argExpr, argExpr, argU16, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr},
	0xab: {},
	0xac: {argExpr, argExpr, argExpr, argExpr},
	0xad: {argExpr},
	0xae: {argExpr, argExpr, argExpr, argExpr, argExpr},
	0xaf: {},
	0xb0: {argExpr},
	0xb1: {},
	0xb2: {argExpr},
	0xb3: {},
	0xb4: {argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr},
	0xb5: {argExpr, argExpr, argExpr, argExpr},
	0xb6: {},
	0xb7: {argExpr, argExpr, argExpr, argExpr, argU16},
	0xb8: {argExpr, argExpr, argExpr, argExpr, argU16},
	0xb9: {argExpr},
	0xba: {},
	0xbb: {argExpr},
	0xbc: {argExpr},
	0xbd: {argExpr},
	0xbe: {argExpr},
	0xbf: {argExpr, argExpr, argExpr},
	0xc0: {argExpr, argExpr, argExpr, argExpr},
	0xc1: {argExpr, argExpr, argExpr, argExpr},
	0xc2: {},
	0xc3: {argExpr, argExpr},
	0xc4: {argExpr, argExpr},
	0xc5: {argExpr, argExpr},
	0xc6: {argExpr, argExpr},
	0xc7: {argExpr, argExpr, argExpr, argExpr},
	0xc8: {argExpr, argExpr},
	0xc9: {argExpr, argExpr, argU16, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr},
	0xca: {},
	0xcb: {},
	0xcc: {},
	0xcd: {},
	0xce: {argExpr, argExpr, argU16, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr},
	0xcf: {},
	0xd0: {argExpr, argExpr},
	0xd1: {argExpr, argExpr, argExpr, argU16, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr},
	0xd2: {},
	0xd3: {argExpr, argExpr, argU16, argExpr, argExpr, argExpr, argExpr},
	0xd4: {argExpr, argExpr},
	0xd5: {argExpr, argExpr},
	0xd6: {argExpr},
	0xd7: {argU16},
	0xd8: {},
	0xd9: {},
	0xda: {},
	0xdb: {},
	0xdc: {},
	0xdd: {argExpr, argExpr, argExpr},
	0xde: {argExpr, argExpr, argExpr, argExpr, argExpr},
	0xdf: {argExpr, argExpr, argExpr, argExpr, argExpr},
	0xe0: {argExpr, argExpr, argExpr, argExpr, argExpr},
	0xe1: {argExpr},
	0xe2: {},
	0xe3: {argExpr},
	0xe4: {argExpr},
	0xe5: {argExpr, argExpr, argExpr, argExpr},
	0xe6: {},
	0xe7: {argExpr, argExpr, argExpr, argExpr, argExpr},
	0xe8: {argExpr, argExpr, argExpr, argExpr, argExpr},
	0xe9: {},
	0xea: {},
	0xeb: {argExpr, argExpr},
	0xec: {argU16, argExpr},
	0xed: {argExpr, argExpr, argExpr, argExpr, argExpr, argExpr},
	0xee: {argExpr},
	0xef: {argExpr, argExpr, argExpr, argU16, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr},
	0xf0: {argExpr},
	0xf1: {argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr, argExpr},
	0xf2: {argExpr},
}

type scriptBin struct {
	id     int
	labels map[uint16]int
	code   []byte
	strs   []byte
}

func parseScriptBin(id int, raw []byte) (*scriptBin, error) {
	if len(raw) < 12 {
		return nil, fmt.Errorf("ail script %d too short (%d bytes)", id, len(raw))
	}
	lblBytes := int(binary.LittleEndian.Uint16(raw[4:6]))
	codeBytes := int(binary.LittleEndian.Uint16(raw[6:8]))
	if 12+lblBytes+codeBytes > len(raw) {
		return nil, fmt.Errorf("ail script %d truncated header (lbl=%d code=%d total=%d)", id, lblBytes, codeBytes, len(raw))
	}
	labels := make(map[uint16]int, lblBytes/4)
	for off := 0; off+4 <= lblBytes; off += 4 {
		lid := binary.LittleEndian.Uint16(raw[12+off : 12+off+2])
		lpc := binary.LittleEndian.Uint16(raw[12+off+2 : 12+off+4])
		labels[lid] = int(lpc)
	}
	codeStart := 12 + lblBytes
	strStart := codeStart + codeBytes
	return &scriptBin{
		id:     id,
		labels: labels,
		code:   raw[codeStart:strStart],
		strs:   raw[strStart:],
	}, nil
}

func (sc *scriptBin) getStringRaw(off uint16) []byte {
	if sc == nil || int(off) >= len(sc.strs) {
		return nil
	}
	s := sc.strs[off:]
	for i, b := range s {
		if b == 0 {
			return s[:i]
		}
	}
	return s
}

type callFrame struct {
	ScriptID int    `json:"script_id"` // -1 for local label call
	RetLabel uint16 `json:"ret_label"`
}

type pendingAssign struct {
	Active bool   `json:"active"`
	VarIdx byte   `json:"var_idx"`
	Mask   uint16 `json:"mask"`
}

func maskShift(mask uint16) uint {
	if mask == 0 {
		return 0
	}
	var s uint
	for (mask & (1 << s)) == 0 {
		s++
	}
	return s
}

func unpackBitfield(word, mask uint16) uint16 {
	if mask == 0 {
		return 0
	}
	return (word & mask) >> maskShift(mask)
}

func packBitfield(cur, mask, val uint16) uint16 {
	if mask == 0 {
		return cur
	}
	if mask != 0xFFFF && int16(val) < 0 {
		val = 0
	}
	sh := maskShift(mask)
	return (cur & ^mask) | ((val << sh) & mask)
}

func (s *Session) getVar(idx byte, mask uint16) uint16 {
	return unpackBitfield(s.vars[idx], mask)
}

func (s *Session) setVar(idx byte, mask uint16, val uint16) {
	s.vars[idx] = packBitfield(s.vars[idx], mask, val)
	if idx >= 0x64 {
		s.globalDirty = true
	}
}

func (s *Session) markScriptCleared(scriptID int) {
	if scriptID < 0x30 {
		return
	}
	rel := scriptID - 0x30
	idx := 0x40 + rel/16
	if idx < 0x64 {
		s.vars[idx] |= 1 << uint(rel&15)
	}
}

func (s *Session) markCGUnlocked(cgID int) {
	if cgID < 2000 {
		return
	}
	rel := cgID - 2000
	idx := 0x64 + rel/16
	if idx < 0xC8 {
		mask := uint16(1 << uint(rel&15))
		if (s.vars[idx] & mask) == 0 {
			s.vars[idx] |= mask
			s.globalDirty = true
		}
	}
}

func (s *Session) isCGUnlocked(cgID int) bool {
	if cgID < 2000 {
		return true
	}
	rel := cgID - 2000
	idx := 0x64 + rel/16
	if idx >= 0xC8 {
		return false
	}
	return (s.vars[idx] & (1 << uint(rel&15))) != 0
}

func (s *Session) loadScript(scriptID int) error {
	if sc, ok := s.scriptCache[scriptID]; ok {
		s.curScript = sc
		s.pc = 0
		return nil
	}
	if s.assets == nil || s.assets.sall == nil || !s.assets.sall.Has(scriptID) {
		return fmt.Errorf("ail: script %d not found", scriptID)
	}
	raw, _, err := s.assets.sall.ReadEntry(scriptID)
	if err != nil {
		return err
	}
	sc, err := parseScriptBin(scriptID, raw)
	if err != nil {
		return err
	}
	s.scriptCache[scriptID] = sc
	s.curScript = sc
	s.pc = 0
	return nil
}

func (s *Session) gotoLabel(labelID uint16) {
	if s.curScript == nil {
		return
	}
	if target, ok := s.curScript.labels[labelID]; ok {
		s.pc = target
	}
}

func (s *Session) readU8() (byte, error) {
	if s.curScript == nil || s.pc >= len(s.curScript.code) {
		return 0, fmt.Errorf("ail: unexpected EOF reading u8 at script %d pc %d", s.curScriptID(), s.pc)
	}
	b := s.curScript.code[s.pc]
	s.pc++
	return b, nil
}

func (s *Session) readU16() (uint16, error) {
	if s.curScript == nil || s.pc+2 > len(s.curScript.code) {
		return 0, fmt.Errorf("ail: unexpected EOF reading u16 at script %d pc %d", s.curScriptID(), s.pc)
	}
	v := binary.LittleEndian.Uint16(s.curScript.code[s.pc : s.pc+2])
	s.pc += 2
	return v, nil
}

func (s *Session) readVal() (uint16, error) {
	b, err := s.readU8()
	if err != nil {
		return 0, err
	}
	w, err := s.readU16()
	if err != nil {
		return 0, err
	}
	if b == 0xFF {
		return w, nil
	}
	return s.getVar(b, w), nil
}

// evalExpr executes AIL's RPN expression evaluator (0x428da0).
func (s *Session) evalExpr() (uint16, error) {
	var stack [32]int32
	sp := 0
	for {
		tag, err := s.readU8()
		if err != nil {
			return 0, err
		}
		if tag == 0x00 {
			v, err := s.readVal()
			if err != nil {
				return 0, err
			}
			if sp < len(stack) {
				stack[sp] = int32(v)
				sp++
			}
			continue
		}
		if tag == 0xFF {
			if sp == 0 {
				return 0, nil
			}
			return uint16(stack[0]), nil
		}
		op, err := s.readU8()
		if err != nil {
			return 0, err
		}
		if op == 10 { // logical NOT
			if sp > 0 {
				if stack[sp-1] == 0 {
					stack[sp-1] = 1
				} else {
					stack[sp-1] = 0
				}
			}
			continue
		}
		if sp < 2 {
			continue
		}
		b := stack[sp-1]
		a := stack[sp-2]
		sp--
		var res int32
		switch op {
		case 0:
			if a > b {
				res = 1
			}
		case 1:
			if a <= b {
				res = 1
			}
		case 2:
			if a != b {
				res = 1
			}
		case 3:
			if a == b {
				res = 1
			}
		case 4:
			if a >= b {
				res = 1
			}
		case 5:
			if a < b {
				res = 1
			}
		case 11:
			if a != 0 && b != 0 {
				res = 1
			}
		case 12:
			if a != 0 || b != 0 {
				res = 1
			}
		case 20:
			res = a + b
		case 21:
			res = a - b
		case 22:
			res = a * b
		case 23:
			if b != 0 {
				res = a / b
			}
		case 24:
			if b != 0 {
				res = a % b
			}
		}
		stack[sp-1] = res
	}
}

func (s *Session) curScriptID() int {
	if s.curScript == nil {
		return -1
	}
	return s.curScript.id
}

func (s *Session) decodeScriptString(off uint16) string {
	if s.curScript == nil {
		return ""
	}
	raw := s.curScript.getStringRaw(off)
	if len(raw) == 0 {
		return ""
	}
	return s.decoder.Decode(raw)
}

func (s *Session) finishPendingAssign(val uint16) {
	if s.pendingAssign.Active {
		s.setVar(s.pendingAssign.VarIdx, s.pendingAssign.Mask, val)
		s.pendingAssign.Active = false
	}
}

func (s *Session) stepVM(budget uint32) (core.Step, error) {
	if budget == 0 {
		budget = 4096
	}
	// If waiting for animation/timer, tick first.
	if s.tickAnimations() {
		s.step = core.StepWait
		return s.step, nil
	}
	if s.step == core.StepAwaitInput ||
		s.step == core.StepAwaitChoice ||
		s.step == core.StepAwaitTitle ||
		s.step == core.StepAwaitSelect ||
		s.step == core.StepAwaitMovie ||
		s.step == core.StepAwaitName {
		return s.step, nil
	}

	for ops := uint32(0); ops < budget; ops++ {
		if s.curScript == nil {
			s.step = core.StepFinished
			return s.step, nil
		}
		code := s.curScript.code
		if s.pc >= len(code) {
			s.onScriptEnd()
			if s.step != core.StepContinue {
				return s.step, nil
			}
			continue
		}
		// Handle 4-byte trailing zero padding at end of script code section.
		if len(code)-s.pc <= 3 {
			allZero := true
			for i := s.pc; i < len(code); i++ {
				if code[i] != 0 {
					allZero = false
					break
				}
			}
			if allZero {
				s.onScriptEnd()
				if s.step != core.StepContinue {
					return s.step, nil
				}
				continue
			}
		}

		op, err := s.readU8()
		if err != nil {
			s.lastErr = err.Error()
			s.step = core.StepFaulted
			return s.step, err
		}

		switch op {
		case 0x00: // CallFunc()
			paused, err := s.execSubcommand(false, 0, 0)
			if err != nil {
				s.lastErr = err.Error()
				s.step = core.StepFaulted
				return s.step, err
			}
			if paused {
				return s.step, nil
			}

		case 0x04: // Var = Expr
			vIdx, err := s.readU8()
			if err != nil {
				return s.fault(err)
			}
			mask, err := s.readU16()
			if err != nil {
				return s.fault(err)
			}
			val, err := s.evalExpr()
			if err != nil {
				return s.fault(err)
			}
			s.setVar(vIdx, mask, val)

		case 0x05: // Var = CallFunc()
			vIdx, err := s.readU8()
			if err != nil {
				return s.fault(err)
			}
			mask, err := s.readU16()
			if err != nil {
				return s.fault(err)
			}
			paused, err := s.execSubcommand(true, vIdx, mask)
			if err != nil {
				return s.fault(err)
			}
			if paused {
				return s.step, nil
			}

		case 0x08: // Unconditional jump
			target, err := s.readU16()
			if err != nil {
				return s.fault(err)
			}
			s.pc = int(target)

		case 0x09: // Switch
			vIdx, err := s.readU8()
			if err != nil {
				return s.fault(err)
			}
			mask, err := s.readU16()
			if err != nil {
				return s.fault(err)
			}
			defPC, err := s.readU16()
			if err != nil {
				return s.fault(err)
			}
			cnt, err := s.readU8()
			if err != nil {
				return s.fault(err)
			}
			curVal := s.getVar(vIdx, mask)
			chosen := int(defPC)
			matched := false
			for i := 0; i < int(cnt); i++ {
				cv, err := s.readU8()
				if err != nil {
					return s.fault(err)
				}
				cpc, err := s.readU16()
				if err != nil {
					return s.fault(err)
				}
				if !matched && (uint16(cv) == curVal || (cv == 0xFF && curVal == 255)) {
					chosen = int(cpc)
					matched = true
				}
			}
			s.pc = chosen

		case 0x0a: // Jump script
			sid, err := s.evalExpr()
			if err != nil {
				return s.fault(err)
			}
			s.markScriptCleared(s.curScriptID())
			if err := s.loadScript(int(sid)); err != nil {
				return s.fault(err)
			}

		case 0x0b: // Call label
			lbl, err := s.evalExpr()
			if err != nil {
				return s.fault(err)
			}
			retLbl, err := s.evalExpr()
			if err != nil {
				return s.fault(err)
			}
			s.callStack = append(s.callStack, callFrame{ScriptID: -1, RetLabel: retLbl})
			s.gotoLabel(lbl)

		case 0x0c: // Goto label
			lbl, err := s.evalExpr()
			if err != nil {
				return s.fault(err)
			}
			s.gotoLabel(lbl)

		case 0x0d: // Return
			if len(s.callStack) > 0 {
				top := s.callStack[len(s.callStack)-1]
				s.callStack = s.callStack[:len(s.callStack)-1]
				if top.ScriptID >= 0 {
					if err := s.loadScript(top.ScriptID); err != nil {
						return s.fault(err)
					}
				}
				s.gotoLabel(top.RetLabel)
			} else {
				s.onScriptEnd()
				if s.step != core.StepContinue {
					return s.step, nil
				}
			}

		case 0x10: // Call script
			sid, err := s.evalExpr()
			if err != nil {
				return s.fault(err)
			}
			lbl, err := s.evalExpr()
			if err != nil {
				return s.fault(err)
			}
			retLbl, err := s.evalExpr()
			if err != nil {
				return s.fault(err)
			}
			s.callStack = append(s.callStack, callFrame{ScriptID: s.curScriptID(), RetLabel: retLbl})
			if err := s.loadScript(int(sid)); err != nil {
				return s.fault(err)
			}
			s.gotoLabel(lbl)

		case 0x11: // End script
			s.onScriptEnd()
			if s.step != core.StepContinue {
				return s.step, nil
			}

		case 0x12: // Jump if zero
			cond, err := s.evalExpr()
			if err != nil {
				return s.fault(err)
			}
			falsePC, err := s.readU16()
			if err != nil {
				return s.fault(err)
			}
			if cond == 0 {
				s.pc = int(falsePC)
			}

		default:
			return s.fault(fmt.Errorf("ail: unknown top opcode 0x%02x at script %d pc %d", op, s.curScriptID(), s.pc-1))
		}
	}
	s.step = core.StepContinue
	return s.step, nil
}

func (s *Session) fault(err error) (core.Step, error) {
	s.lastErr = err.Error()
	s.step = core.StepFaulted
	return s.step, err
}

func (s *Session) onScriptEnd() {
	s.markScriptCleared(s.curScriptID())
	if s.inReplay {
		s.inReplay = false
		s.vars[0xF7] &= ^uint16(0x80)
		s.callStack = nil
		_ = s.loadScript(8) // return to Scene Replay menu
		s.step = core.StepContinue
		return
	}
	if len(s.callStack) > 0 {
		top := s.callStack[len(s.callStack)-1]
		s.callStack = s.callStack[:len(s.callStack)-1]
		if top.ScriptID >= 0 {
			_ = s.loadScript(top.ScriptID)
		}
		s.gotoLabel(top.RetLabel)
		s.step = core.StepContinue
		return
	}
	// Return to Title screen (script 0).
	s.callStack = nil
	_ = s.loadScript(0)
	s.step = core.StepContinue
}

func (s *Session) execSubcommand(assign bool, vIdx byte, mask uint16) (bool, error) {
	cmd, err := s.readU8()
	if err != nil {
		return false, err
	}
	sig, ok := cmdSigs[cmd]
	if !ok {
		return false, fmt.Errorf("ail: unknown subcommand 0x%02x at script %d pc %d", cmd, s.curScriptID(), s.pc-1)
	}
	var args [16]uint16
	for i, ak := range sig {
		var v uint16
		switch ak {
		case argExpr:
			v, err = s.evalExpr()
		case argVal:
			v, err = s.readVal()
		case argU16:
			v, err = s.readU16()
		case argU8:
			var b byte
			b, err = s.readU8()
			v = uint16(b)
		}
		if err != nil {
			return false, err
		}
		args[i] = v
	}

	retVal := uint16(0)
	paused := false

	switch cmd {
	// --- Text & Dialogue ---
	case 0x00: // Append text / choice line
		txt := s.decodeScriptString(args[0])
		if s.pendingChoicesMode || len(s.pendingLines) > 0 {
			s.pendingLines = append(s.pendingLines, txt)
		} else {
			s.pendingLines = append(s.pendingLines, txt)
		}

	case 0x01: // Start new text block
		txt := s.decodeScriptString(args[0])
		s.pendingLines = s.pendingLines[:0]
		s.pendingLines = append(s.pendingLines, txt)
		s.pendingChoicesMode = false

	case 0x02: // Set text box / mode flag
		s.textBoxMode = int(args[0])
		if args[0] != 0 {
			s.msgVisible = false
		}
		s.dirty = true

	case 0x04, 0xd6: // Show dialogue (0xd6 = with screen shake)
		s.presentDialogue(cmd == 0xd6, int(args[0]))
		s.step = core.StepAwaitInput
		paused = true

	case 0xd7: // Set/append extra text string
		txt := s.decodeScriptString(args[0])
		s.pendingLines = append(s.pendingLines, txt)

	case 0x6e: // Set chapter title
		s.chapterTitle = s.decodeScriptString(args[0])

	case 0x08, 0x09: // Choice menu
		cnt := int(args[0])
		if cnt <= 0 || cnt > len(s.pendingLines) {
			cnt = len(s.pendingLines)
		}
		s.choices = s.choices[:0]
		for i := 0; i < cnt; i++ {
			s.choices = append(s.choices, s.pendingLines[i])
		}
		s.pendingLines = s.pendingLines[:0]
		s.choiceHover = 0
		s.choiceActive = true
		s.msgVisible = false
		s.menuActive = false
		s.dirty = true
		if assign {
			s.pendingAssign = pendingAssign{Active: true, VarIdx: vIdx, Mask: mask}
		}
		s.step = core.StepAwaitChoice
		paused = true

	case 0x0b: // CG viewer wait-for-click
		s.cgViewerWait = true
		s.msgVisible = false
		s.dirty = true
		s.step = core.StepAwaitInput
		paused = true

	// --- Interactive Native Menus (Title, Omake, Save, Load, Config, CG, Replay, Music) ---
	case 0xac: // Setup menu BG + button sheet
		s.menuBGID = int(args[0])
		s.menuSheetID = int(args[1])
		s.clearButtons()
		s.setBackBG(s.menuBGID)
		if !s.staging {
			s.commitStage(0)
		}
		s.dirty = true

	case 0xae: // Set button sheet column indices (1-based)
		s.btnCols = buttonCols{
			Normal:   int(args[0]),
			Hover:    int(args[1]),
			Disabled: int(args[2]),
			Selected: int(args[3]),
			DrawMode: int(args[4]),
		}

	case 0x6f: // Set button hit rect
		idx := int(args[0])
		if idx >= 0 && idx < maxButtons {
			b := &s.buttons[idx]
			b.HitX = int(int16(args[1]))
			b.HitY = int(int16(args[2]))
			b.HitW = int(args[3])
			b.HitH = int(args[4])
		}

	case 0xaa: // Register normal button
		idx := int(args[0])
		if idx >= 0 && idx < maxButtons {
			b := &s.buttons[idx]
			b.Active = true
			b.Kind = btnNormal
			b.Enabled = args[1] != 0
			b.Tip = s.formatTip(s.decodeScriptString(args[2]))
			b.DstX = int(int16(args[3]))
			b.DstY = int(int16(args[4]))
			b.SrcX = int(args[5])
			b.SrcY = int(args[6])
			b.W = int(args[7])
			b.H = int(args[8])
			b.Selected = false
			if b.HitW == 0 && b.HitH == 0 && b.W > 0 && b.H > 0 {
				b.HitX, b.HitY, b.HitW, b.HitH = b.DstX, b.DstY, b.W, b.H
			}
			s.dirty = true
		}

	case 0xef: // Register toggle/radio button with explicit active state
		idx := int(args[0])
		if idx >= 0 && idx < maxButtons {
			b := &s.buttons[idx]
			b.Active = true
			b.Kind = btnToggle
			b.Enabled = args[1] != 0
			b.Selected = args[2] != 0
			b.Tip = s.formatTip(s.decodeScriptString(args[3]))
			b.DstX = int(int16(args[4]))
			b.DstY = int(int16(args[5]))
			b.SrcX = int(args[6])
			b.SrcY = int(args[7])
			b.W = int(args[8])
			b.H = int(args[9])
			if b.HitW == 0 && b.HitH == 0 && b.W > 0 && b.H > 0 {
				b.HitX, b.HitY, b.HitW, b.HitH = b.DstX, b.DstY, b.W, b.H
			}
			s.dirty = true
		}

	case 0xc9: // Register checkbox/toggle button
		idx := int(args[0])
		if idx >= 0 && idx < maxButtons {
			b := &s.buttons[idx]
			b.Active = true
			b.Kind = btnNormal
			b.Enabled = args[1] != 0
			b.Tip = s.formatTip(s.decodeScriptString(args[2]))
			b.DstX = int(int16(args[3]))
			b.DstY = int(int16(args[4]))
			b.SrcX = int(args[5])
			b.SrcY = int(args[6])
			b.W = int(args[7])
			b.H = int(args[8])
			if b.HitW == 0 && b.HitH == 0 && b.W > 0 && b.H > 0 {
				b.HitX, b.HitY, b.HitW, b.HitH = b.DstX, b.DstY, b.W, b.H
			}
			s.dirty = true
		}

	case 0xd3: // Register save-slot label / text overlay button
		idx := int(args[0])
		if idx >= 0 && idx < maxButtons {
			b := &s.buttons[idx]
			b.Active = true
			b.Kind = btnLabel
			b.Enabled = args[1] != 0
			b.Tip = s.formatTip(s.decodeScriptString(args[2]))
			b.DstX = int(int16(args[3]))
			b.DstY = int(int16(args[4]))
			b.LabelParam = int(args[6])
			s.dirty = true
		}

	case 0x6c: // Wait for menu button click
		s.menuCount = int(args[0])
		s.menuAllowCancel = args[2] != 0
		s.menuHeaderTip = s.formatTip(s.decodeScriptString(args[4]))
		s.menuActive = true
		s.msgVisible = false
		s.choiceActive = false
		s.menuHover = -1
		if !s.staging {
			s.frontBG = s.backBG
		}
		s.dirty = true
		if assign {
			s.pendingAssign = pendingAssign{Active: true, VarIdx: vIdx, Mask: mask}
		}
		if s.curScriptID() == 0 {
			s.refreshContinueFlag()
			s.step = core.StepAwaitTitle
		} else {
			s.step = core.StepAwaitSelect
		}
		paused = true

	// --- Graphics, Sprites, Overlays, Transitions, Shake ---
	case 0x76: // Begin staging batch
		s.staging = true

	case 0x15, 0x17, 0x18: // Load CG/BG Gall[id]
		cgID := int(args[0])
		s.markCGUnlocked(cgID)
		s.setBackBG(cgID)
		s.clearBackSprites()
		if !s.staging {
			s.commitStage(0)
		}
		s.dirty = true

	case 0x30: // Fill BG solid color (0=black, 1=white)
		s.backBG = bgSpec{Solid: true, ColorIdx: int(args[0])}
		s.clearBackSprites()
		if !s.staging {
			s.commitStage(0)
		}
		s.dirty = true

	case 0x1e: // Draw character sprite at posID on layer
		pallID := int(args[0])
		posID := int(args[1])
		layer := int(args[2])
		s.setBackSprite(layer, pallID, posID)
		if !s.staging {
			s.commitStage(0)
		}
		s.dirty = true

	case 0x1f: // Swap character sprite expression keeping position
		pallID := int(args[0])
		layer := int(args[1])
		s.swapBackSprite(layer, pallID)
		if !s.staging {
			s.commitStage(0)
		}
		s.dirty = true

	case 0x28: // Remove sprite on layer
		layer := int(args[0])
		s.removeBackSprite(layer)
		if !s.staging {
			s.commitStage(0)
		}
		s.dirty = true

	case 0xde: // Slide sprite from posA to posB
		pallID := int(args[0])
		fromPos := int(args[1])
		layer := int(args[2])
		toPos := int(args[3])
		speed := int(args[4])
		s.startSpriteSlide(layer, pallID, fromPos, toPos, speed)
		if s.animating() {
			s.step = core.StepWait
			paused = true
		}

	case 0xe0: // Sprite move
		pallID := int(args[0])
		toPos := int(args[1])
		layer := int(args[2])
		s.setBackSprite(layer, pallID, toPos)
		if !s.staging {
			s.commitStage(0)
		}
		s.dirty = true

	case 0xee: // Add lighting/effect overlay Pall[id]
		pallID := int(args[0])
		s.addOverlay(pallID)
		s.dirty = true

	case 0xf0: // Remove overlay
		s.removeOverlay(int(args[0]))
		s.dirty = true

	case 0xb3: // Clear all overlays
		s.overlays = s.overlays[:0]
		s.dirty = true

	case 0x35: // Hide message window
		s.msgVisible = false
		s.dirty = true

	case 0x33: // Set fade color (0=black, 1=white, 2=direct)
		s.fadeColor = int(args[0])

	case 0x77, 0x78, 0x32, 0x34: // Commit staged scene with transition
		s.staging = false
		durMs := transitionDurationMs(cmd, int(args[0]))
		s.commitStage(durMs)
		if s.animating() {
			s.step = core.StepWait
			paused = true
		}

	case 0x38, 0x3a, 0x3e, 0x40, 0x41, 0x42, 0x66, 0x6d, 0x95, 0x96, 0xc1, 0xc4, 0xc6, 0xeb:
		// Wipe/dissolve/scroll transition commits
		s.staging = false
		s.commitStage(220)
		if s.animating() {
			s.step = core.StepWait
			paused = true
		}

	case 0xa1: // Screen shake
		s.startShake(int(args[0]), int(args[1]), 280)
		s.step = core.StepWait
		paused = true

	case 0xe2: // Screen flash
		s.startFlash(220)
		s.step = core.StepWait
		paused = true

	// --- Waits ---
	case 0x10, 0xb2: // Timed wait
		dur := float64(args[0]) * 60.0
		if dur > 2500 {
			dur = 2500
		}
		if dur > 0 && !s.skipMode {
			s.waitTimerMs = dur
			s.step = core.StepWait
			paused = true
		}

	case 0x13: // Wait for voice/SE completion (non-blocking in mobile VN)

	// --- Audio ---
	case 0x44: // Play BGM (bgmID -> M{id+1:02d}.mp3)
		s.playBGM(int(args[0]))

	case 0x45: // Stop BGM
		s.stopBGM()

	case 0x46: // Play SE (seID, param, mode: 2=loop, 1=oneshot)
		s.playSE(int(args[0]), int(args[2]) == 2)

	case 0x47: // Stop SE
		s.stopSE()

	case 0x48: // Queue character voice (arg0=voiceID, arg1=charGroup)
		s.queuedVoiceID = int(args[0])

	case 0xc2: // Stop voice / audio sync
		s.stopVoice()

	case 0xe4: // Music room preview play
		s.playBGM(int(args[0]))

	// --- Movie ---
	case 0x8a: // Play movie (e.g. "intro1")
		name := strings.TrimSpace(s.decodeScriptString(args[0]))
		if s.startMovie(name) {
			s.step = core.StepAwaitMovie
			paused = true
		}

	// --- Save / Load / Config / System ---
	case 0xc8: // Populate vars[0x25] slot-exists bitmask for save page
		s.savePage = int(args[0])
		s.vars[0x25] = s.slotExistsBitmask(s.savePage)

	case 0xd4: // Load native save slot (page, idxInPage)
		slotIdx := uint32(int(args[0])*10 + int(args[1]))
		if err := s.loadSlotInternal(slotIdx); err == nil {
			paused = true
			return true, nil
		}

	case 0xd5: // Save native save slot (page, idxInPage)
		slotIdx := uint32(int(args[0])*10 + int(args[1]))
		_ = s.saveSlotInternal(slotIdx, "")
		s.refreshContinueFlag()

	case 0xcf: // Reset read-text flags
		for i := range s.readBitmap {
			s.readBitmap[i] = 0
		}
		s.globalDirty = true
		s.saveGlobalFile()

	case 0xca: // Load config snapshot into vars (Config screen init)
		s.syncConfigToVars()

	case 0xcb: // Apply config from vars
		s.applyConfigFromVars()

	case 0xd0: // Set volume slider (channel, value 0..100)
		s.setConfigVolume(int(args[0]), int(args[1]))

	case 0xec: // Confirm/info dialog (str, hasCancel)
		msg := s.decodeScriptString(args[0])
		hasCancel := args[1] != 0
		if hasCancel {
			s.promptText = msg
			s.promptActive = true
			if assign {
				s.pendingAssign = pendingAssign{Active: true, VarIdx: vIdx, Mask: mask}
			}
			s.step = core.StepAwaitName
			paused = true
		} else {
			retVal = 0 // OK
		}

	case 0xa8: // Exit game
		s.stopAudioAll()
		s.hostReq = "exit"
		s.hostReqSerial++
		s.step = core.StepAwaitTitle
		paused = true

	case 0xd8, 0xb1, 0x7a, 0x82, 0x86, 0x87, 0xa6, 0xa9, 0xab, 0xad, 0xbb, 0xcc, 0xcd, 0xdb, 0xe9, 0xea, 0x58, 0x59, 0x5b:
		// Engine mode / window / cursor / system flags — keep vars consistent
		if cmd == 0xb1 {
			s.refreshContinueFlag()
		}
	}

	if assign && !paused {
		s.setVar(vIdx, mask, retVal)
	}
	return paused, nil
}

func transitionDurationMs(cmd byte, speed int) float64 {
	if speed <= 0 {
		return 0
	}
	ms := float64(speed) * 140.0
	if cmd == 0x77 || cmd == 0x78 {
		ms = float64(speed) * 160.0
	}
	if ms > 900 {
		ms = 900
	}
	return ms
}

func (s *Session) formatTip(tip string) string {
	if !strings.ContainsRune(tip, '%') {
		return tip
	}
	// %I = vars[0x08], %F = unlocked CG count, %G = total CG count
	if strings.Contains(tip, "%I") {
		tip = strings.ReplaceAll(tip, "%I", fmt.Sprintf("%d", s.vars[0x08]))
	}
	if strings.Contains(tip, "%F") || strings.Contains(tip, "%G") {
		unlocked, total := s.countCGProgress()
		tip = strings.ReplaceAll(tip, "%F", fmt.Sprintf("%d", unlocked))
		tip = strings.ReplaceAll(tip, "%G", fmt.Sprintf("%d", total))
	}
	return tip
}

func (s *Session) countCGProgress() (unlocked int, total int) {
	seen := make(map[int]bool)
	for _, g := range s.cgGroups {
		for _, v := range g.Variants {
			for _, name := range v {
				id := parseGallName(name)
				if id >= 2000 && !seen[id] {
					seen[id] = true
					total++
					if s.isCGUnlocked(id) {
						unlocked++
					}
				}
			}
		}
	}
	if total == 0 && s.assets != nil && s.assets.gall[2] != nil {
		total = s.assets.gall[2].Count()
		for i := 0; i < total; i++ {
			if s.isCGUnlocked(2000 + i) {
				unlocked++
			}
		}
	}
	return unlocked, total
}

type replayEntry struct {
	ID       uint32
	Title    string
	ScriptID int
	VarIdx   byte
	VarMask  uint16
}

// buildCatalogs parses sall[5] (CG Gallery) and sall[8] (Scene Replay) directly
// from the game's original bytecode so KizunaEngine's native Gallery & Replay
// drawers stay 100% faithful with zero hardcoded tables.
func (s *Session) buildCatalogs() {
	s.cgGroups = s.extractCGGroupsFromScript5()
	s.replays = s.extractReplaysFromScript8()
}

func (s *Session) extractCGGroupsFromScript5() []core.CgGroup {
	if s.assets == nil || s.assets.sall == nil || !s.assets.sall.Has(5) {
		return s.fallbackCGGroups()
	}
	raw, _, err := s.assets.sall.ReadEntry(5)
	if err != nil {
		return s.fallbackCGGroups()
	}
	sc, err := parseScriptBin(5, raw)
	if err != nil {
		return s.fallbackCGGroups()
	}
	// Walk bytecode collecting contiguous CMD_17(cgID) runs separated by CMD_6c or JMP.
	var groups [][]int
	var cur []int
	flush := func() {
		if len(cur) > 0 {
			cp := make([]int, len(cur))
			copy(cp, cur)
			groups = append(groups, cp)
			cur = cur[:0]
		}
	}
	code := sc.code
	pc := 0
	for pc < len(code) {
		if len(code)-pc <= 3 {
			allZ := true
			for i := pc; i < len(code); i++ {
				if code[i] != 0 {
					allZ = false
					break
				}
			}
			if allZ {
				break
			}
		}
		op := code[pc]
		pc++
		switch op {
		case 0x00, 0x05:
			if op == 0x05 {
				pc += 3
			}
			if pc >= len(code) {
				break
			}
			cmd := code[pc]
			pc++
			sig := cmdSigs[cmd]
			var firstConst int = -1
			for i, ak := range sig {
				switch ak {
				case argExpr:
					val, isConst, npc := peekConstExpr(code, pc)
					pc = npc
					if i == 0 && isConst {
						firstConst = int(val)
					}
				case argVal:
					pc += 3
				case argU16:
					pc += 2
				case argU8:
					pc++
				}
			}
			if (cmd == 0x15 || cmd == 0x17 || cmd == 0x18) && firstConst >= 2000 {
				cur = append(cur, firstConst)
			} else if cmd == 0x6c || cmd == 0xac {
				flush()
			}
		case 0x04:
			pc += 3
			_, _, pc = peekConstExpr(code, pc)
		case 0x08:
			pc += 2
			flush()
		case 0x09:
			pc += 5
			if pc < len(code) {
				n := int(code[pc])
				pc += 1 + n*3
			}
			flush()
		case 0x0a, 0x0c:
			_, _, pc = peekConstExpr(code, pc)
			flush()
		case 0x0b:
			_, _, pc = peekConstExpr(code, pc)
			_, _, pc = peekConstExpr(code, pc)
		case 0x0d, 0x11:
			flush()
		case 0x10:
			_, _, pc = peekConstExpr(code, pc)
			_, _, pc = peekConstExpr(code, pc)
			_, _, pc = peekConstExpr(code, pc)
		case 0x12:
			_, _, pc = peekConstExpr(code, pc)
			pc += 2
		default:
			pc = len(code)
		}
	}
	flush()

	if len(groups) == 0 {
		return s.fallbackCGGroups()
	}
	out := make([]core.CgGroup, 0, len(groups))
	for i, grp := range groups {
		variants := make([][]string, 0, len(grp))
		seen := make(map[int]bool)
		for _, id := range grp {
			if seen[id] {
				continue
			}
			seen[id] = true
			variants = append(variants, []string{formatGallName(id)})
		}
		if len(variants) == 0 {
			continue
		}
		out = append(out, core.CgGroup{
			Name:     fmt.Sprintf("CG %02d", i+1),
			Variants: variants,
		})
	}
	return out
}

func (s *Session) fallbackCGGroups() []core.CgGroup {
	if s.assets == nil || s.assets.gall[2] == nil {
		return nil
	}
	cnt := s.assets.gall[2].Count()
	var out []core.CgGroup
	for i := 0; i < cnt; i++ {
		if !s.assets.gall[2].Has(i) {
			continue
		}
		id := 2000 + i
		out = append(out, core.CgGroup{
			Name:     fmt.Sprintf("CG %03d", i+1),
			Variants: [][]string{{formatGallName(id)}},
		})
	}
	return out
}

func (s *Session) extractReplaysFromScript8() []replayEntry {
	if s.assets == nil || s.assets.sall == nil || !s.assets.sall.Has(8) {
		return nil
	}
	raw, _, err := s.assets.sall.ReadEntry(8)
	if err != nil {
		return nil
	}
	sc, err := parseScriptBin(8, raw)
	if err != nil {
		return nil
	}
	type btnMeta struct {
		title   string
		varIdx  byte
		varMask uint16
	}
	// Each page in sall[8] defines buttons 0..11 via JZ v[idx]&mask -> CMD_aa(btnIdx, 1, title)
	// followed by SWITCH with JUMP_SCRIPT(scriptID).
	var entries []replayEntry
	pageBtns := make(map[int]btnMeta)
	var lastCondIdx byte
	var lastCondMask uint16
	var switchTargets map[int]int // caseVal -> pc
	pcToScript := make(map[int]int)
	var switchList []struct {
		btns    map[int]btnMeta
		targets map[int]int
	}

	code := sc.code
	pc := 0
	for pc < len(code) {
		if len(code)-pc <= 3 {
			allZ := true
			for i := pc; i < len(code); i++ {
				if code[i] != 0 {
					allZ = false
					break
				}
			}
			if allZ {
				break
			}
		}
		curPC := pc
		op := code[pc]
		pc++
		switch op {
		case 0x00, 0x05:
			if op == 0x05 {
				pc += 3
			}
			if pc >= len(code) {
				break
			}
			cmd := code[pc]
			pc++
			sig := cmdSigs[cmd]
			var argVals [12]uint16
			for i, ak := range sig {
				switch ak {
				case argExpr:
					val, _, npc := peekConstExpr(code, pc)
					pc = npc
					if i < len(argVals) {
						argVals[i] = val
					}
				case argVal:
					pc += 3
				case argU16:
					if pc+2 <= len(code) {
						v := binary.LittleEndian.Uint16(code[pc : pc+2])
						if i < len(argVals) {
							argVals[i] = v
						}
					}
					pc += 2
				case argU8:
					if pc < len(code) && i < len(argVals) {
						argVals[i] = uint16(code[pc])
					}
					pc++
				}
			}
			if cmd == 0xac {
				pageBtns = make(map[int]btnMeta)
			} else if cmd == 0xaa && argVals[1] == 1 {
				btnIdx := int(argVals[0])
				title := s.decoder.Decode(sc.getStringRaw(argVals[2]))
				if btnIdx < 12 && title != "" {
					pageBtns[btnIdx] = btnMeta{title: title, varIdx: lastCondIdx, varMask: lastCondMask}
				}
			}
		case 0x04:
			pc += 3
			_, _, pc = peekConstExpr(code, pc)
		case 0x08:
			pc += 2
		case 0x09:
			pc += 5
			if pc < len(code) {
				n := int(code[pc])
				pc++
				switchTargets = make(map[int]int)
				for i := 0; i < n && pc+3 <= len(code); i++ {
					cv := int(code[pc])
					cpc := int(binary.LittleEndian.Uint16(code[pc+1 : pc+3]))
					pc += 3
					if cv < 12 {
						switchTargets[cv] = cpc
					}
				}
				if len(pageBtns) > 0 && len(switchTargets) > 0 {
					cpBtns := make(map[int]btnMeta, len(pageBtns))
					for k, v := range pageBtns {
						cpBtns[k] = v
					}
					switchList = append(switchList, struct {
						btns    map[int]btnMeta
						targets map[int]int
					}{btns: cpBtns, targets: switchTargets})
				}
			}
		case 0x0a:
			val, isConst, npc := peekConstExpr(code, pc)
			pc = npc
			if isConst && val > 10 {
				pcToScript[curPC] = int(val)
			}
		case 0x0b:
			_, _, pc = peekConstExpr(code, pc)
			_, _, pc = peekConstExpr(code, pc)
		case 0x0c:
			_, _, pc = peekConstExpr(code, pc)
		case 0x0d, 0x11:
		case 0x10:
			_, _, pc = peekConstExpr(code, pc)
			_, _, pc = peekConstExpr(code, pc)
			_, _, pc = peekConstExpr(code, pc)
		case 0x12:
			vIdx, vMask, npc := peekVarCondExpr(code, pc)
			pc = npc + 2
			if vIdx != 0 {
				lastCondIdx = vIdx
				lastCondMask = vMask
			}
		default:
			pc = len(code)
		}
	}

	// Resolve each switch target PC to its first nearby JUMP_SCRIPT(scriptID).
	jumpPCs := make([]int, 0, len(pcToScript))
	for k := range pcToScript {
		jumpPCs = append(jumpPCs, k)
	}
	sort.Ints(jumpPCs)

	for _, sw := range switchList {
		for btnIdx := 0; btnIdx < 12; btnIdx++ {
			bm, ok1 := sw.btns[btnIdx]
			tpc, ok2 := sw.targets[btnIdx]
			if !ok1 || !ok2 {
				continue
			}
			// Find first JUMP_SCRIPT at or within 64 bytes of tpc.
			sid := -1
			pos := sort.SearchInts(jumpPCs, tpc)
			if pos < len(jumpPCs) && jumpPCs[pos]-tpc < 64 {
				sid = pcToScript[jumpPCs[pos]]
			}
			if sid > 10 {
				entries = append(entries, replayEntry{
					ID:       uint32(len(entries) + 1),
					Title:    bm.title,
					ScriptID: sid,
					VarIdx:   bm.varIdx,
					VarMask:  bm.varMask,
				})
			}
		}
	}
	return entries
}

func peekConstExpr(code []byte, pc int) (uint16, bool, int) {
	var val uint16
	terms := 0
	isConst := true
	for pc < len(code) {
		tag := code[pc]
		pc++
		if tag == 0x00 {
			if pc+3 > len(code) {
				return 0, false, len(code)
			}
			b := code[pc]
			w := binary.LittleEndian.Uint16(code[pc+1 : pc+3])
			pc += 3
			if b != 0xFF {
				isConst = false
			}
			val = w
			terms++
		} else if tag == 0xFF {
			return val, isConst && terms == 1, pc
		} else {
			isConst = false
			pc++
		}
	}
	return 0, false, pc
}

func peekVarCondExpr(code []byte, pc int) (byte, uint16, int) {
	var vIdx byte
	var vMask uint16
	for pc < len(code) {
		tag := code[pc]
		pc++
		if tag == 0x00 {
			if pc+3 > len(code) {
				return 0, 0, len(code)
			}
			b := code[pc]
			w := binary.LittleEndian.Uint16(code[pc+1 : pc+3])
			pc += 3
			if b != 0xFF && vIdx == 0 {
				vIdx = b
				vMask = w
			}
		} else if tag == 0xFF {
			return vIdx, vMask, pc
		} else {
			pc++
		}
	}
	return 0, 0, pc
}

func formatGallName(id int) string {
	return fmt.Sprintf("gall:%d", id)
}

func parseGallName(name string) int {
	if !strings.HasPrefix(name, "gall:") {
		return -1
	}
	var id int
	_, err := fmt.Sscanf(name, "gall:%d", &id)
	if err != nil {
		return -1
	}
	return id
}

// clampFloat keeps animation progress cleanly bounded in [0, 1].
func clamp01(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

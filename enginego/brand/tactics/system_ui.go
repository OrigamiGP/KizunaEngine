package tactics

import (
	"encoding/json"
	"image"
	"os"
	"path/filepath"

	"kizuna/enginego/core"
)

// userConfig persists all settings exposed by SystemMenu.bin / RecSystemMenu.bin (png\sys_back.png + dds\sys_chip.dds).
type userConfig struct {
	BGMLevel     int  `json:"bgm_level"`      // 0..10 (10 segments in SystemMenu.bin)
	SELevel      int  `json:"se_level"`       // 0..10
	VoiceLevel   int  `json:"voice_level"`    // 0..10
	TextSpeed    int  `json:"text_speed"`     // 0..10
	AutoSpeed    int  `json:"auto_speed"`     // 0..10
	MsgOpacity   int  `json:"msg_opacity"`    // 0..10 (default 7 -> ~70%)
	SkipAll      bool `json:"skip_all"`       // false=既読のみ, true=全て
	Fullscreen   bool `json:"fullscreen"`     // true=フルスクリーン, false=ウインドウ
	ScreenEffect bool `json:"screen_effect"`  // true=入, false=切
}

func defaultUserConfig() userConfig {
	return userConfig{
		BGMLevel:     8,
		SELevel:      8,
		VoiceLevel:   10,
		TextSpeed:    8,
		AutoSpeed:    5,
		MsgOpacity:   7,
		SkipAll:      false,
		Fullscreen:   true,
		ScreenEffect: true,
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (s *Session) userConfigPath() string {
	if s.dir == "" {
		return ""
	}
	return filepath.Join(s.dir, "savedata", "tactics_config.json")
}

func (s *Session) loadUserConfig() {
	s.userCfg = defaultUserConfig()
	p := s.userConfigPath()
	if p == "" {
		return
	}
	if raw, err := os.ReadFile(p); err == nil {
		var loaded userConfig
		if json.Unmarshal(raw, &loaded) == nil {
			s.userCfg = loaded
		}
	}
	s.clampUserConfig()
}

func (s *Session) saveUserConfig() {
	s.clampUserConfig()
	p := s.userConfigPath()
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	if raw, err := json.MarshalIndent(s.userCfg, "", "  "); err == nil {
		_ = os.WriteFile(p, raw, 0o644)
	}
}

func (s *Session) clampUserConfig() {
	s.userCfg.BGMLevel = clampInt(s.userCfg.BGMLevel, 0, 10)
	s.userCfg.SELevel = clampInt(s.userCfg.SELevel, 0, 10)
	s.userCfg.VoiceLevel = clampInt(s.userCfg.VoiceLevel, 0, 10)
	s.userCfg.TextSpeed = clampInt(s.userCfg.TextSpeed, 0, 10)
	s.userCfg.AutoSpeed = clampInt(s.userCfg.AutoSpeed, 0, 10)
	s.userCfg.MsgOpacity = clampInt(s.userCfg.MsgOpacity, 0, 10)
}

func (s *Session) effectiveBGMVol(base float64) float64 {
	return base * (float64(clampInt(s.userCfg.BGMLevel, 0, 10)) / 10.0)
}

func (s *Session) effectiveSEVol(base float64) float64 {
	return base * (float64(clampInt(s.userCfg.SELevel, 0, 10)) / 10.0)
}

func (s *Session) effectiveVoiceVol(base float64) float64 {
	return base * (float64(clampInt(s.userCfg.VoiceLevel, 0, 10)) / 10.0)
}

func (s *Session) applyLiveBGMVolume() {
	if s.bgm == "" {
		return
	}
	base := s.bgmVol
	if base <= 0 || base > 1.0 {
		base = 0.75
	}
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindVolume,
		Volume:  s.effectiveBGMVol(base),
		Channel: audioChBGM,
		Group:   audioNoTarget,
	})
}

func (s *Session) autoWaitValue() int {
	// Map 0..10 -> 1..100 for PlayerNotifier._autoDelayMs
	return clampInt(s.userCfg.AutoSpeed*10, 1, 100)
}

// =========================================================================
// Exact 1:1 SystemMenu.bin / RecSystemMenu.bin layout (dds\sys_chip.mesh)
// =========================================================================

var (
	// 6 ten-segment sliders (each segment 19x6, total 190px wide; touch height expanded to 22px)
	sysSliderOrigin = [6][2]int{
		{78, 125},  // 0: BGMボリューム
		{78, 184},  // 1: 効果音ボリューム
		{78, 242},  // 2: 音声ボリューム
		{451, 125}, // 3: メッセージスピード
		{451, 184}, // 4: オートモードスピード
		{451, 486}, // 5: ウインドウの不透明度
	}

	// 3 native toggle pairs (each 87x22)
	sysSkipAllRect   = rect{572, 237, 87, 22} // 全て
	sysSkipReadRect  = rect{662, 237, 87, 22} // 既読のみ
	sysFullRect      = rect{572, 362, 87, 22} // フルスクリーン
	sysWinRect       = rect{662, 362, 87, 22} // ウインドウ
	sysEffOnRect     = rect{572, 420, 87, 22} // 入
	sysEffOffRect    = rect{662, 420, 87, 22} // 切

	// Bottom bar (y=576; touch hitboxes expanded upward to y=564..600 for mobile)
	sysLoadRect       = rect{8, 576, 113, 24}
	sysSaveRect       = rect{130, 576, 113, 24}
	sysBackRecRect    = rect{8, 576, 235, 24} // RecSystemMenu.bin 回想メニューに戻る
	sysResumeRect     = rect{318, 576, 143, 24}
	sysTitleRect      = rect{527, 576, 143, 24}
	sysExitRect       = rect{679, 576, 113, 24}

	// Exact sys_chip.mesh quads
	qSysSegOn     = image.Rect(143, 166, 162, 172) // q[30] 19x6
	qSysSegOff    = image.Rect(423, 166, 442, 172) // q[34] 19x6
	qSysOff       = [3]image.Rectangle{image.Rect(0, 0, 87, 22), image.Rect(87, 0, 174, 22), image.Rect(174, 0, 261, 22)}       // q[0..2] 切
	qSysOn        = [3]image.Rectangle{image.Rect(261, 0, 348, 22), image.Rect(348, 0, 435, 22), image.Rect(0, 22, 87, 44)}      // q[3..5] 入
	qSysExit      = [3]image.Rectangle{image.Rect(87, 22, 200, 46), image.Rect(200, 22, 313, 46), image.Rect(313, 22, 426, 46)}  // q[6..8] ゲーム終了
	qSysFull      = [3]image.Rectangle{image.Rect(0, 46, 87, 68), image.Rect(87, 46, 174, 68), image.Rect(174, 46, 261, 68)}     // q[9..11] フルスクリーン
	qSysResume    = [3]image.Rectangle{image.Rect(261, 46, 404, 70), image.Rect(0, 70, 143, 94), image.Rect(143, 70, 286, 94)}   // q[12..14] ゲームに戻る
	qSysSkipRead  = [3]image.Rectangle{image.Rect(286, 70, 373, 92), image.Rect(373, 70, 460, 92), image.Rect(0, 94, 87, 116)}   // q[15..17] 既読のみ
	qSysLoad      = [3]image.Rectangle{image.Rect(87, 94, 200, 118), image.Rect(200, 94, 313, 118), image.Rect(313, 94, 426, 118)} // q[18..20] ロード
	qSysSave      = [3]image.Rectangle{image.Rect(0, 118, 113, 142), image.Rect(113, 118, 226, 142), image.Rect(226, 118, 339, 142)} // q[21..23] セーブ
	qSysSkipAll   = [3]image.Rectangle{image.Rect(339, 118, 426, 140), image.Rect(0, 142, 87, 164), image.Rect(87, 142, 174, 164)}   // q[24..26] 全て
	qSysTitle     = [3]image.Rectangle{image.Rect(174, 142, 317, 166), image.Rect(317, 142, 460, 166), image.Rect(0, 166, 143, 190)} // q[27..29] タイトルに戻る
	qSysWin       = [3]image.Rectangle{image.Rect(162, 166, 249, 188), image.Rect(249, 166, 336, 188), image.Rect(336, 166, 423, 188)} // q[31..33] ウインドウ
	qSysBackRec   = [3]image.Rectangle{image.Rect(0, 396, 235, 420), image.Rect(235, 396, 470, 420), image.Rect(0, 420, 235, 444)}    // q[40..42] 回想メニューに戻る
)

func (s *Session) isHoveredRect(r rect) bool {
	return s.hoverValid && r.contains(s.hoverX, s.hoverY)
}

func expandBottomHit(r rect) rect {
	return rect{r.x, r.y - 12, r.w, r.h + 12}
}

func (s *Session) renderSystem() {
	if bg := s.loadImage("png\\sys_back.png"); bg != nil {
		blitAlpha(s.frame, bg, bg.Bounds(), 0, 0, 255)
	}
	chip := s.loadImage("dds\\sys_chip.dds")
	if chip == nil {
		return
	}

	// 6 ten-segment sliders
	levels := [6]int{
		s.userCfg.BGMLevel,
		s.userCfg.SELevel,
		s.userCfg.VoiceLevel,
		s.userCfg.TextSpeed,
		s.userCfg.AutoSpeed,
		s.userCfg.MsgOpacity,
	}
	for idx, orig := range sysSliderOrigin {
		lv := clampInt(levels[idx], 0, 10)
		for seg := 0; seg < 10; seg++ {
			q := qSysSegOff
			if seg < lv {
				q = qSysSegOn
			}
			blitAlpha(s.frame, chip, q, orig[0]+seg*19, orig[1], 255)
		}
	}

	// Toggle helper: idx 0=dim, 1=hover, 2=selected
	drawToggle := func(r rect, quads [3]image.Rectangle, active bool) {
		st := 0
		if active {
			st = 2
		} else if s.isHoveredRect(r) {
			st = 1
		}
		blitAlpha(s.frame, chip, quads[st], r.x, r.y, 255)
	}
	drawToggle(sysSkipAllRect, qSysSkipAll, s.userCfg.SkipAll)
	drawToggle(sysSkipReadRect, qSysSkipRead, !s.userCfg.SkipAll)
	drawToggle(sysFullRect, qSysFull, s.userCfg.Fullscreen)
	drawToggle(sysWinRect, qSysWin, !s.userCfg.Fullscreen)
	drawToggle(sysEffOnRect, qSysOn, s.userCfg.ScreenEffect)
	drawToggle(sysEffOffRect, qSysOff, !s.userCfg.ScreenEffect)

	// Bottom bar buttons (exact SystemMenu.bin vs RecSystemMenu.bin)
	drawBtn := func(r rect, quads [3]image.Rectangle) {
		st := 0
		if s.isHoveredRect(expandBottomHit(r)) {
			st = 2
		}
		blitAlpha(s.frame, chip, quads[st], r.x, r.y, 255)
	}
	if s.inReplay {
		drawBtn(sysBackRecRect, qSysBackRec)
	} else {
		drawBtn(sysLoadRect, qSysLoad)
		drawBtn(sysSaveRect, qSysSave)
	}
	drawBtn(sysResumeRect, qSysResume)
	drawBtn(sysTitleRect, qSysTitle)
	drawBtn(sysExitRect, qSysExit)
}

func (s *Session) handleSystemClick(px, py int) (core.Step, error) {
	// 6 ten-segment sliders (hit box includes MIN..MAX band for effortless touch control)
	for idx, orig := range sysSliderOrigin {
		hit := rect{orig[0] - 28, orig[1] - 12, 190 + 56, 30}
		if !hit.contains(px, py) {
			continue
		}
		lv := 0
		if px <= orig[0]-6 {
			lv = 0
		} else if px >= orig[0]+190 {
			lv = 10
		} else {
			lv = clampInt((px-orig[0]+18)/19, 0, 10)
		}
		switch idx {
		case 0:
			s.userCfg.BGMLevel = lv
			s.applyLiveBGMVolume()
		case 1:
			s.userCfg.SELevel = lv
		case 2:
			s.userCfg.VoiceLevel = lv
		case 3:
			s.userCfg.TextSpeed = lv
		case 4:
			s.userCfg.AutoSpeed = lv
		case 5:
			s.userCfg.MsgOpacity = lv
		}
		s.saveUserConfig()
		s.dirty = true
		return s.step, nil
	}

	// 3 toggle pairs
	if sysSkipAllRect.contains(px, py) {
		s.userCfg.SkipAll = true
		s.saveUserConfig()
		s.dirty = true
		return s.step, nil
	}
	if sysSkipReadRect.contains(px, py) {
		s.userCfg.SkipAll = false
		s.saveUserConfig()
		s.dirty = true
		return s.step, nil
	}
	if sysFullRect.contains(px, py) {
		s.userCfg.Fullscreen = true
		s.saveUserConfig()
		s.dirty = true
		return s.step, nil
	}
	if sysWinRect.contains(px, py) {
		s.userCfg.Fullscreen = false
		s.saveUserConfig()
		s.dirty = true
		return s.step, nil
	}
	if sysEffOnRect.contains(px, py) {
		s.userCfg.ScreenEffect = true
		s.saveUserConfig()
		s.dirty = true
		return s.step, nil
	}
	if sysEffOffRect.contains(px, py) {
		s.userCfg.ScreenEffect = false
		s.saveUserConfig()
		s.dirty = true
		return s.step, nil
	}

	// Bottom bar buttons
	if s.inReplay {
		if expandBottomHit(sysBackRecRect).contains(px, py) {
			s.inReplay = false
			s.frames = nil
			s.choices = nil
			s.curSpeaker = ""
			s.curText = ""
			s.msgVisible = false
			s.stopAudioAll()
			s.ui = uiReplay
			s.step = core.StepAwaitInput
			s.dirty = true
			return s.step, nil
		}
	} else {
		if expandBottomHit(sysLoadRect).contains(px, py) {
			s.uiPrev = uiSystem
			s.ui = uiLoad
			s.dirty = true
			return s.step, nil
		}
		if expandBottomHit(sysSaveRect).contains(px, py) {
			s.uiPrev = uiSystem
			s.ui = uiSave
			s.dirty = true
			return s.step, nil
		}
	}
	if expandBottomHit(sysResumeRect).contains(px, py) {
		s.ui = uiNone
		s.dirty = true
		return s.step, nil
	}
	if expandBottomHit(sysTitleRect).contains(px, py) {
		s.enterTitle()
		return s.step, nil
	}
	if expandBottomHit(sysExitRect).contains(px, py) {
		s.hostReq = "exit"
		s.hostReqSerial++
		return s.step, nil
	}
	return s.step, nil
}

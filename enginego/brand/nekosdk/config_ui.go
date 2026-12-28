package nekosdk

import (
	"encoding/json"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"

	"kizuna/enginego/core"
)

// userConfig holds all persistent settings exposed by rinjin.exe's native 環境設定 (h000..h024).
type userConfig struct {
	ScreenMode       int     `json:"screen_mode"`        // 0=WINDOW, 1=FULL 24/32, 2=FULL 16
	Resolution       int     `json:"resolution"`         // 0..5 (default 0 = 1280x720)
	EffectOn         bool    `json:"effect_on"`          // エフェクト
	WaitOn           bool    `json:"wait_on"`            // ウェイト
	SkipWaitOnClick  bool    `json:"skip_wait_on_click"` // ウェイトをクリックで飛ばす
	MsgOpacity       int     `json:"msg_opacity"`        // 0..100 (default 80)
	CheckFlags       [8]bool `json:"check_flags"`        // 8 rows in h013_000
	CameraWork       bool    `json:"camera_work"`        // 演出のカメラワーク
	BlindOff         bool    `json:"blind_off"`          // DLC2 sys_2 CGの目隠し (false=ON/目隠しあり, true=OFF/目隠しなし)
	Kodawari         bool    `json:"kodawari"`           // true=拘り表現, false=通常表現
	TextSpeed        int     `json:"text_speed"`         // 0=低速, 1=通常, 2=高速, 3=即時
	AutoSpeed        int     `json:"auto_speed"`         // 0=低速, 1=通常, 2=高速, 3=即時
	WaitScale        int     `json:"wait_scale"`         // 0..200 (100 = x1.00)
	SkipAll          bool    `json:"skip_all"`           // false=既読のみ, true=全て
	ConfirmKey       int     `json:"confirm_key"`        // 0=Space, 1=Enter
	RightClickAction int     `json:"right_click_action"` // 0=WIN開閉, 1=テキストスキップ, 2=環境設定, 3=セーブ, 4=ロード
	PauseInactive    bool    `json:"pause_inactive"`     // 非アクティブ時にゲームを止める
	OnaholeOn        bool    `json:"onahole_on"`         // 電動オナホール
	EjacColorChange  bool    `json:"ejac_color_change"`  // 射精カウント時のテキストの色変更
	Volumes          [6]int  `json:"volumes"`            // 0..100: Master, BGM, SE, HSE, Voice, BGVoice
	Mutes            [6]bool `json:"mutes"`              // mute toggles for the 6 volume rows
	StopVoiceOnClick bool    `json:"stop_voice_on_click"`
	CharVoiceOn      [4]bool `json:"char_voice_on"` // 高宮桃華, 金森ユウジ, その他・男, その他・女
}

func defaultUserConfig() userConfig {
	return userConfig{
		ScreenMode:       0,
		Resolution:       0,
		EffectOn:         true,
		WaitOn:           true,
		SkipWaitOnClick:  true,
		MsgOpacity:       80,
		CheckFlags:       [8]bool{true, true, true, false, true, true, true, false},
		CameraWork:       true,
		BlindOff:         false,
		Kodawari:         true,
		TextSpeed:        3,
		AutoSpeed:        1,
		WaitScale:        100,
		SkipAll:          false,
		ConfirmKey:       1,
		RightClickAction: 0,
		PauseInactive:    true,
		OnaholeOn:        false,
		EjacColorChange:  true,
		Volumes:          [6]int{100, 85, 85, 85, 100, 80},
		Mutes:            [6]bool{},
		StopVoiceOnClick: true,
		CharVoiceOn:      [4]bool{true, true, true, true},
	}
}

func (s *Session) userConfigPath() string {
	if s.dir == "" {
		return ""
	}
	return filepath.Join(s.dir, "savedata", "nekosdk_config.json")
}

func (s *Session) loadUserConfig() {
	s.userCfg = defaultUserConfig()
	p := s.userConfigPath()
	if p == "" {
		s.kodawari = s.userCfg.Kodawari
		s.blindOff = s.userCfg.BlindOff
		return
	}
	raw, err := os.ReadFile(p)
	if err == nil {
		var loaded userConfig
		if json.Unmarshal(raw, &loaded) == nil {
			s.userCfg = loaded
		}
	}
	s.clampUserConfig()
	s.kodawari = s.userCfg.Kodawari
	s.blindOff = s.userCfg.BlindOff
}

func (s *Session) saveUserConfig() {
	s.clampUserConfig()
	s.userCfg.Kodawari = s.kodawari
	s.userCfg.BlindOff = s.blindOff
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
	s.userCfg.MsgOpacity = clampInt(s.userCfg.MsgOpacity, 0, 100)
	s.userCfg.WaitScale = clampInt(s.userCfg.WaitScale, 0, 200)
	s.userCfg.TextSpeed = clampInt(s.userCfg.TextSpeed, 0, 3)
	s.userCfg.AutoSpeed = clampInt(s.userCfg.AutoSpeed, 0, 3)
	s.userCfg.RightClickAction = clampInt(s.userCfg.RightClickAction, 0, 4)
	for i := 0; i < 6; i++ {
		s.userCfg.Volumes[i] = clampInt(s.userCfg.Volumes[i], 0, 100)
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

func (s *Session) openConfig() {
	if s.ui != uiConfig {
		s.uiPrev = s.ui
		s.userCfgBackup = s.userCfg
		s.userCfg.Kodawari = s.kodawari
		s.userCfg.BlindOff = s.blindOff
		s.userCfgBackup.Kodawari = s.kodawari
		s.userCfgBackup.BlindOff = s.blindOff
	}
	s.ui = uiConfig
	s.step = core.StepAwaitInput
	s.dirty = true
}

func (s *Session) closeConfig(commit bool) {
	if commit {
		s.saveUserConfig()
	} else {
		s.userCfg = s.userCfgBackup
		s.kodawari = s.userCfg.Kodawari
		s.blindOff = s.userCfg.BlindOff
		s.applyLiveBGMVolume()
	}
	if !s.userCfg.EffectOn {
		s.stopEffectsForConfigOff()
	}
	if s.uiPrev == uiTitle {
		s.ui = uiTitle
		s.step = core.StepAwaitTitle
	} else if s.uiPrev == uiNone && (s.flowScript != "" || s.scrScript != "") {
		s.ui = uiNone
		if len(s.choices) > 0 {
			s.step = core.StepAwaitChoice
		} else {
			s.step = core.StepAwaitInput
		}
	} else {
		s.ui = s.uiPrev
		s.step = core.StepAwaitInput
	}
	s.dirty = true
}

// Volume mixing helpers driven by userConfig.
func (s *Session) masterGain() float64 {
	if s.userCfg.Mutes[0] {
		return 0
	}
	return float64(clampInt(s.userCfg.Volumes[0], 0, 100)) / 100.0
}

func (s *Session) categoryGain(idx int) float64 {
	if idx < 0 || idx >= 6 || s.userCfg.Mutes[idx] {
		return 0
	}
	return s.masterGain() * (float64(clampInt(s.userCfg.Volumes[idx], 0, 100)) / 100.0)
}

func (s *Session) effectiveBGMVol(base float64) float64 {
	return base * s.categoryGain(1)
}

func (s *Session) effectiveSEVol(rel string, base float64) float64 {
	norm := normalizeNekoPath(rel)
	idx := 2 // SE
	if strings.Contains(norm, "hse") {
		idx = 3 // HSE
	}
	return base * s.categoryGain(idx)
}

func (s *Session) voiceCharIndex(rel string) int {
	base := strings.ToLower(filepath.Base(normalizeNekoPath(rel)))
	switch {
	case strings.HasPrefix(base, "tou"):
		return 0 // 高宮桃華
	case strings.HasPrefix(base, "kan"):
		return 1 // 金森ユウジ
	case strings.HasPrefix(base, "man"), strings.HasPrefix(base, "dan"), strings.HasPrefix(base, "doc"), strings.HasPrefix(base, "kaz"):
		return 2 // その他・男
	default:
		return 3 // その他・女
	}
}

func (s *Session) effectiveVoiceVol(rel string, base float64, isBG bool) float64 {
	if !s.userCfg.CharVoiceOn[s.voiceCharIndex(rel)] {
		return 0
	}
	idx := 4
	if isBG {
		idx = 5
	}
	return base * s.categoryGain(idx)
}

func (s *Session) applyLiveBGMVolume() {
	if s.bgm == "" {
		return
	}
	base := s.bgmVol
	if base <= 0 || base > 1.0 {
		base = 0.85
	}
	vol := s.effectiveBGMVol(base)
	s.audioQueue = append(s.audioQueue, core.AudioEvent{
		Kind:    audioKindVolume,
		Volume:  vol,
		Channel: audioChBGM,
		Group:   audioNoTarget,
	})
}

func (s *Session) autoWaitValue() int {
	switch s.userCfg.AutoSpeed {
	case 0:
		return 25
	case 1:
		return 50
	case 2:
		return 75
	case 3:
		return 95
	default:
		return 50
	}
}

// =========================================================================
// Exact rinjin.exe 1:1 Config Screen Layout (0x41f740 / 0x423090 / 0x425480 / 0x427ea0 / 0x42b280)
// =========================================================================

var (
	cfgTabRects    = [3]rect{{240, 37, 102, 40}, {348, 37, 102, 40}, {456, 37, 102, 40}}
	cfgActionRects = [3]rect{{799, 27, 86, 50}, {895, 27, 86, 50}, {991, 27, 86, 50}}

	// Tab 0 (画面設定)
	cfgScreenModeRects = [3]rect{{172, 95, 114, 30}, {294, 95, 114, 30}, {416, 95, 114, 30}}
	cfgResRects        = [6]rect{
		{172, 137, 114, 30}, {294, 137, 114, 30}, {416, 137, 114, 30},
		{172, 169, 114, 30}, {294, 169, 114, 30}, {416, 169, 114, 30},
	}
	cfgDispToggleXs  = [3]int{50, 226, 402}
	cfgCameraRects   = [2]rect{{615, 397, 76, 30}, {696, 397, 76, 30}}
	cfgBlindRects    = [2]rect{{913, 397, 76, 30}, {994, 397, 76, 30}}
	cfgKodawariRects = [2]rect{{656, 620, 114, 30}, {913, 620, 114, 30}}

	// Tab 1 (文字・操作設定)
	cfgSpeedXs     = [4]int{64, 186, 308, 430}
	cfgSkipRects   = [2]rect{{617, 116, 76, 30}, {698, 116, 76, 30}}
	cfgKeyRects    = [2]rect{{845, 116, 76, 30}, {926, 116, 76, 30}}
	cfgRClickRects = [5]rect{
		{710, 159, 114, 30}, {832, 159, 114, 30}, {954, 159, 114, 30},
		{710, 191, 114, 30}, {832, 191, 114, 30},
	}
	cfgTextTogglePos = [3][2]int{{617, 254}, {845, 254}, {617, 318}}

	// Tab 2 (音設定)
	cfgVolBarYs      = [6]int{128, 206, 284, 362, 441, 519}
	cfgVolArrowYs    = [6]int{130, 208, 286, 364, 443, 521}
	cfgVolDigitYs    = [6]int{100, 178, 256, 334, 413, 491}
	cfgVolBtnYs      = [6]int{99, 177, 255, 333, 411, 489}
	cfgStopVoiceRect = [2]rect{{617, 116, 76, 30}, {698, 116, 76, 30}}
	cfgCharRects     = [4]rect{{664, 312, 114, 30}, {878, 312, 114, 30}, {664, 478, 114, 30}, {878, 478, 114, 30}}
)

func cfgCheckRect(i int) rect { return rect{603, 121 + i*30, 480, 28} }

func cfgSliderLeftRect(arrowY int) rect  { return rect{119, arrowY, 22, 22} }
func cfgSliderBarRect(barY int) rect     { return rect{155, barY, 300, 26} }
func cfgSliderRightRect(arrowY int) rect { return rect{469, arrowY, 22, 22} }
func cfgMuteRect(row int) rect           { return rect{479, cfgVolBtnYs[row], 42, 20} }
func cfgTestRect(row int) rect           { return rect{533, cfgVolBtnYs[row], 20, 20} }

func (s *Session) drawCfgDigits(img *image.RGBA, text string, x, y int) {
	if img == nil {
		return
	}
	dw := img.Bounds().Dx() / 10
	dh := img.Bounds().Dy()
	cx := x
	for i := 0; i < len(text); i++ {
		ch := text[i]
		if ch >= '0' && ch <= '9' {
			d := int(ch - '0')
			blitAlpha(s.frame, img, image.Rect(d*dw, 0, (d+1)*dw, dh), cx, y, 255)
		}
		cx += dw
	}
}

func (s *Session) drawCfgSlider(h9, h10, h11 *image.RGBA, barY, arrowY, digitY, pct int) {
	lr := cfgSliderLeftRect(arrowY)
	lRow := 0
	if s.isHovered(lr) {
		lRow = 1
	}
	s.blitCell(h10, 2, 5, 0, lRow, lr.x, lr.y)

	rr := cfgSliderRightRect(arrowY)
	rRow := 0
	if s.isHovered(rr) {
		rRow = 1
	}
	s.blitCell(h10, 2, 5, 1, rRow, rr.x, rr.y)

	if h9 != nil {
		w := h9.Bounds().Dx() * clampInt(pct, 0, 100) / 100
		if w > 0 {
			blitAlpha(s.frame, h9, image.Rect(0, 0, w, h9.Bounds().Dy()), 155, barY, 255)
		}
	}
	if h11 != nil && digitY >= 0 {
		s.drawCfgDigits(h11, fmt.Sprintf("%3d", clampInt(pct, 0, 100)), 415, digitY)
	}
}

func (s *Session) drawCfgToggle(h8 *image.RGBA, x, y int, on bool) {
	r0 := rect{x, y, 76, 30}
	row0 := 0
	if on {
		row0 = 2
	} else if s.isHovered(r0) {
		row0 = 1
	}
	s.blitCell(h8, 2, 5, 0, row0, r0.x, r0.y)

	r1 := rect{x + 81, y, 76, 30}
	row1 := 0
	if !on {
		row1 = 2
	} else if s.isHovered(r1) {
		row1 = 1
	}
	s.blitCell(h8, 2, 5, 1, row1, r1.x, r1.y)
}

func (s *Session) renderConfig() {
	if bg := s.loadImage("obj/h000_000.bmp"); bg != nil {
		blitScaledAlpha(s.frame, bg, 0, 0, s.width, s.height, 255)
	}
	if ov := s.loadImage("obj/e001_000.bmp"); ov != nil {
		blitAlpha(s.frame, ov, ov.Bounds(), 0, 0, 255)
	}
	if hdr := s.loadImage("obj/h001_000.bmp"); hdr != nil {
		blitAlpha(s.frame, hdr, hdr.Bounds(), 0, 0, 255)
	}

	tipImg := ""
	tipRows, tipRow, tipX := 1, 0, 20

	// 3 Tabs (h003_000)
	if h3 := s.loadImage("obj/h003_000.bmp"); h3 != nil {
		for t := 0; t < 3; t++ {
			r := cfgTabRects[t]
			row := 0
			if s.configTab == t {
				row = 2
			} else if s.isHovered(r) {
				row = 1
				tipImg, tipRows, tipRow, tipX = "obj/h003_001.bmp", 3, t, 640
			}
			s.blitCell(h3, 3, 5, t, row, r.x, r.y)
		}
	}
	// Top-right 3 Action buttons (h002_000: 初期化 / 取り消し / 設定終了)
	if h2 := s.loadImage("obj/h002_000.bmp"); h2 != nil {
		for i := 0; i < 3; i++ {
			r := cfgActionRects[i]
			row := 0
			if s.isHovered(r) {
				row = 1
				tipImg, tipRows, tipRow, tipX = "obj/h002_001.bmp", 3, i, 690
			}
			s.blitCell(h2, 3, 5, i, row, r.x, r.y)
		}
	}

	h8 := s.loadImage("obj/h008_000.bmp")
	h9 := s.loadImage("obj/h009_000.bmp")
	h10 := s.loadImage("obj/h010_000.bmp")
	h11 := s.loadImage("obj/h011_000.bmp")

	switch s.configTab {
	case 0: // 画面設定
		panelImg := "obj/h005_000.bmp"
		if s.hasBlindDLC && s.store != nil && s.store.Has("sys_2/obj/h105_000.bmp") {
			panelImg = "sys_2/obj/h105_000.bmp"
		}
		if p := s.loadImage(panelImg); p != nil {
			blitAlpha(s.frame, p, p.Bounds(), 45, 91, 255)
		}
		if h6 := s.loadImage("obj/h006_000.bmp"); h6 != nil {
			for i := 0; i < 3; i++ {
				r := cfgScreenModeRects[i]
				row := 0
				if s.userCfg.ScreenMode == i {
					row = 2
				} else if s.isHovered(r) {
					row = 1
					tipImg, tipRows, tipRow, tipX = "obj/h004_000.bmp", 9, 0, 20
				}
				s.blitCell(h6, 3, 5, i, row, r.x, r.y)
			}
		}
		if h7 := s.loadImage("obj/h007_000.bmp"); h7 != nil {
			for i := 0; i < 6; i++ {
				r := cfgResRects[i]
				row := 0
				if s.userCfg.Resolution == i {
					row = 2
				} else if s.isHovered(r) {
					row = 1
					tipImg, tipRows, tipRow, tipX = "obj/h004_000.bmp", 9, 1, 20
				}
				s.blitCell(h7, 6, 5, i, row, r.x, r.y)
			}
		}
		s.drawCfgToggle(h8, cfgDispToggleXs[0], 233, s.userCfg.EffectOn)
		s.drawCfgToggle(h8, cfgDispToggleXs[1], 233, s.userCfg.WaitOn)
		s.drawCfgToggle(h8, cfgDispToggleXs[2], 233, s.userCfg.SkipWaitOnClick)
		s.drawCfgSlider(h9, h10, h11, 311, 313, 283, s.userCfg.MsgOpacity)
		if h12bg := s.loadImage("obj/h012_000.bmp"); h12bg != nil {
			a := uint8(clampInt(s.userCfg.MsgOpacity, 0, 100) * 255 / 100)
			blitAlpha(s.frame, h12bg, h12bg.Bounds(), 89, 531, a)
		}
		if h12fg := s.loadImage("obj/h012_001.bmp"); h12fg != nil {
			blitAlpha(s.frame, h12fg, h12fg.Bounds(), 89, 531, 255)
		}
		if h13 := s.loadImage("obj/h013_000.bmp"); h13 != nil {
			for i := 0; i < 8; i++ {
				r := cfgCheckRect(i)
				row := 0
				if s.userCfg.CheckFlags[i] {
					row = 2
				} else if s.isHovered(r) {
					row = 1
					tipImg, tipRows, tipRow, tipX = "obj/h004_000.bmp", 9, 6, 20
				}
				s.blitCell(h13, 8, 5, i, row, r.x, r.y)
			}
		}
		s.drawCfgToggle(h8, cfgCameraRects[0].x, cfgCameraRects[0].y, s.userCfg.CameraWork)
		if s.hasBlindDLC {
			s.drawCfgToggle(h8, cfgBlindRects[0].x, cfgBlindRects[0].y, !s.blindOff)
			if s.isHovered(cfgBlindRects[0]) || s.isHovered(cfgBlindRects[1]) {
				tipImg, tipRows, tipRow, tipX = "sys_2/obj/h104_000.bmp", 1, 0, 620
			}
		}
		if h14 := s.loadImage("obj/h014_000.bmp"); h14 != nil {
			row0, row1 := 0, 0
			if s.kodawari {
				row0 = 2
			} else {
				row1 = 2
			}
			if s.isHovered(cfgKodawariRects[0]) {
				if row0 == 0 {
					row0 = 1
				}
				tipImg, tipRows, tipRow, tipX = "obj/h004_000.bmp", 9, 8, 20
			}
			if s.isHovered(cfgKodawariRects[1]) {
				if row1 == 0 {
					row1 = 1
				}
				tipImg, tipRows, tipRow, tipX = "obj/h004_000.bmp", 9, 8, 20
			}
			s.blitCell(h14, 2, 5, 0, row0, cfgKodawariRects[0].x, cfgKodawariRects[0].y)
			s.blitCell(h14, 2, 5, 1, row1, cfgKodawariRects[1].x, cfgKodawariRects[1].y)
		}
		if tipImg == "" {
			tipImg, tipRows, tipRow, tipX = "obj/h004_000.bmp", 9, 0, 20
		}

	case 1: // 文字・操作設定
		if p := s.loadImage("obj/h015_000.bmp"); p != nil {
			blitAlpha(s.frame, p, p.Bounds(), 45, 91, 255)
		}
		if h16 := s.loadImage("obj/h016_000.bmp"); h16 != nil {
			for i := 0; i < 4; i++ {
				rText := rect{cfgSpeedXs[i], 126, 114, 30}
				rowT := 0
				if s.userCfg.TextSpeed == i {
					rowT = 2
				} else if s.isHovered(rText) {
					rowT = 1
					tipImg, tipRows, tipRow, tipX = "obj/h004_001.bmp", 3, 0, 20
				}
				s.blitCell(h16, 4, 5, i, rowT, rText.x, rText.y)

				rAuto := rect{cfgSpeedXs[i], 204, 114, 30}
				rowA := 0
				if s.userCfg.AutoSpeed == i {
					rowA = 2
				} else if s.isHovered(rAuto) {
					rowA = 1
					tipImg, tipRows, tipRow, tipX = "obj/h004_001.bmp", 3, 1, 20
				}
				s.blitCell(h16, 4, 5, i, rowA, rAuto.x, rAuto.y)
			}
		}
		if h17 := s.loadImage("obj/h017_000.bmp"); h17 != nil {
			blitAlpha(s.frame, h17, h17.Bounds(), 135, 448, 255)
		}
		// Wait scale slider (0..200 -> 0.00..2.00) with digits at X=407, 429, 443
		s.drawCfgSlider(h9, h10, nil, 573, 575, -1, s.userCfg.WaitScale/2)
		if h11 != nil {
			ws := clampInt(s.userCfg.WaitScale, 0, 200)
			s.drawCfgDigits(h11, fmt.Sprintf("%d", ws/100), 407, 545)
			s.drawCfgDigits(h11, fmt.Sprintf("%02d", ws%100), 429, 545)
		}
		if h18 := s.loadImage("obj/h018_000.bmp"); h18 != nil {
			r0, r1 := cfgSkipRects[0], cfgSkipRects[1]
			row0, row1 := 0, 0
			if !s.userCfg.SkipAll {
				row0 = 2
			} else {
				row1 = 2
			}
			if s.isHovered(r0) && row0 == 0 {
				row0 = 1
			}
			if s.isHovered(r1) && row1 == 0 {
				row1 = 1
			}
			s.blitCell(h18, 2, 5, 0, row0, r0.x, r0.y)
			s.blitCell(h18, 2, 5, 1, row1, r1.x, r1.y)
		}
		if h19 := s.loadImage("obj/h019_000.bmp"); h19 != nil {
			for i := 0; i < 2; i++ {
				r := cfgKeyRects[i]
				row := 0
				if s.userCfg.ConfirmKey == i {
					row = 2
				} else if s.isHovered(r) {
					row = 1
				}
				s.blitCell(h19, 2, 5, i, row, r.x, r.y)
			}
		}
		if h20 := s.loadImage("obj/h020_000.bmp"); h20 != nil {
			for i := 0; i < 5; i++ {
				r := cfgRClickRects[i]
				row := 0
				if s.userCfg.RightClickAction == i {
					row = 2
				} else if s.isHovered(r) {
					row = 1
				}
				s.blitCell(h20, 5, 5, i, row, r.x, r.y)
			}
		}
		s.drawCfgToggle(h8, cfgTextTogglePos[0][0], cfgTextTogglePos[0][1], s.userCfg.PauseInactive)
		s.drawCfgToggle(h8, cfgTextTogglePos[1][0], cfgTextTogglePos[1][1], s.userCfg.OnaholeOn)
		s.drawCfgToggle(h8, cfgTextTogglePos[2][0], cfgTextTogglePos[2][1], s.userCfg.EjacColorChange)
		if tipImg == "" {
			tipImg, tipRows, tipRow, tipX = "obj/h004_001.bmp", 3, 0, 20
		}

	case 2: // 音設定
		if p := s.loadImage("obj/h021_000.bmp"); p != nil {
			blitAlpha(s.frame, p, p.Bounds(), 45, 91, 255)
		}
		h23 := s.loadImage("obj/h023_000.bmp")
		h24 := s.loadImage("obj/h024_000.bmp")
		for i := 0; i < 6; i++ {
			s.drawCfgSlider(h9, h10, h11, cfgVolBarYs[i], cfgVolArrowYs[i], cfgVolDigitYs[i], s.userCfg.Volumes[i])
			mr := cfgMuteRect(i)
			mRow := 0
			if s.userCfg.Mutes[i] {
				mRow = 2
			} else if s.isHovered(mr) {
				mRow = 1
			}
			s.blitCell(h24, 1, 5, 0, mRow, mr.x, mr.y)
			if i > 0 {
				tr := cfgTestRect(i)
				tRow := 0
				if s.isHovered(tr) {
					tRow = 1
				}
				s.blitCell(h23, 1, 5, 0, tRow, tr.x, tr.y)
			}
		}
		s.drawCfgToggle(h8, cfgStopVoiceRect[0].x, cfgStopVoiceRect[0].y, s.userCfg.StopVoiceOnClick)
		if h22 := s.loadImage("obj/h022_000.bmp"); h22 != nil {
			for i := 0; i < 4; i++ {
				r := cfgCharRects[i]
				row := 0
				if s.userCfg.CharVoiceOn[i] {
					row = 2
				} else if s.isHovered(r) {
					row = 1
				}
				s.blitCell(h22, 4, 5, i, row, r.x, r.y)
			}
		}
		if tipImg == "" {
			tipImg, tipRows, tipRow, tipX = "obj/h004_003.bmp", 9, 0, 190
		}
	}

	// Tooltip clamped left of right menubar (X=1118)
	if tipImg != "" {
		if tip := s.loadImage(tipImg); tip != nil {
			tx := tipX
			if tx+tip.Bounds().Dx() > 1110 {
				tx = maxInt(10, 1110-tip.Bounds().Dx())
			}
			s.blitCell(tip, 1, tipRows, 0, tipRow, tx, 666)
		}
	}

	s.renderRightMenubar(5)
}

func (s *Session) handleConfigDrag(px, py int) {
	switch s.configTab {
	case 0: // 画面設定: MsgOpacity slider
		if cfgSliderBarRect(311).pad(12, 16).contains(px, py) {
			v := clampInt((px-155)*100/300, 0, 100)
			if v != s.userCfg.MsgOpacity {
				s.userCfg.MsgOpacity = v
				s.dirty = true
			}
		}
	case 1: // 文字・操作設定: WaitScale slider
		if cfgSliderBarRect(573).pad(12, 16).contains(px, py) {
			v := clampInt((px-155)*200/300, 0, 200)
			if v != s.userCfg.WaitScale {
				s.userCfg.WaitScale = v
				s.dirty = true
			}
		}
	case 2: // 音設定: 6 volume sliders
		for i := 0; i < 6; i++ {
			if cfgSliderBarRect(cfgVolBarYs[i]).pad(12, 14).contains(px, py) {
				v := clampInt((px-155)*100/300, 0, 100)
				if v != s.userCfg.Volumes[i] {
					s.userCfg.Volumes[i] = v
					if i == 0 || i == 1 {
						s.applyLiveBGMVolume()
					}
					s.dirty = true
				}
				return
			}
		}
	}
}

func (s *Session) handleConfigClick(px, py int) (core.Step, error) {
	if handled, st, err := s.handleRightMenubarClick(px, py); handled {
		return st, err
	}
	// 3 Tabs
	for t := 0; t < 3; t++ {
		if cfgTabRects[t].contains(px, py) {
			s.playClickSE()
			s.configTab = t
			s.dirty = true
			return s.step, nil
		}
	}
	// Top-right 3 Action buttons: 初期化 / 取り消し / 設定終了
	if cfgActionRects[0].contains(px, py) {
		s.playClickSE()
		s.userCfg = defaultUserConfig()
		s.kodawari = s.userCfg.Kodawari
		s.blindOff = s.userCfg.BlindOff
		s.applyLiveBGMVolume()
		s.saveUserConfig()
		s.dirty = true
		return s.step, nil
	}
	if cfgActionRects[1].contains(px, py) {
		s.playCancelSE()
		s.closeConfig(false)
		return s.step, nil
	}
	if cfgActionRects[2].contains(px, py) {
		s.playClickSE()
		s.closeConfig(true)
		return s.step, nil
	}

	switch s.configTab {
	case 0: // 画面設定
		for i := 0; i < 3; i++ {
			if cfgScreenModeRects[i].contains(px, py) {
				s.playClickSE()
				s.userCfg.ScreenMode = i
				s.dirty = true
				return s.step, nil
			}
		}
		for i := 0; i < 6; i++ {
			if cfgResRects[i].contains(px, py) {
				s.playClickSE()
				s.userCfg.Resolution = i
				s.dirty = true
				return s.step, nil
			}
		}
		for idx, gx := range cfgDispToggleXs {
			if (rect{gx, 233, 76, 30}).contains(px, py) {
				s.playClickSE()
				if idx == 0 {
					s.userCfg.EffectOn = true
				} else if idx == 1 {
					s.userCfg.WaitOn = true
				} else {
					s.userCfg.SkipWaitOnClick = true
				}
				s.dirty = true
				return s.step, nil
			}
			if (rect{gx + 81, 233, 76, 30}).contains(px, py) {
				s.playClickSE()
				if idx == 0 {
					s.userCfg.EffectOn = false
				} else if idx == 1 {
					s.userCfg.WaitOn = false
				} else {
					s.userCfg.SkipWaitOnClick = false
				}
				s.dirty = true
				return s.step, nil
			}
		}
		if cfgSliderLeftRect(313).contains(px, py) {
			s.playClickSE()
			s.userCfg.MsgOpacity = clampInt(s.userCfg.MsgOpacity-5, 0, 100)
			s.dirty = true
			return s.step, nil
		}
		if cfgSliderRightRect(313).contains(px, py) {
			s.playClickSE()
			s.userCfg.MsgOpacity = clampInt(s.userCfg.MsgOpacity+5, 0, 100)
			s.dirty = true
			return s.step, nil
		}
		if cfgSliderBarRect(311).contains(px, py) {
			s.playClickSE()
			s.userCfg.MsgOpacity = clampInt((px-155)*100/300, 0, 100)
			s.dirty = true
			return s.step, nil
		}
		for i := 0; i < 8; i++ {
			if cfgCheckRect(i).contains(px, py) {
				s.playClickSE()
				s.userCfg.CheckFlags[i] = !s.userCfg.CheckFlags[i]
				s.dirty = true
				return s.step, nil
			}
		}
		if cfgCameraRects[0].contains(px, py) {
			s.playClickSE()
			s.userCfg.CameraWork = true
			s.dirty = true
			return s.step, nil
		}
		if cfgCameraRects[1].contains(px, py) {
			s.playClickSE()
			s.userCfg.CameraWork = false
			s.dirty = true
			return s.step, nil
		}
		if s.hasBlindDLC {
			if cfgBlindRects[0].contains(px, py) {
				s.playClickSE()
				s.blindOff = false
				s.userCfg.BlindOff = false
				s.dirty = true
				return s.step, nil
			}
			if cfgBlindRects[1].contains(px, py) {
				s.playClickSE()
				s.blindOff = true
				s.userCfg.BlindOff = true
				s.dirty = true
				return s.step, nil
			}
		}
		if cfgKodawariRects[0].contains(px, py) {
			s.playClickSE()
			s.kodawari = true
			s.userCfg.Kodawari = true
			s.dirty = true
			return s.step, nil
		}
		if cfgKodawariRects[1].contains(px, py) {
			s.playClickSE()
			s.kodawari = false
			s.userCfg.Kodawari = false
			s.dirty = true
			return s.step, nil
		}

	case 1: // 文字・操作設定
		for i := 0; i < 4; i++ {
			if (rect{cfgSpeedXs[i], 126, 114, 30}).contains(px, py) {
				s.playClickSE()
				s.userCfg.TextSpeed = i
				s.dirty = true
				return s.step, nil
			}
			if (rect{cfgSpeedXs[i], 204, 114, 30}).contains(px, py) {
				s.playClickSE()
				s.userCfg.AutoSpeed = i
				s.dirty = true
				return s.step, nil
			}
		}
		if cfgSliderLeftRect(575).contains(px, py) {
			s.playClickSE()
			s.userCfg.WaitScale = clampInt(s.userCfg.WaitScale-10, 0, 200)
			s.dirty = true
			return s.step, nil
		}
		if cfgSliderRightRect(575).contains(px, py) {
			s.playClickSE()
			s.userCfg.WaitScale = clampInt(s.userCfg.WaitScale+10, 0, 200)
			s.dirty = true
			return s.step, nil
		}
		if cfgSliderBarRect(573).contains(px, py) {
			s.playClickSE()
			s.userCfg.WaitScale = clampInt((px-155)*200/300, 0, 200)
			s.dirty = true
			return s.step, nil
		}
		if cfgSkipRects[0].contains(px, py) {
			s.playClickSE()
			s.userCfg.SkipAll = false
			s.dirty = true
			return s.step, nil
		}
		if cfgSkipRects[1].contains(px, py) {
			s.playClickSE()
			s.userCfg.SkipAll = true
			s.dirty = true
			return s.step, nil
		}
		for i := 0; i < 2; i++ {
			if cfgKeyRects[i].contains(px, py) {
				s.playClickSE()
				s.userCfg.ConfirmKey = i
				s.dirty = true
				return s.step, nil
			}
		}
		for i := 0; i < 5; i++ {
			if cfgRClickRects[i].contains(px, py) {
				s.playClickSE()
				s.userCfg.RightClickAction = i
				s.dirty = true
				return s.step, nil
			}
		}
		for idx, pos := range cfgTextTogglePos {
			if (rect{pos[0], pos[1], 76, 30}).contains(px, py) {
				s.playClickSE()
				if idx == 0 {
					s.userCfg.PauseInactive = true
				} else if idx == 1 {
					s.userCfg.OnaholeOn = true
				} else {
					s.userCfg.EjacColorChange = true
				}
				s.dirty = true
				return s.step, nil
			}
			if (rect{pos[0] + 81, pos[1], 76, 30}).contains(px, py) {
				s.playClickSE()
				if idx == 0 {
					s.userCfg.PauseInactive = false
				} else if idx == 1 {
					s.userCfg.OnaholeOn = false
				} else {
					s.userCfg.EjacColorChange = false
				}
				s.dirty = true
				return s.step, nil
			}
		}

	case 2: // 音設定
		for i := 0; i < 6; i++ {
			changed := false
			if cfgSliderLeftRect(cfgVolArrowYs[i]).contains(px, py) {
				s.userCfg.Volumes[i] = clampInt(s.userCfg.Volumes[i]-5, 0, 100)
				changed = true
			} else if cfgSliderRightRect(cfgVolArrowYs[i]).contains(px, py) {
				s.userCfg.Volumes[i] = clampInt(s.userCfg.Volumes[i]+5, 0, 100)
				changed = true
			} else if cfgSliderBarRect(cfgVolBarYs[i]).contains(px, py) {
				s.userCfg.Volumes[i] = clampInt((px-155)*100/300, 0, 100)
				changed = true
			}
			if changed {
				s.playClickSE()
				if i == 0 || i == 1 {
					s.applyLiveBGMVolume()
				}
				s.dirty = true
				return s.step, nil
			}
			if cfgMuteRect(i).contains(px, py) {
				s.playClickSE()
				s.userCfg.Mutes[i] = !s.userCfg.Mutes[i]
				if i == 0 || i == 1 {
					s.applyLiveBGMVolume()
				}
				s.dirty = true
				return s.step, nil
			}
			if i > 0 && cfgTestRect(i).contains(px, py) {
				switch i {
				case 1:
					if s.cfg.TestBGM != "" {
						s.playBGM(s.cfg.TestBGM, 0.85, true)
					}
				case 2:
					if s.cfg.TestSE != "" {
						s.playUISE(s.cfg.TestSE, 0.90)
					}
				case 3:
					if s.cfg.TestSEH != "" {
						s.playUISE(s.cfg.TestSEH, 0.90)
					}
				case 4:
					if s.cfg.TestVoice != "" {
						s.playVoice(s.cfg.TestVoice, 1.0)
					}
				case 5:
					if s.cfg.TestBack != "" {
						s.playBGVoice(s.cfg.TestBack, 0.90, false, audioChBGVoiceBase+9)
					}
				}
				return s.step, nil
			}
		}
		if cfgStopVoiceRect[0].contains(px, py) {
			s.playClickSE()
			s.userCfg.StopVoiceOnClick = true
			s.dirty = true
			return s.step, nil
		}
		if cfgStopVoiceRect[1].contains(px, py) {
			s.playClickSE()
			s.userCfg.StopVoiceOnClick = false
			s.dirty = true
			return s.step, nil
		}
		for i := 0; i < 4; i++ {
			if cfgCharRects[i].contains(px, py) {
				s.playClickSE()
				s.userCfg.CharVoiceOn[i] = !s.userCfg.CharVoiceOn[i]
				s.dirty = true
				return s.step, nil
			}
		}
	}

	return s.step, nil
}

func (s *Session) hitConfigHoverKey(px, py int) string {
	for i := 0; i < 9; i++ {
		if rightMenuRect(i).contains(px, py) {
			return fmt.Sprintf("rm_%d", i)
		}
	}
	for t := 0; t < 3; t++ {
		if cfgTabRects[t].contains(px, py) {
			return fmt.Sprintf("cfg_tab_%d", t)
		}
	}
	for i := 0; i < 3; i++ {
		if cfgActionRects[i].contains(px, py) {
			return fmt.Sprintf("cfg_act_%d", i)
		}
	}
	switch s.configTab {
	case 0:
		for i := 0; i < 3; i++ {
			if cfgScreenModeRects[i].contains(px, py) {
				return fmt.Sprintf("cfg0_sm_%d", i)
			}
		}
		for i := 0; i < 6; i++ {
			if cfgResRects[i].contains(px, py) {
				return fmt.Sprintf("cfg0_res_%d", i)
			}
		}
		for i := 0; i < 8; i++ {
			if cfgCheckRect(i).contains(px, py) {
				return fmt.Sprintf("cfg0_chk_%d", i)
			}
		}
		if s.hasBlindDLC {
			for i := 0; i < 2; i++ {
				if cfgBlindRects[i].contains(px, py) {
					return fmt.Sprintf("cfg0_blind_%d", i)
				}
			}
		}
		for i := 0; i < 2; i++ {
			if cfgKodawariRects[i].contains(px, py) {
				return fmt.Sprintf("cfg0_kod_%d", i)
			}
		}
	case 1:
		for i := 0; i < 4; i++ {
			if (rect{cfgSpeedXs[i], 126, 114, 30}).contains(px, py) {
				return fmt.Sprintf("cfg1_ts_%d", i)
			}
			if (rect{cfgSpeedXs[i], 204, 114, 30}).contains(px, py) {
				return fmt.Sprintf("cfg1_as_%d", i)
			}
		}
		for i := 0; i < 5; i++ {
			if cfgRClickRects[i].contains(px, py) {
				return fmt.Sprintf("cfg1_rc_%d", i)
			}
		}
	case 2:
		for i := 0; i < 6; i++ {
			if cfgMuteRect(i).contains(px, py) {
				return fmt.Sprintf("cfg2_m_%d", i)
			}
			if i > 0 && cfgTestRect(i).contains(px, py) {
				return fmt.Sprintf("cfg2_t_%d", i)
			}
		}
		for i := 0; i < 4; i++ {
			if cfgCharRects[i].contains(px, py) {
				return fmt.Sprintf("cfg2_c_%d", i)
			}
		}
	}
	return ""
}

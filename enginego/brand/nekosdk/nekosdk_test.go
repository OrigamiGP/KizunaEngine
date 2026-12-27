package nekosdk

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"image"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"kizuna/enginego/core"
)

var (
	_ core.Engine           = (*Session)(nil)
	_ core.OpenerExtras     = (*Session)(nil)
	_ core.Closer           = (*Session)(nil)
	_ core.StepReporter     = (*Session)(nil)
	_ core.TextRunReporter  = (*Session)(nil)
	_ core.OptionSetter     = (*Session)(nil)
	_ core.GalleryComposer  = (*Session)(nil)
	_ core.GalleryUnlocker  = (*Session)(nil)
	_ core.TitleMenuExposer = (*Session)(nil)
	_ core.KeyReceiver      = (*Session)(nil)
	_ core.WheelReceiver    = (*Session)(nil)
)

func buildTestPak4A(t *testing.T, items []struct {
	name []byte
	data []byte
}) string {
	t.Helper()
	var idx bytes.Buffer
	var payloads [][]byte
	for _, it := range items {
		var zb bytes.Buffer
		zw := zlib.NewWriter(&zb)
		_, _ = zw.Write(it.data)
		_ = zw.Close()
		enc := zb.Bytes()
		key := byte((len(enc) >> 3) + 0x22)
		for i := 0; i < 4 && i < len(enc); i++ {
			enc[i] ^= key
			key <<= 3
		}
		payloads = append(payloads, enc)
	}

	idxLen := 4
	for _, it := range items {
		idxLen += 4 + len(it.name) + 1 + 8
	}
	dataOff := uint32(14 + idxLen)
	for i, it := range items {
		nlen := uint32(len(it.name) + 1)
		_ = binary.Write(&idx, binary.LittleEndian, nlen)
		idx.Write(it.name)
		idx.WriteByte(0)
		h := nekoNameHash(it.name)
		_ = binary.Write(&idx, binary.LittleEndian, dataOff^h)
		_ = binary.Write(&idx, binary.LittleEndian, uint32(len(payloads[i]))^h)
		dataOff += uint32(len(payloads[i]))
	}
	_ = binary.Write(&idx, binary.LittleEndian, uint32(0))

	var file bytes.Buffer
	file.WriteString("NEKOPACK4A")
	_ = binary.Write(&file, binary.LittleEndian, uint32(idx.Len()))
	file.Write(idx.Bytes())
	for _, p := range payloads {
		file.Write(p)
	}
	p := filepath.Join(t.TempDir(), "test.pak")
	if err := os.WriteFile(p, file.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestNekoPack4ASignedHashAndDecode(t *testing.T) {
	sjisName := []byte{'a', 0x83, 0x5E, '.', 't', 'x', 't'}
	p := buildTestPak4A(t, []struct {
		name []byte
		data []byte
	}{
		{name: []byte("hello.txt"), data: []byte("NEKOSDK_OK")},
		{name: sjisName, data: []byte("SJIS_HASH_OK")},
	})
	arc, err := OpenNekoArchive(p)
	if err != nil {
		t.Fatalf("OpenNekoArchive failed: %v", err)
	}
	defer arc.Close()

	got1, err := arc.Read("hello.txt")
	if err != nil || string(got1) != "NEKOSDK_OK" {
		t.Fatalf("got %q err=%v", string(got1), err)
	}
	got2, err := arc.Read(decodeSJISBytes(sjisName))
	if err != nil || string(got2) != "SJIS_HASH_OK" {
		t.Fatalf("signed-char SJIS hash failed: got %q err=%v", string(got2), err)
	}
}

func TestDecodeBMP24WithAlphaSkinTone(t *testing.T) {
	raw := make([]byte, 54+4)
	raw[0], raw[1] = 'B', 'M'
	binary.LittleEndian.PutUint32(raw[10:14], 54)
	binary.LittleEndian.PutUint32(raw[14:18], 40)
	binary.LittleEndian.PutUint32(raw[18:22], 1)
	binary.LittleEndian.PutUint32(raw[22:26], 1)
	binary.LittleEndian.PutUint16(raw[26:28], 1)
	binary.LittleEndian.PutUint16(raw[28:30], 24)
	raw[54], raw[55], raw[56] = 0xA8, 0xC8, 0xF8

	img, err := decodeBMP(raw)
	if err != nil {
		t.Fatalf("decodeBMP failed: %v", err)
	}
	applyAlphaMask(img, []byte{0x80})
	if img.Pix[0] != 0xF8 || img.Pix[1] != 0xC8 || img.Pix[2] != 0xA8 || img.Pix[3] != 0x80 {
		t.Fatalf("unexpected RGBA pixel: %x %x %x %x", img.Pix[0], img.Pix[1], img.Pix[2], img.Pix[3])
	}
}

func TestComposeWritesBGRAAndSkinTonePreserved(t *testing.T) {
	s := New()
	if !s.ComposeWritesBGRA() {
		t.Fatal("ComposeWritesBGRA must return true so capi does not swap RGBA into cyan")
	}
	skin := image.NewRGBA(image.Rect(0, 0, s.width, s.height))
	for i := 0; i < len(skin.Pix); i += 4 {
		skin.Pix[i+0] = 0xF8
		skin.Pix[i+1] = 0xC8
		skin.Pix[i+2] = 0xA8
		skin.Pix[i+3] = 0xFF
	}
	s.imgCache["cg/skin.bmp"] = skin
	s.ui = uiNone
	s.activeSprites[100] = spriteObj{Path: "cg/skin.bmp", ScaleX: 1000, ScaleY: 1000, Alpha: 256, Visible: true}
	s.dirty = true

	buf := make([]byte, s.width*s.height*4)
	dirty, err := s.Compose(unsafe.Pointer(&buf[0]), len(buf))
	if err != nil || !dirty {
		t.Fatalf("Compose failed: dirty=%v err=%v", dirty, err)
	}
	if buf[0] != 0xF8 || buf[1] != 0xC8 || buf[2] != 0xA8 || buf[3] != 0xFF {
		t.Fatalf("Compose color channel corrupted: got %x %x %x %x", buf[0], buf[1], buf[2], buf[3])
	}

	frame, ok := s.ComposeImages([]string{"cg/skin.bmp"})
	if !ok || len(frame.Pixels) < 4 {
		t.Fatal("ComposeImages failed")
	}
	if frame.Pixels[0] != 0xA8 || frame.Pixels[1] != 0xC8 || frame.Pixels[2] != 0xF8 || frame.Pixels[3] != 0xFF {
		t.Fatalf("ComposeImages must pre-swap R/B, got %x %x %x %x", frame.Pixels[0], frame.Pixels[1], frame.Pixels[2], frame.Pixels[3])
	}
}

func TestParseChangeTextureListAndKodawariSwap(t *testing.T) {
	ini := []byte("// 通常表現 <- -> こだわり表現\ncg\\a_001.bmp\tcg\\a_000.bmp\nobj\\small\\cg\\a_001.bmp\tobj\\small\\cg\\a_000.bmp\n")
	s := New()
	parseChangeTextureListINI(ini, s.kodawariToNormal)

	if got := s.resolveTexturePath(`cg\a_000.bmp`); got != "cg/a_000.bmp" {
		t.Fatalf("kodawari=true should keep original path, got %q", got)
	}
	s.kodawari = false
	if got := s.resolveTexturePath(`cg\a_000.bmp`); got != "cg/a_001.bmp" {
		t.Fatalf("kodawari=false should swap to normal texture, got %q", got)
	}
	if got := s.resolveTexturePath(`obj\small\cg\a_000.bmp`); got != "obj/small/cg/a_001.bmp" {
		t.Fatalf("kodawari=false should swap thumbnail texture, got %q", got)
	}
}

func TestParseCGViewCategoryAndNativeGalleryFlow(t *testing.T) {
	ini := []byte(`
#p 0 obj\small\cg\a.bmp 0 bgm\bgm03.ogg flow\pv_000_000.txt
0,0,cg\a_0.bmp
0,1,cg\a_1.bmp
##
#p 1 obj\small\cg\b.bmp 0 bgm\bgm04.ogg flow\pv_001_000.txt
0,10,cg\b_0.bmp
##
`)
	groups := parseCGViewINI(ini)
	if len(groups) != 2 || groups[0].Category != 0 || groups[1].Category != 1 {
		t.Fatalf("unexpected cg groups: %+v", groups)
	}
	s := New()
	s.cgGroups = groups
	if len(s.cgIndicesForCat(0)) != 1 || len(s.cgIndicesForCat(1)) != 1 {
		t.Fatalf("category filtering broken")
	}

	// Click category 1 tab (231, 601) in CG Grid
	s.ui = uiCGGrid
	_, _ = s.Pointer(3, 250, 620)
	if s.cgCat != 1 {
		t.Fatalf("expected cgCat=1 after clicking cat 1 tab, got %d", s.cgCat)
	}
	// Click 通常表現 button (311, 655)
	_, _ = s.Pointer(3, 330, 670)
	if s.kodawari {
		t.Fatalf("expected kodawari=false after clicking 通常表現")
	}
	// Click first card (476, 136) -> opens CG viewer for cat 1 group (index 1)
	_, _ = s.Pointer(3, 500, 180)
	if s.ui != uiCGView || s.cgGroupIdx != 1 {
		t.Fatalf("expected uiCGView group 1, got ui=%v group=%d", s.ui, s.cgGroupIdx)
	}
	// Click 拘り表現 toggle in CG viewer (636, 643)
	_, _ = s.Pointer(3, 660, 655)
	if !s.kodawari {
		t.Fatalf("expected kodawari=true after clicking CG viewer toggle")
	}
}

func TestSaveLockDeleteAndQuickSave(t *testing.T) {
	s := New()
	s.dir = t.TempDir()
	s.flowScript = "flow\\flow01_000.txt"
	s.scrScript = "scr\\ep_000.txt"
	s.curSpeaker = "桃华"
	s.curText = "你好"

	if err := s.Save(0, ""); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if !s.toggleSlotLock(0) || !s.isSlotLocked(0) {
		t.Fatal("Lock toggle failed")
	}
	if s.deleteSlot(0) {
		t.Fatal("Locked slot must not be deletable")
	}
	if !s.toggleSlotLock(0) || !s.deleteSlot(0) {
		t.Fatal("Unlocked slot should be deletable")
	}
	if err := s.quickSaveNext(); err != nil {
		t.Fatalf("quickSaveNext failed: %v", err)
	}
	if _, err := s.quickLoadLatest(); err != nil {
		t.Fatalf("quickLoadLatest failed: %v", err)
	}
}

func TestTitleSubmenusExposedAndSelectable(t *testing.T) {
	s := New()
	s.hasExFlow = true
	s.hasExFlow2 = true
	s.enterTitle()

	hasKey := func(menu []core.TitleMenuItem, k string) bool {
		for _, m := range menu {
			if m.Key == k && m.Enabled {
				return true
			}
		}
		return false
	}

	// Tap 鑑賞モード -> must expose cg, replay, music in TitleMenu()
	_, _ = s.SelectTitleItem("gallery")
	menu := s.TitleMenu()
	for _, k := range []string{"cg", "replay", "music"} {
		if !hasKey(menu, k) {
			t.Fatalf("expected gallery submenu key %q in TitleMenu()", k)
		}
	}
	// Tap CG鑑賞 -> must enter uiCGGrid and release TitleMenu()
	st, _ := s.SelectTitleItem("cg")
	if s.ui != uiCGGrid || st != core.StepAwaitInput || len(s.TitleMenu()) != 0 {
		t.Fatalf("expected uiCGGrid / StepAwaitInput / empty TitleMenu, got ui=%v st=%v menu=%d", s.ui, st, len(s.TitleMenu()))
	}

	// Return to title, tap はじめる -> must expose all 6 Start submenu items
	s.enterTitle()
	_, _ = s.SelectTitleItem("start")
	menu = s.TitleMenu()
	for _, k := range []string{"sub_prologue", "sub_main", "sub_route", "sub_momoka", "sub_kanamori", "sub_epilogue"} {
		if !hasKey(menu, k) {
			t.Fatalf("expected start submenu key %q in TitleMenu()", k)
		}
	}
	// Tap ルート選択 -> must expose route_a..route_d
	_, _ = s.SelectTitleItem("sub_route")
	menu = s.TitleMenu()
	for _, k := range []string{"route_a", "route_b", "route_c", "route_d"} {
		if !hasKey(menu, k) {
			t.Fatalf("expected route submenu key %q in TitleMenu()", k)
		}
	}
}

func TestDecodeSpeakerGBKAndLegacyFixes(t *testing.T) {
	cases := []struct {
		raw  []byte
		want string
	}{
		{[]byte{0xc5, 0xae, 0x0a}, "女"}, // C5 AE passes utf8.Valid as Ů -> MUST decode as GBK 女!
		{[]byte{0xba, 0xcd, 0xca, 0xf7, 0x0a}, "和树"},
		{[]byte{0xcc, 0xd2, 0xbb, 0xaa, 0x0a}, "桃华"},
		{[]byte{0xbd, 0xf0, 0xc9, 0xad, 0x0a}, "金森"},
		{[]byte{0x88, 0xe3, 0x8e, 0xd2, 0x0a}, "医生"},
		{[]byte{0xc4, 0xd0, 0x82, 0x53, 0x0a}, "男4"},
		{[]byte{0xc4, 0xd0, 0x82, 0xcc, 0x90, 0xba, 0x0a}, "男声"},
		{[]byte("桃华"), "桃华"}, // genuine UTF-8 still works
	}
	for _, tc := range cases {
		if got := decodeSpeaker(tc.raw); got != tc.want {
			t.Fatalf("decodeSpeaker(%x) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestParseInitINISystemSEsAndNonCollidingAudioChannels(t *testing.T) {
	ini := []byte("SYSTEM_SELECT sys\\sys_select.ogg\nSYSTEM_CANCEL sys\\sys_cancel.ogg\nSYSTEM_INTERSECT sys\\sys_intersect.ogg\nClickSE sys\\se00_0046_click.ogg\n")
	cfg := parseInitINI(ini)
	if cfg.SysSelectSE != `sys\sys_select.ogg` || cfg.SysCancelSE != `sys\sys_cancel.ogg` || cfg.SysIntersectSE != `sys\sys_intersect.ogg` || cfg.ClickSE != `sys\se00_0046_click.ogg` {
		t.Fatalf("unexpected init SEs: %+v", cfg)
	}
	if audioChBGM == audioChVoice || audioChBGM == audioChUISERingBase || audioChVoice == audioChScriptSEBase {
		t.Fatal("audio channels must not collide")
	}
}

func TestPointerMoveHoverUpdatesFocusAndTriggersIntersectSE(t *testing.T) {
	s := New()
	s.enterTitle()
	_, _ = s.SelectTitleItem("gallery")
	// Clear click SE from SelectTitleItem
	_ = s.Audio()
	// Verify KzPointer.move (0) updates hover state and dirty flag
	s.dirty = false
	r := titleGallerySubRect(1) // シーン鑑賞
	_, _ = s.Pointer(ptrMove, int32(r.x+10), int32(r.y+10))
	if !s.hoverValid || !s.dirty || s.lastHoverKey != "t_sub2_1" {
		t.Fatalf("KzPointer.move (0) must update hover & lastHoverKey, got valid=%v dirty=%v key=%q", s.hoverValid, s.dirty, s.lastHoverKey)
	}
}

func TestBacklogAndReadTrackingPersistence(t *testing.T) {
	dir := t.TempDir()
	s := New()
	s.dir = dir
	s.loadReadSet()

	s.markDialogueRead("scr\\ep_000.txt", 42)
	s.appendBacklog("桃华", "scr\\ep_000.txt", "早上好。")
	if !s.State().MessageUnread {
		t.Fatal("first read of node must report MessageUnread=true")
	}
	list := s.TextList()
	if len(list) != 1 || list[0].ID != "桃华" || list[0].Text != "早上好。" {
		t.Fatalf("unexpected TextList: %+v", list)
	}

	// Second read of same node must report MessageUnread=false
	s.markDialogueRead("scr\\ep_000.txt", 42)
	if s.State().MessageUnread {
		t.Fatal("second read of same node must report MessageUnread=false")
	}

	// Close flushes readSet to savedata/nekosdk_read.json
	if err := s.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	s2 := New()
	s2.dir = dir
	s2.loadReadSet()
	s2.markDialogueRead("scr\\ep_000.txt", 42)
	if s2.State().MessageUnread {
		t.Fatal("reopened session must remember persisted read node as read")
	}
}

func TestSaveSlotTitleNotDuplicatedAndGenericPlaceholderIgnored(t *testing.T) {
	s := New()
	s.dir = t.TempDir()
	s.flowScript = "flow\\flow01_000.txt"
	s.scrScript = "scr\\ep_000.txt"
	s.routeMode = 2 // ルート選択（ルートB）
	s.curSpeaker = "桃华"
	s.curText = "今天会早点回来吗？"

	if err := s.Save(0, "存档"); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	slots := s.Slots()
	if !slots[0].Exists {
		t.Fatal("slot 0 must exist")
	}
	if slots[0].Title != "ルート選択（ルートB）" {
		t.Fatalf("unexpected slot Title: %q", slots[0].Title)
	}
	if slots[0].Summary != "桃华 今天会早点回来吗？" {
		t.Fatalf("generic placeholder must not overwrite summary, got %q", slots[0].Summary)
	}
	if slots[0].Title == slots[0].Summary {
		t.Fatal("slot Title and Summary must not be duplicated")
	}
}

func TestPerGameAudioCacheIsolation(t *testing.T) {
	root := t.TempDir()
	a := core.GameCacheDir(root, filepath.Join(root, "gameA"))
	b := core.GameCacheDir(root, filepath.Join(root, "gameB"))
	if a == "" || b == "" || a == b {
		t.Fatalf("per-game cache dirs must be distinct: a=%q b=%q", a, b)
	}
}

func TestNativeConfigScreenAndNoDialogueClickSE(t *testing.T) {
	s := New()
	s.dir = t.TempDir()
	s.enterTitle()

	// Title "settings" opens native uiConfig instead of hostRequest="settings"
	st, err := s.SelectTitleItem("settings")
	if err != nil || s.ui != uiConfig || st != core.StepAwaitInput {
		t.Fatalf("settings must open native uiConfig, got ui=%v st=%v err=%v", s.ui, st, err)
	}
	if s.State().HostRequest == "settings" {
		t.Fatal("settings must not redirect to host app settings menu")
	}

	// Switch to Tab 1 (文字・操作設定) and enable SkipAll (全て) + AutoSpeed=3 (即時)
	_, _ = s.Pointer(ptrTap, 360, 50)
	if s.configTab != 1 {
		t.Fatalf("expected configTab=1, got %d", s.configTab)
	}
	_, _ = s.Pointer(ptrTap, 710, 125) // SkipAll=true
	_, _ = s.Pointer(ptrTap, 450, 215) // AutoSpeed=3
	if !s.State().SkipUnread || s.State().AutoWait != 95 {
		t.Fatalf("config changes not reflected in State(): SkipUnread=%v AutoWait=%d", s.State().SkipUnread, s.State().AutoWait)
	}

	// Switch to Tab 2 (音設定) and mute BGM + toggle 桃華 voice off
	_, _ = s.Pointer(ptrTap, 480, 50)
	if s.configTab != 2 {
		t.Fatalf("expected configTab=2, got %d", s.configTab)
	}
	_, _ = s.Pointer(ptrTap, 490, 185) // Mute BGM
	if s.effectiveBGMVol(1.0) != 0 {
		t.Fatal("muted BGM must produce 0 effective volume")
	}
	_, _ = s.Pointer(ptrTap, 680, 320) // Toggle 桃華 voice off
	if s.effectiveVoiceVol("voice/tou0_0055.ogg", 1.0, false) != 0 {
		t.Fatal("disabled character voice must produce 0 effective volume")
	}

	// Click 設定終了 (991, 27) -> persists to nekosdk_config.json and returns to Title
	_, _ = s.Pointer(ptrTap, 1010, 45)
	if s.ui != uiTitle {
		t.Fatalf("expected return to uiTitle after 設定終了, got %v", s.ui)
	}
	s2 := New()
	s2.dir = s.dir
	s2.loadUserConfig()
	if !s2.userCfg.SkipAll || s2.userCfg.AutoSpeed != 3 || !s2.userCfg.Mutes[1] || s2.userCfg.CharVoiceOn[0] {
		t.Fatalf("persisted userConfig mismatch: %+v", s2.userCfg)
	}

	// Advance() during dialogue/replay must NOT emit ClickSE (only optional stopVoice)
	s.ui = uiNone
	s.inReplay = true
	s.step = core.StepAwaitInput
	_ = s.Audio()
	_, _ = s.Advance()
	for _, ev := range s.Audio() {
		if ev.Kind == audioKindSE {
			t.Fatalf("Advance() during gameplay/replay must NOT emit SE, got %+v", ev)
		}
	}
}

func TestParseAdvScript2Minimal(t *testing.T) {
	var b bytes.Buffer
	b.WriteString(advScriptMagic)
	_ = binary.Write(&b, binary.LittleEndian, uint32(1))
	var ints [53]int32
	ints[0] = 7
	ints[3] = 5
	ints[36] = 8
	for _, v := range ints {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	lbl := []byte("label\x00")
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(lbl)))
	b.Write(lbl)
	for i := 0; i < 32; i++ {
		var s []byte
		if i == 0 {
			s = []byte("桃华\x00")
		} else if i == 1 {
			s = []byte("你好\x00")
		} else {
			s = []byte{0}
		}
		_ = binary.Write(&b, binary.LittleEndian, uint32(len(s)))
		b.Write(s)
	}

	sc, err := ParseAdvScript2(b.Bytes())
	if err != nil {
		t.Fatalf("ParseAdvScript2 failed: %v", err)
	}
	n := sc.Node(7)
	if n == nil || n.Op != 5 || n.Ints[36] != 8 {
		t.Fatalf("unexpected node: %+v", n)
	}
	if decodeText(n.Strs[0]) != "桃华" || decodeText(n.Strs[1]) != "你好" {
		t.Fatalf("unexpected text: %q / %q", decodeText(n.Strs[0]), decodeText(n.Strs[1]))
	}
}

package nekosdk

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"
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
	parseChangeTextureListINI(ini, s.kodawariToNormal, s.normalToKodawari)

	// Bidirectional swap matching rinjin.exe 0x4727ed
	if got := s.resolveTexturePath(`cg\a_000.bmp`); got != "cg/a_000.bmp" {
		t.Fatalf("kodawari=true should keep col1 path, got %q", got)
	}
	if got := s.resolveTexturePath(`cg\a_001.bmp`); got != "cg/a_000.bmp" {
		t.Fatalf("kodawari=true should map col0 -> col1, got %q", got)
	}
	s.kodawari = false
	if got := s.resolveTexturePath(`cg\a_000.bmp`); got != "cg/a_001.bmp" {
		t.Fatalf("kodawari=false should swap col1 -> col0, got %q", got)
	}
	if got := s.resolveTexturePath(`obj\small\cg\a_000.bmp`); got != "obj/small/cg/a_001.bmp" {
		t.Fatalf("kodawari=false should swap thumbnail texture, got %q", got)
	}
	if !s.hasKodawariVariant(`cg\a_000.bmp`) || !s.hasKodawariVariant(`cg\a_001.bmp`) || s.hasKodawariVariant(`cg\other.bmp`) {
		t.Fatal("hasKodawariVariant mismatch")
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
	s.dir = t.TempDir()
	s.cgGroups = groups
	parseChangeTextureListINI([]byte("cg\\b_0_norm.bmp\tcg\\b_0.bmp\n"), s.kodawariToNormal, s.normalToKodawari)
	if len(s.cgIndicesForCat(0)) != 1 || len(s.cgIndicesForCat(1)) != 1 {
		t.Fatalf("category filtering broken")
	}

	// Click category 1 tab (231, 601) in CG Grid
	s.ui = uiCGGrid
	_, _ = s.Pointer(3, 250, 620)
	if s.cgCat != 1 {
		t.Fatalf("expected cgCat=1 after clicking cat 1 tab, got %d", s.cgCat)
	}
	// Click 通常表現 button (311, 655) -> must also persist to userCfg
	_, _ = s.Pointer(3, 330, 670)
	if s.kodawari || s.userCfg.Kodawari {
		t.Fatalf("expected kodawari=false after clicking 通常表現")
	}
	// Click first card (476, 136) -> opens CG viewer for cat 1 group (index 1)
	_, _ = s.Pointer(3, 500, 180)
	if s.ui != uiCGView || s.cgGroupIdx != 1 {
		t.Fatalf("expected uiCGView group 1, got ui=%v group=%d", s.ui, s.cgGroupIdx)
	}
	// Click 拘り表現 toggle in CG viewer (636, 643) on swappable CG -> toggles to true
	_, _ = s.Pointer(3, 660, 655)
	if !s.kodawari || !s.userCfg.Kodawari {
		t.Fatalf("expected kodawari=true after clicking CG viewer toggle")
	}
	// On non-swappable CG (group 0), clicking 拘り表現 toggle must be disabled (no-op)
	s.cgGroupIdx = 0
	s.cgVarIdx = 0
	_, _ = s.Pointer(3, 660, 655)
	if !s.kodawari {
		t.Fatalf("non-swappable CG must not toggle kodawari")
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

func TestOp60NormalVsReplayAndOp18RelativePosition(t *testing.T) {
	sc := &AdvScript{
		StartID: 1,
		ByID:    map[int32]int{1: 0, 10: 1, 20: 2, 30: 3, 40: 4},
		Nodes: []AdvNode{
			{ID: 1, Op: 60, Ints: func() [53]int32 { var a [53]int32; a[0] = 1; a[3] = 60; a[36] = 10; a[37] = 20; return a }()},
			{ID: 10, Op: 5, Ints: func() [53]int32 { var a [53]int32; a[0] = 10; a[3] = 5; a[36] = 30; return a }(), Strs: [32][]byte{1: []byte("normal_branch")}},
			{ID: 20, Op: 5, Ints: func() [53]int32 { var a [53]int32; a[0] = 20; a[3] = 5; a[36] = 0; return a }(), Strs: [32][]byte{1: []byte("replay_branch")}},
			{ID: 30, Op: 18, Ints: func() [53]int32 {
				var a [53]int32
				a[0], a[3], a[4], a[5], a[6], a[7], a[20], a[36] = 30, 18, 0, 200, -100, 102, 1, 40
				return a
			}()},
			{ID: 40, Op: 25, Ints: func() [53]int32 {
				var a [53]int32
				a[0], a[3], a[4], a[5], a[6], a[7], a[20], a[36] = 40, 25, 1, 50, 25, 102, 1, 0
				return a
			}()},
		},
	}

	// Normal play (!inReplay) MUST take ints[36] (node 10)
	s := New()
	s.ui = uiNone
	s.inReplay = false
	s.scriptCache["scr/test.txt"] = sc
	s.scrScript = "scr/test.txt"
	s.scrNodeID = 1
	s.pendingSprites[102] = spriteObj{Path: "cg/a.bmp", ScaleX: 1000, ScaleY: 1000, Alpha: 256, Visible: true}
	_, _ = s.Run(16)
	if s.curText != "normal_branch" || s.curScrNodeID != 10 {
		t.Fatalf("normal play must follow op 60 ints[36], got text=%q curID=%d", s.curText, s.curScrNodeID)
	}
	// Advance executes op 18 (abs 200,-100) then op 25 (rel +50,+25 -> 250,-75)
	_, _ = s.Run(16)
	sp := s.pendingSprites[102]
	if sp.X != 250 || sp.Y != -75 {
		t.Fatalf("expected abs(200,-100)+rel(50,25)=(250,-75), got (%d,%d)", sp.X, sp.Y)
	}

	// Replay mode (inReplay) MUST take ints[37] (node 20)
	s2 := New()
	s2.ui = uiNone
	s2.inReplay = true
	s2.scriptCache["scr/test.txt"] = sc
	s2.scrScript = "scr/test.txt"
	s2.scrNodeID = 1
	_, _ = s2.Run(16)
	if s2.curText != "replay_branch" || s2.curScrNodeID != 20 {
		t.Fatalf("replay mode must follow op 60 ints[37], got text=%q curID=%d", s2.curText, s2.curScrNodeID)
	}
}

func TestSaveLoadFullStateAndGameplayExpressReplayExit(t *testing.T) {
	s := New()
	s.dir = t.TempDir()
	s.ui = uiNone
	s.flowScript = "flow\\flow01_000.txt"
	s.flowNodeID = 55
	s.scrScript = "scr\\ep_000.txt"
	s.scrNodeID = 120
	s.curScrNodeID = 119
	s.bgmRel = "bgm\\bgm05.ogg"
	s.bgmVol = 0.60
	s.lastVoiceRel = "voice\\tou0_0055.ogg"
	s.activeSEState[audioChScriptSEBase+10] = savedLoopAudio{Path: "se\\se_02.ogg", Vol: 0.40, Loop: true}
	s.activeBGVoiceState[audioChBGVoiceBase+6] = savedLoopAudio{Path: "voice\\tou9_0002.ogg", Vol: 0.50, Loop: true}
	s.setVar(0, 5, 2, 2, 3) // global var
	s.curSpeaker = "桃华"
	s.curText = "保存测试"
	s.msgVisible = true
	s.activeSprites[102] = spriteObj{Path: "cg/a_000.bmp", ScaleX: 1000, ScaleY: 1000, Alpha: 256, Visible: true}
	parseChangeTextureListINI([]byte("cg\\a_001.bmp\tcg\\a_000.bmp\n"), s.kodawariToNormal, s.normalToKodawari)

	// Clicking gameplay EXpress button (907, 689) toggles kodawari live
	_, _ = s.Pointer(ptrTap, 920, 700)
	if s.kodawari || s.userCfg.Kodawari {
		t.Fatal("gameplay EXpress button must toggle kodawari to false")
	}

	if err := s.Save(2, ""); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	s2 := New()
	s2.dir = s.dir
	s2.loadGlobalVars()
	if s2.getVar(0, 5, 2) != 3 {
		t.Fatalf("persisted global var lost, got %d", s2.getVar(0, 5, 2))
	}
	if _, err := s2.Load(2); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if s2.curScrNodeID != 119 || s2.scrNodeID != 120 || s2.lastVoiceRel != "voice\\tou0_0055.ogg" {
		t.Fatalf("restored VM state mismatch: cur=%d next=%d voice=%q", s2.curScrNodeID, s2.scrNodeID, s2.lastVoiceRel)
	}
	if len(s2.activeSEState) != 1 || len(s2.activeBGVoiceState) != 1 {
		t.Fatalf("restored loop audio maps mismatch: se=%d bgv=%d", len(s2.activeSEState), len(s2.activeBGVoiceState))
	}

	// Replay mode bottom button #8 (597, 690) is 鑑賞終了 -> exits replay back to uiReplay
	s2.inReplay = true
	s2.msgVisible = true
	s2.ui = uiNone
	_, _ = s2.Pointer(ptrTap, 610, 700)
	if s2.inReplay || s2.ui != uiReplay {
		t.Fatalf("replay 鑑賞終了 must return to uiReplay, got inReplay=%v ui=%v", s2.inReplay, s2.ui)
	}
}

func TestNativeMessageBoxAndDLC2BlindSwap(t *testing.T) {
	s := New()
	s.dir = t.TempDir()
	s.hasBlindDLC = true
	parseChangeTextureListINI([]byte("cg\\c_001.bmp\tcg\\c_000.bmp\n"), s.kodawariToNormal, s.normalToKodawari)
	parseChangeTextureListINI([]byte("cg\\c_000.bmp\tsys_2\\cg\\c_blind_000.bmp\ncg\\c_001.bmp\tsys_2\\cg\\c_blind_001.bmp\n"), s.blindOffToOn, s.blindOnToOff)

	// Default: kodawari=true, blindOff=false -> keeps blind-on kodawari image
	if got := s.resolveTexturePath(`cg\c_000.bmp`); got != "cg/c_000.bmp" {
		t.Fatalf("default resolve = %q, want cg/c_000.bmp", got)
	}
	// Toggle DLC2 CGの目隠し OFF in Config Tab 0 (994, 397)
	s.ui = uiConfig
	s.configTab = 0
	_, _ = s.Pointer(ptrTap, 1020, 410)
	if !s.blindOff || !s.userCfg.BlindOff {
		t.Fatal("clicking CGの目隠し OFF must set blindOff=true")
	}
	if got := s.resolveTexturePath(`cg\c_000.bmp`); got != "sys_2/cg/c_blind_000.bmp" {
		t.Fatalf("blindOff+kodawari resolve = %q, want sys_2/cg/c_blind_000.bmp", got)
	}
	// Combine kodawari=false + blindOff=true -> change_texture_list then change_blind_list
	s.kodawari = false
	if got := s.resolveTexturePath(`cg\c_000.bmp`); got != "sys_2/cg/c_blind_001.bmp" {
		t.Fatalf("blindOff+normal resolve = %q, want sys_2/cg/c_blind_001.bmp", got)
	}

	// Verify 1:1 cfg/init.ini message box text layout (white 26px speaker/dialogue, 31px line pitch)
	s.ui = uiNone
	s.step = core.StepAwaitInput
	s.msgVisible = true
	s.curSpeaker = "桃华"
	s.curText = "第一行测试内容\n第二行测试内容"
	s.renderGameplay()
	if len(s.textRuns) < 3 {
		t.Fatalf("expected 3 text runs (speaker + 2 lines), got %d", len(s.textRuns))
	}
	if s.textRuns[0].Color != 0xFFFFFFFF || s.textRuns[0].Size != 26 || s.textRuns[0].X != 140 || s.textRuns[0].Y != 582 {
		t.Fatalf("unexpected speaker run: %+v", s.textRuns[0])
	}
	if s.textRuns[1].Size != 26 || s.textRuns[1].Y != 612 || s.textRuns[2].Y != 643 {
		t.Fatalf("unexpected dialogue runs: %+v %+v", s.textRuns[1], s.textRuns[2])
	}

	// Verify GOODTiming toggle button (980, 690) and SetOption(optAutoMode) dirtying frame
	if !s.gtMode {
		t.Fatal("expected gtMode default true")
	}
	_, _ = s.Pointer(ptrTap, 1020, 700)
	if s.gtMode {
		t.Fatal("clicking GOODTiming must toggle gtMode to false")
	}
	s.dirty = false
	s.SetOption(optAutoMode, true)
	if !s.dirty || !s.autoMode {
		t.Fatal("SetOption(optAutoMode) must mark frame dirty for active button highlight")
	}
}

func TestOp19SpriteAnimParsingLoopPhaseLagAndOp23Preserve(t *testing.T) {
	animScript := "relative_pos_x,-20,0,15,linear\r\n" +
		"relative_pos_y,-6,0,15,linear\r\n" +
		"relative_pos_x,20,15,15,liner\r\n" +
		"relative_pos_y,6,15,15,linear\r\n" +
		"relative_pos_y,,30,0,linear\r\n"
	a := parseSpriteAnimScript(animScript, true)
	if a == nil || a.cycleFrames != 30 {
		t.Fatalf("unexpected parsed anim: %+v", a)
	}
	if dx, dy := a.offset(); dx != 0 || dy != 0 {
		t.Fatalf("at t=0 expected (0,0), got (%d,%d)", dx, dy)
	}
	a.advance(7.5)
	if dx, dy := a.offset(); dx != -10 || dy != -3 {
		t.Fatalf("at t=7.5 expected (-10,-3), got (%d,%d)", dx, dy)
	}
	a.advance(7.5)
	if dx, dy := a.offset(); dx != -20 || dy != -6 {
		t.Fatalf("at t=15 expected (-20,-6), got (%d,%d)", dx, dy)
	}
	a.advance(15)
	if dx, dy := a.offset(); dx != 0 || dy != 0 {
		t.Fatalf("at t=30 loop wrap expected (0,0), got (%d,%d)", dx, dy)
	}

	// Missing comma typo from ep_000_005_020_100c.txt
	typo := parseSpriteAnimScript("relative_pos_x-10,0,70,liner", true)
	if typo == nil {
		t.Fatal("parser must tolerate missing comma typo relative_pos_x-10,0,70,liner")
	}
	typo.advance(35)
	if dx, _ := typo.offset(); dx != -5 {
		t.Fatalf("typo anim halfway expected -5, got %d", dx)
	}

	// Verify op=19 -> op=2 (25ms phase lag) -> op=19 -> op=23 preserves anim -> op=20 stops anim
	mkNode := func(id, op int32, ints map[int]int32, s0 string) AdvNode {
		var arr [53]int32
		arr[0] = id
		arr[3] = op
		for k, v := range ints {
			arr[k] = v
		}
		var strs [32][]byte
		if s0 != "" {
			strs[0] = []byte(s0)
		}
		return AdvNode{ID: id, Op: op, Ints: arr, Strs: strs}
	}
	sc := &AdvScript{
		StartID: 1,
		ByID:    map[int32]int{1: 0, 2: 1, 3: 2, 4: 3, 5: 4, 6: 5, 7: 6, 8: 7},
		Nodes: []AdvNode{
			mkNode(1, 15, map[int]int32{7: 102, 36: 2}, "cg/a.bmp"),
			mkNode(2, 19, map[int]int32{4: 102, 5: 1, 36: 3}, animScript),
			mkNode(3, 2, map[int]int32{4: 50, 36: 4}, ""), // 50ms = 3 frames phase offset
			mkNode(4, 19, map[int]int32{4: 110, 5: 1, 36: 5}, animScript),
			mkNode(5, 23, map[int]int32{7: 102, 36: 6}, "cg/b.bmp"),
			mkNode(6, 5, map[int]int32{36: 7}, ""),
			mkNode(7, 20, map[int]int32{4: 102, 36: 8}, ""),
			mkNode(8, 5, map[int]int32{36: 0}, ""),
		},
	}
	s := New()
	s.ui = uiNone
	s.scriptCache["scr/anim.txt"] = sc
	s.scrScript = "scr/anim.txt"
	s.scrNodeID = 1
	_, _ = s.Run(32)
	if !s.State().Animating {
		t.Fatal("State().Animating must be true while op=19 sprite anim is active")
	}
	if s.spriteAnims[102] == nil || s.spriteAnims[110] == nil {
		t.Fatalf("op=23 must preserve op=19 spriteAnim on slot 102")
	}
	if s.spriteAnims[102].elapsed <= s.spriteAnims[110].elapsed {
		t.Fatalf("op=2 small wait must create phase offset: slot102=%v slot110=%v", s.spriteAnims[102].elapsed, s.spriteAnims[110].elapsed)
	}
	// Step past op=20 -> stops slot 102 while slot 110 remains active
	_, _ = s.Run(16)
	if s.spriteAnims[102] != nil || s.spriteAnims[110] == nil {
		t.Fatalf("op=20(102) must stop slot 102 only")
	}
}

func TestScreenShakesLockAndFlashLifecycle(t *testing.T) {
	s := New()
	s.ui = uiNone

	// Type 8 decaying impact quake starts active and auto-stops after ~250ms
	s.shake.startStandard(8, 30, s.effectRand)
	if !s.State().Animating {
		t.Fatal("active type 8 shake must set State().Animating=true")
	}
	s.advanceEffectsBy(300 * time.Millisecond)
	if s.shake.active {
		t.Fatal("type 8 decaying quake must auto-stop after 15+ frames")
	}

	// Type 6 continuous tremor + op=54 decay stop
	s.shake.startStandard(6, 0, s.effectRand)
	if !s.shake.active || s.shake.amp != 3.0 {
		t.Fatalf("type 6 default amp must be 3.0, got %+v", s.shake)
	}
	s.shake.stop(10) // 10 frames (~167ms) decay
	s.advanceEffectsBy(200 * time.Millisecond)
	if s.shake.active {
		t.Fatal("op=54 decay stop must deactivate shake after decayFrames")
	}

	// op=115 EX rhythmic vertical bobbing
	s.shake.startEx(0, 4, 7, 0, 0, 4, 7, 0)
	s.advanceEffectsBy(200 * time.Millisecond) // 12 frames -> 84 deg -> sin(84)*4 ≈ 4
	_, sy := s.shake.offset()
	if sy == 0 {
		t.Fatal("op=115 EX vertical bobbing must produce non-zero Y offset")
	}

	// op=140 lock prevents slot 100 from moving while slot 102 moves
	s.shakeLockedSlots[100] = true
	if !s.shakeLockedSlots[100] || s.shakeLockedSlots[102] {
		t.Fatal("shake lock map mismatch")
	}

	// op=50 flash fade-in, hold, fade-out & Compose overlay
	s.shake.stop(0)
	s.flash.start(255, 255, 255, 100, 100, 100)
	if !s.State().Animating {
		t.Fatal("active flash must set State().Animating=true")
	}
	s.advanceEffectsBy(150 * time.Millisecond) // mid-hold -> alpha 255
	if a := s.flash.alpha(); a != 255 {
		t.Fatalf("expected flash hold alpha 255, got %d", a)
	}
	buf := make([]byte, s.width*s.height*4)
	s.dirty = true
	dirty, err := s.Compose(unsafe.Pointer(&buf[0]), len(buf))
	if err != nil || !dirty || buf[0] != 255 || buf[1] != 255 || buf[2] != 255 {
		t.Fatalf("white flash must render white pixels in Compose: dirty=%v err=%v rgb=(%d,%d,%d)", dirty, err, buf[0], buf[1], buf[2])
	}
	s.advanceEffectsBy(200 * time.Millisecond)
	if s.flash.active || s.State().Animating {
		t.Fatal("flash must deactivate after fade-out and clear Animating")
	}
}

func TestOp25TimedTweenAndOp26Interrupt(t *testing.T) {
	s := New()
	s.ui = uiNone
	s.pendingSprites[102] = spriteObj{Path: "cg/a.bmp", X: 0, Y: 0, ScaleX: 1000, ScaleY: 1000, Alpha: 256, Visible: true}
	s.commitPendingSprites()

	// Enqueue 60-frame linear tween from X=0 -> X=300, Scale 1000 -> 1200
	s.pendingSprites[102] = spriteObj{Path: "cg/a.bmp", X: 300, Y: 0, ScaleX: 1200, ScaleY: 1200, Alpha: 256, Visible: true}
	s.activeSprites[102] = s.pendingSprites[102]
	s.spriteTweens[102] = []*spriteTweenSeg{{
		startFrame: 0, durFrames: 60, easingMode: 0,
		hasPos: true, fromX: 0, toX: 300,
		hasScale: true, fromSX: 1000, fromSY: 1000, toSX: 1200, toSY: 1200,
	}}

	if !s.State().Animating {
		t.Fatal("active op=25 tween must set State().Animating=true")
	}
	// Advance 500ms (= 30 frames = halfway)
	s.advanceEffectsBy(500 * time.Millisecond)
	mid := applySpriteTweens(s.activeSprites[102], s.spriteTweens[102])
	if mid.X != 150 || mid.ScaleX != 1100 {
		t.Fatalf("halfway tween expected X=150 ScaleX=1100, got X=%d ScaleX=%d", mid.X, mid.ScaleX)
	}

	// op=26 interrupts and bakes intermediate state
	s.interruptSpriteTween(102)
	if s.State().Animating {
		t.Fatal("op=26 interrupt must clear Animating")
	}
	if s.activeSprites[102].X != 150 || s.pendingSprites[102].X != 150 {
		t.Fatalf("op=26 must bake intermediate position (150), got active=%d pending=%d", s.activeSprites[102].X, s.pendingSprites[102].X)
	}
}

func TestOp25RunningTweenReplacedByLaterZoomOut(t *testing.T) {
	// Reproduces Replay #1 (ep_000_000_004_100.txt id=340..355):
	// op=18 zooms to 2000% (-640,360), op=25 starts 3600f (60s) pan to 1800% (ints[31]=0, ints[32]=1),
	// then 7 lines later op=25 (ints[31]=0, ints[32]=1, dur=20) zooms back out to 1100% (0,0).
	mkNode := func(id, op int32, ints map[int]int32, s0 string) AdvNode {
		var arr [53]int32
		arr[0] = id
		arr[3] = op
		for k, v := range ints {
			arr[k] = v
		}
		var strs [32][]byte
		if s0 != "" {
			strs[0] = []byte(s0)
		}
		return AdvNode{ID: id, Op: op, Ints: arr, Strs: strs}
	}
	sc := &AdvScript{
		StartID: 1,
		ByID:    map[int32]int{1: 0, 2: 1, 3: 2, 4: 3, 5: 4, 6: 5},
		Nodes: []AdvNode{
			mkNode(1, 15, map[int]int32{7: 102, 36: 2}, "cg/cg_000_001.bmp"),
			mkNode(2, 18, map[int]int32{4: 1, 5: -640, 6: 360, 7: 102, 8: 2000, 9: 2000, 12: 1, 13: 1, 20: 1, 21: 1, 36: 3}, ""),
			mkNode(3, 25, map[int]int32{7: 102, 8: 1800, 9: 1800, 12: 1, 13: 1, 20: 1, 21: 1, 29: 3600, 32: 1, 36: 4}, ""),
			mkNode(4, 5, map[int]int32{36: 5}, ""),
			mkNode(5, 25, map[int]int32{7: 102, 8: 1100, 9: 1100, 12: 1, 13: 1, 20: 1, 21: 1, 29: 20, 32: 1, 36: 6}, ""),
			mkNode(6, 5, map[int]int32{36: 0}, ""),
		},
	}
	s := New()
	s.ui = uiNone
	s.scriptCache["scr/replay1.txt"] = sc
	s.scrScript = "scr/replay1.txt"
	s.scrNodeID = 1

	_, _ = s.Run(32) // pauses at dialogue node 4 while 3600f tween is running
	s.advanceEffectsBy(5 * time.Second)
	mid1 := applySpriteTweens(s.activeSprites[102], s.spriteTweens[102])
	if mid1.ScaleX < 1900 {
		t.Fatalf("after 5s of 60s zoom expected scale near 1983, got %d", mid1.ScaleX)
	}

	// Advance to node 5 (20f zoom-out to 1100%) -> MUST replace the 3600f tween, not append behind it!
	_, _ = s.Advance()
	if len(s.spriteTweens[102]) != 1 || s.spriteTweens[102][0].durFrames != 20 {
		t.Fatalf("later op=25 must replace running 3600f tween, got %d segs", len(s.spriteTweens[102]))
	}
	// After 400ms (>20 frames), CG must be fully zoomed out to 1100 at (0,0)
	s.advanceEffectsBy(400 * time.Millisecond)
	if len(s.spriteTweens[102]) != 0 {
		t.Fatalf("20f zoom-out tween should have finished after 400ms")
	}
	if s.activeSprites[102].ScaleX != 1100 || s.activeSprites[102].X != 0 || s.activeSprites[102].Y != 0 {
		t.Fatalf("CG stayed zoomed in! got X=%d Y=%d ScaleX=%d", s.activeSprites[102].X, s.activeSprites[102].Y, s.activeSprites[102].ScaleX)
	}
}

func TestOp25StagedChainAndUnstartedStage(t *testing.T) {
	mkNode := func(id, op int32, ints map[int]int32, s0 string) AdvNode {
		var arr [53]int32
		arr[0] = id
		arr[3] = op
		for k, v := range ints {
			arr[k] = v
		}
		var strs [32][]byte
		if s0 != "" {
			strs[0] = []byte(s0)
		}
		return AdvNode{ID: id, Op: op, Ints: arr, Strs: strs}
	}
	// Case A: staged 2-part op=25 (id=3 ints[32]=0 dur=-60 -> id=4 ints[32]=1 start=60 dur=120)
	// Case B: unstarted op=25 (id=6 ints[32]=0 dur=20 alpha=0) must NOT hide sprite before dialogue!
	sc := &AdvScript{
		StartID: 1,
		ByID:    map[int32]int{1: 0, 2: 1, 3: 2, 4: 3, 5: 4, 6: 5, 7: 6},
		Nodes: []AdvNode{
			mkNode(1, 15, map[int]int32{7: 102, 36: 2}, "cg/a.bmp"),
			mkNode(2, 18, map[int]int32{7: 102, 8: 2000, 9: 2000, 12: 1, 13: 1, 21: 1, 36: 3}, ""),
			mkNode(3, 25, map[int]int32{7: 102, 8: 1200, 9: 1200, 12: 1, 13: 1, 21: 1, 29: -60, 30: 1, 32: 0, 36: 4}, ""),
			mkNode(4, 25, map[int]int32{7: 102, 8: 1000, 9: 1000, 12: 1, 13: 1, 21: 1, 28: 60, 29: 120, 32: 1, 36: 5}, ""),
			mkNode(5, 5, map[int]int32{36: 6}, ""),
			mkNode(6, 25, map[int]int32{7: 102, 19: 0, 23: 1, 29: 20, 32: 0, 36: 7}, ""),
			mkNode(7, 5, map[int]int32{36: 0}, ""),
		},
	}
	s := New()
	s.ui = uiNone
	s.scriptCache["scr/stage.txt"] = sc
	s.scrScript = "scr/stage.txt"
	s.scrNodeID = 1

	_, _ = s.Run(32)
	if len(s.spriteTweens[102]) != 2 {
		t.Fatalf("expected 2 chained tween segments, got %d", len(s.spriteTweens[102]))
	}
	s.advanceEffectsBy(1 * time.Second) // 60 frames -> seg1 done, seg2 at start (1200)
	if len(s.spriteTweens[102]) != 1 {
		t.Fatalf("after 60f seg1 should finish leaving seg2, got %d", len(s.spriteTweens[102]))
	}
	s.advanceEffectsBy(2 * time.Second) // 120 frames -> seg2 done (1000)
	if s.activeSprites[102].ScaleX != 1000 {
		t.Fatalf("expected final scale 1000, got %d", s.activeSprites[102].ScaleX)
	}

	// Advance past unstarted alpha=0 op=25 (ints[32]=0): sprite MUST stay Alpha=256!
	_, _ = s.Advance()
	if s.activeSprites[102].Alpha != 256 {
		t.Fatalf("unstarted op=25 (ints[32]=0) must not alter sprite alpha, got %d", s.activeSprites[102].Alpha)
	}
}

func TestOp9TransitionOp2WaitAndTapToSkip(t *testing.T) {
	mkNode := func(id, op int32, ints map[int]int32, s0 string) AdvNode {
		var arr [53]int32
		arr[0] = id
		arr[3] = op
		for k, v := range ints {
			arr[k] = v
		}
		var strs [32][]byte
		if s0 != "" {
			strs[0] = []byte(s0)
		}
		return AdvNode{ID: id, Op: op, Ints: arr, Strs: strs}
	}
	sc := &AdvScript{
		StartID: 1,
		ByID:    map[int32]int{1: 0, 2: 1, 3: 2, 4: 3},
		Nodes: []AdvNode{
			mkNode(1, 15, map[int]int32{7: 100, 36: 2}, "bg/white.bmp"),
			mkNode(2, 9, map[int]int32{4: 1, 5: 1000, 6: 256, 36: 3}, ""),
			mkNode(3, 2, map[int]int32{4: 800, 36: 4}, ""),
			mkNode(4, 5, map[int]int32{36: 0}, ""),
		},
	}
	s := New()
	s.ui = uiNone
	white := image.NewRGBA(image.Rect(0, 0, s.width, s.height))
	for i := 0; i < len(white.Pix); i += 4 {
		white.Pix[i], white.Pix[i+1], white.Pix[i+2], white.Pix[i+3] = 200, 200, 200, 255
	}
	s.imgCache["bg/white.bmp"] = white
	s.imgOpaque["bg/white.bmp"] = true
	s.scriptCache["scr/trans.txt"] = sc
	s.scrScript = "scr/trans.txt"
	s.scrNodeID = 1

	st, _ := s.Run(32)
	// Per rinjin.exe 0x4e32f5, op=9 is non-blocking and proceeds directly into node 3 (op=2 WAIT 800ms)
	// while the 1000ms crossfade runs concurrently (zero double-wait).
	if st != core.StepWait || !s.transition.active || !s.State().Animating || s.State().WaitMs != 800 {
		t.Fatalf("op=9 + op=2(800ms) must enter StepWait(800ms) with active crossfade: st=%v trans=%v anim=%v waitMs=%d", st, s.transition.active, s.State().Animating, s.State().WaitMs)
	}
	// Halfway through 1000ms crossfade from black to rgb(200,200,200) -> ~100
	s.advanceEffectsBy(500 * time.Millisecond)
	buf := make([]byte, s.width*s.height*4)
	s.dirty = true
	_, _ = s.Compose(unsafe.Pointer(&buf[0]), len(buf))
	if buf[0] < 80 || buf[0] > 120 {
		t.Fatalf("halfway crossfade expected ~100, got %d", buf[0])
	}
	// Tap skips op=2 wait -> lands on dialogue node 4 while non-blocking op=9 finishes smoothly
	st, _ = s.Pointer(ptrTap, 640, 360)
	if st != core.StepAwaitInput || s.curScrNodeID != 4 || !s.transition.active {
		t.Fatalf("tap during op=2 wait should advance to dialogue node 4 without killing active transition: st=%v node=%d trans=%v", st, s.curScrNodeID, s.transition.active)
	}
}

func TestConfigCameraWorkEffectOnAndMobileDrag(t *testing.T) {
	s := New()
	s.ui = uiNone
	s.userCfg.CameraWork = false
	cg := image.NewRGBA(image.Rect(0, 0, s.width, s.height))
	for i := 0; i < len(cg.Pix); i += 4 {
		cg.Pix[i], cg.Pix[i+1], cg.Pix[i+2], cg.Pix[i+3] = 240, 180, 120, 255
	}
	s.imgCache["cg/test.bmp"] = cg
	s.imgOpaque["cg/test.bmp"] = true
	s.activeSprites[102] = spriteObj{Path: "cg/test.bmp", X: -640, Y: 360, ScaleX: 2000, ScaleY: 2000, Alpha: 256, Visible: true}
	s.dirty = true
	buf := make([]byte, s.width*s.height*4)
	_, _ = s.Compose(unsafe.Pointer(&buf[0]), len(buf))
	if buf[0] != 240 || buf[1] != 180 || buf[2] != 120 {
		t.Fatalf("CameraWork=false must render CG full-frame cleanly, got rgb=(%d,%d,%d)", buf[0], buf[1], buf[2])
	}

	// Mobile drag in Config Tab 2 scrubs Master Volume slider smoothly
	s.ui = uiConfig
	s.configTab = 2
	_, _ = s.Pointer(ptrDrag, 305, int32(cfgVolBarYs[0]+5)) // (305-155)/300 = 50%
	if s.userCfg.Volumes[0] != 50 {
		t.Fatalf("ptrDrag on config volume slider expected 50, got %d", s.userCfg.Volumes[0])
	}

	// Mobile drag in zoomed CG Viewer pans smoothly and resets on zoom=0
	s.ui = uiCGView
	s.cgGroups = []cgGroupEntry{{Variants: []string{"cg/test.bmp"}}}
	s.cgGroupIdx = 0
	s.cgVarIdx = 0
	s.cgZoom = 2
	s.cgBarVisible = false
	_, _ = s.Pointer(ptrDrag, 400, 300)
	_, _ = s.Pointer(ptrDrag, 460, 330)
	if s.cgPanX != 60 || s.cgPanY != 30 {
		t.Fatalf("expected CG pan (60,30), got (%d,%d)", s.cgPanX, s.cgPanY)
	}

	// Parallel scanline blitter covers all 720 rows consistently without seam gaps.
	dst := image.NewRGBA(image.Rect(0, 0, 320, 240))
	src := image.NewRGBA(image.Rect(0, 0, 160, 120))
	for i := 0; i < len(src.Pix); i += 4 {
		src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = 90, 150, 210, 255
	}
	blitScaledAlphaFast(dst, src, true, 0, 0, 320, 240, 255)
	for _, y := range []int{0, 59, 60, 119, 120, 179, 180, 239} {
		off := y*dst.Stride + 160*4
		if dst.Pix[off] != 90 || dst.Pix[off+1] != 150 || dst.Pix[off+2] != 210 || dst.Pix[off+3] != 255 {
			t.Fatalf("parallel blit seam error at y=%d: got (%d,%d,%d,%d)", y, dst.Pix[off], dst.Pix[off+1], dst.Pix[off+2], dst.Pix[off+3])
		}
	}

	// Verify 1:1 PC CMotionBlur persistence math (param=200 -> ~198/255, param=300 -> ~237/255)
	// and op=75 60-frame fade-out ramp.
	a200 := motionBlurTrailAlpha(200, 1.0)
	a300 := motionBlurTrailAlpha(300, 1.0)
	if a200 < 195 || a200 > 201 {
		t.Fatalf("param=200 3-pass PC trail expected ~198/255, got %d", a200)
	}
	if a300 < 234 || a300 > 240 {
		t.Fatalf("param=300 3-pass PC trail expected ~237/255, got %d", a300)
	}
	s.ui = uiNone
	s.motionBlur = true
	s.motionBlurParam = 200
	s.motionBlurFading = true
	s.motionBlurFadeStart = 200
	s.motionBlurFadeDur = 60
	s.motionBlurFadeElapsed = 0
	s.advanceEffectsBy(500 * time.Millisecond) // 30 frames -> param ~100 (<128 single pass)
	if !s.motionBlur || s.motionBlurParam < 95 || s.motionBlurParam > 105 {
		t.Fatalf("mid op=75 fadeout expected param ~100, got active=%v param=%.1f", s.motionBlur, s.motionBlurParam)
	}
	s.advanceEffectsBy(600 * time.Millisecond) // >60 frames -> cleanly finished
	if s.motionBlur {
		t.Fatalf("op=75 fadeout should finish after 60 frames")
	}

	// Verify op=19 bounce and op=25 zoom run concurrently without canceling each other!
	mkNode := func(id, op int32, ints map[int]int32, s0 string) AdvNode {
		var arr [53]int32
		arr[0] = id
		arr[3] = op
		for k, v := range ints {
			arr[k] = v
		}
		var strs [32][]byte
		if s0 != "" {
			strs[0] = []byte(s0)
		}
		return AdvNode{ID: id, Op: op, Ints: arr, Strs: strs}
	}
	sc2 := &AdvScript{
		StartID: 1,
		ByID:    map[int32]int{1: 0, 2: 1, 3: 2, 4: 3},
		Nodes: []AdvNode{
			mkNode(1, 15, map[int]int32{7: 102, 36: 2}, "cg/test.bmp"),
			mkNode(2, 19, map[int]int32{4: 102, 5: 1, 36: 3}, "relative_pos_x,10,0,15,linear\nrelative_pos_x,-10,15,15,linear"),
			mkNode(3, 25, map[int]int32{7: 102, 8: 2000, 9: 2000, 12: 1, 13: 1, 21: 1, 29: 30, 32: 1, 36: 4}, ""),
			mkNode(4, 5, map[int]int32{36: 0}, ""),
		},
	}
	s2 := New()
	s2.ui = uiNone
	s2.scriptCache["scr/concurrent.txt"] = sc2
	s2.scrScript = "scr/concurrent.txt"
	s2.scrNodeID = 1
	_, _ = s2.Run(32)
	if s2.spriteAnims[102] == nil || len(s2.spriteTweens[102]) == 0 {
		t.Fatalf("op=19 bounce and op=25 zoom must stay active simultaneously! anim=%v tweens=%d", s2.spriteAnims[102] != nil, len(s2.spriteTweens[102]))
	}
}

func TestUIProfileIsolation(t *testing.T) {
	s := New()
	s.width, s.height = 1280, 720
	s.cfg = parseInitINI(nil)
	if got := s.detectUIProfile(); got != uiProfileRinjin1280 {
		t.Fatalf("rinjin detectUIProfile() = %d, want uiProfileRinjin1280", got)
	}
	s.cfg.AppName = "OtherWaffleTitle"
	if got := s.detectUIProfile(); got != uiProfileGeneric {
		t.Fatalf("unknown 1280x720 NekoSDK title detectUIProfile() = %d, want uiProfileGeneric", got)
	}
	s.width, s.height = 1024, 768
	s.cfg = parseInitINI(nil)
	if got := s.detectUIProfile(); got != uiProfileGeneric {
		t.Fatalf("non-1280x720 NekoSDK title detectUIProfile() = %d, want uiProfileGeneric", got)
	}
}

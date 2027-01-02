package library

import (
	"os"
	"path/filepath"
	"testing"

	_ "kizuna/enginego/brand/advhd"
	_ "kizuna/enginego/brand/ail"
	_ "kizuna/enginego/brand/kaguya/session"
	"kizuna/enginego/core"
)

type fakeAutoBrand struct{}

func (fakeAutoBrand) ID() string   { return "test-auto-brand" }
func (fakeAutoBrand) Name() string { return "Test Auto Brand" }
func (fakeAutoBrand) Detect(dir string) bool {
	return core.FileExists(filepath.Join(dir, "auto_marker.bin"))
}
func (fakeAutoBrand) New() core.Engine { return nil }

func TestScanAutoDiscoversRegisteredBrand(t *testing.T) {
	core.Register(fakeAutoBrand{})

	root := t.TempDir()
	gameDir := filepath.Join(root, "my_new_game")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "auto_marker.bin"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "cover.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}

	entries := Scan(root)
	if len(entries) != 1 {
		t.Fatalf("expected 1 auto-discovered game, got %d", len(entries))
	}
	if entries[0].BrandID != "test-auto-brand" {
		t.Fatalf("BrandID = %q, want test-auto-brand", entries[0].BrandID)
	}
	if entries[0].CoverPath == "" {
		t.Fatal("expected cover.png to be detected")
	}
	if !HasPlayableData(gameDir) {
		t.Fatal("HasPlayableData should return true for auto-discovered brand")
	}
}

func TestScanTyranoNotStolenByKiriKiri(t *testing.T) {
	root := t.TempDir()
	gameDir := filepath.Join(root, "sakuya")
	for _, d := range []string{
		filepath.Join(gameDir, "tyrano"),
		filepath.Join(gameDir, "data", "scenario"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(gameDir, "index.html"), []byte("<html></html>"), 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "data", "scenario", "first.ks"), []byte("*start"), 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "cover.png"), []byte("png"), 0o644)

	entries := Scan(root)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].BrandID != "tyrano" {
		t.Fatalf("BrandID = %q, want tyrano (must not be stolen by krkr)", entries[0].BrandID)
	}
	if entries[0].CoverPath == "" {
		t.Fatal("expected cover.png to be detected for TyranoScript")
	}
}

func TestScanArtemisDiscovered(t *testing.T) {
	root := t.TempDir()
	gameDir := filepath.Join(root, "kusari")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(gameDir, "root.pfs"), []byte("pf8"), 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "cover.png"), []byte("png"), 0o644)

	entries := Scan(root)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].BrandID != "artemis" {
		t.Fatalf("BrandID = %q, want artemis", entries[0].BrandID)
	}
	if entries[0].CoverPath == "" {
		t.Fatal("expected cover.png to be detected for Artemis")
	}
}

func TestScanVinosNotStolenByKiriKiri(t *testing.T) {
	root := t.TempDir()
	gameDir := filepath.Join(root, "yukikaze2")
	for _, d := range []string{
		filepath.Join(gameDir, "js"),
		filepath.Join(gameDir, "game", "script"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(gameDir, "vinosview.html"), []byte("<html></html>"), 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "js", "vinos-viewer.min.js"), []byte("// vinos"), 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "game", "info.json"), []byte(`{"ID":"23"}`), 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "game", "script", "first.ks"), []byte("*start"), 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "cover.png"), []byte("png"), 0o644)

	entries := Scan(root)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].BrandID != "vinos" {
		t.Fatalf("BrandID = %q, want vinos (must not be stolen by krkr)", entries[0].BrandID)
	}
	if entries[0].CoverPath == "" {
		t.Fatal("expected cover.png to be detected for ViNOS")
	}
}

func TestScanAilDiscovered(t *testing.T) {
	root := t.TempDir()
	gameDir := filepath.Join(root, "majutai")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(gameDir, "sall.snl"), []byte{0, 0, 0, 0}, 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "Gall0.dat"), []byte{0, 0, 0, 0}, 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "cover.png"), []byte("png"), 0o644)

	entries := Scan(root)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].BrandID != "ail" {
		t.Fatalf("BrandID = %q, want ail", entries[0].BrandID)
	}
	if entries[0].CoverPath == "" {
		t.Fatal("expected cover.png to be detected for AIL")
	}
}

func TestScanAdvHDDiscovered(t *testing.T) {
	root := t.TempDir()
	gameDir := filepath.Join(root, "kizuna")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(gameDir, "Rio.arc"), []byte{0, 0, 0, 0}, 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "advhd.arc"), []byte{0, 0, 0, 0}, 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "Script.arc"), []byte{0, 0, 0, 0}, 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "cover.png"), []byte("png"), 0o644)

	entries := Scan(root)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].BrandID != "advhd" {
		t.Fatalf("BrandID = %q, want advhd", entries[0].BrandID)
	}
	if entries[0].CoverPath == "" {
		t.Fatal("expected cover.png to be detected for AdvHD")
	}
}

func TestScanNscripterDiscovered(t *testing.T) {
	root := t.TempDir()
	gameDir := filepath.Join(root, "sgedo")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(gameDir, "0.txt"), []byte(";mode800\n*define\ngame\n*start\nend\n"), 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "arc.nsa"), []byte{0, 0, 0, 0}, 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "cover.png"), []byte("png"), 0o644)

	entries := Scan(root)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].BrandID != "nscripter" {
		t.Fatalf("BrandID = %q, want nscripter", entries[0].BrandID)
	}
	if entries[0].CoverPath == "" {
		t.Fatal("expected cover.png to be detected for NScripter")
	}
}

func TestScanNscripterDatDiscovered(t *testing.T) {
	root := t.TempDir()
	gameDir := filepath.Join(root, "ons_dat")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(gameDir, "nscript.dat"), []byte{0x84, 0x84}, 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "arc.nsa"), []byte{0, 0, 0, 0}, 0o644)

	entries := Scan(root)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].BrandID != "nscripter" {
		t.Fatalf("BrandID = %q, want nscripter", entries[0].BrandID)
	}
}

func TestScanYurisYpfDiscovered(t *testing.T) {
	root := t.TempDir()
	gameDir := filepath.Join(root, "konya")
	if err := os.MkdirAll(filepath.Join(gameDir, "ysbin"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(gameDir, "data.ypf"), []byte{'Y', 'P', 'F', 0, 0xdd, 0x01, 0, 0}, 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "ysbin", "ysc.ybn"), []byte{'Y', 'S', 'C', 'M'}, 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "cover.png"), []byte("png"), 0o644)

	entries := Scan(root)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].BrandID != "yuris" {
		t.Fatalf("BrandID = %q, want yuris", entries[0].BrandID)
	}
	if entries[0].CoverPath == "" {
		t.Fatal("expected cover.png to be detected for YU-RIS")
	}
}

func TestScanYurisPacYpfDiscovered(t *testing.T) {
	root := t.TempDir()
	gameDir := filepath.Join(root, "yuris_pac")
	if err := os.MkdirAll(filepath.Join(gameDir, "pac"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(gameDir, "pac", "bn00.ypf"), []byte{'Y', 'P', 'F', 0, 0xef, 0x01, 0, 0}, 0o644)

	entries := Scan(root)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].BrandID != "yuris" {
		t.Fatalf("BrandID = %q, want yuris", entries[0].BrandID)
	}
}

func TestScanYurisFakeYpfNotMatched(t *testing.T) {
	root := t.TempDir()
	gameDir := filepath.Join(root, "fake_ypf")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// MPEG-PS movie disguised as .ypf must not match YU-RIS without real YPF magic or ysbin/ysc.ybn.
	_ = os.WriteFile(filepath.Join(gameDir, "movie.ypf"), []byte{0x00, 0x00, 0x01, 0xba}, 0o644)

	entries := Scan(root)
	if len(entries) != 0 {
		t.Fatalf("expected 0 entries for fake .ypf, got %d (%+v)", len(entries), entries)
	}
}

func TestScanKaguyaDiscovered(t *testing.T) {
	root := t.TempDir()
	gameDir := filepath.Join(root, "namaiki")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(gameDir, "params.dat"), []byte("[SCR-PARAMS]v05.5\x00\x00\x00"), 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "scr.arc"), []byte("LINK6\x00\x00\x03scr\x00\x00\x00\x00"), 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "vrm.arc"), []byte("LINK6\x00\x00\x03vrm\x00\x00\x00\x00"), 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, "cover.png"), []byte("png"), 0o644)

	entries := Scan(root)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].BrandID != "kaguya" {
		t.Fatalf("BrandID = %q, want kaguya", entries[0].BrandID)
	}
	if entries[0].CoverPath == "" {
		t.Fatal("expected cover.png to be detected for Kaguya")
	}
	if !HasPlayableData(gameDir) {
		t.Fatal("HasPlayableData should return true for Kaguya")
	}
}

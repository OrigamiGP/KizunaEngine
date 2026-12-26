package library

import (
	"os"
	"path/filepath"
	"testing"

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

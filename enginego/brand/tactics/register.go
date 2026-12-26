package tactics

import (
	"os"
	"path/filepath"

	"kizuna/enginego/core"
)

type brand struct{}

func init() { core.Register(brand{}) }

func (brand) ID() string   { return "tactics" }
func (brand) Name() string { return "Tactics / Nexton (ARC)" }

func (brand) Detect(dir string) bool {
	binPath := filepath.Join(dir, "bin.arc")
	resPath := filepath.Join(dir, "res.arc")
	if !core.FileExists(binPath) || !core.FileExists(resPath) {
		return false
	}
	f, err := os.Open(binPath)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [16]byte
	if _, err := f.Read(magic[:]); err != nil {
		return false
	}
	return string(magic[:]) == "TACTICS_ARC_FILE"
}

func (brand) New() core.Engine { return New() }

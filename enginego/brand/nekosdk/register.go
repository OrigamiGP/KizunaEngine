package nekosdk

import (
	"os"
	"path/filepath"

	"kizuna/enginego/core"
)

type brand struct{}

func init() { core.Register(brand{}) }

func (brand) ID() string   { return "nekosdk" }
func (brand) Name() string { return "NekoSDK (Waffle)" }

func (brand) Detect(dir string) bool {
	cfgPath := filepath.Join(dir, "cfg.pak")
	flowPath := filepath.Join(dir, "flow.pak")
	if !core.FileExists(cfgPath) || !core.FileExists(flowPath) {
		return false
	}
	f, err := os.Open(cfgPath)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [10]byte
	if _, err := f.Read(magic[:]); err != nil {
		return false
	}
	return string(magic[:]) == "NEKOPACK4A"
}

func (brand) New() core.Engine { return New() }

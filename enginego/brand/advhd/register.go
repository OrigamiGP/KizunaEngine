package advhd

import (
	"os"
	"strings"

	"kizuna/enginego/core"
)

type brand struct{}

func init() { core.Register(brand{}) }

func (brand) ID() string   { return "advhd" }
func (brand) Name() string { return "WillPlus AdvHD" }

func (brand) Detect(dir string) bool {
	if !core.DirExists(dir) {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	var hasRio, hasCompanion bool
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		switch strings.ToLower(e.Name()) {
		case "rio.arc":
			hasRio = true
		case "advhd.arc", "rio1.arc", "script.arc", "sysgraphic.arc":
			hasCompanion = true
		}
	}
	return hasRio && hasCompanion
}

func (brand) New() core.Engine { return New() }

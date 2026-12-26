package flyingshine

import (
	"path/filepath"

	"kizuna/enginego/core"
)

type brand struct{}

func init() { core.Register(brand{}) }

func (brand) ID() string   { return "flyingshine" }
func (brand) Name() string { return "FlyingShine (DSF)" }

func (brand) Detect(dir string) bool {
	return core.FileExists(filepath.Join(dir, "script.pd")) &&
		core.FileExists(filepath.Join(dir, "cg.pd"))
}

func (brand) New() core.Engine { return New() }

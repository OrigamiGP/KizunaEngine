package ail

import (
	"os"
	"strings"

	"kizuna/enginego/core"
)

type brand struct{}

func init() { core.Register(brand{}) }

func (brand) ID() string   { return "ail" }
func (brand) Name() string { return "AIL (Team SOIF)" }

func (brand) Detect(dir string) bool {
	if !core.DirExists(dir) {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	var hasSall, hasGall0 bool
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		switch strings.ToLower(e.Name()) {
		case "sall.snl":
			hasSall = true
		case "gall0.dat":
			hasGall0 = true
		}
	}
	return hasSall && hasGall0
}

func (brand) New() core.Engine { return New() }

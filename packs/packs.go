// Package packs holds the rescue packs that come with Afterlife.
package packs

import (
	"embed"
	"fmt"
	"io/fs"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
)

//go:embed *.yaml
var files embed.FS

// All reads every pack.
func All() ([]*pack.Pack, error) {
	names, err := fs.Glob(files, "*.yaml")
	if err != nil {
		return nil, err
	}
	var out []*pack.Pack
	for _, name := range names {
		f, err := files.Open(name)
		if err != nil {
			return nil, err
		}
		p, err := pack.Read(f)
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out = append(out, p)
	}
	return out, nil
}

// Real leaves out the packs for made-up gadgets.
func Real() ([]*pack.Pack, error) {
	all, err := All()
	var out []*pack.Pack
	for _, p := range all {
		if !p.Gadget.Pretend {
			out = append(out, p)
		}
	}
	return out, err
}

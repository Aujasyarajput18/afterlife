package engine

import (
	"maps"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
)

// Memory is what an engine has to remember when the computer restarts:
// without it, numbers would start over, and a gadget could take new commands
// for old ones.
type Memory struct {
	Want   map[string]string            `json:"want,omitempty"`   // how the owner wants the gadget to be
	Is     map[string]string            `json:"is,omitempty"`     // how it last said it is
	Counts map[string]int64             `json:"counts,omitempty"` // numbers that go up all the time
	Kept   map[string]string            `json:"kept,omitempty"`   // values made up once and used again
	Said   map[string]map[string]string `json:"said,omitempty"`   // what the gadget said about itself
}

// Memory returns a copy of what the engine knows.
func (e *Engine) Memory() Memory {
	said := make(map[string]map[string]string, len(e.said))
	for name, fields := range e.said {
		said[name] = maps.Clone(fields)
	}
	return Memory{Want: maps.Clone(e.want), Is: maps.Clone(e.is), Counts: maps.Clone(e.counts), Kept: maps.Clone(e.kept), Said: said}
}

// Remember gives a new engine the memory of an earlier one.
func (e *Engine) Remember(m Memory) {
	for _, state := range []struct{ from, to map[string]string }{{m.Want, e.want}, {m.Is, e.is}} {
		for control, value := range state.from {
			if pack.Valid(control, value) {
				state.to[control] = value
			}
		}
	}
	maps.Copy(e.counts, m.Counts)
	maps.Copy(e.kept, m.Kept)
	for name, fields := range m.Said {
		for path, value := range fields {
			e.said.put(name, path, value)
		}
	}
}

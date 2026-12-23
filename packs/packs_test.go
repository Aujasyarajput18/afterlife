package packs

import "testing"

// Everybody trusts the packs that come with Afterlife, so nothing about them
// may be odd.
func TestPacks(t *testing.T) {
	all, err := All()
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, p := range all {
		if err := p.Check(); err != nil {
			t.Errorf("%s: %v", p.Gadget.Name, err)
		}
		if names[p.Gadget.Name] {
			t.Errorf("two packs are called %s", p.Gadget.Name)
		}
		names[p.Gadget.Name] = true
		if p.Gadget.Single {
			t.Errorf("%s only works for one gadget", p.Gadget.Name)
		}
		for _, l := range p.Links() {
			t.Errorf("%s: %s mentions %s", p.Gadget.Name, l.Where, l.Text)
		}
		if x := p.Proof; x == nil || x.Of == 0 || x.Right < x.Of {
			t.Errorf("%s has not proved itself: %+v", p.Gadget.Name, x)
		}
	}
}

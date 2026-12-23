package home

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/relay"
)

// written reports how often the files of a home were written while time
// passed, by name.
func (st *street) written(long time.Duration) map[string]int {
	st.t.Helper()
	was, n := map[string]os.FileInfo{}, map[string]int{}
	look := func() {
		filepath.Walk(st.dir, func(name string, now os.FileInfo, err error) error {
			if err == nil && !now.IsDir() {
				if old := was[name]; old == nil || !os.SameFile(old, now) {
					n[filepath.Base(name)]++
				}
				was[name] = now
			}
			return nil
		})
	}
	look()
	clear(n)
	for began := time.Now(); time.Since(began) < long; time.Sleep(time.Second) {
		look()
	}
	return n
}

// TestSpareTheCard makes sure that a day in which nothing happens is not
// written down. Memory cards wear out.
func TestSpareTheCard(t *testing.T) {
	for _, brand := range []string{"Plonk", "Glowbert"} {
		t.Run(brand, func(t *testing.T) {
			t.Parallel()
			onStreet(t, brand, func(st *street) {
				st.standBy()
				time.Sleep(11 * time.Minute)
				// It looks up its two names again and again, in turn.
				ask := func() {
					for _, name := range []string{"one.example", "two.example", "one.example"} {
						st.gadget.event(relay.Event{Kind: "lookup", Host: name})
					}
				}
				ask()
				time.Sleep(11 * time.Minute)
				stop := make(chan struct{})
				defer close(stop)
				go func() {
					for {
						select {
						case <-stop:
							return
						case <-time.After(20 * time.Second):
							ask()
						}
					}
				}()
				if n := st.written(3 * time.Hour); n[homeFile] > 0 || n[packFile] > 0 || n[memoryFile] > 18 {
					t.Errorf("in three quiet hours, files were written this often: %v", n)
				}
			})
		})
	}
}

// TestDamagedFiles has a computer that lost its power at the worst moment.
func TestDamagedFiles(t *testing.T) {
	onStreet(t, "Glowbert", func(st *street) {
		st.standBy()
		st.vanish()
		st.expect("afterlife", 5*time.Minute)
		st.works("afterlife")
		id := st.gadget.saved.ID
		st.unplug()
		st.home.Close()
		spoil := func(name, text string) {
			t.Helper()
			if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		path := func(name string) string { return filepath.Join(st.dir, "gadgets", id, name) }
		if _, err := os.Stat(path(memoryFile)); err != nil {
			t.Fatal(err)
		}

		// Without its memory, a gadget still works.
		spoil(path(memoryFile), `{"counts":{"a":`)
		st.boot()
		st.plugIn()
		st.expect("afterlife", 5*time.Minute)
		st.works("afterlife")
		st.unplug()
		st.home.Close()

		// Without its pack, it cannot be helped, but everything else goes on.
		spoil(path(packFile), "afterlife: 1\ngadget: {na")
		var said []string
		home, err := Open(Options{Net: st.house.Computer(), Dir: st.dir, Problem: func(s string) { said = append(said, s) }})
		if err != nil {
			t.Fatal(err)
		}
		if v := home.View(); len(v.Gadgets) != 1 || v.Gadgets[0].Mode != relay.Watch || v.Gadgets[0].Pack || v.Gadgets[0].Verdict != "" {
			t.Errorf("after the pack was lost: %+v", v.Gadgets)
		}
		if len(said) != 1 || !strings.Contains(said[0], "the rescue pack of It") {
			t.Errorf("it said %q", said)
		}
		home.Close()

		// If the list is damaged, there is still the one before it.
		const half = `{"afterlife_home":1,"gadgets":[{"id":`
		list := filepath.Join(st.dir, homeFile)
		spoil(list, half)
		said = nil
		if home, err = Open(Options{Net: st.house.Computer(), Dir: st.dir, Problem: func(s string) { said = append(said, s) }}); err != nil {
			t.Fatal(err)
		}
		if v := home.View(); len(v.Gadgets) != 1 || len(said) != 2 || !strings.Contains(said[0], "the version before it") {
			t.Errorf("after the list was damaged: %+v, and it said %q", v.Gadgets, said)
		}
		home.Close()

		// If both are, nothing is overwritten.
		spoil(list, half)
		spoil(list+before, "{}")
		if _, err := Open(Options{Net: st.house.Computer(), Dir: st.dir}); err == nil || !strings.HasSuffix(err.Error(), "home.json is damaged") {
			t.Errorf("a damaged list: %v", err)
		}
		if b, _ := os.ReadFile(list); string(b) != half {
			t.Errorf("the damaged list was replaced with %q", b)
		}
		spoil(list, `{"afterlife_home":2}`)
		if _, err := Open(Options{Net: st.house.Computer(), Dir: st.dir}); err == nil || !strings.Contains(err.Error(), "newer") {
			t.Errorf("a list from the future: %v", err)
		}

		// The street wants its home back.
		if err := os.Remove(list); err != nil {
			t.Fatal(err)
		}
		if st.home, err = Open(Options{Net: st.house.Computer(), Dir: st.dir}); err != nil {
			t.Fatal(err)
		}
		st.plugIn()
	})
}

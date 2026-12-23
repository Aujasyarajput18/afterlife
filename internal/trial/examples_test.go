package trial

import (
	"bytes"
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/learn"
	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/pretend"
	"github.com/Aujasyarajput18/afterlife/internal/record"
)

var update = flag.Bool("update", false, "make the example packs and recordings again")

// TestExamples keeps the examples in the repository honest: every example
// pack has to foresee its whole recording, and the recording still has to
// lead to a pack that does.
func TestExamples(t *testing.T) {
	for _, s := range pretend.Brands() {
		if !s.Rescuable() {
			continue
		}
		t.Run(s.Brand, func(t *testing.T) {
			name := strings.ToLower(s.Brand)
			packFile := filepath.Join("..", "..", "packs", "example-"+name+".yaml")
			recordingFile := filepath.Join("..", "..", "examples", name+".alrec")
			if *update {
				var o *Outcome
				synctest.Test(t, func(t *testing.T) {
					o = Run(t.Context(), s)
					time.Sleep(time.Minute)
				})
				res, x, err := learn.Prove(o.Recording, s.Brand+" "+s.Model, s.Kind, o.Recording.Started)
				if err != nil || x.Right < x.Of {
					t.Fatalf("%v, %+v", err, x)
				}
				g := &res.Pack.Gadget
				g.Brand, g.Model, g.Pretend = s.Brand, s.Model, true
				g.Notes = "An example. This gadget and its company are made up."
				o.Recording.Gadget = g.Name
				for file, w := range map[string]func(*bytes.Buffer) error{
					packFile:      func(b *bytes.Buffer) error { return res.Pack.Write(b) },
					recordingFile: func(b *bytes.Buffer) error { return o.Recording.Write(b) },
				} {
					var b bytes.Buffer
					if err := errors.Join(w(&b), os.WriteFile(file, b.Bytes(), 0o644)); err != nil {
						t.Fatal(err)
					}
				}
			}
			f, err := os.Open(recordingFile)
			if errors.Is(err, fs.ErrNotExist) {
				t.Skip("the recordings are not here")
			}
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			r, err := record.Read(f)
			if err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(packFile)
			if err != nil {
				t.Fatal(err)
			}
			p, err := pack.Read(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			fresh, err := learn.Learn(r, "again", "")
			if err != nil {
				t.Fatal(err)
			}
			for what, p := range map[string]*pack.Pack{"the example": p, "a new pack": fresh.Pack} {
				x, err := learn.Test(r, p)
				if err != nil {
					t.Fatal(err)
				}
				if x.Right < x.Of || x.Of < 20 {
					t.Errorf("%s foresees %d of %d", what, x.Right, x.Of)
				}
			}
		})
	}
}

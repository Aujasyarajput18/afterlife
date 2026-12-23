package pack

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/Aujasyarajput18/afterlife/internal/wire"
	"go.yaml.in/yaml/v3"
)

// TestGuide keeps docs/packs.md in step with the program.
func TestGuide(t *testing.T) {
	b, err := os.ReadFile("../../docs/packs.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	blocks := regexp.MustCompile("(?s)```yaml\n(.*?)```").FindAllStringSubmatch(text, -1)
	if len(blocks) != 2 {
		t.Fatalf("the guide has %d examples", len(blocks))
	}
	p, err := Read(strings.NewReader(blocks[0][1]))
	if err != nil {
		t.Fatalf("the first example: %v", err)
	}
	if can := p.Can(); len(can) != 1 || can[0] != "power" {
		t.Errorf("the first example can do %v", can)
	}
	splits := strings.Split("\n"+blocks[1][1], "\nsplit:")[1:]
	if len(splits) != 4 {
		t.Errorf("there are %d ways to split a connection", len(splits))
	}
	for _, s := range splits {
		var x struct{ Split *wire.Split }
		d := yaml.NewDecoder(strings.NewReader("split:" + s))
		d.KnownFields(true)
		if err := d.Decode(&x); err != nil {
			t.Errorf("%s: %v", s, err)
		} else if err := checkSplit(x.Split); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	for _, m := range wire.Methods {
		if !strings.Contains(text, "`"+m.Name+"`") {
			t.Errorf("the guide does not mention the checksum %s", m.Name)
		}
	}
	for _, c := range append(append([]string{}, ColorStyles...), ColorParts...) {
		if !strings.Contains(text, c+"`") {
			t.Errorf("the guide does not mention the color style %s", c)
		}
	}
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type)
	walk = func(x reflect.Type) {
		for x.Kind() == reflect.Pointer || x.Kind() == reflect.Slice || x.Kind() == reflect.Map {
			x = x.Elem()
		}
		if x.Kind() != reflect.Struct || seen[x] {
			return
		}
		seen[x] = true
		for i := range x.NumField() {
			f := x.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			if name != "" && !regexp.MustCompile("[`{ ]"+regexp.QuoteMeta(name)+"[:`]").MatchString(text) {
				t.Errorf("the guide does not mention %s of %s", name, x.Name())
			}
			walk(f.Type)
		}
	}
	walk(reflect.TypeOf(Pack{}))
}

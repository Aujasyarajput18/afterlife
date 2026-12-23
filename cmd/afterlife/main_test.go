package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
)

// say runs a command as if it had been typed.
func say(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := start(t.Context(), args, &out)
	return out.String(), err
}

func example(kind, brand string) string {
	if kind == "pack" {
		return filepath.Join("..", "..", "packs", "example-"+brand+".yaml")
	}
	return filepath.Join("..", "..", "examples", brand+".alrec")
}

func TestHelp(t *testing.T) {
	for _, args := range [][]string{nil, {"help"}, {"--help"}, {"-h"}} {
		out, err := say(t, args...)
		if err != nil {
			t.Errorf("%q: %v", args, err)
		}
		for _, c := range commands() {
			if !strings.Contains(out, c.about) {
				t.Errorf("%q does not explain %s", args, c.name)
			}
		}
	}
	if _, err := say(t, "dance"); err == nil || !strings.Contains(err.Error(), `"dance"`) {
		t.Errorf("an unknown command: %v", err)
	}
	for _, c := range commands() {
		if _, err := say(t, c.name, "--help"); !errors.Is(err, flag.ErrHelp) && c.name != "version" {
			t.Errorf("%s --help: %v", c.name, err)
		}
	}
}

func TestParse(t *testing.T) {
	for _, args := range [][]string{{"a", "b", "-o", "c"}, {"-o", "c", "a", "b"}, {"a", "--o=c", "b"}} {
		f := flag.NewFlagSet("", flag.ContinueOnError)
		f.SetOutput(io.Discard)
		o := f.String("o", "", "")
		if got, err := parse(f, args, 2); err != nil || !slices.Equal(got, []string{"a", "b"}) || *o != "c" {
			t.Errorf("%q became %q, %q (%v)", args, got, *o, err)
		}
	}
	f := flag.NewFlagSet("", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	if _, err := parse(f, []string{"a"}, 2); err == nil {
		t.Error("a missing file was not noticed")
	}
	if _, err := parse(f, []string{"a"}, 0); err == nil {
		t.Error("something that does not belong there was not noticed")
	}
}

func TestPacksAreListed(t *testing.T) {
	out, err := say(t, "packs")
	if err != nil || !strings.Contains(out, "Glowbert Color Bulb") || !strings.Contains(out, "made-up") {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestInspect(t *testing.T) {
	out, err := say(t, "inspect", example("pack", "lumpkin"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Lumpkin Bedside Lamp (bulb)", "This gadget is made up", "power, brightness, temperature", "port 8081 (websocket)", "the current time", "Nobody can explain"} {
		if !strings.Contains(out, want) {
			t.Errorf("the pack's explanation lacks %q:\n%s", want, out)
		}
	}
	out, err = say(t, "inspect", example("recording", "tinwatt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"A recording of Tinwatt Mini Plug", "passwords", "you chose power on"} {
		if !strings.Contains(out, want) {
			t.Errorf("the recording's explanation lacks %q:\n%s", want, out)
		}
	}
	for _, text := range []string{"", "{", "{}", "hello", "afterlife: 99\n", "\x00\x01\x02"} {
		name := filepath.Join(t.TempDir(), "nonsense")
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := say(t, "inspect", name); err == nil {
			t.Errorf("%q was explained: %s", text, out)
		}
	}
	if _, err := say(t, "inspect", "does-not-exist"); err == nil {
		t.Error("a file that does not exist was explained")
	}
}

func TestLearnAndProve(t *testing.T) {
	name := filepath.Join(t.TempDir(), "mine.yaml")
	out, err := say(t, "learn", example("recording", "plonk"), "-o", name, "--name", "Kitchen kettle plug")
	if err != nil || !strings.Contains(out, "can be rescued") || !strings.Contains(out, "Hidden test: ") {
		t.Fatalf("%v\n%s", err, out)
	}
	p, err := openPack(name)
	if err != nil || p.Gadget.Name != "Kitchen kettle plug" || p.Gadget.Kind != "plug" {
		t.Fatalf("%v, %+v", err, p)
	}
	if out, err := say(t, "prove", name, example("recording", "plonk")); err != nil {
		t.Errorf("the pack does not foresee its own recording: %v\n%s", err, out)
	}
	if out, err := say(t, "prove", example("pack", "plonk"), example("recording", "tinwatt")); err == nil || !strings.Contains(out, "0 of ") {
		t.Errorf("a pack for another gadget passed: %v\n%s", err, out)
	}
	// Without -o, nothing but the pack is printed, so that it can be piped.
	out, err = say(t, "learn", example("recording", "tinwatt"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pack.Read(strings.NewReader(out)); err != nil {
		t.Errorf("what was printed is not a pack: %v\n%s", err, out)
	}
	if _, err := say(t, "learn", example("recording", "tinwatt"), "--kind", "toaster"); err == nil {
		t.Error("a toaster was learned")
	}
}

func TestKey(t *testing.T) {
	t.Setenv("AFTERLIFE_KEY", "")
	dir := filepath.Join(t.TempDir(), "new", "folder")
	if _, err := say(t, "key", "--data", dir); err == nil || !strings.Contains(err.Error(), "there is no key") {
		t.Errorf("before there is a key: %v", err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("asking for the key left something behind")
	}
	k, where, err := theKey(dir)
	if err != nil || len(k) < 20 {
		t.Fatalf("%q, %v", k, err)
	}
	if again, _, err := theKey(dir); err != nil || again != k || where != "in "+filepath.Join(dir, "key.txt") {
		t.Errorf("the key changed from %q to %q (%v)", k, again, err)
	}
	if shown, err := say(t, "key", "--data", dir); err != nil || shown != k+"\n" {
		t.Errorf("the command shows %q, not %q (%v)", shown, k, err)
	}
	if i, err := os.Stat(filepath.Join(dir, "key.txt")); err != nil || i.Mode().Perm()&0o077 != 0 {
		t.Errorf("others can read the key: %v, %v", i.Mode(), err)
	}
	if other, _, _ := theKey(t.TempDir()); other == k {
		t.Error("two homes have the same key")
	}
	t.Setenv("AFTERLIFE_KEY", "short")
	if _, _, err := theKey(dir); err == nil {
		t.Error("a short key was taken")
	}
	t.Setenv("AFTERLIFE_KEY", "a much longer one")
	if k, where, err := theKey(dir); err != nil || k != "a much longer one" || where != "set by AFTERLIFE_KEY" {
		t.Errorf("%q, %v", k, err)
	}
}

func TestRunRefuses(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	dir := filepath.Join(t.TempDir(), "data")
	for what, args := range map[string][]string{
		"is Afterlife running already?":             {"--at", taken.Addr().String()},
		"--address should look like":                {"--at", "127.0.0.1:0", "--address", "router"},
		`not "dns.example"`:                         {"--at", "127.0.0.1:0", "--address", "127.0.0.1", "--dns", "dns.example"},
		"leads back to Afterlife":                   {"--at", "127.0.0.1:0", "--address", "192.0.2.1", "--dns", "9.9.9.9, 192.0.2.1"},
		`"70000" is not a port`:                     {"--at", "127.0.0.1:0", "--ports", "8081,70000"},
		`there is nothing to do with "everything"`:  {"everything"},
		"flag provided but not defined: -frobinate": {"--frobinate"},
	} {
		_, err := say(t, append([]string{"run", "--data", dir}, args...)...)
		if err == nil || !strings.Contains(err.Error(), what) {
			t.Errorf("%q: %v", args, err)
		}
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the data folder was touched all the same")
	}
}

func TestLocal(t *testing.T) {
	for at, want := range map[string]bool{
		"127.0.0.1:5252": true, "localhost:5252": true, "[::1]:5252": true, "127.0.0.9:1": true,
		":5252": false, "0.0.0.0:5252": false, "192.168.1.10:5252": false, "[::]:5252": false, "nonsense": false,
	} {
		if local(at) != want {
			t.Errorf("local(%q) is %v", at, !want)
		}
	}
}

func TestSurroundings(t *testing.T) {
	n, err := surroundings(context.Background(), "192.0.2.10", "9.9.9.9,192.0.2.5:5353", 0, func(string) {})
	if err != nil || !slices.Equal(n.DNS, []string{"9.9.9.9:53", "192.0.2.5:5353"}) || n.Address().String() != "192.0.2.10" {
		t.Errorf("%+v, %v", n, err)
	}
}

// TestRunning tells Afterlife from other programs that use its port.
func TestRunning(t *testing.T) {
	many := strings.Repeat(`{"id":"0123456789ab","name":"Lamp"},`, 500)
	for body, want := range map[string]bool{
		`{"gadgets":[` + many + `{}],"version":"1.0.0"}`:        true,
		`{"gadgets":[],"version":"1.0.0","demo":{"things":[]}}`: false,
		`{"error":"this dashboard needs its key"}`:              false,
		`<html>"version" 7 of something else`:                   false,
		``:                                                      false,
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body) }))
		if got := running(t.Context(), s.Listener.Addr().String()); got != want {
			t.Errorf("%.60s… is Afterlife: %v", body, got)
		}
		s.Close()
		if running(t.Context(), s.Listener.Addr().String()) {
			t.Error("nobody is Afterlife")
		}
	}
}

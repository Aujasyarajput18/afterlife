package record

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestRoundTrip(t *testing.T) {
	var file bytes.Buffer
	c, err := NewRecorder("lamp", &file)
	if err != nil {
		t.Fatal(err)
	}
	c.Lookup("iot.example")
	n := c.Open("iot.example", 443, true)
	c.Said(n, Up, []byte(`{"a":"<b>"}`))
	c.Said(n, Down, []byte{0x55, 0xaa, 0})
	c.Mark("power", "on", time.Now())
	c.Closed(n, "gadget")
	c.Refused("other.example", 8883)

	live := c.Recording()
	var again bytes.Buffer
	if err := live.Write(&again); err != nil {
		t.Fatal(err)
	}
	if again.String() != file.String() {
		t.Fatalf("the live file and the saved one differ:\n%s\n%s", file.String(), again.String())
	}
	if !strings.Contains(file.String(), `<b>`) {
		t.Error("text should stay readable")
	}
	r, err := Read(&file)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Events) != 7 || string(r.Events[2].Data()) != `{"a":"<b>"}` || !bytes.Equal(r.Events[3].Data(), []byte{0x55, 0xaa, 0}) {
		t.Fatalf("got %+v", r.Events)
	}
	if m := r.Marks(); len(m) != 1 || m[0].Value != "on" {
		t.Fatalf("marks: %+v", m)
	}
	if !r.Started.Equal(live.Started) {
		t.Error("the start time changed")
	}
}

func TestDamagedFiles(t *testing.T) {
	head := `{"afterlife_recording":1,"started":"2026-01-01T00:00:00Z"}` + "\n"
	r, err := Read(strings.NewReader(head + `{"t":1,"e":"mark","control":"power","value":"on"}` + "\n" + `{"t":2,"e":"ma`))
	if err != nil || len(r.Events) != 1 {
		t.Fatalf("a half-written last line should be ignored: %v %v", r, err)
	}
	for name, text := range map[string]string{
		"empty":        "",
		"other json":   `{"hello":1}`,
		"not json":     "hello",
		"newer format": `{"afterlife_recording":9,"started":"2026-01-01T00:00:00Z"}`,
		"broken line":  head + "{\n{}\n",
		"bad time":     head + `{"t":-5,"e":"up"}` + "\n",
	} {
		if _, err := Read(strings.NewReader(text)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestUntil(t *testing.T) {
	r := &Recording{Started: time.Now(), Events: []Event{{At: 1}, {At: 2}, {At: 3}}}
	if n := len(r.Until(2).Events); n != 1 {
		t.Errorf("Until(2) kept %d events", n)
	}
	if n := len(r.Until(9).Events); n != 3 {
		t.Errorf("Until(9) kept %d events", n)
	}
}

func FuzzRead(f *testing.F) {
	f.Add([]byte(`{"afterlife_recording":1,"started":"2026-01-01T00:00:00Z"}` + "\n" + `{"t":1,"e":"up","c":1,"hex":"zz"}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := Read(bytes.NewReader(b))
		if err != nil {
			return
		}
		for i := range r.Events {
			r.Events[i].Data()
			r.Time(&r.Events[i])
		}
	})
}

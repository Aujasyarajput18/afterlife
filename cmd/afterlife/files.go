package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/home"
	"github.com/Aujasyarajput18/afterlife/internal/learn"
	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/record"
	"github.com/Aujasyarajput18/afterlife/packs"
)

func openPack(name string) (*pack.Pack, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	p, err := pack.Read(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return p, nil
}

func openRecording(name string) (*record.Recording, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r, err := record.Read(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return r, nil
}

func runLearn(_ context.Context, args []string, out io.Writer) error {
	f := flags("learn")
	to := f.String("o", "", "the `file` to write the pack to; without it, the pack is printed")
	name := f.String("name", "", "what the gadget is called in the shop, such as \"Glowbert Color Bulb\"")
	kind := f.String("kind", "", "plug or bulb, if Afterlife should not decide by itself")
	files, err := parse(f, args, 1)
	if err != nil {
		return err
	}
	if *kind != "" && *kind != "plug" && *kind != "bulb" {
		return errors.New("--kind is either plug or bulb")
	}
	r, err := openRecording(files[0])
	if err != nil {
		return err
	}
	if *name == "" {
		*name = "Unnamed gadget"
	}
	res, exam, err := learn.Prove(r, *name, *kind, time.Now())
	if err != nil && !errors.Is(err, learn.ErrNoExam) {
		return err
	}
	say := io.Writer(os.Stderr) // so that the pack can go into a file or another program
	if *to != "" {
		say = out
	}
	fmt.Fprintln(say, map[string]string{
		learn.Ready:   "This gadget can be rescued.",
		learn.Partly:  "Some of what the app does can be rescued.",
		learn.Unsure:  "Perhaps this gadget can be rescued. Only a try with it can tell.",
		learn.Nothing: "Nothing was learned, so nobody can tell yet whether this gadget can be rescued.",
		learn.No:      "This gadget can't be rescued.",
	}[res.Verdict])
	for _, x := range append(slices.Clone(res.Why), res.Notes...) {
		fmt.Fprintln(say, "  -", x)
	}
	if res.Pack == nil {
		return errors.New("there is no pack to write")
	}
	if exam != nil {
		fmt.Fprintf(say, "Hidden test: %d of %d messages foreseen, in a part of the recording it had not been shown.\n", exam.Right, exam.Of)
		misses(say, exam)
	} else {
		fmt.Fprintln(say, "The recording is too short to keep a part of it for a test.")
	}
	var b bytes.Buffer
	if err := res.Pack.Write(&b); err != nil {
		return err
	}
	if *to == "" {
		_, err = out.Write(b.Bytes())
		return err
	}
	if err := os.WriteFile(*to, b.Bytes(), 0o644); err != nil {
		return err
	}
	fmt.Fprintln(say, "Written to", *to)
	return nil
}

func misses(out io.Writer, x *learn.Exam) {
	for _, c := range x.Checks {
		if c.Right || c.New {
			continue
		}
		fmt.Fprintf(out, "\n  %s  %s: %s\n", at(c.At), c.Name, c.Why)
		if c.Want != "" {
			fmt.Fprintln(out, "         company:  ", short(c.Want))
		}
		if c.Got != "" {
			fmt.Fprintln(out, "         Afterlife:", short(c.Got))
		}
	}
}

func at(d time.Duration) string {
	return fmt.Sprintf("%02d:%04.1f", int(d.Minutes()), (d - d.Truncate(time.Minute)).Seconds())
}

func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return s
}

func runProve(_ context.Context, args []string, out io.Writer) error {
	files, err := parse(flags("prove"), args, 2)
	if err != nil {
		return err
	}
	p, err := openPack(files[0])
	if err != nil {
		return err
	}
	r, err := openRecording(files[1])
	if err != nil {
		return err
	}
	x, err := learn.Test(r, p)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%d of %d messages of the company are foreseen by this pack.\n", x.Right, x.Of)
	misses(out, x)
	if x.Right < x.Of {
		return fmt.Errorf("%d mistakes", x.Of-x.Right)
	}
	return nil
}

func runInspect(_ context.Context, args []string, out io.Writer) error {
	files, err := parse(flags("inspect"), args, 1)
	if err != nil {
		return err
	}
	f, err := os.Open(files[0])
	if err != nil {
		return err
	}
	defer f.Close()
	start, _ := bufio.NewReader(f).Peek(64)
	if bytes.HasPrefix(bytes.TrimSpace(start), []byte("{")) {
		return inspectRecording(files[0], out)
	}
	return inspectPack(files[0], out)
}

func inspectRecording(name string, out io.Writer) error {
	r, err := openRecording(name)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "A recording of %s, made on %s, %s long.\nIt can hold passwords of the gadget: do not give it away.\n\n", cmpOr(r.Gadget, "a gadget"), r.Started.Format("2 January 2006"), r.Length().Round(time.Second))
	lines, marks := learn.Conversation(r), r.Marks()
	for _, l := range lines {
		for len(marks) > 0 && marks[0].At <= l.At.Seconds() {
			fmt.Fprintf(out, "%s  *  you chose %s %s\n", at(time.Duration(marks[0].At*float64(time.Second))), marks[0].Control, marks[0].Value)
			marks = marks[1:]
		}
		if l.Name == "housekeeping" {
			continue
		}
		way, what := "<-", l.Why
		if l.Up {
			way, what = "->", l.Name
		}
		fmt.Fprintf(out, "%s  %s  %-28s %s\n", at(l.At), way, what, short(l.Text))
	}
	return nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func inspectPack(name string, out io.Writer) error {
	p, err := openPack(name)
	if err != nil {
		return err
	}
	l := home.Explain(p)
	fmt.Fprintf(out, "%s (%s)\n", p.Gadget.Name, p.Gadget.Kind)
	if p.Gadget.Pretend {
		fmt.Fprintln(out, "This gadget is made up.")
	}
	fmt.Fprintln(out, "Can change:", strings.Join(p.Can(), ", "))
	if x := p.Proof; x != nil {
		fmt.Fprintf(out, "Hidden test: %d of %d messages foreseen", x.Right, x.Of)
		if x.Drill != "" {
			fmt.Fprintf(out, "; a real gadget passed the shutdown drill on %s", x.Drill)
		}
		fmt.Fprintln(out, ".")
	}
	if p.Gadget.Single {
		fmt.Fprintln(out, "It only works for the one gadget it was learned from.")
	}
	fmt.Fprint(out, "\nStands in for\n")
	for _, s := range l.Servers {
		safe := ""
		if s.TLS {
			safe = ", encrypted"
		}
		fmt.Fprintf(out, "  %s, port %d (%s%s)\n", s.Host, s.Port, s.Speaks, safe)
	}
	if links := p.Links(); len(links) > 0 {
		fmt.Fprint(out, "\nBe careful: it tells the gadget about places that Afterlife does not stand in for\n")
		for _, l := range links {
			fmt.Fprintf(out, "  %s, in %s\n", l.Text, l.Where)
		}
	}
	titles := map[string]string{"answer": "When the gadget says", "command": "When you change", "beat": "Again and again, every"}
	for _, r := range l.Rules {
		fmt.Fprintf(out, "\n%s %s\n", titles[r.Kind], strings.TrimSpace(r.When+"  "+r.Like))
		if len(r.Tells) > 0 {
			fmt.Fprintf(out, "  it reveals its %s\n", strings.Join(r.Tells, ", "))
		}
		if len(r.Answers) == 0 {
			fmt.Fprintln(out, "  nothing has to be said")
		}
		for _, a := range r.Answers {
			line, holes := "", []home.Piece(nil)
			for _, x := range append(slices.Clone(a.Head), append([]home.Piece{{Text: " "}}, a.Body...)...) {
				if !x.Hole {
					line += x.Text
					continue
				}
				line += "‹" + x.Text + "›"
				holes = append(holes, x)
			}
			fmt.Fprintf(out, "  Afterlife says: %s\n", short(line))
			for _, x := range holes {
				fmt.Fprintf(out, "      ‹%s›  %s\n", x.Text, x.Explain)
			}
		}
	}
	if l.Unknown > 0 {
		fmt.Fprintf(out, "\nNobody can explain %d of these values. They are repeated as they were.\n", l.Unknown)
	}
	return nil
}

func runPacks(_ context.Context, args []string, out io.Writer) error {
	if _, err := parse(flags("packs"), args, 0); err != nil {
		return err
	}
	all, err := packs.All()
	if err != nil {
		return err
	}
	pretend := 0
	for _, p := range all {
		if p.Gadget.Pretend {
			pretend++
			continue
		}
		fmt.Fprintf(out, "%-40s %s\n", p.Gadget.Name, strings.Join(p.Can(), ", "))
	}
	if pretend == len(all) {
		fmt.Fprintln(out, "There is no pack for a real gadget yet. Yours could be the first: teach Afterlife your gadget, and share its pack.")
	}
	if pretend > 0 {
		fmt.Fprintf(out, "\nThere are also %d packs for made-up gadgets, as examples:\n", pretend)
		for _, p := range all {
			if p.Gadget.Pretend {
				fmt.Fprintf(out, "%-40s %s\n", p.Gadget.Name, strings.Join(p.Can(), ", "))
			}
		}
	}
	return nil
}

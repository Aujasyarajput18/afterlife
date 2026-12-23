// Afterlife keeps smart gadgets working after their company is gone.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/api"
	"github.com/Aujasyarajput18/afterlife/internal/demo"
	"github.com/Aujasyarajput18/afterlife/web"
)

// version is set when a release is built.
var version = ""

func about() string {
	if version != "" {
		return version
	}
	if b, ok := debug.ReadBuildInfo(); ok && b.Main.Version != "" && b.Main.Version != "(devel)" {
		return b.Main.Version
	}
	return "development"
}

type command struct {
	name, args, about string
	run               func(ctx context.Context, args []string, out io.Writer) error
}

func commands() []command {
	return []command{
		{"demo", "", "try everything in a pretend house, without any hardware", runDemo},
		{"check", "", "see whether this computer is ready to look after your gadgets", runCheck},
		{"run", "", "look after your gadgets", runHome},
		{"key", "", "show the key that other devices need for the dashboard", runKey},
		{"learn", "<recording>", "make a rescue pack from a recording", runLearn},
		{"prove", "<pack> <recording>", "test a rescue pack against a recording", runProve},
		{"inspect", "<file>", "explain a rescue pack or a recording in plain words", runInspect},
		{"packs", "", "list the rescue packs that come with Afterlife", runPacks},
		{"version", "", "say which Afterlife this is", func(_ context.Context, _ []string, out io.Writer) error {
			_, err := fmt.Fprintln(out, "afterlife", about(), runtime.GOOS+"/"+runtime.GOARCH)
			return err
		}},
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := start(ctx, os.Args[1:], os.Stdout); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "afterlife:", err)
			os.Exit(1)
		}
		os.Exit(2)
	}
}

func start(ctx context.Context, args []string, out io.Writer) error {
	name := "help"
	if len(args) > 0 {
		name, args = strings.TrimLeft(args[0], "-"), args[1:]
	}
	for _, c := range commands() {
		if c.name == name {
			return c.run(ctx, args, out)
		}
	}
	fmt.Fprint(out, "Afterlife keeps smart gadgets working after their company is gone.\n\nUsage: afterlife <command>\n\n")
	for _, c := range commands() {
		fmt.Fprintf(out, "  %-26s %s\n", strings.TrimSpace(c.name+" "+c.args), c.about)
	}
	fmt.Fprint(out, "\nadd --help to a command to see its options\n")
	if name != "help" && name != "h" {
		return fmt.Errorf("there is no command called %q", name)
	}
	return nil
}

func flags(name string) *flag.FlagSet {
	f := flag.NewFlagSet("afterlife "+name, flag.ContinueOnError)
	f.Usage = func() {
		for _, c := range commands() {
			if c.name == name {
				fmt.Fprintf(f.Output(), "afterlife %s: %s\n\n", strings.TrimSpace(name+" "+c.args), c.about)
			}
		}
		f.VisitAll(func(o *flag.Flag) {
			value, about := flag.UnquoteUsage(o)
			fmt.Fprintf(f.Output(), "  %-24s %s", "--"+strings.TrimSpace(o.Name+" "+value), about)
			if o.DefValue != "" && o.DefValue != "false" {
				fmt.Fprintf(f.Output(), " (usually %s)", o.DefValue)
			}
			fmt.Fprintln(f.Output())
		})
	}
	return f
}

// parse reads options and what they are about, in any order.
func parse(f *flag.FlagSet, args []string, want int) ([]string, error) {
	var rest []string
	for {
		if err := f.Parse(args); err != nil {
			return nil, err
		}
		if args = f.Args(); len(args) == 0 {
			break
		}
		rest, args = append(rest, args[0]), args[1:]
	}
	if len(rest) != want {
		f.Usage()
		if want == 0 {
			return nil, fmt.Errorf("there is nothing to do with %q", rest[0])
		}
		return nil, fmt.Errorf("%d files are needed, not %d", want, len(rest))
	}
	return rest, nil
}

func runDemo(ctx context.Context, args []string, out io.Writer) error {
	f := flags("demo")
	at := f.String("at", "127.0.0.1:5252", "`where` to show the dashboard")
	quiet := f.Bool("no-browser", false, "do not open the browser")
	pages := f.String("pages", "", "a `folder` with other pages for the dashboard, for people who work on them")
	if _, err := parse(f, args, 0); err != nil {
		return err
	}
	w, err := demo.Start()
	if err != nil {
		return err
	}
	s := api.New(api.Options{Home: w.Home, World: w, Pages: dashboard(*pages), Version: about()})
	defer s.Close()
	l, err := net.Listen("tcp", *at)
	if err != nil {
		return fmt.Errorf("the dashboard: %w", err)
	}
	link := "http://" + l.Addr().String()
	fmt.Fprintf(out, "\n  A pretend house with six gadgets is waiting for you:\n\n      %s\n\n  Nothing in it is real, and nothing leaves this computer. Ctrl+C ends it.\n\n", link)
	if !*quiet {
		browse(link)
	}
	return serve(ctx, l, s)
}

func dashboard(dir string) fs.FS {
	if dir != "" {
		return os.DirFS(dir)
	}
	return web.Files
}

// serve answers until the program is told to stop.
func serve(ctx context.Context, l net.Listener, h http.Handler) error {
	s := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10, BaseContext: func(net.Listener) context.Context { return ctx }}
	done := make(chan error, 1)
	go func() { done <- s.Serve(l) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	last, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Shutdown(last); err != nil {
		s.Close()
	}
	return nil
}

func browse(link string) {
	switch runtime.GOOS {
	case "darwin":
		exec.Command("open", link).Start()
	case "windows":
		exec.Command("rundll32", "url.dll,FileProtocolHandler", link).Start()
	default:
		if os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "" {
			exec.Command("xdg-open", link).Start()
		}
	}
}

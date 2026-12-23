package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/api"
	"github.com/Aujasyarajput18/afterlife/internal/home"
	"github.com/Aujasyarajput18/afterlife/internal/relay"
	"github.com/Aujasyarajput18/afterlife/packs"
)

// folder is where everything is kept, unless the owner says otherwise.
func folder() string {
	if d := os.Getenv("STATE_DIRECTORY"); d != "" { // set by systemd
		return d
	}
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "afterlife")
	}
	return "afterlife-data"
}

// surroundings works out the network this computer is in.
func surroundings(ctx context.Context, address, dns string, wait time.Duration, say func(string)) (*relay.Real, error) {
	n := &relay.Real{}
	if address != "" {
		a, err := netip.ParseAddr(address)
		if err != nil || !a.Is4() {
			return nil, errors.New("--address should look like 192.168.1.10")
		}
		n.Own = a
	}
	for end := time.Now().Add(wait); !n.Address().IsValid(); {
		if time.Now().After(end) {
			return nil, errors.New("this computer has no address on a home network; connect it, or give its address with --address")
		}
		say("Waiting for the network…")
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(11 * time.Second):
		}
	}
	if dns == "" {
		n.DNS, _ = relay.FindDNS(ctx, n.Address(), n.Router())
		if len(n.DNS) == 0 {
			return nil, errors.New("no DNS server was found; name one with --dns, such as --dns 9.9.9.9")
		}
		return n, nil
	}
	for s := range strings.SplitSeq(dns, ",") {
		s = strings.TrimSpace(s)
		a, err := netip.ParseAddrPort(s)
		if err != nil {
			ip, err := netip.ParseAddr(s)
			if err != nil || !ip.Is4() {
				return nil, fmt.Errorf("--dns should look like 9.9.9.9 or 192.168.1.5:5353, not %q", s)
			}
			a = netip.AddrPortFrom(ip, 53)
		}
		if a.Port() == 53 && (a.Addr() == n.Address() || a.Addr().IsLoopback()) {
			return nil, errors.New("--dns leads back to Afterlife itself")
		}
		n.DNS = append(n.DNS, a.String())
	}
	return n, nil
}

// local reports whether only this computer can reach an address like
// 127.0.0.1:5252.
func local(at string) bool {
	host, _, err := net.SplitHostPort(at)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return host == "localhost" || err == nil && ip.IsLoopback()
}

// savedKey reads the key that other devices need, if there is one already. It
// also says where it is kept.
func savedKey(dir string) (key, where string, err error) {
	if k := strings.TrimSpace(os.Getenv("AFTERLIFE_KEY")); k != "" {
		if len(k) < 12 {
			return "", "", errors.New("AFTERLIFE_KEY is too short: use at least 12 letters")
		}
		return k, "set by AFTERLIFE_KEY", nil
	}
	name := filepath.Join(dir, "key.txt")
	b, err := os.ReadFile(name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", "", err
	}
	if key = strings.TrimSpace(string(b)); len(key) < 12 {
		key = ""
	}
	return key, "in " + name, nil
}

// theKey is the saved key, or a new one if there is none.
func theKey(dir string) (key, where string, err error) {
	if key, where, err = savedKey(dir); err != nil || key != "" {
		return key, where, err
	}
	text := strings.ToLower(rand.Text())
	key = strings.Join([]string{text[:5], text[5:10], text[10:15], text[15:20]}, "-")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	return key, where, os.WriteFile(filepath.Join(dir, "key.txt"), []byte(key+"\n"), 0o600)
}

// runKey only reads. A key made here, by another user or in another folder,
// would open nothing.
func runKey(_ context.Context, args []string, out io.Writer) error {
	f := flags("key")
	data := f.String("data", folder(), "the `folder` where everything is kept")
	if _, err := parse(f, args, 0); err != nil {
		return err
	}
	key, where, err := savedKey(*data)
	if err != nil {
		return err
	}
	if key == "" {
		return fmt.Errorf("there is no key %s; one is made when the dashboard is opened to other devices: afterlife run --at :5252", where)
	}
	_, err = fmt.Fprintln(out, key)
	return err
}

func numbers(list string) (out []int, err error) {
	for s := range strings.SplitSeq(list, ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("%q is not a port", s)
		}
		out = append(out, n)
	}
	return out, nil
}

func terminal() bool {
	i, err := os.Stdout.Stat()
	return err == nil && i.Mode()&os.ModeCharDevice != 0
}

func runHome(ctx context.Context, args []string, out io.Writer) error {
	f := flags("run")
	at := f.String("at", "127.0.0.1:5252", "`where` to show the dashboard; :5252 opens it to other devices at home, with a key")
	data := f.String("data", folder(), "the `folder` where everything is kept")
	address := f.String("address", "", "this computer's `address` at home, if it is not found by itself")
	dns := f.String("dns", "", "the DNS `server` that knows everything else, if it is not the router")
	names := f.String("names", "", "more `names` this computer goes by, such as pi.lan, with commas between them")
	ports := f.String("ports", "", "more `ports` that gadgets connect to, with commas between them")
	show := f.Bool("open", false, "open the dashboard in the browser")
	if _, err := parse(f, args, 0); err != nil {
		return err
	}
	more, err := numbers(*ports)
	if err != nil {
		return err
	}
	// Two Afterlives must not use the same folder. The second one stops here.
	l, err := net.Listen("tcp", *at)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return fmt.Errorf("%s is taken: is Afterlife running already?", *at)
		}
		return fmt.Errorf("the dashboard: %w", err)
	}
	defer l.Close()
	key, where := "", ""
	if !local(*at) {
		if key, where, err = theKey(*data); err != nil {
			return err
		}
	}
	problem := func(s string) { fmt.Fprintln(os.Stderr, time.Now().Format("15:04:05"), s) }
	n, err := surroundings(ctx, *address, *dns, 5*time.Minute, problem)
	if err != nil {
		return err
	}
	library, err := packs.Real()
	if err != nil {
		return err
	}
	h, err := home.Open(home.Options{Dir: *data, Net: n, Library: library, Ports: more, Problem: problem})
	if err != nil {
		return err
	}
	known := strings.FieldsFunc(*names, func(r rune) bool { return r == ',' || r == ' ' })
	if name, err := os.Hostname(); err == nil {
		name, _, _ = strings.Cut(name, ".")
		known = append(known, name, name+".local")
	}
	s := api.New(api.Options{Home: h, Pages: dashboard(""), Version: about(), Key: key, Names: known})
	v := h.View()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	link := "http://" + net.JoinHostPort("127.0.0.1", port)
	fmt.Fprintf(out, "\n  Afterlife looks after %s.\n\n", count(len(v.Gadgets), "gadget"))
	fmt.Fprintf(out, "  Dashboard            %s\n", link)
	if key != "" {
		fmt.Fprintf(out, "  On other devices     http://%s\n", net.JoinHostPort(v.Address, port))
		if terminal() {
			fmt.Fprintf(out, "  The key for them     %s\n", key)
		} else {
			fmt.Fprintf(out, "  The key for them     %s\n", where)
		}
	}
	fmt.Fprintf(out, "  This computer        %s, the DNS server for your gadgets\n", v.Address)
	fmt.Fprintf(out, "  Everything else      asked at %s\n", strings.Join(n.DNS, ", "))
	fmt.Fprintf(out, "  Kept in              %s\n\n", *data)
	if closed := slices.DeleteFunc(slices.Clone(v.Ports), func(p home.PortView) bool { return p.Error == "" }); len(closed) > 0 {
		fmt.Fprintf(out, "  %s could not be opened. This tells you why:  afterlife check\n\n", count(len(closed), "port"))
	}
	if *show {
		browse(link)
	}
	err = serve(ctx, l, s)
	return errors.Join(err, s.Close())
}

func count(n int, what string) string {
	switch n {
	case 0:
		return "no " + what + " yet"
	case 1:
		return "one " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func runCheck(ctx context.Context, args []string, out io.Writer) error {
	f := flags("check")
	address := f.String("address", "", "this computer's `address` at home, if it is not found by itself")
	dns := f.String("dns", "", "the DNS `server` that knows everything else, if it is not the router")
	if _, err := parse(f, args, 0); err != nil {
		return err
	}
	good := func(format string, a ...any) { fmt.Fprintf(out, "  ok    "+format+"\n", a...) }
	bad := 0
	wrong := func(format string, a ...any) { bad++; fmt.Fprintf(out, "  no    "+format+"\n", a...) }
	hint := func(format string, a ...any) { fmt.Fprintf(out, "        "+format+"\n", a...) }
	fmt.Fprintln(out)
	n, err := surroundings(ctx, *address, *dns, 0, func(string) {})
	if err != nil {
		wrong("%s", sentence(err))
		return errors.New("this computer is not ready")
	}
	good("This computer is %s at home.", n.Address())
	if r := n.Router(); r.IsValid() {
		good("The router is %s.", r)
	} else {
		hint("The router was not found. That is no problem.")
	}
	answered := false
	for _, s := range n.DNS {
		if err := relay.Answers(ctx, s); err == nil {
			good("%s knows where everything else on the internet is.", s)
			answered = true
		}
	}
	if !answered {
		wrong("No DNS server answers at %s.", strings.Join(n.DNS, " or "))
		hint("Is the internet connection working? If it is, name another server: --dns 9.9.9.9")
	}
	if running(ctx, "127.0.0.1:5252") {
		good("Afterlife is running already, so its doors are open. See http://127.0.0.1:5252/#/connect")
		return nil
	}
	var refused, taken []string
	try := func(name string, open func() (io.Closer, error)) {
		c, err := open()
		switch {
		case err == nil:
			c.Close()
			good("Port %s is free.", name)
		case errors.Is(err, fs.ErrPermission):
			refused = append(refused, name)
		case errors.Is(err, syscall.EADDRINUSE):
			taken = append(taken, name)
		default:
			wrong("Port %s: %v", name, err)
		}
	}
	try("53 (DNS)", func() (io.Closer, error) {
		return n.Packets(53, func(netip.AddrPort, []byte) []byte { return nil })
	})
	for _, p := range relay.Usual {
		try(strconv.Itoa(p), func() (io.Closer, error) { return n.Listen(p) })
	}
	if len(taken) > 0 {
		wrong("Another program uses port %s.", strings.Join(taken, ", "))
		hint("Gadgets that need it can't be helped until that program is gone, or on another computer.")
		if runtime.GOOS != "windows" {
			hint("To see which one it is:  sudo lsof -nP -i :%s", strings.Fields(taken[0])[0])
		}
	}
	if len(refused) > 0 {
		wrong("This user may not open port %s.", strings.Join(refused, ", "))
		if exe, err := os.Executable(); err == nil && runtime.GOOS == "linux" {
			hint("Allow it once:  sudo setcap cap_net_bind_service=+ep %s", exe)
		} else {
			hint("Start Afterlife as an administrator.")
		}
	}
	if bad > 0 {
		return errors.New("this computer is not quite ready")
	}
	fmt.Fprint(out, "\n  This computer is ready. Start with:  afterlife run --open\n\n")
	return nil
}

func sentence(err error) string {
	s := err.Error()
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

// running reports whether an Afterlife answers on this computer.
func running(ctx context.Context, at string) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, "GET", "http://"+at+"/api/state", nil)
	if err != nil {
		return false
	}
	a, err := http.DefaultClient.Do(r)
	if err != nil {
		return false
	}
	defer a.Body.Close()
	var state struct {
		Version string          `json:"version"`
		Demo    json.RawMessage `json:"demo"` // it opens no doors
	}
	return a.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(a.Body, 16<<20)).Decode(&state) == nil && state.Version != "" && state.Demo == nil
}

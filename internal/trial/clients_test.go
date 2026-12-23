package trial

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os/exec"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/pretend"
	"github.com/Aujasyarajput18/afterlife/internal/relay"
)

// These tests talk to Afterlife with programs that other people wrote, so
// that a mistake shared by the pretend gadgets and Afterlife is noticed. A
// program that is not installed is skipped.

func tool(t *testing.T, name string, args ...string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s is not installed", name)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, args...).CombinedOutput()
	if err != nil && ctx.Err() == nil {
		t.Logf("%s: %v", name, err)
	}
	return string(out)
}

// standIn starts Afterlife in a company's place and returns the street.
func standIn(t *testing.T, brand string) (*street, *relay.Gadget) {
	certs, err := relay.NewCerts(t.TempDir()) // as in a real home, with keys for old gadgets too
	if err != nil {
		t.Fatal(err)
	}
	var s *pretend.Spec
	for _, b := range pretend.Brands() {
		if b.Brand == brand {
			s = b
		}
	}
	var p *pack.Pack
	t.Run("learn", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			o := Run(t.Context(), s)
			time.Sleep(time.Minute)
			p = o.Result.Pack
		})
	})
	st := &street{Real: relay.Real{Own: netip.MustParseAddr("127.0.0.1"), DNS: []string{"127.0.0.1:9"}}, home: map[int]string{}, cloud: map[int]string{}}
	st.dns = fmt.Sprintf("127.0.0.1:%d", freeUDP(t))
	r := relay.New(st, certs)
	if err := r.Serve(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	g := r.Add(st.Own, nil)
	g.Use(p)
	if err := g.SetMode(relay.Local); err != nil {
		t.Fatal(err)
	}
	return st, g
}

func port(address string) string { return address[strings.LastIndexByte(address, ':')+1:] }

func TestDig(t *testing.T) {
	st, _ := standIn(t, "Plonk")
	ask := func(kind string) string {
		return strings.TrimSpace(tool(t, "dig", "+short", "+time=2", "+tries=1", "-p", port(st.dns), "@127.0.0.1", "device.plonk.example", kind))
	}
	if got := ask("A"); got != "127.0.0.1" {
		t.Errorf("the name leads to %q", got)
	}
	if got := ask("AAAA"); got != "" {
		t.Errorf("there should be no IPv6 address, not %q", got)
	}
	if got := tool(t, "dig", "+time=2", "+tries=1", "-p", port(st.dns), "@127.0.0.1", "device.plonk.example", "TYPE65"); !strings.Contains(got, "NOERROR") {
		t.Errorf("a question about HTTPS records is not answered properly:\n%s", got)
	}
}

func TestCurl(t *testing.T) {
	t.Run("http", func(t *testing.T) {
		st, _ := standIn(t, "Plonk")
		url := "http://device.plonk.example:" + port(st.home[80]) + "/api/v1/plug"
		ask := func(body string) map[string]any {
			out := tool(t, "curl", "-sS", "--max-time", "10", "--resolve", "device.plonk.example:"+port(st.home[80])+":127.0.0.1",
				"-H", "Content-Type: application/json", "-d", body, url)
			var v map[string]any
			if err := json.Unmarshal([]byte(out), &v); err != nil {
				t.Fatalf("the answer to %s was %q", body, out)
			}
			return v
		}
		v := ask(`{"op":"hello","sn":"bfcurlcurlcurl99","seq":7,"secret":"0123456789abcdef0123456789abcdef","firmware":"1.0.3","rssi":-50}`)
		if v["op"] != "welcome" || fmt.Sprint(v["seq"]) != "7" || v["err"] != 0.0 {
			t.Errorf("it was greeted with %v", v)
		}
		if at, _ := v["ts"].(float64); time.Since(time.Unix(int64(at), 0)).Abs() > 5*time.Second {
			t.Errorf("the time is wrong: %v", v)
		}
	})
	t.Run("https", func(t *testing.T) {
		st, _ := standIn(t, "Glowbert")
		out := tool(t, "curl", "-sS", "-k", "--max-time", "10", "--resolve", "start.glowbert.example:"+port(st.home[443])+":127.0.0.1",
			"https://start.glowbert.example:"+port(st.home[443])+"/v2/dispatch?deviceId=A1B2C3D4E5F6&firmware=1.0.3")
		if !strings.Contains(out, "mq.glowbert.example") {
			t.Errorf("it was sent to %q", out)
		}
	})
	t.Run("mqtt", func(t *testing.T) {
		st, _ := standIn(t, "Glowbert")
		if v := tool(t, "curl", "--version"); !strings.Contains(v, " mqtt") {
			t.Skip("this curl does not speak MQTT")
		}
		out := tool(t, "curl", "-sS", "-v", "--max-time", "4", "-d", `{"cmd":"hello","seq":3,"deviceId":"A1B2C3D4E5F6","session":"x","firmware":"1.0.3","rssi":-50}`,
			"mqtt://A1B2C3D4E5F6:secretsecret@"+st.home[8883]+"/glowbert/A1B2C3D4E5F6/up")
		if strings.Contains(out, "curl: (") {
			t.Errorf("it could not publish: %s", out)
		}
		out = tool(t, "curl", "-sS", "-v", "--max-time", "2", "mqtt://A1B2C3D4E5F6:secretsecret@"+st.home[8883]+"/glowbert/A1B2C3D4E5F6/down")
		if !strings.Contains(out, "timed out") { // it waits for messages until the time is up
			t.Errorf("it could not subscribe: %s", out)
		}
	})
}

// TestOldTLS: many gadgets never learned anything newer than TLS 1.0.
func TestOldTLS(t *testing.T) {
	st, _ := standIn(t, "Glowbert")
	for _, version := range []string{"-tls1", "-tls1_1", "-tls1_2", "-tls1_3"} {
		for _, cipher := range []string{"", "AES128-SHA"} {
			if version == "-tls1_3" && cipher != "" {
				continue
			}
			args := []string{"s_client", version, "-connect", st.home[443], "-servername", "start.glowbert.example"}
			if version != "-tls1_3" {
				if cipher == "" {
					cipher = "DEFAULT"
				}
				args = append(args, "-cipher", cipher+":@SECLEVEL=0")
			}
			out := tool(t, "openssl", args...)
			if strings.Contains(out, "unknown option") || strings.Contains(out, "no protocols available") {
				t.Logf("this openssl does not know %s", version)
				continue
			}
			if !strings.Contains(out, "Cipher is ") && !strings.Contains(out, "Cipher    : ") || strings.Contains(out, "(NONE)") {
				t.Errorf("%s with %q does not work:\n%s", version, cipher, out)
			}
		}
	}
}

func TestNodeWebSocket(t *testing.T) {
	st, g := standIn(t, "Lumpkin")
	script := `
const ws = new WebSocket("ws://` + st.home[8081] + `/device");
const say = (o) => ws.send(JSON.stringify(o));
ws.onopen = () => say({action: "hello", devId: "1012345678", mid: "1", secret: "0123456789abcdef0123456789abcdef", firmware: "1.0.3"});
ws.onmessage = (m) => {
  const v = JSON.parse(m.data);
  console.log(v.action);
  if (v.action === "welcome") say({action: "state", devId: "1012345678", mid: "2", attrs: JSON.stringify({sw: "ON", lum: 1000, kelvin: 4600}), rssi: -50, uptime: 12});
  if (v.action === "ok") console.log("ready");
  if (v.action === "set") { console.log("set " + v.attrs); ws.close(); }
};
ws.onerror = (e) => { console.log("error " + e.message); process.exit(1); };
setTimeout(() => process.exit(0), 9000);
`
	done := make(chan string)
	go func() { done <- tool(t, "node", "-e", script) }()
	for range 80 { // the same wish until the gadget is there
		time.Sleep(100 * time.Millisecond)
		if g.Status().Is["power"] == "on" {
			break
		}
	}
	if err := g.Set("brightness", "50"); err != nil {
		t.Error(err)
	}
	out := <-done
	if !strings.Contains(out, "welcome") || !strings.Contains(out, "ok") || !strings.Contains(out, "set ") || !strings.Contains(out, "505") {
		t.Errorf("the conversation was:\n%s", out)
	}
}

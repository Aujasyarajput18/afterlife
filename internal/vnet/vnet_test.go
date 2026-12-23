package vnet

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func TestTalkingAndCutting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := New()
		server, client := n.Host("203.0.113.1"), n.Host("10.0.0.2")
		l, err := server.Listen(80)
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, "hello "+r.RemoteAddr[:8])
		})}
		go srv.Serve(l)
		defer srv.Close()

		c, err := client.Dial(t.Context(), "203.0.113.1:80")
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(c, "GET / HTTP/1.0\r\n\r\n")
		all, err := io.ReadAll(c)
		if err != nil || !contains(all, "hello 10.0.0.2") {
			t.Fatalf("got %q, %v", all, err)
		}

		held, _ := client.Dial(t.Context(), "203.0.113.1:80")
		server.Power(false)
		if _, err := held.Read(make([]byte, 1)); !errors.Is(err, syscall.ECONNRESET) {
			t.Fatalf("a cut connection should be reset, got %v", err)
		}
		if _, err := client.Dial(t.Context(), "203.0.113.1:80"); !errors.Is(err, syscall.ECONNREFUSED) {
			t.Fatalf("a machine that is off should refuse, got %v", err)
		}

		server.Silent(true)
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		defer cancel()
		began := time.Now()
		if _, err := client.Dial(ctx, "203.0.113.1:80"); !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("a silent machine should time out, got %v", err)
		}
		if waited := time.Since(began); waited != 4*time.Second {
			t.Fatalf("waited %v", waited)
		}
	})
}

func TestDeadlineCanMove(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := New()
		l, _ := n.Host("10.0.0.1").Listen(1)
		defer l.Close()
		c, err := n.Host("10.0.0.2").Dial(t.Context(), "10.0.0.1:1")
		if err != nil {
			t.Fatal(err)
		}
		for range 3 {
			c.SetReadDeadline(time.Now().Add(time.Second))
			if _, err := c.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("want a timeout, got %v", err)
			}
		}
		far, _ := l.Accept()
		c.SetReadDeadline(time.Time{})
		go func() { time.Sleep(time.Hour); far.Write([]byte("x")) }()
		if n, err := c.Read(make([]byte, 4)); n != 1 || err != nil {
			t.Fatalf("got %d, %v", n, err)
		}
		far.Close()
		if _, err := c.Read(make([]byte, 4)); err != io.EOF {
			t.Fatalf("want EOF, got %v", err)
		}
	})
}

func contains(b []byte, s string) bool {
	for i := 0; i+len(s) <= len(b); i++ {
		if string(b[i:i+len(s)]) == s {
			return true
		}
	}
	return false
}

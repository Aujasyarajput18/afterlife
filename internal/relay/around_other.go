//go:build !darwin

package relay

import (
	"context"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"time"
)

func systemRouter() netip.Addr {
	switch runtime.GOOS {
	case "linux":
		b, _ := os.ReadFile("/proc/net/route")
		return linuxRouter(string(b))
	case "freebsd", "openbsd", "netbsd", "dragonfly":
		return bsdRouter(run("route", "-n", "get", "default"))
	}
	return netip.Addr{}
}

func systemDevices() map[netip.Addr]string {
	switch runtime.GOOS {
	case "linux":
		b, _ := os.ReadFile("/proc/net/arp")
		return neighbors(string(b))
	case "windows":
		return neighbors(run("arp", "-a"))
	}
	return neighbors(run("arp", "-an"))
}

// run starts a small system program and returns what it prints.
func run(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, name, args...).Output()
	return string(out)
}

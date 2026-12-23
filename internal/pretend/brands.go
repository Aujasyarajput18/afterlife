package pretend

import (
	"maps"
	"time"
)

// Brands are the companies of the demo. They are as different from each other
// as real ones: one is asked every few seconds, one keeps an MQTT line open,
// one speaks in bytes. None of them exists.
func Brands() []*Spec {
	return []*Spec{plonk(), glowbert(), tinwatt(), lumpkin(), fortwick()}
}

// brand fills in what most companies do the same way.
func brand(seed uint64, name, model, kind string, keys map[string]string) *Spec {
	s := &Spec{
		Seed: seed, Brand: name, Model: model, Kind: kind,
		Style: "json", VerbKey: "type", On: `"on"`, Off: `"off"`, IDStyle: "mac",
		Echo: true, Acks: true, Welcome: true, PingBy: "gadget", Every: 8 * time.Second,
		Keys: map[string]string{
			"id": "deviceId", "secret": "secret", "seq": "seq", "stamp": "time", "token": "token", "code": "code",
			"msg": "message", "power": "power", "bright": "brightness", "temp": "temperature", "color": "color",
			"fw": "firmware", "rssi": "rssi", "up": "uptime", "load": "load", "trace": "trace", "sign": "sign",
			"r": "r", "g": "g", "b": "b", "h": "h", "s": "s", "v": "v", "nonce": "messageId",
		},
		Words: map[string]string{
			"hello": "hello", "welcome": "welcome", "state": "state", "noted": "ok", "ping": "ping", "pong": "pong",
			"set": "set", "done": "done", "beat": "check", "alive": "alive", "none": "nothing",
		},
		Silent: map[string]bool{},
	}
	maps.Copy(s.Keys, keys)
	return s
}

// plonk makes a plug that asks its company every two seconds whether there is
// anything to do. Cheap, simple and very common.
func plonk() *Spec {
	s := brand(101, "Plonk", "Smart Plug", "plug", map[string]string{"id": "sn", "power": "relay", "code": "err", "stamp": "ts"})
	s.Host, s.Port = "device.plonk.example", 80
	s.Wire, s.Path, s.Poll, s.PingBy, s.Every = "poll", "/api/v1/plug", "edge", "", 2*time.Second
	s.VerbKey, s.On, s.Off, s.Stamp, s.IDStyle = "op", "1", "0", "s", "letters"
	return s
}

// glowbert makes a color bulb. It first asks over HTTPS where to go, then
// keeps an encrypted MQTT connection open.
func glowbert() *Spec {
	s := brand(102, "Glowbert", "Color Bulb", "bulb", map[string]string{"bright": "dim", "power": "lamp", "color": "rgb", "stamp": "t", "token": "session"})
	s.Host, s.Port, s.TLS = "mq.glowbert.example", 8883, true
	s.Boot = &Boot{Host: "start.glowbert.example", Port: 443, TLS: true, Path: "/v2/dispatch", Token: true}
	s.Wire, s.Client = "mqtt", "glowbert-{id}"
	s.Topics = map[string]string{"up": "glowbert/{id}/up", "down": "glowbert/{id}/down"}
	s.VerbKey, s.Wrap, s.Stamp, s.Token, s.PushID = "cmd", "state", "ms", true, "count"
	s.On, s.Off = "true", "false"
	s.Bright, s.Color = &Range{0, 254}, "#hex"
	s.PingBy, s.Shuffle = "", 1<<3|1<<2
	return s
}

// tinwatt makes a plug that speaks a binary language with checksums, straight
// from the example code of its chip.
func tinwatt() *Spec {
	s := brand(103, "Tinwatt", "Mini Plug", "plug", nil)
	s.Host, s.Port, s.Wire = "gw.tinwatt.example", 6668, "frames"
	s.Style, s.On, s.Off, s.Stamp, s.VerbKey = "binary", "1", "0", "s", ""
	s.Every, s.PushID = 6*time.Second, "count"
	s.Frame = Frame{
		Magic: []byte{0x55, 0xaa}, Version: true, Seq: 2, Len: 2, LenCounts: "body", Check: "crc16-modbus", TLV: true,
		Codes: map[string]byte{"hello": 1, "welcome": 0x81, "ping": 2, "pong": 0x82, "state": 5, "noted": 0x85, "set": 7, "done": 0x87, "beat": 9, "alive": 0x89},
	}
	s.Shuffle = 1<<3 | 1<<6
	return s
}

// lumpkin makes a white lamp for the bedside table, with a WebSocket and
// values written as a text inside the message.
func lumpkin() *Spec {
	s := brand(104, "Lumpkin", "Bedside Lamp", "bulb", map[string]string{"bright": "lum", "temp": "kelvin", "power": "sw", "id": "devId", "stamp": "at", "seq": "mid"})
	s.Host, s.Port, s.Wire, s.Path = "ws.lumpkin.example", 8081, "websocket", "/device"
	s.Boot = &Boot{Host: "api.lumpkin.example", Port: 80, Path: "/getserver", Post: true, GivesIP: true}
	s.VerbKey, s.Wrap, s.Stringed, s.Spaced, s.Stamp = "action", "attrs", true, true, "iso"
	s.On, s.Off, s.Full, s.Noise, s.IDStyle = `"ON"`, `"OFF"`, true, true, "digits"
	s.Bright, s.Temp = &Range{10, 1000}, &Range{2700, 6500}
	s.Shuffle = 1 << 2
	return s
}

// fortwick did everything right: its plug checks that it is really talking to
// its company. Nobody can stand in for it, and Afterlife says so.
func fortwick() *Spec {
	s := brand(105, "Fortwick", "Secure Plug", "plug", nil)
	s.Host, s.Port, s.TLS, s.ChecksCert = "iot.fortwick.example", 8443, true, true
	s.Wire, s.End = "lines", "\n"
	return s
}

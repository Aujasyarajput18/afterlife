package learn

import (
	"strings"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/record"
	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// Line is one message of a recording, with what the learner made of it.
type Line struct {
	At     time.Duration // since the recording began
	Server string
	Conn   int
	Up     bool   // said by the gadget
	Name   string // what the pack calls it
	Why    string // what made the company say it
	Text   string // its content, readable
}

// Conversation retells a recording message by message.
func Conversation(r *record.Recording) []Line {
	s := readStory(r)
	if len(s.msgs) == 0 || len(s.servers) == 0 {
		return nil
	}
	s.build("", "")
	var out []Line
	for _, m := range s.msgs {
		l := Line{At: m.At.Sub(r.Started), Server: m.on.name, Conn: m.talk.id, Up: m.Dir == wire.Up, Text: Show(m.Message)}
		switch {
		case m.Housekeeping():
			l.Name = "housekeeping"
		case m.Dir == wire.Up && m.class != nil:
			l.Name = m.class.name
		case m.cause != nil:
			l.Why = "you chose " + m.cause.control + " " + m.cause.value
		case m.answers != nil && m.answers.class != nil:
			l.Why = "answer to " + m.answers.class.name
		}
		out = append(out, l)
	}
	return out
}

// Show writes a message for people.
func Show(m *wire.Message) string {
	var b strings.Builder
	if h := m.Head(); h != "" {
		b.WriteString(h + " ")
	}
	if p := m.Packet; p != nil && p.Type != wire.Publish {
		b.WriteString(p.Name() + " ")
	}
	if body := m.Body(); body != nil {
		b.WriteString(readable(body.Data))
	}
	return strings.TrimSpace(b.String())
}

func readable(data []byte) string {
	odd := 0
	for _, c := range data {
		if c < ' ' && c != '\n' && c != '\r' && c != '\t' || c >= 0x7f {
			odd++
		}
	}
	if odd*4 <= len(data) {
		return strings.TrimRight(strings.Map(func(r rune) rune {
			if r < ' ' && r != '\n' && r != '\t' || r == 0x7f || r == 0xfffd {
				return '·'
			}
			return r
		}, string(data)), "\r\n·")
	}
	const digits = "0123456789abcdef"
	var b strings.Builder
	for i, c := range data {
		if i > 0 && i%2 == 0 {
			b.WriteByte(' ')
		}
		b.WriteByte(digits[c>>4])
		b.WriteByte(digits[c&15])
	}
	return b.String()
}

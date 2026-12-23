package pack

import (
	"fmt"
	"strconv"
	"strings"
)

// Explain says in plain words where a value comes from.
func (h Hole) Explain() string {
	s := ""
	switch {
	case h.Copy != "":
		s = FieldName(h.Copy) + " of the gadget's message, repeated"
	case h.Recall != "":
		s = fmt.Sprintf("the %s that the gadget gave in its “%s” message", FieldName(h.Recall), h.From)
	case h.Control != "":
		s = "the " + h.Control + " you want" + h.Codec.explain()
	case h.Clock != "":
		s = "the current time"
		switch h.Clock {
		case "s":
			s += ", in seconds"
		case "ms":
			s += ", in milliseconds"
		}
		if h.Zone != 0 {
			s += fmt.Sprintf(", %+g hours from UTC", float64(h.Zone)/3600)
		}
	case h.Count == "connection":
		s = "a number that goes up by one, starting again with every connection"
	case h.Count != "":
		s = "a number that goes up by one"
	case h.Invent != nil:
		s = fmt.Sprintf("%d letters made up by the server", h.Invent.Length)
		if h.Invent.Keep != "" {
			s += ", which the gadget repeats later"
		}
	case h.Address:
		s = "the address of this computer"
	case h.Unknown != nil:
		return fmt.Sprintf("nobody knows what this is; it was %q in the recording", *h.Unknown)
	}
	if h.Guess {
		s += " (a guess)"
	}
	return s
}

func (c *Codec) explain() string {
	switch {
	case c.Values != nil:
		return fmt.Sprintf(": %s for on, %s for off", c.Values["on"], c.Values["off"])
	case c.Color != "" && len(c.Scale) == 2:
		return fmt.Sprintf(": its %s from %d to %d", c.Color, c.Scale[0], c.Scale[1])
	case c.Color != "":
		return " as " + c.Color
	case len(c.Scale) == 2:
		return fmt.Sprintf(": %d to %d", c.Scale[0], c.Scale[1])
	}
	return ""
}

// FieldName makes a field path easier to read.
func FieldName(path string) string {
	switch path {
	case "user":
		return "user name"
	case "pass":
		return "password"
	case "connect":
		return "client name"
	case "body":
		return "content"
	}
	if strings.HasPrefix(path, "b") && strings.Contains(path, "-") && !strings.Contains(path, ".") {
		return "bytes " + path[1:]
	}
	for kind, name := range map[string]string{"topic.": "topic", "path.": "address"} {
		if n, err := strconv.Atoi(strings.TrimPrefix(path, kind)); err == nil && strings.HasPrefix(path, kind) {
			return fmt.Sprintf("part %d of the %s", n+1, name)
		}
	}
	if i := strings.LastIndexAny(path, ".~"); i >= 0 && i+1 < len(path) {
		if last := path[i+1:]; last[0] < '0' || last[0] > '9' {
			return "“" + last + "”"
		}
	}
	return path
}

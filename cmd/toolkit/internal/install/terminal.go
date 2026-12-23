package install

import (
	"io"
	"os"
	"strings"
)

// palette wraps ANSI colors when enabled for a writer (TTY, no NO_COLOR).
type palette struct {
	on bool
}

func paletteFor(w io.Writer) palette {
	if os.Getenv("NO_COLOR") != "" {
		return palette{}
	}
	if os.Getenv("CLICOLOR") == "0" {
		return palette{}
	}
	f, ok := w.(*os.File)
	if !ok {
		return palette{}
	}
	fi, err := f.Stat()
	if err != nil {
		return palette{}
	}
	if (fi.Mode() & os.ModeCharDevice) == 0 {
		return palette{}
	}
	return palette{on: true}
}

func (p palette) wrap(code, s string) string {
	if !p.on || s == "" {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}

func (p palette) Green(s string) string  { return p.wrap("32", s) }
func (p palette) Orange(s string) string { return p.wrap("38;5;208", s) }

// statusColor wraps one status token (enabled, dirty, commit hash, …).
func (p palette) statusColor(word string, warn bool) string {
	if warn {
		return p.Orange(word)
	}
	return p.Green(word)
}

// colorDirty highlights the substring "dirty" in s when warn styling applies.
func (p palette) colorDirty(s string) string {
	const tok = "dirty"
	i := strings.Index(s, tok)
	if i < 0 {
		return s
	}
	return s[:i] + p.statusColor(tok, true) + s[i+len(tok):]
}

// colorStatusPrefix colors the first token of value and leaves the rest plain.
func (p palette) colorStatusPrefix(value string, warn bool) string {
	if value == "" {
		return value
	}
	i := strings.Index(value, " ")
	if i < 0 {
		return p.statusColor(value, warn)
	}
	return p.statusColor(value[:i], warn) + value[i:]
}
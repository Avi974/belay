package main

import (
	"io"
	"os"
	"strconv"
)

// ANSI SGR codes. Styles are combined by concatenating codes, never by
// nesting paint calls, since an inner reset would cancel the outer style.
const (
	sgrReset   = "\x1b[0m"
	sgrBold    = "\x1b[1m"
	sgrDim     = "\x1b[2m"
	sgrRed     = "\x1b[31m"
	sgrGreen   = "\x1b[32m"
	sgrYellow  = "\x1b[33m"
	sgrMagenta = "\x1b[35m"
	sgrCyan    = "\x1b[36m"
)

// colorMode is the value of --color.
type colorMode string

const (
	colorAuto   colorMode = "auto"
	colorAlways colorMode = "always"
	colorNever  colorMode = "never"
)

// painter colors terminal output. When disabled every method returns its
// input unchanged, so callers never branch on color support.
type painter struct{ enabled bool }

// newPainter decides whether w gets color. auto colors only a terminal, and
// never when NO_COLOR is set or TERM is dumb.
func newPainter(w io.Writer, mode colorMode) painter {
	switch mode {
	case colorAlways:
		return painter{enabled: true}
	case colorNever:
		return painter{enabled: false}
	}
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return painter{}
	}
	return painter{enabled: isTerminal(w)}
}

// paint wraps s in the given SGR codes.
func (p painter) paint(codes, s string) string {
	if !p.enabled || s == "" {
		return s
	}
	return codes + s + sgrReset
}

func (p painter) dim(s string) string   { return p.paint(sgrDim, s) }
func (p painter) green(s string) string { return p.paint(sgrGreen, s) }
func (p painter) red(s string) string   { return p.paint(sgrRed, s) }
func (p painter) boldRed(s string) string {
	return p.paint(sgrBold+sgrRed, s)
}
func (p painter) yellow(s string) string  { return p.paint(sgrYellow, s) }
func (p painter) magenta(s string) string { return p.paint(sgrMagenta, s) }
func (p painter) cyan(s string) string    { return p.paint(sgrCyan, s) }

// count renders n in the given SGR codes, leaving zero plain so a clean run
// stays quiet.
func (p painter) count(n int, codes string) string {
	s := strconv.Itoa(n)
	if n == 0 {
		return s
	}
	return p.paint(codes, s)
}

// marker colors an action's leading symbol.
func (p painter) marker(symbol string) string {
	switch symbol {
	case "+":
		return p.green(symbol)
	case "~":
		return p.yellow(symbol)
	case "-":
		return p.magenta(symbol)
	case "!":
		return p.boldRed(symbol)
	case "?":
		return p.dim(symbol)
	case ">":
		return p.cyan(symbol)
	}
	return symbol
}

// isTerminal reports whether w is a character device, the dependency-free
// stand-in for an isatty check.
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

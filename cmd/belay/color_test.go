package main

import "testing"

func TestPainter(t *testing.T) {
	plain := newPainter(nil, colorNever)
	if got := plain.green("+"); got != "+" {
		t.Fatalf("disabled painter = %q, want plain", got)
	}

	colored := newPainter(nil, colorAlways)
	for symbol, want := range map[string]string{
		"+": sgrGreen + "+\x1b[0m",
		"~": sgrYellow + "~\x1b[0m",
		"-": sgrMagenta + "-\x1b[0m",
		"!": sgrBold + sgrRed + "!\x1b[0m",
		"?": sgrDim + "?\x1b[0m",
	} {
		if got := colored.marker(symbol); got != want {
			t.Errorf("marker(%q) = %q, want %q", symbol, got, want)
		}
	}

	if got := colored.count(0, sgrRed); got != "0" {
		t.Errorf("zero count = %q, want plain", got)
	}
	if got := colored.count(3, sgrGreen); got != sgrGreen+"3\x1b[0m" {
		t.Errorf("nonzero count = %q", got)
	}
}

func TestPainterAutoOptOut(t *testing.T) {
	t.Setenv("TERM", "")
	t.Setenv("NO_COLOR", "1")
	if p := newPainter(nil, colorAuto); p.enabled {
		t.Error("NO_COLOR did not disable auto color")
	}

	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "dumb")
	if p := newPainter(nil, colorAuto); p.enabled {
		t.Error("TERM=dumb did not disable auto color")
	}

	// An explicit mode wins over both opt-outs.
	if p := newPainter(nil, colorAlways); !p.enabled {
		t.Error("--color always was disabled by the environment")
	}
	if p := newPainter(nil, colorNever); p.enabled {
		t.Error("--color never enabled color")
	}
}

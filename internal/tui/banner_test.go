package tui

import (
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"resolvebench/internal/models"
)

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(s string) string {
	return ansiRE.ReplaceAllString(s, "")
}

func TestCrysknifeCrestDimensionsAndColors(t *testing.T) {
	initStyles()
	if len(crysknifeCrestLines) != len(bannerGradient) {
		t.Fatalf("line count %d != bannerGradient count %d", len(crysknifeCrestLines), len(bannerGradient))
	}
	for i, line := range crysknifeCrestLines {
		if rc := utf8.RuneCountInString(line); rc != 71 {
			t.Errorf("line %d rune count = %d, want 71", i, rc)
		}
	}

	rendered := strings.TrimSuffix(renderCrysknifeCrest(), "\n")
	lines := strings.Split(rendered, "\n")
	if len(lines) != 8 {
		t.Fatalf("rendered line count = %d, want 8", len(lines))
	}
	for i, l := range lines {
		plain := stripANSI(l)
		if rc := utf8.RuneCountInString(plain); rc != 71 {
			t.Errorf("rendered line %d rune count = %d, want 71", i, rc)
		}
	}
}

func TestHeaderResponsiveTiers(t *testing.T) {
	initStyles()
	m := &Model{
		version:      "3.1.0",
		protocol:     models.ProtocolUDP,
		profile:      models.ProfileStandard,
		scoreProfile: models.ScoreBalanced,
	}

	// Wide & tall terminal -> full D4 Crysknife Crest
	m.width, m.height = 100, 32
	full := stripANSI(m.header())
	if !strings.Contains(full, "⟨ R E S O L V E  ·  B E N C H ⟩") {
		t.Errorf("expected full Crysknife Crest header at 100x32, got:\n%s", full)
	}

	// Narrow terminal -> compact single-line header (no wrapping)
	m.width, m.height = 70, 32
	compact := stripANSI(m.header())
	if strings.Contains(compact, "⟨ R E S O L V E  ·  B E N C H ⟩") {
		t.Errorf("expected compact header at 70x32, got full banner")
	}
	if !strings.Contains(compact, "⟨◆⟩ RESOLVEBENCH") {
		t.Errorf("expected compact Crysknife wordmark at 70x32, got:\n%s", compact)
	}

	// Short terminal -> compact header
	m.width, m.height = 100, 20
	short := stripANSI(m.header())
	if strings.Contains(short, "⟨ R E S O L V E  ·  B E N C H ⟩") {
		t.Errorf("expected compact header at 100x20, got full banner")
	}
}

func TestGradientBars(t *testing.T) {
	initStyles()
	p := stripANSI(progressBar(50, 100, 20))
	if got := utf8.RuneCountInString(p); got != 20 {
		t.Errorf("progressBar width = %d, want 20", got)
	}
	b := stripANSI(inlineBar(85, 100, 10))
	if got := utf8.RuneCountInString(b); got != 10 {
		t.Errorf("inlineBar width = %d, want 10", got)
	}
}

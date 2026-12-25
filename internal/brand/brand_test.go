package brand

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSchemeSwitchingAppliesDistinctNeutralPalettes(t *testing.T) {
	defer SetScheme(SchemeBlue)

	for _, tc := range []struct {
		scheme Scheme
		dark   bool
		accent ui.Color
	}{
		{SchemeBlue, false, ui.Hex("#2563EB")},
		{SchemeBlue, true, ui.Hex("#3B82F6")},
		{SchemeGraphite, false, ui.Hex("#18181B")},
		{SchemeGraphite, true, ui.Hex("#F4F4F5")},
	} {
		SetScheme(tc.scheme)
		var got ui.Theme
		tt := ui.NewTester(func(c *ui.Context) {
			Apply(c)
			got = *c.Theme()
		}, 120, 60)
		tt.SetDark(tc.dark)
		tt.Frame()
		if got.Accent != tc.accent {
			t.Fatalf("scheme=%s dark=%v accent=%+v want %+v", tc.scheme, tc.dark, got.Accent, tc.accent)
		}
	}
}

func TestNormalizeSchemeDefaultsToBlue(t *testing.T) {
	if NormalizeScheme("") != SchemeBlue || NormalizeScheme("teal") != SchemeBlue {
		t.Fatal("unknown theme should fall back to blue")
	}
	if NormalizeScheme("GRAPHITE") != SchemeGraphite {
		t.Fatal("graphite normalization failed")
	}
}

func TestApplyGlassCardStaysLuminousUnderLightVibrancy(t *testing.T) {
	defer SetGlass(false)
	SetGlass(true)

	tt := ui.NewTester(func(c *ui.Context) {
		Apply(c)
		c.Root().Background(ui.Transparent)
		ui.Box(c).Fill().Padding(12).Background(ui.Transparent).Children(func() {
			card := ui.Box(c).Fill().Radius(12)
			ApplyGlassCard(c, card, c.Theme().Surface, c.Theme().Border)
		})
	}, 200, 120)
	tt.SetDark(false)
	tt.SetVibrancy(true)
	img := tt.Image()
	px := img.RGBAAt(100, 60)
	// Premultiplied or straight RGBA over transparent backdrop must stay bright
	// translucent white (not muddy dark gray from shader sampling RGBA(0,0,0,0)).
	if px.A < 150 || px.R < 180 || px.G < 180 || px.B < 180 {
		t.Fatalf("light vibrancy glass card rendered too dark: %+v", px)
	}
}

func TestApplyFloatingGlassStaysLuminousInLightMode(t *testing.T) {
	defer SetGlass(false)
	SetGlass(true)

	tt := ui.NewTester(func(c *ui.Context) {
		Apply(c)
		c.Root().Background(ui.Transparent)
		ui.Box(c).Fill().Padding(10).Background(ui.Transparent).Children(func() {
			bar := ui.Box(c).Fill().Radius(12)
			ApplyFloatingGlass(c, bar, 0.14, c.Theme().Background, c.Theme().Border)
		})
	}, 200, 64)
	tt.SetDark(false)
	img := tt.Image()
	px := img.RGBAAt(100, 32)
	if px.A < 210 || px.R < 220 || px.G < 220 || px.B < 220 {
		t.Fatalf("light floating glass rendered muddy/dark: %+v", px)
	}
}

func TestOverlaySelectionStaysHighContrastInGraphite(t *testing.T) {
	defer SetScheme(SchemeBlue)
	SetScheme(SchemeGraphite)
	primary, halo := OverlaySelection()
	if primary.R < 240 || primary.G < 240 || primary.B < 240 {
		t.Fatalf("graphite overlay selection should be bright white, got %+v", primary)
	}
	if halo.A < 150 {
		t.Fatalf("graphite overlay selection halo too faint: %+v", halo)
	}
}

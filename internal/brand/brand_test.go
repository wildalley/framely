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

// Package brand holds the product name and the shared visual theme.
//
// Installed files and configuration use Framely. The system application ID
// stays stable so upgrades retain portal permissions and stored credentials.
package brand

import (
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
)

const (
	// Name is the product name shown in windows, the tray and dialogs.
	Name = "Framely"
	// ChineseName is shown next to Name where there is room.
	ChineseName = "取景"
)

// Scheme identifies a user-selectable visual palette.
type Scheme string

const (
	// SchemeBlue is the default native neutral palette with a restrained system blue accent.
	SchemeBlue Scheme = "blue"
	// SchemeGraphite is a high-contrast achromatic monochrome studio palette.
	SchemeGraphite Scheme = "graphite"
)

var activeScheme atomic.Value

func init() {
	activeScheme.Store(SchemeBlue)
}

// NormalizeScheme maps any stored or user-supplied value to a supported scheme.
func NormalizeScheme(s string) Scheme {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case string(SchemeGraphite):
		return SchemeGraphite
	default:
		return SchemeBlue
	}
}

// SetScheme switches the active visual scheme for subsequent frames.
func SetScheme(s Scheme) {
	activeScheme.Store(NormalizeScheme(string(s)))
}

// CurrentScheme returns the currently active visual scheme.
func CurrentScheme() Scheme {
	if v, ok := activeScheme.Load().(Scheme); ok && v != "" {
		return v
	}
	return SchemeBlue
}

// SchemeLabel returns the localized display name of a scheme.
func SchemeLabel(s Scheme) string {
	switch NormalizeScheme(string(s)) {
	case SchemeGraphite:
		return "极致石墨灰"
	default:
		return "原生系统蓝"
	}
}

// Title names a window after one of the product's tools.
func Title(tool string) string {
	if tool == "" {
		return Name
	}
	return Name + " · " + tool
}

type palette struct {
	bg, surface, surfaceHover, surfacePressed ui.Color
	stage, border                             ui.Color
	accent, accentHover, accentPressed        ui.Color
	accentText, ink, soft, selection          ui.Color
	focus, selectionFill                      ui.Color
}

var (
	// Signal marks live recording and active capture status.
	Signal = ui.Hex("#E5484D")

	blueLight = palette{
		bg:             ui.Hex("#FFFFFF"),
		surface:        ui.Hex("#F4F4F6"),
		surfaceHover:   ui.Hex("#EAEAEF"),
		surfacePressed: ui.Hex("#DFDFE6"),
		stage:          ui.Hex("#EAECEF"),
		border:         ui.Hex("#E2E3E8"),
		accent:         ui.Hex("#2563EB"),
		accentHover:    ui.Hex("#1D4ED8"),
		accentPressed:  ui.Hex("#1E40AF"),
		accentText:     ui.Hex("#FFFFFF"),
		ink:            ui.Hex("#1D4ED8"),
		soft:           ui.Hex("#2563EB").Alpha(.11),
		selection:      ui.Hex("#2563EB"),
		focus:          ui.Hex("#2563EB").Alpha(.45),
		selectionFill:  ui.Hex("#2563EB").Alpha(.20),
	}
	blueDark = palette{
		bg:             ui.Hex("#16171A"),
		surface:        ui.Hex("#1F2025"),
		surfaceHover:   ui.Hex("#282A31"),
		surfacePressed: ui.Hex("#32353E"),
		stage:          ui.Hex("#101114"),
		border:         ui.Hex("#2C2E36"),
		accent:         ui.Hex("#3B82F6"),
		accentHover:    ui.Hex("#2563EB"),
		accentPressed:  ui.Hex("#1D4ED8"),
		accentText:     ui.Hex("#FFFFFF"),
		ink:            ui.Hex("#60A5FA"),
		soft:           ui.Hex("#3B82F6").Alpha(.18),
		selection:      ui.Hex("#60A5FA"),
		focus:          ui.Hex("#60A5FA").Alpha(.65),
		selectionFill:  ui.Hex("#60A5FA").Alpha(.28),
	}
	graphiteLight = palette{
		bg:             ui.Hex("#FFFFFF"),
		surface:        ui.Hex("#F5F5F5"),
		surfaceHover:   ui.Hex("#EBEBEB"),
		surfacePressed: ui.Hex("#E0E0E0"),
		stage:          ui.Hex("#ECECEC"),
		border:         ui.Hex("#E4E4E7"),
		accent:         ui.Hex("#18181B"),
		accentHover:    ui.Hex("#2E2E34"),
		accentPressed:  ui.Hex("#3F3F46"),
		accentText:     ui.Hex("#FFFFFF"),
		ink:            ui.Hex("#18181B"),
		soft:           ui.Hex("#18181B").Alpha(.09),
		selection:      ui.Hex("#18181B"),
		focus:          ui.Hex("#18181B").Alpha(.42),
		selectionFill:  ui.Hex("#18181B").Alpha(.16),
	}
	graphiteDark = palette{
		bg:             ui.Hex("#141416"),
		surface:        ui.Hex("#1D1D20"),
		surfaceHover:   ui.Hex("#27272B"),
		surfacePressed: ui.Hex("#323238"),
		stage:          ui.Hex("#0E0E10"),
		border:         ui.Hex("#2B2B30"),
		accent:         ui.Hex("#F4F4F5"),
		accentHover:    ui.Hex("#E4E4E7"),
		accentPressed:  ui.Hex("#D4D4D8"),
		accentText:     ui.Hex("#141416"),
		ink:            ui.Hex("#F4F4F5"),
		soft:           ui.Hex("#F4F4F5").Alpha(.14),
		selection:      ui.Hex("#E4E4E7"),
		focus:          ui.Hex("#E4E4E7").Alpha(.55),
		selectionFill:  ui.Hex("#E4E4E7").Alpha(.24),
	}
)

func activePalette(dark bool) palette {
	switch CurrentScheme() {
	case SchemeGraphite:
		if dark {
			return graphiteDark
		}
		return graphiteLight
	default:
		if dark {
			return blueDark
		}
		return blueLight
	}
}

// Accent is the accent glyph color for the given light/dark mode.
func Accent(dark bool) ui.Color {
	return activePalette(dark).ink
}

// Selection is the crisp outline color for canvas and region selection frames.
func Selection(dark bool) ui.Color {
	return activePalette(dark).selection
}

// Stage is the neutral backdrop behind an image canvas so white and dark
// screenshots both separate cleanly from the window chrome.
func Stage(c *ui.Context) ui.Color {
	return activePalette(c.Theme().Dark).stage
}

// Apply sets the active neutral brand theme on c, keeping system text metrics
// and light/dark mode native.
func Apply(c *ui.Context) {
	t := *c.Theme()
	p := activePalette(t.Dark)
	t.Background = p.bg
	t.Surface = p.surface
	t.SurfaceHover = p.surfaceHover
	t.SurfacePressed = p.surfacePressed
	t.Border = p.border
	t.Focus = p.focus
	t.Selection = p.selectionFill
	t.Accent = p.accent
	t.AccentHover = p.accentHover
	t.AccentPressed = p.accentPressed
	t.AccentText = p.accentText
	t.InactiveAccent = p.accent.Alpha(.55)
	if t.Radius < 8 {
		t.Radius = 8
	}
	c.SetTheme(&t)
}

// Soft is a translucent highlight fill for active tools, chips and nav items.
func Soft(c *ui.Context) ui.Color {
	return activePalette(c.Theme().Dark).soft
}

// Ink is high-contrast text or icon color paired with Soft.
func Ink(c *ui.Context) ui.Color {
	return activePalette(c.Theme().Dark).ink
}

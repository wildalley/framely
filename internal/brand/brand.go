// Package brand holds the product name and the shared visual theme.
//
// Installed files and configuration use Framely. The system application ID
// stays stable so upgrades retain portal permissions and stored credentials.
package brand

import (
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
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

// Appearance selects light/dark mode or follows the system.
type Appearance string

const (
	AppearanceSystem Appearance = "system"
	AppearanceLight  Appearance = "light"
	AppearanceDark   Appearance = "dark"
)

var (
	activeScheme     atomic.Value
	activeAppearance atomic.Value
	activeGlass      atomic.Bool
)

func init() {
	activeScheme.Store(SchemeBlue)
	activeAppearance.Store(AppearanceSystem)
}

// NormalizeAppearance maps any stored or user-supplied value to a supported appearance mode.
func NormalizeAppearance(s string) Appearance {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case string(AppearanceLight):
		return AppearanceLight
	case string(AppearanceDark):
		return AppearanceDark
	default:
		return AppearanceSystem
	}
}

// SetAppearance switches light/dark/system mode for subsequent frames.
func SetAppearance(a Appearance) {
	activeAppearance.Store(NormalizeAppearance(string(a)))
}

// CurrentAppearance returns the currently active appearance mode.
func CurrentAppearance() Appearance {
	if v, ok := activeAppearance.Load().(Appearance); ok && v != "" {
		return v
	}
	return AppearanceSystem
}

// ThemeSource returns the MyGo ThemeSource corresponding to the active appearance mode.
func ThemeSource() mygo.ThemeSource {
	switch CurrentAppearance() {
	case AppearanceLight:
		return mygo.ThemeLight
	case AppearanceDark:
		return mygo.ThemeDark
	default:
		return mygo.ThemeSystem
	}
}

// SetGlass enables or disables MyGo Liquid Glass surfaces and native window vibrancy.
func SetGlass(on bool) { activeGlass.Store(on) }

// Glass reports whether Liquid Glass styling is currently active.
func Glass() bool { return activeGlass.Load() }

// WindowVibrancy returns the MyGo window vibrancy material matching the current Glass setting.
func WindowVibrancy() mygo.Vibrancy {
	if Glass() {
		return mygo.VibrancySidebar
	}
	return mygo.VibrancyNone
}

// adaptiveGlass draws MyGo's native Liquid Glass in light mode and a deep
// Raycast/Linear-style obsidian smoked blur in dark mode (pure glass.Blur
// backdrop blur + smoked dark gradient + 1px specular top catch-light),
// avoiding the milky mid-gray lift of macOS dark regular glass.
type adaptiveGlass struct {
	clarity       float32
	lightTint     ui.Color
	lightTop      ui.Color
	lightBottom   ui.Color
	lightRimAlpha float32
	flatLight     bool
	blur          float32
	topAlpha      float32
	bottomAlpha   float32
	borderAlpha   float32
	rimAlpha      float32
}

func (m adaptiveGlass) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	if box.W <= 0 || box.H <= 0 {
		return
	}
	t := p.Theme()
	rad := max(radii[0], radii[1], radii[2], radii[3])
	if !t.Dark {
		if m.flatLight {
			if p.Preferences().ReduceTransparency {
				p.FillRadii(box, radii, t.Surface)
				return
			}
			if m.blur > 0 {
				glass.Blur{Radius: m.blur}.PaintMaterial(p, box, radii)
			}
			if m.lightTop.A > 0 && m.lightBottom.A > 0 {
				p.FillGradient(box, ui.LinearGradient{
					From:  m.lightTop,
					To:    m.lightBottom,
					Angle: 180,
				}, rad)
			} else {
				fill := m.lightTint
				if fill.A == 0 {
					fill = ui.RGBA(252, 253, 255, .78)
				}
				p.FillRadii(box, radii, fill)
			}
			if m.lightRimAlpha > 0 && box.W > rad*2+8 {
				inset := max(float32(4), rad*0.65)
				p.Clip(box, rad, func() {
					p.Line(box.X+inset, box.Y+0.75, box.X+box.W-inset, box.Y+0.75, 1, ui.RGBA(255, 255, 255, m.lightRimAlpha))
				})
			}
			return
		}
		glass.Glass{Style: glass.Regular, Clarity: m.clarity, Tint: m.lightTint}.PaintMaterial(p, box, radii)
		return
	}
	if p.Preferences().ReduceTransparency {
		p.FillRadii(box, radii, t.Surface)
		p.Stroke(box, t.Border, rad, 1)
		return
	}
	if m.blur > 0 {
		glass.Blur{Radius: m.blur}.PaintMaterial(p, box, radii)
	}
	p.FillGradient(box, ui.LinearGradient{
		From:  ui.RGBA(28, 30, 37, m.topAlpha),
		To:    ui.RGBA(14, 15, 19, m.bottomAlpha),
		Angle: 180,
	}, rad)
	if m.borderAlpha > 0 {
		p.Stroke(box, ui.RGBA(255, 255, 255, m.borderAlpha), rad, 1)
	}
	if m.rimAlpha > 0 && box.W > rad*2+8 {
		inset := max(float32(4), rad*0.65)
		p.Clip(box, rad, func() {
			p.Line(box.X+inset, box.Y+0.75, box.X+box.W-inset, box.Y+0.75, 1, ui.RGBA(255, 255, 255, m.rimAlpha))
		})
	}
}

// ApplyPanelBackdrop styles a window root or stage with the unified Glass
// studio gradient (or transparent under OS vibrancy), ensuring Settings, OCR,
// Video, Scroll and the Editor share the exact same backdrop depth.
func ApplyPanelBackdrop(c *ui.Context, e ui.Element) ui.Element {
	if c.Vibrancy() {
		return e.Background(ui.Transparent)
	}
	if !Glass() {
		return e.Background(c.Theme().Background)
	}
	if c.Theme().Dark {
		return e.Gradient(ui.Hex("#161922"), ui.Hex("#0B0C11"), 180)
	}
	return e.Gradient(ui.Hex("#F3F5FB"), ui.Hex("#E3E8F3"), 180)
}

// ApplyGlass styles e with adaptive glass (light Liquid Glass / dark obsidian
// smoked blur) when Glass() is enabled, or falls back to opaque colors. Use
// this for floating bars/popovers drawn over in-window content.
func ApplyGlass(e ui.Element, clarity float32, fallbackBg, fallbackBorder ui.Color) ui.Element {
	if Glass() {
		return e.Material(adaptiveGlass{
			clarity:     clarity,
			blur:        14,
			topAlpha:    .56,
			bottomAlpha: .66,
			borderAlpha: .14,
			rimAlpha:    .22,
		}).Border(0, ui.Transparent)
	}
	return e.Background(fallbackBg).Border(1, fallbackBorder)
}

// ApplyFloatingGlass styles a standalone transparent floating window (such as
// the recording control bar, countdown badge or long-screenshot console).
// Light mode uses a luminous frosted white gradient with a subtle top specular
// highlight so transparent buffers never pick up a muddy gray cast; dark mode
// uses deep obsidian smoked glass with crisp specular highlights.
func ApplyFloatingGlass(c *ui.Context, e ui.Element, clarity float32, fallbackBg, fallbackBorder ui.Color) ui.Element {
	if Glass() {
		if c.Theme().Dark {
			return e.Material(adaptiveGlass{
				clarity:     clarity,
				blur:        0,
				topAlpha:    .91,
				bottomAlpha: .96,
				borderAlpha: .14,
				rimAlpha:    .22,
			}).Border(0, ui.Transparent)
		}
		return e.Material(adaptiveGlass{
			flatLight:     true,
			lightTop:      ui.RGBA(255, 255, 255, .95),
			lightBottom:   ui.RGBA(246, 248, 252, .91),
			lightRimAlpha: .90,
			blur:          0,
		}).Border(1, ui.RGBA(15, 23, 42, .11))
	}
	return e.Background(fallbackBg).Border(1, fallbackBorder)
}

// ApplyGlassCard styles a grouped card inside a desktop panel window (settings,
// OCR, recording, long-screenshot setup) using the exact same adaptive glass
// material as floating toolbars so every window shares one cohesive glass look.
func ApplyGlassCard(c *ui.Context, e ui.Element, fallbackBg, fallbackBorder ui.Color) ui.Element {
	if Glass() {
		if c.Vibrancy() {
			// Under OS window vibrancy (Windows 11 / macOS) the window root
			// framebuffer is transparent (0,0,0,0) because DWM/AppKit paints
			// vibrancy behind the swapchain. Running shader glass.Glass over
			// transparent black without a light fill produces dark muddy gray
			// cards; use a luminous translucent white card surface instead.
			if !c.Theme().Dark {
				e.Shadow(0, 2, 10, 0, ui.RGBA(15, 23, 42, .05))
				return e.Material(adaptiveGlass{
					flatLight:     true,
					lightTop:      ui.RGBA(255, 255, 255, .86),
					lightBottom:   ui.RGBA(250, 251, 255, .79),
					lightRimAlpha: .80,
					blur:          0,
				}).Border(1, GlassWellBorder(c))
			}
			return e.Material(adaptiveGlass{
				blur:        0,
				topAlpha:    .58,
				bottomAlpha: .68,
				borderAlpha: .13,
				rimAlpha:    .20,
			}).Border(0, ui.Transparent)
		}
		if !c.Theme().Dark {
			e.Shadow(0, 4, 14, 0, ui.RGBA(15, 23, 42, .06))
		}
		return e.Material(adaptiveGlass{
			clarity:     0.22,
			blur:        12,
			topAlpha:    .58,
			bottomAlpha: .68,
			borderAlpha: .13,
			rimAlpha:    .20,
		}).Border(0, ui.Transparent)
	}
	return e.Background(fallbackBg).Border(1, fallbackBorder)
}

// ApplyGlassBar styles a sticky header or footer bar inside a desktop panel
// window with the same adaptive glass material as floating toolbars.
func ApplyGlassBar(c *ui.Context, e ui.Element, topBorder bool, fallbackBg, fallbackBorder ui.Color) ui.Element {
	if Glass() {
		e.Material(adaptiveGlass{
			clarity:     0.18,
			flatLight:   true,
			blur:        12,
			topAlpha:    .52,
			bottomAlpha: .62,
			borderAlpha: 0,
			rimAlpha:    0,
		})
		if topBorder {
			return e.BorderWidth(1, 0, 0, 0).BorderColor(GlassDivider(c))
		}
		return e.BorderWidth(0, 0, 1, 0).BorderColor(GlassDivider(c))
	}
	e.Background(fallbackBg)
	if topBorder {
		return e.BorderWidth(1, 0, 0, 0).BorderColor(fallbackBorder)
	}
	return e.BorderWidth(0, 0, 1, 0).BorderColor(fallbackBorder)
}

// ApplySidebarGlass styles a desktop panel sidebar (such as Settings navigation)
// with the same adaptive glass material as floating toolbars.
func ApplySidebarGlass(c *ui.Context, e ui.Element, fallbackBg, fallbackBorder ui.Color) ui.Element {
	if c.Vibrancy() {
		return e.Background(ui.Transparent).BorderWidth(0, 1, 0, 0).BorderColor(GlassDivider(c))
	}
	if Glass() {
		return e.Material(adaptiveGlass{
			clarity:     0.20,
			flatLight:   true,
			blur:        12,
			topAlpha:    .48,
			bottomAlpha: .58,
			borderAlpha: 0,
			rimAlpha:    0,
		}).BorderWidth(0, 1, 0, 0).BorderColor(GlassDivider(c))
	}
	return e.Background(fallbackBg).BorderWidth(0, 1, 0, 0).BorderColor(fallbackBorder)
}

// PanelBg returns the root background color for desktop panel windows.
// With native window vibrancy (macOS / Windows 11) it stays transparent;
// with shader-based Glass on Linux it uses a deep obsidian dark canvas or a
// cool soft light stage so cards separate cleanly with high contrast.
func PanelBg(c *ui.Context) ui.Color {
	if c.Vibrancy() {
		return ui.Transparent
	}
	if !Glass() {
		return c.Theme().Background
	}
	if c.Theme().Dark {
		return ui.Hex("#0E0F13")
	}
	return ui.Hex("#F1F3F7")
}

// GlassWell is a translucent recessed pill/track fill inside glass bars,
// falling back to Surface when glass mode is off.
func GlassWell(c *ui.Context) ui.Color {
	if !Glass() {
		return c.Theme().Surface
	}
	if c.Theme().Dark {
		return ui.RGBA(255, 255, 255, .055)
	}
	return ui.RGBA(15, 23, 42, .04)
}

// GlassWellBorder is a delicate hairline border for pills inside glass bars.
func GlassWellBorder(c *ui.Context) ui.Color {
	if !Glass() {
		return c.Theme().Border.Alpha(.75)
	}
	if c.Theme().Dark {
		return ui.RGBA(255, 255, 255, .10)
	}
	return ui.RGBA(15, 23, 42, .08)
}

// GlassDivider is a subtle hairline separator inside glass toolbars and panels.
func GlassDivider(c *ui.Context) ui.Color {
	if !Glass() {
		return c.Theme().Border
	}
	if c.Theme().Dark {
		return ui.RGBA(255, 255, 255, .11)
	}
	return ui.RGBA(15, 23, 42, .12)
}

// GlassButton styles a standard secondary button inside a Liquid Glass container
// so its idle/hover/pressed fills stay translucent rather than opaque gray.
func GlassButton(c *ui.Context, b ui.Element) ui.Element {
	if !Glass() {
		return b
	}
	t := c.Theme()
	bg := GlassWell(c)
	switch {
	case b.Pressed():
		bg = t.SurfacePressed
	case b.Hovered():
		bg = t.SurfaceHover
	}
	return b.Background(bg).Border(1, GlassWellBorder(c))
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

// OverlaySelection returns the primary stroke and outer contrast halo for
// screen-selection frames drawn over the dimmed desktop capture. In Graphite
// mode it switches to crisp high-contrast white+slate so selection edges stay
// unmistakable against dark IDEs, terminals and the 42% dim veil.
func OverlaySelection() (primary, halo ui.Color) {
	if CurrentScheme() == SchemeGraphite {
		return ui.Hex("#FFFFFF"), ui.RGBA(15, 23, 42, .72)
	}
	return ui.Hex("#3B82F6"), ui.RGBA(255, 255, 255, .78)
}

// Success is a calm emerald tone for completed saves, checks and tests.
func Success(dark bool) ui.Color {
	if dark {
		return ui.Hex("#4ADE80")
	}
	return ui.Hex("#15803D")
}

// Warning is an amber tone for non-blocking cautions.
func Warning(dark bool) ui.Color {
	if dark {
		return ui.Hex("#FBBF24")
	}
	return ui.Hex("#B45309")
}

// Stage is the neutral backdrop behind an image canvas so white and dark
// screenshots both separate cleanly from the window chrome.
func Stage(c *ui.Context) ui.Color {
	return activePalette(c.Theme().Dark).stage
}

// Apply sets the active neutral brand theme on c, keeping system text metrics
// and respecting the user's light/dark/system appearance preference.
func Apply(c *ui.Context) {
	var t ui.Theme
	switch CurrentAppearance() {
	case AppearanceLight:
		t = *ui.LightTheme().WithPreferences(c.Preferences())
	case AppearanceDark:
		t = *ui.DarkTheme().WithPreferences(c.Preferences())
	default:
		t = *c.Theme()
	}
	p := activePalette(t.Dark)
	t.Background = p.bg
	t.Surface = p.surface
	if t.Dark {
		t.Text = ui.Hex("#F3F5F9")
		t.TextMuted = ui.Hex("#9CA3AF")
		t.Danger = ui.Hex("#F87171")
	} else {
		t.Text = ui.Hex("#14171F")
		t.TextMuted = ui.Hex("#525866")
		t.Danger = ui.Hex("#DC2626")
	}
	if Glass() {
		if t.Dark {
			t.SurfaceHover = ui.RGBA(255, 255, 255, .10)
			t.SurfacePressed = ui.RGBA(255, 255, 255, .16)
		} else {
			t.SurfaceHover = ui.RGBA(15, 23, 42, .075)
			t.SurfacePressed = ui.RGBA(15, 23, 42, .14)
		}
	} else {
		t.SurfaceHover = p.surfaceHover
		t.SurfacePressed = p.surfacePressed
	}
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

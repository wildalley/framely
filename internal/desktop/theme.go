package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/assets"
	"github.com/wildalley/framely/internal/brand"
)

var markIcon = ui.MustParseSVG(assets.Mark)

// panelTheme applies the active neutral brand theme to a desktop panel and
// keeps scroll indicators light while retaining native scrolling, keyboard
// navigation and pointer hit targets.
func panelTheme(c *ui.Context) {
	brand.Apply(c)
	theme := *c.Theme()
	theme.ScrollbarWidth = 3
	theme.Scrollbar = theme.Text.Alpha(.45)
	c.SetTheme(&theme)
}

// brandMark is a clean neutral tile containing the product glyph.
func brandMark(c *ui.Context, size float32) {
	ui.Box(c).Size(size, size).Radius(size*.26).Shrink(0).Center().
		Background(brand.GlassWell(c)).Border(1, brand.GlassWellBorder(c)).
		Children(func() {
			ui.Icon(c, markIcon).Size(size*.6, size*.6).TextColor(brand.Accent(c.Theme().Dark))
		})
}

// panelHeader is the shared title row: brand mark, title, optional subtitle
// and trailing controls.
func panelHeader(c *ui.Context, title, subtitle string, trailing func()) {
	ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
		brandMark(c, 28)
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			ui.Text(c, title).FontSize(16).FontWeight(650).MaxLines(1)
			if subtitle != "" {
				ui.Text(c, subtitle).FontSize(12).TextColor(c.Theme().TextMuted).MaxLines(1)
			}
		})
		if trailing != nil {
			trailing()
		}
	})
}

// settingCard wraps a group of related controls in a clean surface container,
// switching to a subtle frosted glass card when GlassUI is enabled.
func settingCard(c *ui.Context, children func()) {
	t := c.Theme()
	card := ui.Column(c).FillWidth().Padding(12, 14).Gap(8).Radius(12)
	brand.ApplyGlassCard(c, card, t.Surface, t.Border)
	card.Children(children)
}

// sectionHeading renders a crisp section title and optional description.
func sectionHeading(c *ui.Context, title, desc string) {
	ui.Column(c).Gap(2).Children(func() {
		ui.Text(c, title).FontSize(15).FontWeight(650)
		if desc != "" {
			ui.Text(c, desc).FontSize(12).TextColor(c.Theme().TextMuted)
		}
	})
}

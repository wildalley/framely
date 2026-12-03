//go:build linux

package editor

import (
	"sync"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"
)

const transparentWindowCSS = `window.framely-transparent,
window.framely-transparent > box,
window.framely-transparent.background,
window.framely-transparent decoration {
  background-color: transparent;
  background-image: none;
  box-shadow: none;
  border: none;
}
`

var (
	transparentCSSOnce                  sync.Once
	transparentCSSOK                    bool
	gtkCSSProviderNew                   func() uintptr
	gtkCSSProviderLoadFromData          func(provider uintptr, data string, length int, errPtr uintptr) bool
	gtkStyleContextAddProviderForScreen func(screen, provider uintptr, priority uint32)
	gtkWidgetGetStyleContext            func(widget uintptr) uintptr
	gtkStyleContextAddClass             func(ctx uintptr, name string)
	gtkWidgetGetScreen                  func(widget uintptr) uintptr
	transparentProvider                 uintptr
)

func initTransparentCSS() bool {
	transparentCSSOnce.Do(func() {
		gtk, err := purego.Dlopen("libgtk-3.so.0", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		purego.RegisterLibFunc(&gtkCSSProviderNew, gtk, "gtk_css_provider_new")
		purego.RegisterLibFunc(&gtkCSSProviderLoadFromData, gtk, "gtk_css_provider_load_from_data")
		purego.RegisterLibFunc(&gtkStyleContextAddProviderForScreen, gtk, "gtk_style_context_add_provider_for_screen")
		purego.RegisterLibFunc(&gtkWidgetGetStyleContext, gtk, "gtk_widget_get_style_context")
		purego.RegisterLibFunc(&gtkStyleContextAddClass, gtk, "gtk_style_context_add_class")
		purego.RegisterLibFunc(&gtkWidgetGetScreen, gtk, "gtk_widget_get_screen")
		transparentProvider = gtkCSSProviderNew()
		if transparentProvider == 0 {
			return
		}
		gtkCSSProviderLoadFromData(transparentProvider, transparentWindowCSS, -1, 0)
		transparentCSSOK = true
	})
	return transparentCSSOK
}

// makeWindowTransparent clears GTK3's default opaque theme background and
// decoration box-shadow on a Transparent GtkWindow so GtkGLArea alpha=0 pixels
// reveal the real desktop instead of a white/dark window card.
func makeWindowTransparent(w *mygo.Window) {
	if w == nil || !initTransparentCSS() {
		return
	}
	handle := w.NativeHandle()
	if handle == 0 {
		return
	}
	if screen := gtkWidgetGetScreen(handle); screen != 0 {
		const priorityUser = 800
		gtkStyleContextAddProviderForScreen(screen, transparentProvider, priorityUser)
	}
	if ctx := gtkWidgetGetStyleContext(handle); ctx != 0 {
		gtkStyleContextAddClass(ctx, "framely-transparent")
	}
}

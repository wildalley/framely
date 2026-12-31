"""Render editable SVG brand assets with librsvg (rsvg-convert or librsvg-2)."""
import ctypes
from pathlib import Path
import shutil
import subprocess

ROOT = Path(__file__).resolve().parents[1]
ASSETS = ROOT / "assets"


class _RsvgRectangle(ctypes.Structure):
    _fields_ = [
        ("x", ctypes.c_double),
        ("y", ctypes.c_double),
        ("width", ctypes.c_double),
        ("height", ctypes.c_double),
    ]


def _render_with_librsvg(svg_path: Path, png_path: Path, width: int, height: int) -> None:
    rsvg = ctypes.CDLL("librsvg-2.so.2")
    cairo = ctypes.CDLL("libcairo.so.2")

    rsvg.rsvg_handle_new_from_file.argtypes = [ctypes.c_char_p, ctypes.c_void_p]
    rsvg.rsvg_handle_new_from_file.restype = ctypes.c_void_p
    rsvg.rsvg_handle_render_document.argtypes = [
        ctypes.c_void_p,
        ctypes.c_void_p,
        ctypes.POINTER(_RsvgRectangle),
        ctypes.c_void_p,
    ]
    rsvg.rsvg_handle_render_document.restype = ctypes.c_int

    cairo.cairo_image_surface_create.argtypes = [ctypes.c_int, ctypes.c_int, ctypes.c_int]
    cairo.cairo_image_surface_create.restype = ctypes.c_void_p
    cairo.cairo_create.argtypes = [ctypes.c_void_p]
    cairo.cairo_create.restype = ctypes.c_void_p
    cairo.cairo_surface_write_to_png.argtypes = [ctypes.c_void_p, ctypes.c_char_p]
    cairo.cairo_surface_write_to_png.restype = ctypes.c_int
    cairo.cairo_destroy.argtypes = [ctypes.c_void_p]
    cairo.cairo_surface_destroy.argtypes = [ctypes.c_void_p]

    err = ctypes.c_void_p()
    handle = rsvg.rsvg_handle_new_from_file(str(svg_path).encode("utf-8"), ctypes.byref(err))
    if not handle:
        raise RuntimeError(f"librsvg failed to load {svg_path}")
    surface = cairo.cairo_image_surface_create(0, width, height)  # CAIRO_FORMAT_ARGB32
    cr = cairo.cairo_create(surface)
    viewport = _RsvgRectangle(0.0, 0.0, float(width), float(height))
    ok = rsvg.rsvg_handle_render_document(handle, cr, ctypes.byref(viewport), ctypes.byref(err))
    if not ok:
        cairo.cairo_destroy(cr)
        cairo.cairo_surface_destroy(surface)
        raise RuntimeError(f"librsvg failed to render {svg_path}")
    status = cairo.cairo_surface_write_to_png(surface, str(png_path).encode("utf-8"))
    cairo.cairo_destroy(cr)
    cairo.cairo_surface_destroy(surface)
    if status != 0:
        raise RuntimeError(f"cairo failed to write {png_path} (status={status})")


def main() -> None:
    renderer = shutil.which("rsvg-convert")
    targets = [
        ("app-icon", 512, 512),
        ("tray-icon", 64, 64),
        ("tray-template", 32, 32),
        ("tray-recording", 64, 64),
    ]
    if renderer is not None:
        for name, _, _ in targets:
            subprocess.run([renderer, str(ASSETS / f"{name}.svg"), "-o", str(ASSETS / f"{name}.png")], check=True)
        for size in (32, 64, 128, 256, 512):
            subprocess.run(
                [renderer, "-w", str(size), "-h", str(size), str(ASSETS / "app-icon.svg"), "-o", str(ASSETS / "icons" / f"{size}x{size}.png")],
                check=True,
            )
        return

    for name, w, h in targets:
        _render_with_librsvg(ASSETS / f"{name}.svg", ASSETS / f"{name}.png", w, h)
    for size in (32, 64, 128, 256, 512):
        _render_with_librsvg(ASSETS / "app-icon.svg", ASSETS / "icons" / f"{size}x{size}.png", size, size)


if __name__ == "__main__":
    main()

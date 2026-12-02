//go:build !windows && !linux

package editor

import (
	"context"
	"image"

	"github.com/egoist/mygo"
)

func detectNativeWindows(_ context.Context, _ []mygo.Display) []image.Rectangle {
	return nil
}

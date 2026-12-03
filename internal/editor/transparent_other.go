//go:build !linux

package editor

import "github.com/egoist/mygo"

func makeWindowTransparent(*mygo.Window) {}

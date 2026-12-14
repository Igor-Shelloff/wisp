//go:build !windows

package autostart

import "errors"

var errUnsupported = errors.New("autostart is only supported on Windows")

func Enable(exe string) error { return errUnsupported }
func Disable() error          { return nil }
func Enabled() bool           { return false }

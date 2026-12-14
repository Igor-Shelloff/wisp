//go:build !windows

package sys

import "os/exec"

func HiddenCommand(name string, args ...string) *exec.Cmd { return exec.Command(name, args...) }

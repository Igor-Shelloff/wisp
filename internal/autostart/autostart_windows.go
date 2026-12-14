//go:build windows

package autostart

import (
	"fmt"
	"os"
	"os/user"

	"wisp/internal/sys"
)

func Enable(exe string) error {
	u, err := user.Current()
	if err != nil {
		return err
	}
	f, err := os.CreateTemp("", "wisp-task-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(buildTaskXML(exe, BackgroundArg, u.Uid)); err != nil {
		f.Close()
		return err
	}
	f.Close()

	if err := sys.HiddenCommand("schtasks", "/Create", "/TN", TaskName, "/XML", f.Name(), "/F").Run(); err != nil {
		return fmt.Errorf("cannot create the startup task: %w", err)
	}
	return nil
}

func Disable() error {
	if !Enabled() {
		return nil
	}
	if err := sys.HiddenCommand("schtasks", "/Delete", "/TN", TaskName, "/F").Run(); err != nil {
		return fmt.Errorf("cannot remove the startup task: %w", err)
	}
	return nil
}

func Enabled() bool {
	return sys.HiddenCommand("schtasks", "/Query", "/TN", TaskName).Run() == nil
}

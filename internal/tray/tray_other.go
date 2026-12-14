//go:build !windows

package tray

import "errors"

type Tray struct{}

func Start(cb Callbacks, initial State) (*Tray, error) {
	return nil, errors.New("tray is only supported on Windows")
}

func (t *Tray) SetState(s State)                {}
func (t *Tray) Notify(token, body string) error { return errors.New("tray unavailable") }
func (t *Tray) Stop()                           {}

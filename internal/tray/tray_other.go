//go:build !windows

package tray

import "errors"

func Run(string, string) error {
	return errors.New("valdog tray is only supported on Windows")
}

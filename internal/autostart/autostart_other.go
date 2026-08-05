//go:build !windows

package autostart

import "errors"

var ErrUnsupported = errors.New("autostart is only supported on Windows")

func Set(string) error {
	return ErrUnsupported
}

func Disable() error {
	return ErrUnsupported
}

func Enabled() (bool, error) {
	return false, ErrUnsupported
}

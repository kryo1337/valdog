package autostart

import "os"

func Enable() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return Set(`"` + exe + `" tray`)
}

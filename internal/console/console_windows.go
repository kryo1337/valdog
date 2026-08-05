package console

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

const attachParentProcess = ^uintptr(0)

var procAttachConsole = windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole")

func Attach() bool {
	inherited := valid(windows.STD_OUTPUT_HANDLE)
	if !attachParent() && !inherited {
		return false
	}
	adopt(windows.STD_INPUT_HANDLE, "CONIN$", &os.Stdin)
	adopt(windows.STD_OUTPUT_HANDLE, "CONOUT$", &os.Stdout)
	adopt(windows.STD_ERROR_HANDLE, "CONOUT$", &os.Stderr)
	return true
}

func attachParent() bool {
	r, _, err := procAttachConsole.Call(attachParentProcess)
	if r != 0 {
		return true
	}
	return errors.Is(err, windows.ERROR_ACCESS_DENIED)
}

func valid(id uint32) bool {
	h, err := windows.GetStdHandle(id)
	if err != nil || h == 0 || h == windows.InvalidHandle {
		return false
	}
	_, err = windows.GetFileType(h)
	return err == nil
}

func adopt(id uint32, name string, f **os.File) {
	if valid(id) {
		return
	}
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return
	}
	h, err := windows.CreateFile(p,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return
	}
	if err := windows.SetStdHandle(id, h); err != nil {
		windows.CloseHandle(h)
		return
	}
	*f = os.NewFile(uintptr(h), name)
}

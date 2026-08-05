//go:build !windows

package console

func Attach() bool {
	return true
}

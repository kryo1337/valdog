package lockfile

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Lockfile struct {
	Name     string
	PID      int
	Port     int
	Password string
	Protocol string
}

func localAppData() (string, error) {
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		return v, nil
	}
	return os.UserCacheDir()
}

func DefaultPath() (string, error) {
	base, err := localAppData()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "Riot Games", "Riot Client", "Config", "lockfile"), nil
}

func Parse(s string) (Lockfile, error) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 5 {
		return Lockfile{}, fmt.Errorf("lockfile: expected 5 fields, got %d", len(parts))
	}
	pid, err := strconv.Atoi(parts[1])
	if err != nil {
		return Lockfile{}, fmt.Errorf("lockfile: bad pid %q", parts[1])
	}
	port, err := strconv.Atoi(parts[2])
	if err != nil {
		return Lockfile{}, fmt.Errorf("lockfile: bad port %q", parts[2])
	}
	return Lockfile{
		Name:     parts[0],
		PID:      pid,
		Port:     port,
		Password: parts[3],
		Protocol: parts[4],
	}, nil
}

func Read(path string) (Lockfile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Lockfile{}, err
	}
	return Parse(string(b))
}

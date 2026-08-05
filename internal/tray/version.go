package tray

import (
	"strconv"
	"strings"
)

func updateEntry(latest, current string) (string, bool) {
	if current == "dev" || !newerVersion(latest, current) {
		return "", false
	}
	return "> update available (" + latest + ")", true
}

func newerVersion(latest, current string) bool {
	a, ok := versionParts(latest)
	if !ok {
		return false
	}
	b, ok := versionParts(current)
	if !ok {
		return false
	}
	for i := 0; i < len(a) || i < len(b); i++ {
		x, y := versionPart(a, i), versionPart(b, i)
		if x != y {
			return x > y
		}
	}
	return false
}

func versionParts(v string) ([]int, bool) {
	fields := strings.Split(strings.TrimPrefix(v, "v"), ".")
	parts := make([]int, len(fields))
	for i, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil || n < 0 {
			return nil, false
		}
		parts[i] = n
	}
	return parts, true
}

func versionPart(parts []int, i int) int {
	if i < len(parts) {
		return parts[i]
	}
	return 0
}

package lockfile

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type GameInfo struct {
	Region        string
	Shard         string
	ClientVersion string
}

const accountXPPath = ".a.pvp.net/account-xp/v1/"

var (
	glzRe     = regexp.MustCompile(`glz-([a-z0-9]+)-1\.([a-z0-9]+)\.a\.pvp\.net`)
	versionRe = regexp.MustCompile(`release-[\d.]+-shipping-\d+-\d+`)
	idRe      = regexp.MustCompile(`^[a-z0-9]{1,16}$`)
)

func ValidVersion(s string) bool {
	return s != "" && versionRe.FindString(s) == s
}

func LogPath() (string, error) {
	base, err := localAppData()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "VALORANT", "Saved", "Logs", "ShooterGame.log"), nil
}

func ParseLog(r io.Reader) (GameInfo, error) {
	var info GameInfo
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if info.Shard == "" {
			if i := strings.Index(line, accountXPPath); i >= 0 {
				host := line[:i]
				if j := strings.LastIndexByte(host, '.'); j >= 0 && idRe.MatchString(host[j+1:]) {
					info.Shard = host[j+1:]
				}
			}
		}
		if info.Region == "" {
			if m := glzRe.FindStringSubmatch(line); m != nil && idRe.MatchString(m[1]) {
				info.Region = m[1]
				if info.Shard == "" && idRe.MatchString(m[2]) {
					info.Shard = m[2]
				}
			}
		}
		if info.ClientVersion == "" && strings.Contains(line, "CI server version:") {
			if m := versionRe.FindString(line); m != "" {
				info.ClientVersion = m
			}
		}
	}
	if err := sc.Err(); err != nil {
		return info, err
	}
	if info.Shard == "pbe" {
		info.Region = "na"
	}
	return info, nil
}

func ReadLog(path string) (GameInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return GameInfo{}, err
	}
	defer f.Close()
	return ParseLog(f)
}

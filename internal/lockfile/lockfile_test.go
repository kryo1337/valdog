package lockfile

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	lf, err := Parse("Riot Client:12345:54321:s3cr3t:https\n")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if lf.Name != "Riot Client" || lf.PID != 12345 || lf.Port != 54321 || lf.Password != "s3cr3t" || lf.Protocol != "https" {
		t.Fatalf("unexpected lockfile: %+v", lf)
	}
}

func TestParseErrors(t *testing.T) {
	cases := []string{"", "a:b:c:d", "Riot Client:x:54321:p:https", "Riot Client:1:y:p:https"}
	for _, in := range cases {
		if _, err := Parse(in); err == nil {
			t.Fatalf("expected error for %q", in)
		}
	}
}

const logFixture = `[2024.01.02-10.00.00:000][  0]LogShooter: Display: CI server version: release-08.01-shipping-13-2317983
[2024.01.02-10.00.01:000][  1]LogPlatformSvcTitle: Display: [PlatformSvc] Requesting https://pd.eu.a.pvp.net/account-xp/v1/players/aaaa-bbbb
[2024.01.02-10.00.02:000][  2]LogNet: Display: connecting to https://glz-eu-1.eu.a.pvp.net/pregame/v1/players/aaaa-bbbb
`

func TestParseLog(t *testing.T) {
	info, err := ParseLog(strings.NewReader(logFixture))
	if err != nil {
		t.Fatalf("ParseLog: %v", err)
	}
	if info.Shard != "eu" {
		t.Errorf("shard = %q, want eu", info.Shard)
	}
	if info.Region != "eu" {
		t.Errorf("region = %q, want eu", info.Region)
	}
	if info.ClientVersion != "release-08.01-shipping-13-2317983" {
		t.Errorf("version = %q", info.ClientVersion)
	}
}

func TestParseLogPBE(t *testing.T) {
	const fixture = `LogPlatformSvcTitle: Display: https://pd.pbe.a.pvp.net/account-xp/v1/players/x
LogNet: connecting to https://glz-latam-1.pbe.a.pvp.net/core-game/v1/players/x
`
	info, err := ParseLog(strings.NewReader(fixture))
	if err != nil {
		t.Fatalf("ParseLog: %v", err)
	}
	if info.Shard != "pbe" || info.Region != "na" {
		t.Fatalf("got region=%q shard=%q, want na/pbe", info.Region, info.Shard)
	}
}

func TestParseLogRejectsCraftedShard(t *testing.T) {
	const fixture = `LogPlatformSvcTitle: Display: Requesting https://attacker.example/x.a.pvp.net/account-xp/v1/players/x
LogPlatformSvcTitle: Display: Requesting https://pd.EU.a.pvp.net/account-xp/v1/players/x
LogNet: connecting to https://glz-eu-1.eu.a.pvp.net/pregame/v1/players/x
`
	info, err := ParseLog(strings.NewReader(fixture))
	if err != nil {
		t.Fatalf("ParseLog: %v", err)
	}
	if info.Region != "eu" || info.Shard != "eu" {
		t.Fatalf("got region=%q shard=%q, want eu/eu", info.Region, info.Shard)
	}
}

func TestValidVersion(t *testing.T) {
	if !ValidVersion("release-08.01-shipping-13-2317983") {
		t.Fatal("valid version rejected")
	}
	bad := []string{"", "release-99", "release-08.01-shipping-13-2317983 extra", "x release-08.01-shipping-13-2317983"}
	for _, v := range bad {
		if ValidVersion(v) {
			t.Fatalf("ValidVersion(%q) = true", v)
		}
	}
}

func TestParseLogGLZOnly(t *testing.T) {
	info, err := ParseLog(strings.NewReader("connecting https://glz-ap-1.ap.a.pvp.net/pregame\n"))
	if err != nil {
		t.Fatalf("ParseLog: %v", err)
	}
	if info.Region != "ap" || info.Shard != "ap" {
		t.Fatalf("got region=%q shard=%q", info.Region, info.Shard)
	}
	if info.ClientVersion != "" {
		t.Fatalf("version = %q, want empty", info.ClientVersion)
	}
}

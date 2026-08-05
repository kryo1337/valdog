package tray

import "testing"

func TestNewerVersion(t *testing.T) {
	cases := []struct {
		latest  string
		current string
		want    bool
	}{
		{"v1.2.3", "v1.2.3", false},
		{"v1.2.3", "1.2.3", false},
		{"1.2.3", "v1.2.3", false},
		{"v1.2.2", "v1.2.3", false},
		{"v1.2.4", "v1.2.3", true},
		{"v1.3.0", "v1.2.9", true},
		{"v2.0", "v1.9.9", true},
		{"v1.2", "v1.2.0", false},
		{"v1.2.0", "v1.2", false},
		{"v1.2.1", "v1.2", true},
		{"", "v1.2.3", false},
		{"v1.2.3", "", false},
		{"v1.2.3-rc1", "v1.2.3", false},
		{"latest", "v1.2.3", false},
		{"v1.2.4", "dev", false},
	}
	for _, tc := range cases {
		if got := newerVersion(tc.latest, tc.current); got != tc.want {
			t.Errorf("newerVersion(%q, %q) = %v, want %v", tc.latest, tc.current, got, tc.want)
		}
	}
}

func TestUpdateEntry(t *testing.T) {
	title, show := updateEntry("v1.2.4", "v1.2.3")
	if !show || title != "> update available (v1.2.4)" {
		t.Fatalf("updateEntry = %q, %v, want the newer tag shown", title, show)
	}

	if _, show := updateEntry("v1.2.4", "dev"); show {
		t.Fatal("a dev build must not offer an update")
	}
	if _, show := updateEntry("v1.2.3", "v1.2.3"); show {
		t.Fatal("the running version is not an update")
	}
	if _, show := updateEntry("v1.2.2", "v1.2.3"); show {
		t.Fatal("an older tag must hide the entry again")
	}
	if _, show := updateEntry("", "v1.2.3"); show {
		t.Fatal("a missing tag must hide the entry again")
	}
}

package localapi

import (
	"encoding/base64"
	"testing"
)

func TestDecodePrivate(t *testing.T) {
	cases := []struct {
		name string
		json string
		want PrivatePresence
	}{
		{
			name: "flat",
			json: `{"isValid":true,"sessionLoopState":"INGAME","partyId":"party-1","partySize":3,"accountLevel":204}`,
			want: PrivatePresence{SessionLoopState: StateIngame, PartyID: "party-1", PartySize: 3, AccountLevel: 204},
		},
		{
			name: "nested",
			json: `{"isValid":true,
				"matchPresenceData":{"sessionLoopState":"PREGAME"},
				"partyPresenceData":{"partyId":"party-2","partySize":5},
				"playerPresenceData":{"accountLevel":57}}`,
			want: PrivatePresence{SessionLoopState: StatePregame, PartyID: "party-2", PartySize: 5, AccountLevel: 57},
		},
		{
			name: "mixed",
			json: `{"sessionLoopState":"MENUS","accountLevel":12,"partyPresenceData":{"partyId":"party-3","partySize":1}}`,
			want: PrivatePresence{SessionLoopState: StateMenus, PartyID: "party-3", PartySize: 1, AccountLevel: 12},
		},
		{
			name: "unknown state",
			json: `{"sessionLoopState":"SOMETHING"}`,
			want: PrivatePresence{SessionLoopState: StateUnknown},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodePrivate(base64.StdEncoding.EncodeToString([]byte(tc.json)))
			if err != nil {
				t.Fatalf("DecodePrivate: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestDecodePrivateEmpty(t *testing.T) {
	got, err := DecodePrivate("")
	if err != nil {
		t.Fatalf("DecodePrivate: %v", err)
	}
	if got.SessionLoopState != StateUnknown {
		t.Fatalf("got %+v", got)
	}
}

func TestDecodePrivateBadBase64(t *testing.T) {
	if _, err := DecodePrivate("!!!!"); err == nil {
		t.Fatal("expected error")
	}
}

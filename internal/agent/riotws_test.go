package agent

import (
	"context"
	"testing"
	"time"

	"github.com/kryo1337/valdog/internal/lockfile"
)

const (
	selfPUUID  = "11111111-1111-1111-1111-111111111111"
	otherPUUID = "22222222-2222-2222-2222-222222222222"
)

func TestIsSelfPresenceEvent(t *testing.T) {
	cases := []struct {
		name string
		data string
		want bool
	}{
		{
			name: "self in uri",
			data: `[8,"OnJsonApiEvent_chat_v4_presences",{"data":{},"eventType":"Update","uri":"/chat/v4/presences/` + selfPUUID + `"}]`,
			want: true,
		},
		{
			name: "self in data puuid",
			data: `[8,"OnJsonApiEvent_chat_v4_presences",{"data":{"puuid":"` + selfPUUID + `"},"uri":"/chat/v4/presences"}]`,
			want: true,
		},
		{
			name: "self in presences list",
			data: `[8,"OnJsonApiEvent_chat_v4_presences",{"data":{"presences":[{"puuid":"` + otherPUUID + `"},{"puuid":"` + selfPUUID + `"}]},"uri":"/chat/v4/presences"}]`,
			want: true,
		},
		{
			name: "friend only",
			data: `[8,"OnJsonApiEvent_chat_v4_presences",{"data":{"presences":[{"puuid":"` + otherPUUID + `"}]},"uri":"/chat/v4/presences/` + otherPUUID + `"}]`,
			want: false,
		},
		{
			name: "other event name",
			data: `[8,"OnJsonApiEvent_chat_v4_friends",{"data":{"puuid":"` + selfPUUID + `"},"uri":"/chat/v4/friends"}]`,
			want: false,
		},
		{
			name: "subscription ack",
			data: `[5,"OnJsonApiEvent_chat_v4_presences"]`,
			want: false,
		},
		{
			name: "empty frame",
			data: `[]`,
			want: false,
		},
		{
			name: "not json",
			data: `not json`,
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isSelfPresenceEvent([]byte(tc.data), selfPUUID); got != tc.want {
				t.Errorf("isSelfPresenceEvent = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWatchPresencesSignalsAfterSubscribing(t *testing.T) {
	rs := riotWSServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	events := make(chan struct{}, 1)
	alive := make(chan struct{}, 1)
	go watchPresences(ctx, lockfile.Lockfile{Port: rs.port, Password: "x"}, selfPUUID, events, alive)

	select {
	case <-events:
	case <-time.After(10 * time.Second):
		t.Fatal("a successful subscribe should signal the loop")
	}
	select {
	case <-alive:
		t.Fatal("subscribing alone must not count as a live subscription")
	case <-time.After(500 * time.Millisecond):
	}
	select {
	case <-alive:
	case <-time.After(watchGrace + 10*time.Second):
		t.Fatal("surviving the grace window should report the subscription alive")
	}
}

func TestWatchPresencesStaysSilentWhenTheSocketDiesEarly(t *testing.T) {
	rs := riotWSDeadServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	events := make(chan struct{}, 1)
	alive := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- watchPresences(ctx, lockfile.Lockfile{Port: rs.port, Password: "x"}, selfPUUID, events, alive)
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a socket that dies should report an error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the watcher to die")
	}
	select {
	case <-alive:
		t.Fatal("a subscription that dies before the grace window must not report alive")
	default:
	}
}

func TestIsSelfPresenceEventWithoutSelfPUUID(t *testing.T) {
	data := `[8,"OnJsonApiEvent_chat_v4_presences",{"data":{"puuid":"` + selfPUUID + `"},"uri":"/chat/v4/presences"}]`
	if isSelfPresenceEvent([]byte(data), "") {
		t.Error("an unknown self puuid must not match")
	}
}

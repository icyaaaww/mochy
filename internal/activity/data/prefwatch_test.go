package data

import (
	"context"
	"testing"

	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/store"
)

var watchedPrefs = PrefWatch{Topics: []string{"memory", "capture", "model"}}

// A pref watch wakes its owner for a hint of one of its topics and for a
// resync, and for nothing else.
func TestPrefWatchWakesOnlyForItsOwner(t *testing.T) {
	t.Parallel()
	pref := func(payload string) store.Hint {
		return store.Hint{Topic: domain.PrefTopic, Payload: []byte(payload)}
	}
	for name, tc := range map[string]struct {
		h    store.Hint
		want bool
	}{
		"memory":         {pref(`{"owner":"alice","topic":"memory"}`), true},
		"capture":        {pref(`{"owner":"alice","topic":"capture"}`), true},
		"model":          {pref(`{"owner":"alice","topic":"model"}`), true},
		"another owner":  {pref(`{"owner":"bob","topic":"memory"}`), false},
		"unknown switch": {pref(`{"owner":"alice","topic":"theme"}`), false},
		"identity":       {pref(`{"owner":"alice","topic":"identity"}`), false},
		"malformed":      {pref(`alice`), false},
		"other topic":    {store.Hint{Topic: "other", Payload: []byte(`{"owner":"alice","topic":"memory"}`)}, false},
		"resync":         {store.Hint{Topic: store.ResyncTopic}, true},
	} {
		if got := watchedPrefs.wakes(tc.h, "alice"); got != tc.want {
			t.Errorf("%s: wakes = %v, want %v", name, got, tc.want)
		}
	}
}

type chanHints struct{ c chan store.Hint }

func (h chanHints) Publish(store.Tx, string, []byte) error { return nil }
func (h chanHints) Subscribe(context.Context, ...string) <-chan store.Hint {
	return h.c
}

// Wakes the reader has not taken merge into one, and the watch closes when
// its hints end.
func TestPrefWatchMergesAndCloses(t *testing.T) {
	t.Parallel()
	in := make(chan store.Hint)
	w := watchedPrefs
	w.Hints = chanHints{in}
	out := w.Watch(t.Context(), "alice")
	for range 3 {
		in <- store.Hint{Topic: domain.PrefTopic, Payload: []byte(`{"owner":"alice","topic":"memory"}`)}
	}
	in <- store.Hint{Topic: domain.PrefTopic, Payload: []byte(`{"owner":"bob","topic":"memory"}`)}
	close(in)
	n := 0
	for range out {
		n++
	}
	if n != 1 {
		t.Fatalf("wakes = %d, want the three merged into 1", n)
	}
}

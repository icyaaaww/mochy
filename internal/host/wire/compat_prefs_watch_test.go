package wire

import (
	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/store"
	"testing"
)

func TestPrefWatchWakesOnlyForItsOwner(t *testing.T) {
	t.Parallel()
	pref := func(payload string) store.Hint {
		return store.Hint{Topic: actdomain.PrefTopic, Payload: []byte(payload)}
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
		if got := forOwner(tc.h, "alice"); got != tc.want {
			t.Errorf("%s: forOwner = %v, want %v", name, got, tc.want)
		}
	}
}

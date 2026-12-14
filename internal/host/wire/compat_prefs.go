package wire

import (
	activitydata "github.com/mochyai/mochy/internal/activity/data"
	capturedata "github.com/mochyai/mochy/internal/capture/data"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	memoryapp "github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	modelsql "github.com/mochyai/mochy/internal/model/data/sql"
)

// compatPrefs are the owners of the old preferences: memory's settings
// alone (extraction is not wired), capture's consent, and the watch over
// their hints.
func (s *stack) compatPrefs() kit.Prefs {
	return kit.Prefs{
		Memory:  memoryapp.NewSettingsService(s.DB, memorydata.Binder(s.DB)),
		Consent: s.Capture.Consent,
		Watch:   activitydata.PrefWatch{Hints: s.DB.Hints(), Topics: prefTopics}.Watch,
		Tx:      s.DB,
	}
}

// prefTopics are the pref hint topics of the three switches; the old
// frontend knows no other, so any other topic (identity, agent) is not
// forwarded.
var prefTopics = []string{memorydata.HintTopic, capturedata.HintTopic, modelsql.HintTopic}

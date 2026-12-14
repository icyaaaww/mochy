package loop

import (
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

// FinishStop is the stop reason of a round that ended with the provider
// finish reason, by the model's finish vocabulary (modeldomain.ClassifyFinish).
func FinishStop(reason string) StopReason {
	switch c := modeldomain.ClassifyFinish(reason); {
	case c.CutAtLength():
		return StopLength
	case c == modeldomain.FinishStoppedEarly:
		return StopFiltered
	}
	return StopEndTurn
}

// cutFailure is the failure a round cut short by its finish reason ends
// the run with; ok is false for any other stop.
func cutFailure(s StopReason) (FailureKind, bool) {
	switch s {
	case StopLength:
		return runevent.FailureOutputTruncated, true
	case StopFiltered:
		return runevent.FailureContentFiltered, true
	}
	return "", false
}

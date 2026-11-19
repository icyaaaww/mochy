package domain

type AttemptPlan string

const (
	AttemptDone       AttemptPlan = "done"
	AttemptEndStopped AttemptPlan = "end_stopped"
	AttemptDrive      AttemptPlan = "drive"
)

// PlanAttempt decides an attempt from the run's root alone: ended is Done
// (it also covers a crash between the run end and work.End), stopping ends
// it stopped, anything else drives. Whether the run waits is the loop's
// NextStep, folded from committed history.
func PlanAttempt(r Record) AttemptPlan {
	switch {
	case r.Ended():
		return AttemptDone
	case r.Stopping():
		return AttemptEndStopped
	}
	return AttemptDrive
}

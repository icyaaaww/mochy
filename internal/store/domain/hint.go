package domain

// MaxHintBytes bounds a Hint payload: it carries IDs only.
const MaxHintBytes = 256

// Hint is a wake-up signal delivered after commit. It may be lost, merged
// or repeated and carries IDs only.
type Hint struct {
	Topic   string
	Payload []byte
}

// Topics the store publishes itself.
const (
	// ResyncTopic is the synthetic Hint sent after a subscription reconnects:
	// poll everything once. Every subscriber gets it whatever its topics.
	ResyncTopic = "store:resync"
)

// IsResync reports the synthetic reconnect Hint.
func (h Hint) IsResync() bool { return h.Topic == ResyncTopic }

// CheckHint rejects a payload over MaxHintBytes.
func CheckHint(h Hint) error {
	if len(h.Payload) > MaxHintBytes {
		return ErrHintTooLarge
	}
	return nil
}

// CoalesceHints drops repeats of the same (Topic, Payload) within one Tx,
// keeping first-seen order, and rejects an oversized Hint.
func CoalesceHints(hs []Hint) ([]Hint, error) {
	out := make([]Hint, 0, len(hs))
	seen := make(map[[2]string]bool, len(hs))
	for _, h := range hs {
		if err := CheckHint(h); err != nil {
			return nil, err
		}
		k := [2]string{h.Topic, string(h.Payload)}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, h)
	}
	return out, nil
}

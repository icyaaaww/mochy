package domain

import (
	"encoding/json"

	"github.com/mochyai/mochy/internal/kernel"
)

// PrefTopic is the Hint every preference owner publishes when an owner's
// preferences change; its payload is a PrefHint.
const PrefTopic = "account-pref-changed"

// PrefHint is the payload of PrefTopic. Topic names which preference to
// re-read; Tree narrows an agent draft's hint to its tree.
type PrefHint struct {
	Owner kernel.OwnerID `json:"owner"`
	Topic string         `json:"topic"`
	Tree  kernel.TreeID  `json:"tree,omitempty"`
}

func (h PrefHint) Encode() ([]byte, error) { return json.Marshal(h) }

func DecodePrefHint(b []byte) (PrefHint, error) {
	var h PrefHint
	err := json.Unmarshal(b, &h)
	return h, err
}

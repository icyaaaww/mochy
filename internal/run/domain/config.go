package domain

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// configV1 is the stored form of a ConfigSnapshot (and optional machine mount
// intent) that travels with a queued turn; inbox keeps it as opaque bytes.
type configV1 struct {
	V        int               `json:"v"`
	Body     []byte            `json:"body"`
	Hash     []byte            `json:"hash"`
	Mode     agentdomain.Mode  `json:"mode"`
	FgWindow time.Duration     `json:"fg_window"`
	Mount    *kernel.MachineID `json:"mount,omitempty"`
}

// EncodeTurnConfig encodes c and the turn's machine mount intent (nil keeps
// the mount, pointer to "" detaches) as the bytes a queued turn stores.
func EncodeTurnConfig(c ConfigSnapshot, mount *kernel.MachineID) ([]byte, error) {
	b, err := json.Marshal(configV1{V: 1, Body: c.Body, Hash: c.Hash, Mode: c.Mode, FgWindow: c.FgWindow, Mount: mount})
	if err != nil {
		return nil, fmt.Errorf("run: encode config: %w", err)
	}
	return b, nil
}

// DecodeTurnConfig reads what EncodeTurnConfig wrote.
func DecodeTurnConfig(b []byte) (ConfigSnapshot, *kernel.MachineID, error) {
	var v configV1
	if err := json.Unmarshal(b, &v); err != nil {
		return ConfigSnapshot{}, nil, fmt.Errorf("%w: config: %w", ErrInvalidRun, err)
	}
	if v.V != 1 {
		return ConfigSnapshot{}, nil, fmt.Errorf("%w: config version %d", ErrInvalidRun, v.V)
	}
	var mount *kernel.MachineID
	if v.Mount != nil {
		m := *v.Mount
		mount = &m
	}
	return ConfigSnapshot{Body: slices.Clone(v.Body), Hash: slices.Clone(v.Hash),
		Mode: v.Mode, FgWindow: v.FgWindow}, mount, nil
}

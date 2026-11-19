package domain

import (
	"errors"
	"fmt"
)

var (
	ErrInvalidSpec     = errors.New("agent: invalid spec")
	ErrModeConflict    = errors.New("agent: chat mode cannot select tool groups or skills")
	ErrReservedID      = errors.New("agent: preset id uses the reserved builtin: prefix")
	ErrBuiltinReadOnly = errors.New("agent: built-in agents are read-only")
	ErrNameTaken       = errors.New("agent: preset name taken")
	ErrPresetNotFound  = errors.New("agent: preset not found")
	ErrDraftNotFound   = errors.New("agent: draft not found")
	ErrConflict        = errors.New("agent: conflict")
	ErrBaseChanged     = errors.New("agent: base preset changed since the draft started")
	ErrSaveAsRequired  = errors.New("agent: draft base is built-in or deleted; save as a new preset")
	ErrModelRequired   = errors.New("agent: no model given by request, draft or preset")
	ErrUnknownSkill    = errors.New("agent: unknown skill")
	ErrSkillManifest   = errors.New("agent: invalid skill manifest")
	ErrSkillChanged    = errors.New("agent: skill content changed since admission")
	// ErrSkillWarning marks a skill that loaded but breaks a soft rule.
	ErrSkillWarning = errors.New("agent: skill warning")
	// ErrInvalidOrder is an ErrInvalidSpec, so callers mapping that keep working.
	ErrInvalidOrder = fmt.Errorf("%w: the order must name each of the owner's presets once", ErrInvalidSpec)
)

package domain

import "errors"

var (
	ErrEmptyContent     = errors.New("inbox: empty content")
	ErrNoOwner          = errors.New("inbox: no owner")
	ErrInvalidItem      = errors.New("inbox: invalid item")
	ErrNotPromotable    = errors.New("inbox: item not promotable")
	ErrItemClaimed      = errors.New("inbox: item claimed")
	ErrItemWithdrawn    = errors.New("inbox: item withdrawn")
	ErrNotClaimable     = errors.New("inbox: item not claimable")
	ErrNoToolCall       = errors.New("inbox: no tool call")
	ErrInvalidSpec      = errors.New("inbox: invalid ask spec")
	ErrInvalidPrompts   = errors.New("inbox: invalid prompts")
	ErrInvalidSubject   = errors.New("inbox: invalid subject")
	ErrPresenceMismatch = errors.New("inbox: presence key mismatch")
	ErrInvalidAnswer    = errors.New("inbox: invalid answer")
	ErrInvalidOutcome   = errors.New("inbox: invalid outcome")
	ErrInvalidPresence  = errors.New("inbox: invalid presence")
	ErrInvalidSnapshot  = errors.New("inbox: invalid snapshot")
	ErrNotPending       = errors.New("inbox: item not pending")
	ErrInvalidDelivery  = errors.New("inbox: invalid delivery")
	ErrInboxFull        = errors.New("inbox: inbox full")
	ErrItemTooLarge     = errors.New("inbox: item too large")
)

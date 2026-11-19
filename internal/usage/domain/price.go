package domain

import (
	"errors"
	"math"
)

// ErrCreditsExhausted: the owner's balance on the request's channel is
// used up; the request is refused before anything is sent.
var ErrCreditsExhausted = errors.New("usage: channel balance used up")

// MicroCredits is how many of the unit balances and charges are kept in
// make one credit.
const MicroCredits = 1_000_000

// ToMicro is credits in micro-credits, rounded.
func ToMicro(credits float64) int64 { return int64(math.Round(credits * MicroCredits)) }

// Credits is micro in credits.
func Credits(micro int64) float64 { return float64(micro) / MicroCredits }

// Price is what one request costs, in micro-credits per million tokens of
// each kind: the configured credits per million tokens, ToMicro'd, so the
// stored price is exact. It is frozen in the request's Attribution at
// Begin, so a price changed while the request runs does not change its
// charge. The zero Price charges nothing: a request on the owner's own
// channel.
type Price struct {
	Input, Cached, CacheWrite, Output int64
}

// Cost is what u costs at p in micro-credits, rounded up so no priced
// request is free. Input counts every prompt token: cache reads and writes
// are priced apart from the fresh rest, never below zero.
func (p Price) Cost(u TokenUsage) int64 {
	fresh := max(u.Input-u.CachedInput-u.CacheWrite, 0)
	// tokens × micro-credits per 1M tokens / 1M = micro-credits.
	cost := fresh*p.Input + u.CachedInput*p.Cached + u.CacheWrite*p.CacheWrite + u.Output*p.Output
	return (cost + MicroCredits - 1) / MicroCredits
}

// Charge is what t takes off the owner's balance on its channel: the cost
// of its new usage less that of the old, at the frozen price. Only a
// Finish has usage, so it is the whole cost of the request, a late one
// upgrading an Interrupted record included.
func (t Transition) Charge() int64 {
	p := t.Attribution.Price
	return p.Cost(t.To.Usage) - p.Cost(t.From.Usage)
}

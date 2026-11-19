package domain

import (
	"math/big"
	"math/rand/v2"
	"testing"
)

// micro is credits per million tokens as a Price field.
func micro(credits float64) int64 { return ToMicro(credits) }

// Ports old TestCreditCostPricesEachTokenKind: each request is priced per
// token kind, cache reads and writes apart from the rest of the prompt,
// output at its own price, rounded up; an unpriced model costs nothing.
func TestPriceCost(t *testing.T) {
	official := Price{Input: micro(2), Cached: micro(0.5), CacheWrite: micro(3), Output: micro(8)}
	for _, c := range []struct {
		name string
		p    Price
		u    TokenUsage
		want int64
	}{
		// 500 fresh×2 + 400 cached×0.5 + 100 written×3 + 100 out×8
		{"each kind", official, TokenUsage{Known: true, Input: 1000, CachedInput: 400, CacheWrite: 100, Output: 100},
			1000 + 200 + 300 + 800},
		{"a priced request is never free", Price{Input: micro(0.001)}, TokenUsage{Known: true, Input: 1}, 1},
		{"unpriced", Price{}, TokenUsage{Known: true, Input: 5}, 0},
		{"cache counts above the prompt", official, TokenUsage{Known: true, Input: 10, CachedInput: 20}, 10},
		{"no usage", official, TokenUsage{}, 0},
	} {
		if got := c.p.Cost(c.u); got != c.want {
			t.Errorf("%s: cost %d, want %d", c.name, got, c.want)
		}
	}
}

// A Finish is charged its whole cost at the price frozen at Begin, a late
// one upgrading an Interrupted record too; Begin and Interrupt charge
// nothing.
func TestTransitionCharge(t *testing.T) {
	a := Attribution{Price: Price{Input: micro(2), Output: micro(8)}}
	used := TokenUsage{Known: true, Input: 100, Output: 10}
	for _, c := range []struct {
		name     string
		from, to State
		want     int64
	}{
		{"begin", State{}, State{Status: StatusOpen}, 0},
		{"finish", State{Status: StatusOpen}, State{Status: StatusCompleted, Usage: used}, 100*2 + 10*8},
		{"interrupt", State{Status: StatusOpen}, State{Status: StatusInterrupted}, 0},
		{"late finish", State{Status: StatusInterrupted}, State{Status: StatusCompleted, Usage: used}, 100*2 + 10*8},
	} {
		if got := (Transition{From: c.from, To: c.to, Attribution: a}).Charge(); got != c.want {
			t.Errorf("%s: charge %d, want %d", c.name, got, c.want)
		}
	}
	if ToMicro(8.42) != 8_420_000 || Credits(1_500_000) != 1.5 {
		t.Fatalf("units: %d %v", ToMicro(8.42), Credits(1_500_000))
	}
}

// A request at the most Finish accepts, at the highest price the bound is
// meant for, costs exactly what the arithmetic says; int64 does not wrap
// anywhere inside the bound. The reference is big-integer.
func TestPriceCostInsideTheBoundIsExact(t *testing.T) {
	const top = 10_000 * MicroCredits // credits per million tokens, in micro
	ref := func(p Price, u TokenUsage) int64 {
		fresh := max(u.Input-u.CachedInput-u.CacheWrite, 0)
		sum := new(big.Int)
		for _, t := range [][2]int64{{fresh, p.Input}, {u.CachedInput, p.Cached}, {u.CacheWrite, p.CacheWrite}, {u.Output, p.Output}} {
			sum.Add(sum, new(big.Int).Mul(big.NewInt(t[0]), big.NewInt(t[1])))
		}
		sum.Add(sum, big.NewInt(MicroCredits-1))
		return sum.Div(sum, big.NewInt(MicroCredits)).Int64()
	}
	p := Price{Input: top, Cached: top, CacheWrite: top, Output: top}
	cases := []TokenUsage{
		{Known: true, Input: MaxTokens, CachedInput: MaxTokens, CacheWrite: MaxTokens, Output: MaxTokens},
		{Known: true, Input: MaxTokens, Output: MaxTokens},
		{Known: true, CachedInput: MaxTokens, CacheWrite: MaxTokens, Output: MaxTokens},
		{Known: true, Input: MaxTokens, CachedInput: MaxTokens / 2, CacheWrite: MaxTokens / 2, Output: MaxTokens},
	}
	rng := rand.New(rand.NewPCG(7, 11))
	for range 2000 {
		cases = append(cases, TokenUsage{Known: true, Input: rng.Int64N(MaxTokens + 1), CachedInput: rng.Int64N(MaxTokens + 1),
			CacheWrite: rng.Int64N(MaxTokens + 1), Output: rng.Int64N(MaxTokens + 1)})
	}
	for _, u := range cases {
		if err := u.validateReported(); err != nil {
			t.Fatalf("%+v: %v", u, err)
		}
		got, want := p.Cost(u), ref(p, u)
		if got != want || got < 0 {
			t.Fatalf("%+v: cost %d, exact %d", u, got, want)
		}
		if c := (Transition{From: State{Status: StatusInterrupted}, To: State{Status: StatusCompleted, Usage: u},
			Attribution: Attribution{Price: p}}).Charge(); c != want {
			t.Fatalf("%+v: charge %d, exact %d", u, c, want)
		}
	}
}

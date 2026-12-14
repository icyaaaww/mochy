package probe

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// balancePaths are each balance reader's GET, relative to the channel's
// current base URL.
var balancePaths = map[string]string{
	domain.BalanceDeepSeek:      "/user/balance",
	domain.BalanceMoonshot:      "/users/me/balance",
	domain.BalanceOpenRouterKey: "/key",
}

// Balance reads c's balance alone.
func (r *Reader) Balance(ctx context.Context, c app.ProbeChannel) (*domain.ChannelBalance, error) {
	if !c.HasPreset || balancePaths[c.Preset.Balance] == "" {
		return nil, domain.ErrNoBalance
	}
	b, res := r.balance(ctx, c)
	if res.Err != nil {
		return nil, res.Err
	}
	return b, nil
}

// balance reads c's balance; the result says whether the key worked.
func (r *Reader) balance(ctx context.Context, c app.ProbeChannel) (*domain.ChannelBalance, result) {
	base := c.Channel.BaseURL()
	res := r.get(ctx, c, request{url: join(base, balancePaths[c.Preset.Balance]), auth: bearer(c.Key), bound: base, keyed: true})
	if !res.OK {
		return nil, res
	}
	var (
		b   *domain.ChannelBalance
		err error
	)
	switch c.Preset.Balance {
	case domain.BalanceDeepSeek:
		b, err = parseDeepSeekBalance(res.body)
	case domain.BalanceMoonshot:
		b, err = parseMoonshotBalance(res.body, c.Preset.Currency)
	case domain.BalanceOpenRouterKey:
		b, err = parseOpenRouterKey(res.body)
	}
	if err != nil {
		// The key worked; only the answer is not understood.
		res.Err = &domain.ProbeError{Kind: domain.ProbeHTTP, Status: 200}
		return nil, res
	}
	return b, res
}

// Prefer CNY, otherwise the first entry. An empty wallet can give way
// to a funded one, but never hide a debt. Keep the original amount text.
func parseDeepSeekBalance(body []byte) (*domain.ChannelBalance, error) {
	var v struct {
		IsAvailable  *bool `json:"is_available"`
		BalanceInfos []struct {
			Currency     string `json:"currency"`
			TotalBalance string `json:"total_balance"`
		} `json:"balance_infos"`
	}
	if err := json.Unmarshal(body, &v); err != nil || len(v.BalanceInfos) == 0 {
		return nil, errShape
	}
	info := v.BalanceInfos[0]
	for _, i := range v.BalanceInfos {
		if i.Currency == "CNY" {
			info = i
			break
		}
	}
	amount, err := strconv.ParseFloat(strings.TrimSpace(info.TotalBalance), 64)
	if err != nil {
		return nil, errShape
	}
	if amount == 0 {
		for _, other := range v.BalanceInfos {
			value, err := strconv.ParseFloat(strings.TrimSpace(other.TotalBalance), 64)
			if err == nil && finite(value) && value > 0 {
				info, amount = other, value
				break
			}
		}
	}
	low := amount <= 0 || (v.IsAvailable != nil && !*v.IsAvailable)
	return &domain.ChannelBalance{Kind: domain.BalanceAccount, Amount: info.TotalBalance, Currency: info.Currency, Low: low}, nil
}

// parseMoonshotBalance reads GET /users/me/balance, which names no
// currency: the known channel's.
func parseMoonshotBalance(body []byte, currency string) (*domain.ChannelBalance, error) {
	var v struct {
		Data *struct {
			AvailableBalance num `json:"available_balance"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &v); err != nil || v.Data == nil || !v.Data.AvailableBalance.ok {
		return nil, errShape
	}
	a := v.Data.AvailableBalance.v
	return &domain.ChannelBalance{Kind: domain.BalanceAccount, Amount: money(a), Currency: currency, Low: a <= 0}, nil
}

// parseOpenRouterKey reads GET /key: what is left of the key's limit, or
// with no limit this month's spend. It is the key's, not the account's.
func parseOpenRouterKey(body []byte) (*domain.ChannelBalance, error) {
	var v struct {
		Data *struct {
			Limit                  *float64 `json:"limit"`
			LimitRemaining         *float64 `json:"limit_remaining"`
			UsageMonthly           *float64 `json:"usage_monthly"`
			IsFreeTier             bool     `json:"is_free_tier"`
			FreeModelDailyRequests *struct {
				Remaining *int `json:"remaining"`
			} `json:"free_model_daily_requests"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &v); err != nil || v.Data == nil {
		return nil, errShape
	}
	d := v.Data
	b := &domain.ChannelBalance{Currency: "USD", UsedMonth: d.UsageMonthly}
	if d.Limit != nil && d.LimitRemaining != nil {
		b.Kind, b.Amount, b.Limit, b.Low = domain.BalanceKeyRemaining, money(*d.LimitRemaining), d.Limit, *d.LimitRemaining <= 0
	} else {
		used := 0.0
		if d.UsageMonthly != nil {
			used = *d.UsageMonthly
		}
		b.Kind, b.Amount, b.UsedMonth = domain.BalanceMonthUsed, money(used), nil
	}
	if d.IsFreeTier && d.FreeModelDailyRequests != nil {
		b.FreeRequestsLeft = d.FreeModelDailyRequests.Remaining
	}
	return b, nil
}

// money is an amount as text to two decimals.
func money(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }

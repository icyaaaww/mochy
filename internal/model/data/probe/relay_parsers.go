package probe

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

type sub2RateLimit struct {
	Limit     num `json:"limit"`
	Used      num `json:"used"`
	Remaining num `json:"remaining"`
}

func (r *Reader) trySub2APIUsage(ctx context.Context, c app.ProbeChannel, root string) relayTry {
	res := r.get(ctx, c, request{url: join(root, "/v1/usage"), bound: root, auth: bearer(c.Key)})
	if !res.OK {
		return failTry(res)
	}
	var v struct {
		Mode       string          `json:"mode"`
		IsValid    *bool           `json:"isValid"`
		Unit       string          `json:"unit"`
		Balance    num             `json:"balance"`
		Remaining  num             `json:"remaining"`
		Quota      *sub2RateLimit  `json:"quota"`
		RateLimits json.RawMessage `json:"rate_limits"`
	}
	if json.Unmarshal(res.body, &v) != nil || v.IsValid == nil || (v.Mode != "quota_limited" && v.Mode != "unrestricted") {
		return relayTry{res: res, nonAuth: true}
	}
	cur := "USD"
	if u := strings.ToUpper(strings.TrimSpace(v.Unit)); u == "USD" || u == "CNY" {
		cur = u
	}
	invalid := !*v.IsValid
	switch {
	case v.Balance.ok:
		return relayTry{res: res, balance: &domain.ChannelBalance{
			Kind: domain.BalanceAccount, Amount: money(v.Balance.v), Currency: cur, Low: v.Balance.v <= 0 || invalid,
		}}
	case v.Quota != nil && v.Quota.Remaining.ok:
		return relayTry{res: res, balance: remainingBalance(*v.Quota, cur, invalid, true)}
	case v.Remaining.ok:
		return relayTry{res: res, balance: &domain.ChannelBalance{
			Kind: domain.BalanceKeyRemaining, Amount: money(v.Remaining.v), Currency: cur, Low: v.Remaining.v <= 0 || invalid,
		}}
	}
	if best, ok := minRateLimit(v.RateLimits); ok {
		return relayTry{res: res, balance: remainingBalance(best, cur, invalid, false)}
	}
	return relayTry{res: res, nonAuth: true}
}

func remainingBalance(rl sub2RateLimit, cur string, invalid, includeUsed bool) *domain.ChannelBalance {
	b := &domain.ChannelBalance{
		Kind: domain.BalanceKeyRemaining, Amount: money(rl.Remaining.v), Currency: cur, Low: rl.Remaining.v <= 0 || invalid,
	}
	if rl.Limit.ok {
		l := rl.Limit.v
		b.Limit = &l
	}
	if includeUsed && rl.Used.ok {
		u := rl.Used.v
		b.UsedTotal = &u
	}
	return b
}

func minRateLimit(raw json.RawMessage) (sub2RateLimit, bool) {
	if len(raw) == 0 {
		return sub2RateLimit{}, false
	}
	var list []sub2RateLimit
	if json.Unmarshal(raw, &list) != nil {
		var byName map[string]sub2RateLimit
		if json.Unmarshal(raw, &byName) != nil {
			return sub2RateLimit{}, false
		}
		for _, item := range byName {
			list = append(list, item)
		}
	}
	var (
		best  sub2RateLimit
		found bool
	)
	for _, item := range list {
		if !item.Remaining.ok {
			continue
		}
		if !found || item.Remaining.v < best.Remaining.v {
			best, found = item, true
		}
	}
	return best, found
}

func (r *Reader) tryLiteLLMKey(ctx context.Context, c app.ProbeChannel, root string) relayTry {
	res := r.get(ctx, c, request{url: join(root, "/key/info"), bound: root, auth: bearer(c.Key)})
	if !res.OK {
		return failTry(res)
	}
	var v struct {
		Info map[string]json.RawMessage `json:"info"`
	}
	if json.Unmarshal(res.body, &v) != nil || v.Info == nil {
		return relayTry{res: res, nonAuth: true}
	}
	var spend, maxBudget num
	if raw, ok := v.Info["spend"]; !ok || json.Unmarshal(raw, &spend) != nil || !spend.ok {
		return relayTry{res: res, nonAuth: true}
	}
	_, hasMax := v.Info["max_budget"]
	_, hasName := v.Info["key_name"]
	_, hasToken := v.Info["token_id"]
	if !hasMax && !hasName && !hasToken {
		return relayTry{res: res, nonAuth: true}
	}
	if raw, ok := v.Info["max_budget"]; ok {
		if err := json.Unmarshal(raw, &maxBudget); err != nil {
			maxBudget = num{}
		}
	}
	if maxBudget.ok && maxBudget.v > 0 {
		return remainingCost(res, maxBudget.v, spend.v, true)
	}
	return relayTry{res: res, balance: &domain.ChannelBalance{
		Kind: domain.BalanceTotalUsed, Amount: money(spend.v), Currency: "USD",
	}}
}

func (r *Reader) tryCRSStats(ctx context.Context, c app.ProbeChannel, root string) relayTry {
	// Machine and browser relays only seal header credentials and store
	// request bodies in plaintext queue payloads; never place a key in Body
	// outside in-process server egress.
	if c.Target.Location != egress.LocationServer {
		return relayTry{}
	}
	payload, err := json.Marshal(struct {
		APIKey string `json:"apiKey"`
	}{APIKey: c.Key.Reveal()})
	if err != nil {
		return relayTry{}
	}
	res := r.get(ctx, c, request{method: http.MethodPost, url: join(root, "/apiStats/api/user-stats"), bound: root, body: payload})
	if !res.OK {
		return failTry(res)
	}
	var v struct {
		Success *bool `json:"success"`
		Data    *struct {
			Limits *struct {
				TotalCostLimit   num `json:"totalCostLimit"`
				DailyCostLimit   num `json:"dailyCostLimit"`
				CurrentTotalCost num `json:"currentTotalCost"`
				CurrentDailyCost num `json:"currentDailyCost"`
			} `json:"limits"`
			Usage *struct {
				Total *struct {
					Cost num `json:"cost"`
				} `json:"total"`
			} `json:"usage"`
		} `json:"data"`
	}
	if json.Unmarshal(res.body, &v) != nil || v.Success == nil || !*v.Success || v.Data == nil {
		return relayTry{res: res, nonAuth: true}
	}
	l := v.Data.Limits
	var usageCost num
	if v.Data.Usage != nil && v.Data.Usage.Total != nil {
		usageCost = v.Data.Usage.Total.Cost
	}
	var (
		totalUsed    float64
		hasTotalUsed bool
	)
	if l != nil && l.CurrentTotalCost.ok {
		totalUsed, hasTotalUsed = l.CurrentTotalCost.v, true
	} else if usageCost.ok {
		totalUsed, hasTotalUsed = usageCost.v, true
	}
	if l != nil && l.TotalCostLimit.ok && l.TotalCostLimit.v > 0 && hasTotalUsed {
		return remainingCost(res, l.TotalCostLimit.v, totalUsed, true)
	}
	if l != nil && l.DailyCostLimit.ok && l.DailyCostLimit.v > 0 && l.CurrentDailyCost.ok {
		return remainingCost(res, l.DailyCostLimit.v, l.CurrentDailyCost.v, false)
	}
	if hasTotalUsed {
		return relayTry{res: res, balance: &domain.ChannelBalance{
			Kind: domain.BalanceTotalUsed, Amount: money(totalUsed), Currency: "USD",
		}}
	}
	return relayTry{res: res, nonAuth: true}
}

func (r *Reader) tryUserBalance(ctx context.Context, c app.ProbeChannel, root string) relayTry {
	res := r.get(ctx, c, request{url: join(root, "/api/v1/user/balance"), bound: root, auth: bearer(c.Key)})
	if !res.OK {
		return failTry(res)
	}
	var v struct {
		Error               json.RawMessage `json:"error"`
		TotalBalance        num             `json:"total_balance"`
		SubscriptionBalance num             `json:"subscription_balance"`
		PayAsYouGoBalance   num             `json:"pay_as_you_go_balance"`
	}
	if json.Unmarshal(res.body, &v) != nil || hasJSONError(v.Error) {
		return relayTry{res: res, nonAuth: true}
	}
	if !v.TotalBalance.ok || (!v.SubscriptionBalance.ok && !v.PayAsYouGoBalance.ok) {
		return relayTry{res: res, nonAuth: true}
	}
	return relayTry{res: res, balance: &domain.ChannelBalance{
		Kind: domain.BalanceAccount, Amount: money(v.TotalBalance.v), Currency: "USD", Low: v.TotalBalance.v <= 0,
	}}
}

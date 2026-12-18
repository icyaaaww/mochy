package probe

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

type billingSubscription struct {
	Error        json.RawMessage `json:"error"`
	Object       string          `json:"object"`
	HardLimitUSD num             `json:"hard_limit_usd"`
	Balance      num             `json:"balance"`
}

type billingMemo struct {
	done bool
	sub  billingSubscription
	res  result
	ok   bool
}

func (r *Reader) fetchBillingSubscription(ctx context.Context, c app.ProbeChannel, root string, memo *billingMemo) (billingSubscription, result, bool) {
	if memo != nil && memo.done {
		return memo.sub, memo.res, memo.ok
	}
	res := r.get(ctx, c, request{url: join(root, "/v1/dashboard/billing/subscription"), bound: root, auth: bearer(c.Key)})
	var (
		sub billingSubscription
		ok  bool
	)
	if res.OK && json.Unmarshal(res.body, &sub) == nil && !hasJSONError(sub.Error) {
		ok = true
	}
	if memo != nil {
		*memo = billingMemo{done: true, sub: sub, res: res, ok: ok}
	}
	return sub, res, ok
}

func (r *Reader) tryNewAPIToken(ctx context.Context, c app.ProbeChannel, root string, memo *billingMemo) relayTry {
	res := r.get(ctx, c, request{url: join(root, "/api/usage/token/"), bound: root, auth: bearer(c.Key)})
	if !res.OK {
		return failTry(res)
	}
	var v struct {
		Code json.RawMessage `json:"code"`
		Data *struct {
			Object         string          `json:"object"`
			TotalGranted   num             `json:"total_granted"`
			TotalUsed      num             `json:"total_used"`
			TotalAvailable num             `json:"total_available"`
			UnlimitedQuota *bool           `json:"unlimited_quota"`
			UserQuota      json.RawMessage `json:"user_quota"`
		} `json:"data"`
	}
	if json.Unmarshal(res.body, &v) != nil || v.Data == nil {
		return relayTry{res: res, nonAuth: true}
	}
	var codeBool bool
	hasBoolCode := len(v.Code) > 0 && json.Unmarshal(v.Code, &codeBool) == nil
	if hasBoolCode && !codeBool {
		return relayTry{res: res, nonAuth: true}
	}
	d := v.Data
	uqAvail, uqUsed, hasUQ := parseUserQuota(d.UserQuota)
	matched := (hasBoolCode && codeBool) || d.Object == "token_usage"
	hasField := d.TotalGranted.ok || d.TotalUsed.ok || d.TotalAvailable.ok || d.UnlimitedQuota != nil || hasUQ
	if !matched || !hasField {
		return relayTry{res: res, nonAuth: true}
	}

	st, stRes, stOK := r.relayStatus(ctx, c, root)
	if !stOK {
		return failTry(stRes)
	}
	cur, scale := "USD", 1.0/st.quotaPerUnit
	if st.displayType == "CNY" && st.exchangeRate > 0 {
		cur, scale = "CNY", st.exchangeRate/st.quotaPerUnit
	}
	conv := func(q float64) (float64, bool) {
		val := q * scale
		return val, finite(val)
	}
	if hasUQ {
		amt, ok := conv(uqAvail.v)
		if !ok {
			return relayTry{res: res, nonAuth: true}
		}
		b := &domain.ChannelBalance{Kind: domain.BalanceAccount, Amount: money(amt), Currency: cur, Low: amt <= 0}
		if uqUsed.ok {
			if u, ok := conv(uqUsed.v); ok {
				b.UsedTotal = &u
			}
		}
		return relayTry{res: res, balance: b}
	}
	unlimited := (d.UnlimitedQuota != nil && *d.UnlimitedQuota) || (d.TotalGranted.ok && d.TotalGranted.v < 0)
	// Gateways configured in account-quota mode report the account's real
	// remaining quota in total_available (including zero or debt) even when the
	// key has unlimited_quota=true, and expose the account's real cap (< sentinel)
	// on /v1/dashboard/billing/subscription instead of the 1e8 unlimited sentinel.
	if unlimited && d.TotalAvailable.ok && !(d.TotalGranted.ok && d.TotalGranted.v < 0) &&
		finite(d.TotalAvailable.v/st.quotaPerUnit) && d.TotalAvailable.v/st.quotaPerUnit < unlimitedHardLimit {
		sub, subRes, subOK := r.fetchBillingSubscription(ctx, c, root, memo)
		if !subOK && isTransient(subRes) {
			return failTry(subRes)
		}
		if subOK && sub.HardLimitUSD.ok && sub.HardLimitUSD.v >= 0 && sub.HardLimitUSD.v < unlimitedHardLimit {
			avail, ok := conv(d.TotalAvailable.v)
			if !ok {
				return relayTry{res: res, nonAuth: true}
			}
			b := &domain.ChannelBalance{Kind: domain.BalanceAccount, Amount: money(avail), Currency: cur, Low: avail <= 0}
			if d.TotalUsed.ok {
				if u, ok := conv(d.TotalUsed.v); ok {
					b.UsedTotal = &u
				}
			}
			return relayTry{res: res, balance: b}
		}
	}
	if unlimited || (!d.TotalAvailable.ok && !d.TotalGranted.ok) {
		used := 0.0
		if d.TotalUsed.ok {
			var ok bool
			if used, ok = conv(d.TotalUsed.v); !ok {
				return relayTry{res: res, nonAuth: true}
			}
		}
		return relayTry{res: res, balance: &domain.ChannelBalance{
			Kind: domain.BalanceTotalUsed, Amount: money(used), Currency: cur,
		}}
	}
	var rawRem float64
	switch {
	case d.TotalAvailable.ok:
		rawRem = d.TotalAvailable.v
	case d.TotalGranted.ok && d.TotalUsed.ok:
		rawRem = d.TotalGranted.v - d.TotalUsed.v
	default:
		rawRem = d.TotalGranted.v
	}
	rem, ok := conv(rawRem)
	if !ok {
		return relayTry{res: res, nonAuth: true}
	}
	b := &domain.ChannelBalance{Kind: domain.BalanceKeyRemaining, Amount: money(rem), Currency: cur, Low: rem <= 0}
	if d.TotalGranted.ok && d.TotalGranted.v >= 0 {
		if l, ok := conv(d.TotalGranted.v); ok {
			b.Limit = &l
		}
	}
	if d.TotalUsed.ok {
		if u, ok := conv(d.TotalUsed.v); ok {
			b.UsedTotal = &u
		}
	}
	return relayTry{res: res, balance: b}
}

func (r *Reader) tryBillingCompat(ctx context.Context, c app.ProbeChannel, root string, memo *billingMemo) relayTry {
	sub, res, ok := r.fetchBillingSubscription(ctx, c, root, memo)
	if !res.OK {
		return failTry(res)
	}
	if !ok || (sub.Object != "billing_subscription" && !sub.HardLimitUSD.ok && !sub.Balance.ok) {
		return relayTry{res: res, nonAuth: true}
	}
	if sub.Balance.ok {
		return relayTry{res: res, balance: &domain.ChannelBalance{
			Kind: domain.BalanceAccount, Amount: money(sub.Balance.v), Currency: "USD", Low: sub.Balance.v <= 0,
		}}
	}
	endDate := r.clock.Now().UTC().AddDate(0, 0, 1).Format("2006-01-02")
	usagePath := fmt.Sprintf("/v1/dashboard/billing/usage?start_date=1970-01-01&end_date=%s", endDate)
	ures := r.get(ctx, c, request{url: join(root, usagePath), bound: root, auth: bearer(c.Key)})
	if !ures.OK {
		return failTry(ures)
	}
	var u struct {
		Error      json.RawMessage `json:"error"`
		TotalUsage num             `json:"total_usage"`
		UsedUSD    num             `json:"used_usd"`
	}
	if json.Unmarshal(ures.body, &u) != nil || hasJSONError(u.Error) {
		return relayTry{res: ures, nonAuth: true}
	}
	var (
		used   float64
		usedOK bool
	)
	if u.TotalUsage.ok && finite(u.TotalUsage.v/100) {
		used, usedOK = u.TotalUsage.v/100, true
	} else if u.UsedUSD.ok {
		used, usedOK = u.UsedUSD.v, true
	}
	if !usedOK {
		return relayTry{res: ures, nonAuth: true}
	}
	if sub.HardLimitUSD.ok && sub.HardLimitUSD.v > 0 && sub.HardLimitUSD.v < unlimitedHardLimit {
		return remainingCost(ures, sub.HardLimitUSD.v, used, true)
	}
	return relayTry{res: ures, balance: &domain.ChannelBalance{
		Kind: domain.BalanceTotalUsed, Amount: money(used), Currency: "USD",
	}}
}

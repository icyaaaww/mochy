package probe

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/model/domain"
)

// OpenRouter's GET /key, in its documented shape (no key was at hand).
const (
	orKeyLimited = `{"data":{"label":"sk-or-v1-0e6…","limit":10,"limit_remaining":7.6,"usage":2.4,"usage_monthly":2.4,"is_free_tier":true,"free_model_daily_requests":{"used":13,"limit":50,"remaining":37}}}`
	orKeyNoLimit = `{"data":{"limit":null,"limit_remaining":null,"usage_monthly":12.4,"is_free_tier":false,"budgets":[]}}`
	orKeySpent   = `{"data":{"limit":10,"limit_remaining":0,"usage_monthly":10,"is_free_tier":false}}`
	// Kimi's GET /users/me/balance, documented; it names no currency.
	moonshotBalance = `{"code":0,"data":{"available_balance":42.5,"voucher_balance":0,"cash_balance":42.5},"scode":"0x0","status":true}`
	moonshotSpent   = `{"code":0,"data":{"available_balance":-0.02,"voucher_balance":0,"cash_balance":-0.02},"status":true}`
	deepseekSpent   = `{"is_available":false,"balance_infos":[{"currency":"USD","total_balance":"0.00"},{"currency":"CNY","total_balance":"0.00"}]}`
)

func intp(v int) *int { return &v }

func TestBalance(t *testing.T) {
	for _, tt := range []struct {
		name, id, path, body string
		want                 domain.ChannelBalance
	}{
		{"deepseek", "deepseek", "/v1/user/balance", fixture(t, "ds_balance.json"),
			domain.ChannelBalance{Kind: domain.BalanceAccount, Amount: "79.37", Currency: "CNY"}},
		{"deepseek spent, CNY first", "deepseek", "/v1/user/balance", deepseekSpent,
			domain.ChannelBalance{Kind: domain.BalanceAccount, Amount: "0.00", Currency: "CNY", Low: true}},
		{"positive before zero", "deepseek", "/v1/user/balance",
			`{"is_available":true,"balance_infos":[{"currency":"USD","total_balance":"3.2500"},{"currency":"CNY","total_balance":"0.00"}]}`,
			domain.ChannelBalance{Kind: domain.BalanceAccount, Amount: "3.2500", Currency: "USD"}},
		{"both positive", "deepseek", "/v1/user/balance",
			`{"balance_infos":[{"currency":"USD","total_balance":"7.00"},{"currency":"CNY","total_balance":"1.00"}]}`,
			domain.ChannelBalance{Kind: domain.BalanceAccount, Amount: "1.00", Currency: "CNY"}},
		{"unavailable with funds", "deepseek", "/v1/user/balance",
			`{"is_available":false,"balance_infos":[{"currency":"CNY","total_balance":"0"},{"currency":"USD","total_balance":"2.00"}]}`,
			domain.ChannelBalance{Kind: domain.BalanceAccount, Amount: "2.00", Currency: "USD", Low: true}},
		{"overdrawn", "deepseek", "/v1/user/balance",
			`{"balance_infos":[{"currency":"CNY","total_balance":"-1.00"},{"currency":"USD","total_balance":"2.00"}]}`,
			domain.ChannelBalance{Kind: domain.BalanceAccount, Amount: "-1.00", Currency: "CNY", Low: true}},
		{"kimi", "moonshotai-cn", "/v1/users/me/balance", moonshotBalance,
			domain.ChannelBalance{Kind: domain.BalanceAccount, Amount: "42.50", Currency: "CNY"}},
		{"kimi spent", "moonshotai-cn", "/v1/users/me/balance", moonshotSpent,
			domain.ChannelBalance{Kind: domain.BalanceAccount, Amount: "-0.02", Currency: "CNY", Low: true}},
		{"openrouter limited, free tier", "openrouter", "/v1/key", orKeyLimited,
			domain.ChannelBalance{Kind: domain.BalanceKeyRemaining, Amount: "7.60", Currency: "USD", Limit: fp(10), UsedMonth: fp(2.4), FreeRequestsLeft: intp(37)}},
		{"openrouter no limit", "openrouter", "/v1/key", orKeyNoLimit,
			domain.ChannelBalance{Kind: domain.BalanceMonthUsed, Amount: "12.40", Currency: "USD"}},
		{"openrouter spent", "openrouter", "/v1/key", orKeySpent,
			domain.ChannelBalance{Kind: domain.BalanceKeyRemaining, Amount: "0.00", Currency: "USD", Limit: fp(10), UsedMonth: fp(10), Low: true}},
		{"siliconflow funded", "siliconflow-cn", "/v1/user/info",
			`{"code":20000,"message":"Ok","status":true,"data":{"totalBalance":" 18.45 "}}`,
			domain.ChannelBalance{Kind: domain.BalanceAccount, Amount: "18.45", Currency: "CNY"}},
		{"siliconflow zero", "siliconflow-cn", "/v1/user/info",
			`{"status":true,"data":{"totalBalance":"0.00"}}`,
			domain.ChannelBalance{Kind: domain.BalanceAccount, Amount: "0.00", Currency: "CNY", Low: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			u := newUpstream(t, map[string]reply{tt.path: {200, tt.body}})
			b, _, err := newReader(&sender{}).Balance(t.Context(), channel(t, u, tt.id, "sk-test"))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(*b, tt.want) {
				t.Fatalf("got  %+v\nwant %+v", *b, tt.want)
			}
			if h, _ := u.got(tt.path); h.Get("Authorization") != "Bearer sk-test" {
				t.Fatal("balance sent without the key")
			}
		})
	}
}

// A channel without a balance has none to read; a failed read says why.
func TestBalanceErrors(t *testing.T) {
	u := newUpstream(t, map[string]reply{"/v1/key": {401, fixture(t, "or_key_nokey.json")}})
	r := newReader(&sender{})
	if _, _, err := r.Balance(t.Context(), channel(t, u, "zhipuai", "k")); !errors.Is(err, domain.ErrNoBalance) {
		t.Fatalf("no balance: %v", err)
	}
	if _, adapter, err := r.Balance(t.Context(), channel(t, u, "", "k")); !errors.Is(err, domain.ErrNoBalance) || adapter != domain.BalanceAdapterNone {
		t.Fatalf("unknown channel: err=%v adapter=%q", err, adapter)
	}
	_, _, err := r.Balance(t.Context(), channel(t, u, "openrouter", "k"))
	var pe *domain.ProbeError
	if !errors.As(err, &pe) || pe.Kind != domain.ProbeAuth || pe.Status != 401 {
		t.Fatalf("refused: %v", err)
	}
	u = newUpstream(t, map[string]reply{
		"/v1/user/balance": {200, `{"unexpected":true}`},
		"/v1/user/info":    {200, `{"status":false,"data":{"totalBalance":"10.00"}}`},
	})
	if _, _, err := r.Balance(t.Context(), channel(t, u, "deepseek", "k")); !errors.As(err, &pe) || pe.Kind != domain.ProbeHTTP {
		t.Fatalf("unreadable: %v", err)
	}
	if _, _, err := r.Balance(t.Context(), channel(t, u, "siliconflow-cn", "k")); !errors.As(err, &pe) || pe.Kind != domain.ProbeHTTP {
		t.Fatalf("status false: %v", err)
	}
}

// OpenRouter's key is judged by its balance: the list stays public.
func TestProbeOpenRouterKey(t *testing.T) {
	u := newUpstream(t, map[string]reply{
		"/v1/models": {200, fixture(t, "openrouter_models.json")},
		"/v1/key":    {401, fixture(t, "or_key_nokey.json")},
	})
	got := newReader(&sender{}).Probe(t.Context(), channel(t, u, "openrouter", "sk-or-v1-bad"))
	if got.Auth != domain.AuthInvalid || got.Error.Kind != domain.ProbeAuth || len(got.Models) != 3 || got.ModelsError != nil {
		t.Fatalf("auth %s error %+v models %d", got.Auth, got.Error, len(got.Models))
	}
}

// Nothing of the key or the upstream's text reaches the result.
func TestProbeSendsNoUpstreamText(t *testing.T) {
	u := newUpstream(t, map[string]reply{"/v1/models": {401, fixture(t, "ds_bad.json")}, "/v1/user/balance": {500, "sk-secret-echo"}})
	r := newReader(&sender{}).Probe(t.Context(), channel(t, u, "deepseek", "sk-secret-echo"))
	s := fmt.Sprintf("%+v %v %v", r, r.Error, r.ModelsError)
	if strings.Contains(s, "sk-secret") || strings.Contains(s, "Authentication") {
		t.Fatalf("leaked: %s", s)
	}
}

// A sender that cannot reach the channel (the computer is offline, the
// browser tab gone) is a network failure; so is an upstream that is not
// there. An answer over the limit is refused as http.
func TestProbeTransportFailures(t *testing.T) {
	u := newUpstream(t, nil)
	off := &sender{fail: &egress.Error{Kind: egress.KindNotReady, Reason: egress.ReasonMachineOffline}}
	got := newReader(off).Probe(t.Context(), channel(t, u, "deepseek", "k"))
	if got.Auth != domain.AuthUnknown || got.Error == nil || got.Error.Kind != domain.ProbeNetwork ||
		got.ModelsError.Kind != domain.ProbeNetwork {
		t.Fatalf("no sender: %+v", got)
	}
	u.Close()
	got = newReader(&sender{}).Probe(t.Context(), channel(t, u, "deepseek", "k"))
	if got.Error == nil || got.Error.Kind != domain.ProbeNetwork {
		t.Fatalf("unreachable: %+v", got.Error)
	}
	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.Copy(w, io.LimitReader(zeros{}, maxBody+1))
	}))
	defer big.Close()
	c := channel(t, &upstream{Server: big}, "", "k")
	res := newReader(&sender{}).get(t.Context(), c, request{url: big.URL, keyed: true})
	if res.OK || res.Err == nil || res.Err.Kind != domain.ProbeHTTP {
		t.Fatalf("over the limit: %+v", res)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// Every request to a channel carries the headers it was given (a known
// channel's), the public catalog none of them; each leaves from the
// channel's target.
func TestProbeCarriesChannelHeaders(t *testing.T) {
	u := newUpstream(t, map[string]reply{
		"/v1/models":     {200, fixture(t, "openrouter_models.json")},
		"/v1/key":        {200, orKeyNoLimit},
		"/api/v1/models": {200, fixture(t, "aihubmix_catalog.json")},
	})
	s := &sender{}
	c := channel(t, u, "openrouter", "sk-or")
	c.Header = http.Header{"X-Openrouter-Title": {"Mochy"}}
	newReader(s).Probe(t.Context(), c)
	for _, p := range []string{"/v1/models", "/v1/key"} {
		if h, _ := u.got(p); h.Get("X-OpenRouter-Title") != "Mochy" {
			t.Fatalf("%s headers %v", p, h)
		}
	}
	for _, tg := range s.targets {
		if tg != c.Target {
			t.Fatalf("sent from %+v, want %+v", tg, c.Target)
		}
	}
	a := channel(t, u, "aihubmix", "sk-a")
	a.Header = http.Header{"X-Channel": {"yes"}}
	newReader(s).Probe(t.Context(), a)
	if h, _ := u.got("/api/v1/models"); h.Get("X-Channel") != "" {
		t.Fatalf("the public catalog got the channel's headers: %v", h)
	}
}

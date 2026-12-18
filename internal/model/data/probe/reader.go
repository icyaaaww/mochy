package probe

import (
	"context"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// catalogTTL is how long AiHubMix's public catalog is reused: it is the
// same for every user and about 1MB.
const catalogTTL = 10 * time.Minute

// Reader implements app.ChannelReader over an egress.Sender.
type Reader struct {
	sender egress.Sender
	clock  kernel.Clock

	mu        sync.Mutex
	catalog   map[string]catalogEntry
	catalogAt time.Time
	statuses  map[statusKey]statusEntry
}

var _ app.ChannelReader = (*Reader)(nil)

// NewReader reads through s; clock ages the cached public catalog.
func NewReader(s egress.Sender, clock kernel.Clock) *Reader {
	return &Reader{sender: s, clock: clock}
}

// Probe reads c's model list, the key check and the balance at once.
func (r *Reader) Probe(ctx context.Context, c app.ProbeChannel) domain.ProbeResult {
	var (
		wg              sync.WaitGroup
		models          []domain.ChannelModel
		list, chk, bal  result
		balance         *domain.ChannelBalance
		hasList, hasBal bool
		keyed           = c.Key.Reveal() != ""
		hasChk          = keyed && c.HasPreset && c.Preset.Check != ""
	)
	if kind := listKind(c); kind != domain.ListNone {
		hasList = true
		wg.Go(func() { models, list = r.models(ctx, c, kind) })
	}
	if hasChk {
		base := c.Channel.BaseURL()
		wg.Go(func() {
			chk = r.get(ctx, c, request{url: join(base, c.Preset.Check), auth: bearer(c.Key), bound: base, keyed: true})
		})
	}
	if keyed && c.HasPreset && c.Preset.Balance != "" {
		hasBal = true
		wg.Go(func() { balance, bal = r.balance(ctx, c) })
	}
	wg.Wait()

	out := domain.ProbeResult{Auth: domain.AuthUnknown, Models: []domain.ChannelModel{}, Balance: balance}
	var all []domain.ProbeOutcome
	if hasList {
		all = append(all, list.ProbeOutcome)
		out.ModelsError = list.Err
		if models != nil {
			out.Models = models
		}
	}
	if hasChk {
		all = append(all, chk.ProbeOutcome)
	}
	if hasBal {
		all = append(all, bal.ProbeOutcome)
	}
	out.Auth, out.Error = domain.JudgeProbe(all)
	if keyed && !c.HasPreset && mayProbeRelayBalance(out.Auth, hasList, list) {
		out.Balance, out.BalanceAdapter = r.probeRelayBalance(ctx, c, list.header, out.Auth == domain.AuthOK)
	}
	return out
}

// listJudgesKey reports whether c's model list tells whether its key
// works: not when the list is public (OpenRouter), nor when the channel
// has a check for that because its list answers any key (AiHubMix).
func listJudgesKey(c app.ProbeChannel, kind string) bool {
	return kind != domain.ListOpenRouter && (!c.HasPreset || c.Preset.Check == "")
}

// listKind is how c's models are read: its known channel's way, else by
// its first format.
func listKind(c app.ProbeChannel) string {
	if c.HasPreset {
		return c.Preset.ModelList
	}
	if fs := c.Channel.Formats(); len(fs) > 0 {
		switch fs[0] {
		case domain.FormatAnthropic:
			return domain.ListAnthropic
		case domain.FormatGoogle:
			return domain.ListGemini
		}
	}
	return domain.ListOpenAI
}

// baseFor is the base URL c sends the first of formats it lists to; its
// own base URL when it lists none of them or sends that one to a full
// endpoint.
func baseFor(c *domain.Channel, formats ...domain.Format) string {
	listed := c.Formats()
	for _, f := range formats {
		if slices.Contains(listed, f) {
			base, _ := c.Address(f)
			return base
		}
	}
	return c.BaseURL()
}

// origin is u's scheme and host.
func origin(u string) string {
	parsed, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}

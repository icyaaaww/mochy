package app

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/domain"
)

// Router resolves routes for RoutePreview and turns a CallSpec into a
// Bound model for Bind. live holds the calls of this process by branch,
// for SwitchNow.
type Router struct {
	routes    RouteSource
	states    RouteRepo
	sender    egress.Sender
	models    ChatModels
	creds     CredentialSource
	images    Images
	usage     UsageLog
	publicURL bool
	opts      options
	live      liveCalls
}

// NewRouter: publicURLReachable says whether upstreams can fetch this
// deployment's signed URLs; it is fixed per deployment (D-model-app-14).
func NewRouter(routes RouteSource, states RouteRepo, sender egress.Sender, models ChatModels, creds CredentialSource,
	images Images, usage UsageLog, publicURLReachable bool, opts ...Option) *Router {
	return &Router{routes: routes, states: states, sender: sender, models: models, creds: creds, images: images,
		usage: usage, publicURL: publicURLReachable, opts: collect(opts)}
}

// resolve loads the route inputs, asks Ready once per distinct location
// (D-model-app-3) and resolves the candidates. An empty model is the
// deployment default model when defaults are configured; the model
// resolved is returned. call says the route is for a call rather than a
// preview (readiness).
func (r *Router) resolve(ctx context.Context, owner kernel.OwnerID, model domain.ModelID, branch kernel.BranchID,
	want kernel.ThinkingLevel, call bool) (domain.Route, RouteInputs, domain.ModelID, error) {
	if model == "" && r.opts.defaults != nil {
		var err error
		if model, err = r.opts.defaults.DefaultModel(ctx, owner); err != nil {
			return domain.Route{}, RouteInputs{}, model, err
		}
	}
	in, err := r.routes.Load(ctx, owner, model, branch)
	if err != nil {
		return domain.Route{}, in, model, err
	}
	system, chans := r.opts.system.bindings(in.Model.ClientKey())
	if len(chans) > 0 && in.Channels == nil {
		in.Channels = map[domain.ChannelID]*domain.Channel{}
	}
	for id, c := range chans {
		in.Channels[id] = c
	}
	ready := map[domain.Location]domain.Readiness{}
	for _, b := range append(in.Model.Bindings(), system...) {
		loc := domain.Location{Kind: egress.LocationServer}
		if c := in.Channels[b.Channel]; c != nil {
			loc = c.Location()
		} else if r.opts.system.entry(b.Channel) == nil {
			continue
		}
		if _, done := ready[loc]; done {
			continue
		}
		if ready[loc], err = r.readiness(ctx, owner, loc, call); err != nil {
			return domain.Route{}, in, model, err
		}
	}
	groups := r.opts.system.resolveGroups(in.Model, system, ready, owner, want)
	route, err := domain.ResolveWithGroups(in.Model, in.Channels, in.Order, system, ready, owner, want, groups)
	return route, in, model, err
}

// readiness is the location's verdict. A client (browser) channel is
// never ready: no browser executor sends from this server, so the channel
// is skipped and the next one serves, its stored mode kept; so is a
// machine channel with no computer chosen. A call tries a machine channel
// whatever its computer's state now: the send waits for a computer
// reconnecting or starting up, and a computer that cannot send moves the
// call on with a fallback the user sees. A preview shows what the
// computer can do now.
func (r *Router) readiness(ctx context.Context, owner kernel.OwnerID, loc domain.Location, call bool) (domain.Readiness, error) {
	switch {
	case loc.Kind == egress.LocationBrowser:
		return domain.Readiness{Skip: domain.SkipClientUnavailable}, nil
	case loc.Unbound():
		return domain.Readiness{Skip: domain.SkipMachineUnavailable}, nil
	case loc.Kind == egress.LocationMachine && call:
		return domain.Readiness{Ready: true}, nil
	}
	v := r.sender.Ready(ctx, targetOf(loc, owner, nil))
	switch {
	case v.OK:
		return domain.Readiness{Ready: true}, nil
	case loc.Kind == egress.LocationMachine:
		return domain.Readiness{Reason: string(v.Reason), Skip: domain.SkipMachineUnavailable}, nil
	}
	return domain.Readiness{Reason: string(v.Reason)}, nil
}

// PreviewCandidate is a candidate without its credential.
type PreviewCandidate struct {
	Channel  domain.ChannelID
	Upstream string
	Format   domain.Format
	Location domain.Location
}

// PreviewHop is one binding in try order with its channel's name and
// client key, usable or with the reason it is not.
type PreviewHop struct {
	Channel   domain.ChannelID
	Key       string
	Name      string
	Upstream  string
	Location  domain.Location
	Available bool
	Reason    domain.SkipReason
}

type Preview struct {
	Candidates []PreviewCandidate
	Skipped    []domain.Skipped
	Hops       []PreviewHop
	Thinking   kernel.ThinkingLevel
}

func hopsOf(hs []domain.Hop) []PreviewHop {
	out := make([]PreviewHop, len(hs))
	for i, h := range hs {
		out[i] = PreviewHop{Key: h.Key, Name: h.Name, Channel: h.Channel, Upstream: h.Upstream, Location: h.Location,
			Available: h.Available, Reason: h.Reason}
	}
	return out
}

// Preview shows the candidates from the top, where a call's chain starts.
// When every channel is skipped it returns the skipped list, not
// ErrNoReadyCandidate.
func (r *Router) Preview(ctx context.Context, owner kernel.OwnerID, model domain.ModelID,
	thinking kernel.ThinkingLevel) (Preview, error) {
	route, in, _, err := r.resolve(ctx, owner, model, "", thinking, false)
	var nr *domain.NoReadyError
	if errors.As(err, &nr) {
		t := domain.ResolveThinking(thinking, in.Model.Thinking())
		return Preview{Skipped: nr.Skipped, Hops: hopsOf(nr.Hops), Thinking: t}, nil
	}
	if err != nil {
		return Preview{}, err
	}
	p := Preview{Skipped: route.Skipped, Hops: hopsOf(route.Hops), Thinking: route.Thinking}
	for _, c := range route.Candidates {
		p.Candidates = append(p.Candidates, PreviewCandidate{Channel: c.Channel, Upstream: c.Upstream,
			Format: c.Format, Location: c.Location})
	}
	return p, nil
}

package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/domain"
	usageapp "github.com/mochyai/mochy/internal/usage/app"
)

func TestGroupIsOnePublicAttempt(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		manual, exhaust, stream bool
	}{
		{"manual switches sources", true, false, true}, {"each exhausted pass costs one outer try", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newBindEnv(t, "own")
			e.routes.manual = tc.manual
			p := domain.DefaultRetryPolicy()
			p.MaxRetries = 1
			group := SystemChannel{ID: "public", Grant: new(100.0), Retry: &p, Models: []SystemListing{{Model: "m1", Upstream: "gpt-6.1-sol", Price: officialPrice}}}
			for _, id := range []string{"c", "d", "e"} {
				group.Sources = append(group.Sources, SystemChannel{ID: id, Format: domain.FormatOpenAI, BaseURL: "https://" + id + ".test", Key: kernel.NewSecret(id), Models: []SystemListing{{Model: "gpt-6.1-sol", Upstream: "private-" + id}}})
			}
			s, err := NewSystemChannels([]SystemChannel{group}, nil)
			if err != nil {
				t.Fatal(err)
			}
			ledger := newFakeLedger()
			e.router = NewRouter(e.routes, e.states, e.sender, e.chats, e.creds, e.images, ledger.log(), true, WithSystem(s), WithRetryPolicy(p), noBackoff)
			e.routes.order = []domain.ChannelID{"managed:public", "own"}
			view, err := e.router.Preview(t.Context(), owner, "m1", "", "")
			if err != nil || len(view.Hops) != 2 || view.Hops[0].Key != "managed:public" || view.Hops[0].Upstream != "m1" || len(view.Candidates) != 2 || view.Candidates[0].Format != "" {
				t.Fatalf("preview %+v %v", view, err)
			}
			route, _, _, err := e.router.resolve(t.Context(), owner, "m1", "", "", false)
			if err != nil {
				t.Fatal(err)
			}
			public := route.Candidates[0]
			leaf := public.Group.Candidates[0]
			if public.ModelKey != "m1" || leaf.ModelKey != "gpt-6.1-sol" || leaf.Family.Name != "gpt-6.1-sol" {
				t.Fatalf("public model %s, physical model %s, family %s", public.ModelKey, leaf.ModelKey, leaf.Family.Name)
			}
			keys := s.entries[0].group.sources.Keys()
			for i, key := range keys {
				if tc.exhaust || i == 0 {
					e.sender.script[key] = failing(12, 503, "hidden error")
				}
			}
			notices := new(noticeLog)
			if _, err = e.run(t, notices, tc.stream); err != nil {
				t.Fatal(err)
			}
			got := e.sender.channels()
			want := []string{keys[0], keys[0], keys[1]}
			if tc.exhaust {
				pass := []string{keys[0], keys[0], keys[1], keys[1], keys[2], keys[2]}
				want = append(append(slices.Clone(pass), pass...), "own")
			}
			if !slices.Equal(got, want) {
				t.Fatalf("requests %v, want %v", got, want)
			}
			if !tc.exhaust && (len(notices.retries) != 0 || len(notices.fallbacks) != 0) {
				t.Fatalf("inner notice exposed: %+v", notices)
			}
			for i, b := range ledger.begins() {
				a := b.Attribution
				if a.ChannelID == "own" {
					continue
				}
				if a.ChannelID != "managed:public" || a.UpstreamModel != "m1" || a.Price != officialPrice.usage() || a.LogicalID == "" || a.SourceAttempt != i%6+1 {
					t.Fatalf("attempt %d: %+v", i, a)
				}
			}
		})
	}
}

func TestGroupAttemptLimits(t *testing.T) {
	for _, tc := range []struct {
		name   string
		limits domain.AttemptLimits
		stall  bool
	}{
		{"source waits for first frame", domain.AttemptLimits{FirstFrameTimeout: time.Second}, false},
		{"source stalls mid-stream", domain.AttemptLimits{IdleTimeout: time.Second}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newBindEnv(t, "other")
				p := domain.RetryPolicy{AttemptLimits: tc.limits}
				list := []SystemListing{{Model: "m1"}}
				s, err := NewSystemChannels([]SystemChannel{{ID: "public", Models: list, Retry: &p, Sources: []SystemChannel{
					{ID: "s1", Format: domain.FormatOpenAI, BaseURL: "https://one.example", Key: kernel.NewSecret("one"), Models: list},
					{ID: "s2", Format: domain.FormatOpenAI, BaseURL: "https://two.example", Key: kernel.NewSecret("two"), Models: list},
				}}}, nil)
				if err != nil {
					t.Fatal(err)
				}
				keys := s.entries[0].group.sources.Keys()
				var chats ChatModels = e.chats
				if tc.stall {
					sc := newScriptedStreamChats()
					stall := []streamStep{
						{after: 100 * time.Millisecond, msg: &schema.Message{Role: schema.Assistant, Content: "partial"}},
						{after: time.Minute, msg: &schema.Message{Role: schema.Assistant, Content: "late"}},
					}
					sc.scripts["https://one.example"] = stall
					sc.scripts["https://two.example"] = stall
					chats = sc
				} else {
					for _, key := range keys {
						e.sender.script[key] = []reply{{hang: true}}
					}
				}
				e.router = NewRouter(e.routes, e.states, e.sender, chats, e.creds, e.images, e.usage.log(), true,
					WithSystem(s), WithRetryPolicy(domain.RetryPolicy{}))
				e.routes.order = []domain.ChannelID{"managed:public", "other"}
				got, err := runFailover(t, e, new(noticeLog), true)
				wantSends := []string{keys[0], keys[1], "other"}
				if err != nil || got != "ok" || !slices.Equal(e.sender.channels(), wantSends) {
					t.Fatalf("response %q, err %v, sends %v, want %v", got, err, e.sender.channels(), wantSends)
				}
			})
		})
	}
}

func TestLongHealthyStreamNotCutByTotalDuration(t *testing.T) {
	const chunks = 20
	const gap = 10 * time.Second
	steps := make([]streamStep, chunks)
	for i := range steps {
		steps[i] = streamStep{
			after: gap,
			msg:   &schema.Message{Role: schema.Assistant, Content: "x"},
		}
	}
	want := strings.Repeat("x", chunks)
	limits := domain.AttemptLimits{
		FirstFrameTimeout: 15 * time.Second,
		IdleTimeout:       15 * time.Second,
	}

	for _, tc := range []struct {
		name      string
		aggregate bool
	}{
		{"direct channel", false},
		{"aggregate channel", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				chats := newScriptedStreamChats()
				var e *bindEnv
				var wantSend string
				if tc.aggregate {
					e = newBindEnv(t, "other")
					list := []SystemListing{{Model: "m1"}}
					inner := domain.RetryPolicy{AttemptLimits: limits, MaxRetries: 2}
					s, err := NewSystemChannels([]SystemChannel{{ID: "public", Models: list, Retry: &inner, Sources: []SystemChannel{
						{ID: "s1", Format: domain.FormatOpenAI, BaseURL: "https://one.example", Key: kernel.NewSecret("one"), Models: list},
						{ID: "s2", Format: domain.FormatOpenAI, BaseURL: "https://two.example", Key: kernel.NewSecret("two"), Models: list},
					}}}, nil)
					if err != nil {
						t.Fatal(err)
					}
					chats.scripts["https://one.example"] = steps
					wantSend = s.entries[0].group.sources.Keys()[0]
					e.router = NewRouter(e.routes, e.states, e.sender, chats, e.creds, e.images, e.usage.log(), true,
						WithSystem(s), WithRetryPolicy(domain.RetryPolicy{AttemptLimits: limits, MaxRetries: 2}), noBackoff)
					e.routes.order = []domain.ChannelID{"managed:public", "other"}
				} else {
					e = newBindEnv(t, "a", "b")
					chats.scripts["a"] = steps
					wantSend = "a"
					e.router = NewRouter(e.routes, e.states, e.sender, chats, e.creds, e.images, e.usage.log(), true,
						WithRetryPolicy(domain.RetryPolicy{AttemptLimits: limits, MaxRetries: 2}), noBackoff)
				}
				e.setPolicy(domain.RoutingPolicy{
					SlowTTFT:          12 * time.Second,
					FirstFrameTimeout: 30 * time.Second,
				})

				start := time.Now()
				var notices noticeLog
				got, err := runFailover(t, e, &notices, true)
				elapsed := time.Since(start)
				retries, fallbacks := notices.snapshot()
				if err != nil || got != want || elapsed != chunks*gap {
					t.Fatalf("reply=%q err=%v elapsed=%v, want %d chars in %v", got, err, elapsed, chunks, chunks*gap)
				}
				if !slices.Equal(e.sender.channels(), []string{wantSend}) || len(retries) != 0 || len(fallbacks) != 0 || len(e.states.markLog()) != 0 {
					t.Fatalf("sends=%v retries=%+v fallbacks=%+v marks=%v", e.sender.channels(), retries, fallbacks, e.states.markLog())
				}
			})
		})
	}
}

func TestGroupResumeAndExplicitSwitch(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		sameRun, upgrade, skipBegin bool
		want                        string
	}{
		{"takeover keeps selected source", true, false, false, "two"},
		{"manual new run starts inner chain from top", false, false, false, "one"},
		{"upgrade retains selected public channel", true, true, false, "one"},
		{"skip while opening usage exits public channel", true, false, true, "own"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newBindEnv(t, "own")
			e.routes.manual = true
			list := []SystemListing{{Model: "m1"}}
			ch := SystemChannel{ID: "public", Models: list}
			for _, id := range []string{"one", "two"} {
				ch.Sources = append(ch.Sources, SystemChannel{ID: id, Format: domain.FormatOpenAI, BaseURL: "https://" + id + ".example", Key: kernel.NewSecret(id), Models: list})
			}
			s, err := NewSystemChannels([]SystemChannel{ch}, nil)
			if err != nil {
				t.Fatal(err)
			}
			keys := s.entries[0].group.sources.Keys()
			st := domain.RouteState{Model: "m1", Channel: domain.ChannelRef{ID: "managed:public", Upstream: "m1"}, Run: "previous",
				Inner: &domain.InnerRoute{Model: "m1", Channel: domain.ChannelRef{ID: domain.ChannelID(keys[1]), Upstream: "m1"}}}
			if tc.sameRun {
				st.Run = e.spec.Run
			}
			if tc.upgrade {
				st.Channel.Upstream = "legacy-model"
				st.Inner = nil
			}
			e.states.routes[e.spec.Branch] = st
			e.routes.order = []domain.ChannelID{"own", "managed:public"}
			u := e.usage.log()
			if tc.skipBegin {
				u.Begin = beginFunc(func(ctx context.Context, b usageapp.BeginInput) error {
					if b.Attribution.ChannelID != "managed:public" {
						return nil
					}
					if err := e.router.SwitchNow(t.Context(), owner, e.spec.Branch, e.spec.Model, "managed:public", "own"); err != nil {
						return err
					}
					<-ctx.Done()
					return ctx.Err()
				})
			}
			e.router = NewRouter(e.routes, e.states, e.sender, e.chats, e.creds, e.images, u, true, WithSystem(s), noBackoff)
			got, err := e.run(t, new(noticeLog), true)
			if err != nil || got != "ok" {
				t.Fatalf("response %q: %v", got, err)
			}
			want := map[string]string{"one": keys[0], "two": keys[1], "own": "own"}[tc.want]
			if !slices.Equal(e.sender.channels(), []string{want}) {
				t.Fatalf("sent %v, want %s", e.sender.channels(), want)
			}
		})
	}
}

func TestGroupRetryRecordsSourceBeforeSendAndRefreshesHealth(t *testing.T) {
	e := newBindEnv(t)
	list := []SystemListing{{Model: "m1"}}
	ch := SystemChannel{ID: "public", Models: list, Retry: &domain.RetryPolicy{MaxRetries: 2, SuspectWindow: time.Hour}}
	for _, id := range []string{"a", "b"} {
		ch.Sources = append(ch.Sources, SystemChannel{ID: id, Format: domain.FormatOpenAI, BaseURL: "https://" + id + ".example", Key: kernel.NewSecret(id), Models: list})
	}
	s, err := NewSystemChannels([]SystemChannel{ch}, nil)
	if err != nil {
		t.Fatal(err)
	}
	keys := s.entries[0].group.sources.Keys()
	for _, k := range keys {
		e.sender.script[k] = failing(3, 503, "busy")
	}
	u := e.usage.log()
	n := 0
	var newer time.Time
	u.Begin = beginFunc(func(ctx context.Context, b usageapp.BeginInput) error {
		n++
		if n == 7 {
			st := e.states.route(e.spec.Branch)
			if st == nil || st.Inner == nil || string(st.Inner.Channel.ID) != keys[0] || len(st.Inner.Failed) != 0 {
				return fmt.Errorf("before sending the new pass, route = %+v", st)
			}
			newer = time.Now()
			return e.states.MarkFailed(ctx, owner, keys[0]+"|m1", newer)
		}
		return nil
	})
	e.router = NewRouter(e.routes, e.states, e.sender, e.chats, e.creds, e.images, u, true, WithSystem(s), noBackoff)
	b, err := e.router.Bind(t.Context(), e.spec)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Release()
	switches := 0
	if _, err = agentRun(t, b, false, &switches); err != nil {
		t.Fatal(err)
	}
	st := e.states.route(e.spec.Branch)
	if n != 7 || st.Inner == nil || string(st.Inner.Channel.ID) != keys[0] || len(st.Inner.Failed) != 0 || !e.states.failing()[keys[0]+"|m1"].Equal(newer) {
		t.Fatalf("served at attempt %d, route %+v, health %v", n, st, e.states.failing())
	}
	// Another round on the same bound model reads current health before retrying:
	// the suspect source gets fixed 2-request silent probing before switching to b.
	delete(e.states.failures, keys[1]+"|m1")
	e.sender.script[keys[0]] = failing(3, 503, "busy")
	if _, err = agentRun(t, b, false, &switches); err != nil {
		t.Fatal(err)
	}
	if got := e.sender.channels(); !slices.Equal(got, []string{keys[0], keys[0], keys[0], keys[1], keys[1], keys[1], keys[0], keys[0], keys[0], keys[1]}) {
		t.Fatalf("round sends = %v", got)
	}
}

func TestGroupAndPublicRetriesKeepSeparateSchedules(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newBindEnv(t, "own")
		list := []SystemListing{{Model: "m1"}}
		inner := domain.RetryPolicy{MaxRetries: 1, InitialDelay: time.Second, MaxDelay: time.Second}
		outer := domain.RetryPolicy{MaxRetries: 2, InitialDelay: 3 * time.Second, MaxDelay: 6 * time.Second}
		s, err := NewSystemChannels([]SystemChannel{{ID: "public", Models: list, Retry: &inner, Sources: []SystemChannel{
			{ID: "a", Format: domain.FormatOpenAI, BaseURL: "https://a.example", Key: kernel.NewSecret("a"), Models: list},
			{ID: "b", Format: domain.FormatOpenAI, BaseURL: "https://b.example", Key: kernel.NewSecret("b"), Models: list},
		}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		keys := s.entries[0].group.sources.Keys()
		for _, key := range keys {
			e.sender.script[key] = failing(6, 503, "busy")
		}
		start := time.Now()
		var sends []time.Duration
		u := e.usage.log()
		u.Begin = beginFunc(func(context.Context, usageapp.BeginInput) error {
			sends = append(sends, time.Since(start))
			return nil
		})
		e.router = NewRouter(e.routes, e.states, e.sender, e.chats, e.creds, e.images, u, true, WithSystem(s), WithRetryPolicy(outer))
		e.routes.order = []domain.ChannelID{"managed:public", "own"}
		notices := new(noticeLog)
		if _, err = e.run(t, notices, false); err != nil {
			t.Fatal(err)
		}
		wantTimes := []time.Duration{0, 1, 1, 2, 5, 6, 6, 7, 13, 14, 14, 15, 15}
		for i := range wantTimes {
			wantTimes[i] *= time.Second
		}
		pass := []string{keys[0], keys[0], keys[1], keys[1]}
		wantChannels := append(slices.Repeat(pass, 3), "own")
		if !slices.Equal(sends, wantTimes) || !slices.Equal(e.sender.channels(), wantChannels) || len(notices.retries) != 2 {
			t.Fatalf("sends %v at %v, public retries %v", e.sender.channels(), sends, notices.retries)
		}
	})
}

func TestSourceErrorKeepsStreamStateAndHidesUpstreamStatus(t *testing.T) {
	for _, status := range []int{401, 429} {
		err := publicFailure(&CallError{Class: domain.FailUnavailable, Status: status, MidStream: true, Err: fmt.Errorf("private upstream details")}, domain.FailUnavailable)
		ce, ok := errors.AsType[*CallError](err)
		if !ok || ce.Status != 0 || !ce.MidStream || ce.Err.Error() != "deployment channel request failed" {
			t.Fatalf("public failure %+v", ce)
		}
	}
}

func TestSourceIDRequiredBeforeNamespacing(t *testing.T) {
	_, err := NewSystemChannels([]SystemChannel{{ID: "group", Sources: []SystemChannel{{Format: domain.FormatOpenAI, BaseURL: "https://a.example"}}}}, nil)
	if err == nil {
		t.Fatal("empty source ID accepted")
	}
}

func TestGroupManualSwitchBlamesPublicAndSourceAndProbesSilently(t *testing.T) {
	e := newBindEnv(t, "own")
	list := []SystemListing{{Model: "m1"}}
	inner := domain.RetryPolicy{MaxRetries: 4, SuspectWindow: time.Hour}
	outer := domain.RetryPolicy{MaxRetries: 4, SuspectWindow: time.Hour}
	ch := SystemChannel{ID: "public", Models: list, Retry: &inner}
	for _, id := range []string{"s1", "s2"} {
		ch.Sources = append(ch.Sources, SystemChannel{ID: id, Format: domain.FormatOpenAI, BaseURL: "https://" + id + ".example", Key: kernel.NewSecret(id), Models: list})
	}
	s, err := NewSystemChannels([]SystemChannel{ch}, nil)
	if err != nil {
		t.Fatal(err)
	}
	keys := s.entries[0].group.sources.Keys()
	e.router = NewRouter(e.routes, e.states, e.sender, e.chats, e.creds, e.images, e.usage.log(), true,
		WithSystem(s), WithRetryPolicy(outer), noBackoff)
	e.routes.order = []domain.ChannelID{"managed:public", "own"}

	// Run 1: user skips managed:public while s1 is hanging -> both public and s1 become suspect.
	e.sender.hung = make(chan string, 1)
	e.sender.script[keys[0]] = []reply{{hang: true}}
	go func() {
		<-e.sender.hung
		if err := e.router.SwitchNow(context.Background(), owner, e.spec.Branch, e.spec.Model, "managed:public", ""); err != nil {
			t.Error(err)
		}
	}()
	var log1 noticeLog
	if reply, err := e.run(t, &log1, true); err != nil || reply != "ok" {
		t.Fatalf("run 1: reply=%q err=%v", reply, err)
	}
	marks := e.states.markLog()
	if !slices.Contains(marks, "failed managed:public|m1") || !slices.Contains(marks, "failed "+keys[0]+"|m1") {
		t.Fatalf("run 1 marks = %v, want both public and active source blamed", marks)
	}

	// Run 2 (new run past sticky TTL): s1 probes silently with 2 requests (not 5),
	// s2 fails all 5; outer public is also under silent probe (2 passes, 0 run_retry),
	// then switches to healthy own with provider_fallback only.
	e.states.routes = map[kernel.BranchID]domain.RouteState{}
	e.spec.Run, e.spec.Admit = "run-2", "k2"
	e.sender.sent = nil
	e.sender.script[keys[0]] = failing(10, 503, "busy")
	e.sender.script[keys[1]] = failing(10, 503, "busy")
	var log2 noticeLog
	if reply, err := e.run(t, &log2, true); err != nil || reply != "ok" {
		t.Fatalf("run 2: reply=%q err=%v", reply, err)
	}
	retries, fallbacks := log2.snapshot()
	if len(retries) != 0 {
		t.Fatalf("silent probe emitted retries: %+v", retries)
	}
	if len(fallbacks) != 1 || fallbacks[0].From.ID != "managed:public" || fallbacks[0].To.ID != "own" {
		t.Fatalf("fallbacks = %+v", fallbacks)
	}
	// Pass 1: s1 (suspect -> 2), s2 (healthy -> 5). Pass 2: both suspect (no healthy source left -> 5 each).
	if got0, got1, gotOwn := e.sender.count(keys[0]), e.sender.count(keys[1]), e.sender.count("own"); got0 != 7 || got1 != 10 || gotOwn != 1 {
		t.Fatalf("run 2 counts s1=%d s2=%d own=%d, want 7/10/1", got0, got1, gotOwn)
	}
}

// Skipping an aggregate channel during a usage-store failure backoff on an
// inner source moves the call on without blaming either the public channel or
// the inner source.
func TestGroupSwitchNowDuringInfraBackoffDoesNotBlamePublicOrSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newBindEnv(t, "own")
		list := []SystemListing{{Model: "m1"}}
		inner := domain.RetryPolicy{MaxRetries: 2, InitialDelay: time.Hour, MaxDelay: time.Hour, SuspectWindow: time.Hour}
		outer := domain.RetryPolicy{MaxRetries: 2, SuspectWindow: time.Hour}
		s, err := NewSystemChannels([]SystemChannel{{ID: "public", Models: list, Retry: &inner, Sources: []SystemChannel{
			{ID: "s1", Format: domain.FormatOpenAI, BaseURL: "https://s1.example", Key: kernel.NewSecret("s1"), Models: list},
			{ID: "s2", Format: domain.FormatOpenAI, BaseURL: "https://s2.example", Key: kernel.NewSecret("s2"), Models: list},
		}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		e.usage.beginErr = errors.New("db unavailable")
		e.usage.beginFailures = 1
		e.router = NewRouter(e.routes, e.states, e.sender, e.chats, e.creds, e.images, e.usage.log(), true,
			WithSystem(s), WithRetryPolicy(outer))
		e.routes.order = []domain.ChannelID{"managed:public", "own"}

		type result struct {
			reply string
			err   error
		}
		done := make(chan result, 1)
		var log noticeLog
		go func() {
			reply, err := e.run(t, &log, true)
			done <- result{reply: reply, err: err}
		}()
		synctest.Wait()
		if err := e.router.SwitchNow(t.Context(), owner, e.spec.Branch, e.spec.Model, "managed:public", ""); err != nil {
			t.Fatal(err)
		}
		res := <-done
		if res.err != nil || res.reply != "ok" {
			t.Fatalf("reply=%q err=%v", res.reply, res.err)
		}
		if !slices.Equal(e.sender.channels(), []string{"own"}) {
			t.Fatalf("sent = %v, want [own]", e.sender.channels())
		}
		if marks := e.states.markLog(); len(marks) != 0 {
			t.Fatalf("infra-backoff group switch must not blame public or source: marks = %v", marks)
		}
	})
}

// A manual switch that arrives in the transition after source s1 has been
// switched to untouched source s2 blames public (and s1 via its own exhaustion)
// without blaming untouched s2.
func TestGroupSwitchNowBetweenSourcesDoesNotBlameUntouchedNextSource(t *testing.T) {
	e := newBindEnv(t, "own")
	list := []SystemListing{{Model: "m1"}}
	inner := domain.RetryPolicy{MaxRetries: 0, SuspectWindow: time.Hour}
	outer := domain.RetryPolicy{MaxRetries: 2, SuspectWindow: time.Hour}
	s, err := NewSystemChannels([]SystemChannel{{ID: "public", Models: list, Retry: &inner, Sources: []SystemChannel{
		{ID: "s1", Format: domain.FormatOpenAI, BaseURL: "https://s1.example", Key: kernel.NewSecret("s1"), Models: list},
		{ID: "s2", Format: domain.FormatOpenAI, BaseURL: "https://s2.example", Key: kernel.NewSecret("s2"), Models: list},
	}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	keys := s.entries[0].group.sources.Keys()
	e.sender.script[keys[0]] = failing(1, 503, "busy")
	e.router = NewRouter(e.routes, e.states, e.sender, e.chats, e.creds, e.images, e.usage.log(), true,
		WithSystem(s), WithRetryPolicy(outer), noBackoff)
	e.routes.order = []domain.ChannelID{"managed:public", "own"}

	switched := false
	e.states.onSave = func(st domain.RouteState) {
		if !switched && st.Inner != nil && string(st.Inner.Channel.ID) == keys[1] {
			switched = true
			if err := e.router.SwitchNow(context.Background(), owner, e.spec.Branch, e.spec.Model, "managed:public", ""); err != nil {
				t.Errorf("SwitchNow: %v", err)
			}
		}
	}

	var log noticeLog
	if reply, err := e.run(t, &log, true); err != nil || reply != "ok" {
		t.Fatalf("reply=%q err=%v", reply, err)
	}
	if !switched {
		t.Fatal("never hit s1->s2 transition save")
	}
	if !slices.Equal(e.sender.channels(), []string{keys[0], "own"}) {
		t.Fatalf("sent = %v, want [%s own]", e.sender.channels(), keys[0])
	}
	marks := e.states.markLog()
	if !slices.Contains(marks, "failed managed:public|m1") || !slices.Contains(marks, "failed "+keys[0]+"|m1") {
		t.Fatalf("marks = %v, want public and s1 blamed", marks)
	}
	if slices.Contains(marks, "failed "+keys[1]+"|m1") {
		t.Fatalf("untouched s2 must not be blamed: marks = %v", marks)
	}
}

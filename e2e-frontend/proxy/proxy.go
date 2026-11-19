// Package proxy is the load balancer in front of the new-server instances: each
// request, stream reads included, goes to the next ready instance in
// turn, so consecutive requests of one flow land on different instances.
// Responses are flushed as they arrive.
package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sync"
	"sync/atomic"
	"time"
)

// Header names the instance that answered, for the driver and the report.
const Header = "X-E2E-Instance"

// probeEvery is how often each instance's /readyz is polled.
const probeEvery = 200 * time.Millisecond

// Proxy balances over a fixed list of instances.
type Proxy struct {
	backends []*backend
	next     atomic.Uint64
	srv      *http.Server
	ln       net.Listener
	stop     context.CancelFunc
	wg       sync.WaitGroup
	logMu    sync.Mutex
	log      io.Writer
}

type backend struct {
	name  string
	url   *url.URL
	rp    *httputil.ReverseProxy
	ready atomic.Bool
	hits  atomic.Int64
}

// Start listens on addr ("127.0.0.1:0" for any port) in front of the
// instances, named by their base URLs, and probes them until Close. Each
// request is logged to accessLog (nil logs nothing) when it starts as
// "start instance method path >" and when it ends as "start instance
// method path status duration"; status 499 means the client left first and
// 0 that the dial was refused and the request went to the next instance.
func Start(addr string, names []string, instances []string, accessLog io.Writer) (*Proxy, error) {
	if len(names) != len(instances) || len(instances) == 0 {
		return nil, errors.New("proxy: want one name per instance, at least one")
	}
	if accessLog == nil {
		accessLog = io.Discard
	}
	p := &Proxy{log: accessLog}
	for i, raw := range instances {
		u, err := url.Parse(raw)
		if err != nil {
			return nil, err
		}
		b := &backend{name: names[i], url: u}
		b.rp = &httputil.ReverseProxy{
			// The inbound Host is kept, so the instance sees the origin the
			// browser opened; no X-Forwarded-* is added.
			Rewrite: func(r *httputil.ProxyRequest) {
				r.Out.URL.Scheme, r.Out.URL.Host = u.Scheme, u.Host
				r.Out.Host = r.In.Host
			},
			FlushInterval: -1,
			ModifyResponse: func(resp *http.Response) error {
				resp.Header.Set(Header, b.name)
				return nil
			},
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				// A refused dial means the instance is gone; stop routing to
				// it until a probe sees it ready again. Nothing was sent, so a
				// request with no body is handed to the next instance (the
				// browser reconnects within milliseconds of a crash, before
				// any probe has seen it).
				var op *net.OpError
				if errors.As(err, &op) && op.Op == "dial" {
					b.ready.Store(false)
					if a, ok := r.Context().Value(attemptKey{}).(*attempt); ok && a.replayable {
						a.refused = true
						return
					}
				}
				w.Header().Set(Header, b.name)
				w.WriteHeader(http.StatusBadGateway)
			},
		}
		p.backends = append(p.backends, b)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	p.ln = ln
	ctx, cancel := context.WithCancel(context.Background())
	p.stop = cancel
	p.probeAll(ctx)
	p.wg.Add(1)
	go p.probeLoop(ctx)
	p.srv = &http.Server{Handler: p}
	go p.srv.Serve(ln)
	return p, nil
}

// URL is the origin the browser opens.
func (p *Proxy) URL() string { return "http://" + p.ln.Addr().String() }

// Close stops serving and probing.
func (p *Proxy) Close() {
	p.stop()
	_ = p.srv.Close()
	p.wg.Wait()
}

// Hits is how many requests each instance was given, by name.
func (p *Proxy) Hits() map[string]int64 {
	out := map[string]int64{}
	for _, b := range p.backends {
		out[b.name] = b.hits.Load()
	}
	return out
}

// Ready is which instances the proxy routes to now, by name: a draining or
// dead instance is false from the probe or refused dial that saw it.
func (p *Proxy) Ready() map[string]bool {
	out := map[string]bool{}
	for _, b := range p.backends {
		out[b.name] = b.ready.Load()
	}
	return out
}

// attempt is one pass over an instance: whether the request may be handed
// to another (it has no body, decided on the inbound request, not on the
// copy ReverseProxy hands the error handler) and whether the dial was
// refused.
type attempt struct{ replayable, refused bool }

type attemptKey struct{}

// ServeHTTP hands the request to the next ready instance, or answers 503
// when none is ready. A refused dial on a request with no body moves on to
// the next instance, each at most once.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	for range p.backends {
		b := p.pick()
		if b == nil {
			break
		}
		b.hits.Add(1)
		start := time.Now()
		p.logf("%s %s %s %s >\n", start.Format("15:04:05.000"), b.name, r.Method, r.URL.RequestURI())
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		a := &attempt{replayable: r.Body == http.NoBody}
		b.rp.ServeHTTP(sw, r.WithContext(context.WithValue(r.Context(), attemptKey{}, a)))
		if a.refused {
			sw.status = 0
		} else if r.Context().Err() != nil {
			sw.status = 499 // the client went away first
		}
		p.logf("%s %s %s %s %d %dms\n", start.Format("15:04:05.000"), b.name, r.Method, r.URL.RequestURI(),
			sw.status, time.Since(start).Milliseconds())
		if !a.refused {
			return
		}
	}
	http.Error(w, "no ready instance", http.StatusServiceUnavailable)
}

func (p *Proxy) logf(format string, args ...any) {
	p.logMu.Lock()
	defer p.logMu.Unlock()
	fmt.Fprintf(p.log, format, args...)
}

// statusWriter records the status; Unwrap lets the reverse proxy flush
// through it.
type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusWriter) WriteHeader(code int) {
	if !w.wrote {
		w.status, w.wrote = code, true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (p *Proxy) pick() *backend {
	n := uint64(len(p.backends))
	start := p.next.Add(1)
	for i := range n {
		if b := p.backends[(start+i)%n]; b.ready.Load() {
			return b
		}
	}
	return nil
}

func (p *Proxy) probeLoop(ctx context.Context) {
	defer p.wg.Done()
	t := time.NewTicker(probeEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.probeAll(ctx)
		}
	}
}

// probeAll marks each instance ready when its /readyz answers 200; a
// draining instance answers 503 and stops getting new requests.
func (p *Proxy) probeAll(ctx context.Context) {
	for _, b := range p.backends {
		b.ready.Store(probe(ctx, b.url.String()+"/readyz"))
	}
}

var probeClient = &http.Client{Timeout: probeEvery, Transport: &http.Transport{Proxy: nil}}

func probe(ctx context.Context, u string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false
	}
	resp, err := probeClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

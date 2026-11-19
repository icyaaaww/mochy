package launch

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// Throttle is a proxy in front of the upstream that waits Gap after each
// streamed event, so a reply arrives in steps a browser can see grow
// (fakeup sends its chunks back to back).
type Throttle struct {
	srv *http.Server
	ln  net.Listener
}

// StartThrottle proxies upstream (a base URL with /v1) on a loopback port.
func StartThrottle(upstream string, gap time.Duration) (*Throttle, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	base := strings.TrimSuffix(upstream, "/v1")
	t := &Throttle{ln: ln}
	t.srv = &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forward(w, r, base+r.URL.RequestURI(), gap)
	})}
	go t.srv.Serve(ln)
	return t, nil
}

// URL is the base URL with /v1 the channel points at.
func (t *Throttle) URL() string { return "http://" + t.ln.Addr().String() + "/v1" }

// Close stops the proxy.
func (t *Throttle) Close() { _ = t.srv.Close() }

func forward(w http.ResponseWriter, r *http.Request, target string, gap time.Duration) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target, bytes.NewReader(body))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	req.Header = r.Header.Clone()
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(resp.StatusCode)
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		_, _ = io.Copy(w, resp.Body)
		return
	}
	flusher, _ := w.(http.Flusher)
	rd := bufio.NewReader(resp.Body)
	for {
		line, err := rd.ReadString('\n')
		_, _ = io.WriteString(w, line)
		if line == "\n" {
			if flusher != nil {
				flusher.Flush()
			}
			select {
			case <-time.After(gap):
			case <-r.Context().Done():
				return
			}
		}
		if err != nil {
			return
		}
	}
}

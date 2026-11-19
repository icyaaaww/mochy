package launch

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/mochyai/e2efrontend/proxy"
)

// ClusterOptions configure N instances of one deployment.
type ClusterOptions struct {
	Bin         string
	Dir         string
	FrontendDir string
	Upstream    string
	DSN         string // one PostgreSQL database every instance shares
	N           int
	Args        []string // flags every instance gets, e.g. lease timings
	Env         []string // variables every instance gets, e.g. the egress proxy
}

// Cluster is N new-server processes sharing the database, the deployment config,
// the root key (MOCHY_ROOT_KEY) and the local launch token
// (MOCHY_LAUNCH_TOKEN), behind the round-robin proxy. Each keeps its own
// state dir and with it its own localfs blob root: localfs locks its root
// for one process (decision D-host-5) and the new server links no shared blob store.
type Cluster struct {
	Proxy   *proxy.Proxy
	Access  string // the proxy's access log
	access  *os.File
	mu      sync.Mutex
	servers []*Server
	names   []string
}

// StartCluster starts the instances one after another and the proxy.
func StartCluster(ctx context.Context, o ClusterOptions) (*Cluster, error) {
	var key [32]byte
	_, _ = rand.Read(key[:])
	env := append([]string{"MOCHY_ROOT_KEY=" + hex.EncodeToString(key[:]), "MOCHY_LAUNCH_TOKEN=" + rand.Text()}, o.Env...)
	c := &Cluster{}
	var urls []string
	var err error
	for i := 1; i <= o.N; i++ {
		name := fmt.Sprintf("i%d", i)
		var s *Server
		s, err = Start(ctx, Options{Bin: o.Bin, Dir: filepath.Join(o.Dir, name), FrontendDir: o.FrontendDir,
			Upstream: o.Upstream, DSN: o.DSN, Env: env, Args: o.Args})
		if err != nil {
			c.Stop()
			return nil, fmt.Errorf("launch: instance %s: %w", name, err)
		}
		c.servers, c.names = append(c.servers, s), append(c.names, name)
		urls = append(urls, s.URL())
	}
	c.Access = filepath.Join(o.Dir, "proxy.log")
	if c.access, err = os.Create(c.Access); err != nil {
		c.Stop()
		return nil, err
	}
	p, err := proxy.Start("127.0.0.1:0", c.names, urls, c.access)
	if err != nil {
		c.Stop()
		return nil, err
	}
	c.Proxy = p
	return c, nil
}

// URL is the proxy's origin.
func (c *Cluster) URL() string { return c.Proxy.URL() }

// Logs maps each instance to its log file.
func (c *Cluster) Logs() map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]string{}
	for i, s := range c.servers {
		out[c.names[i]] = s.Log
	}
	return out
}

// Names lists the instances in order.
func (c *Cluster) Names() []string { return c.names }

func (c *Cluster) server(name string) (int, *Server, error) {
	for i, n := range c.names {
		if n == name {
			return i, c.servers[i], nil
		}
	}
	return 0, nil, fmt.Errorf("launch: no instance %q", name)
}

// Signal sends sig to one instance without waiting for it to exit.
func (c *Cluster) Signal(name string, sig syscall.Signal) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, s, err := c.server(name)
	if err != nil {
		return err
	}
	return s.Signal(sig)
}

// Restart waits for the instance to exit, starts it again on the same
// address and waits for its health; a running instance is left as is.
func (c *Cluster) Restart(ctx context.Context, name string) error {
	c.mu.Lock()
	i, s, err := c.server(name)
	c.mu.Unlock()
	if err != nil {
		return err
	}
	select {
	case <-s.Exited():
	default:
		return nil
	}
	ns, err := s.Restart(ctx)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.servers[i] = ns
	c.mu.Unlock()
	return nil
}

// Stop stops the proxy and every instance.
func (c *Cluster) Stop() {
	if c.Proxy != nil {
		c.Proxy.Close()
	}
	if c.access != nil {
		c.access.Close()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.servers {
		s.Stop()
	}
}

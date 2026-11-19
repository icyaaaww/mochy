package main

import (
	"context"
	"time"

	"github.com/mochyai/difftest/fakeup"
	"github.com/mochyai/e2efrontend/launch"
)

// Modes.
const (
	modeSQLite = "sqlite"
	modePG     = "pg"
	modeMulti  = "multi"
	modeOld    = "old" // the old server (main 9fe5a2d) on PostgreSQL behind Front
)

// instancesOf is how many server processes each mode runs; sqlite and old run one
// with no proxy.
var instancesOf = map[string]int{modeSQLite: 1, modePG: 1, modeMulti: 2, modeOld: 1}

// pgTimings are the lease, drain and probe options both PostgreSQL modes
// pass, so a takeover after a kill happens in seconds. pg uses them too, so
// pg and multi differ only in the instance count. A process fences itself
// when a renewal has failed for 2/3 of the lease, so on a loaded host a
// 3s lease stopped both instances on one stalled round trip (503 on every
// route for a second); 9s waits out a 6s stall and a takeover still lands
// well inside the chaos flows' wait.
var pgTimings = []string{"--lease-ttl=9s", "--drain-grace=6s", "--drain-probe-delay=500ms"}

// stack is one run's upstream, the egress the servers send everything
// else through, its control endpoint and the server: one process in sqlite
// mode, the old process behind Front in old mode, a cluster behind the
// proxy otherwise.
type stack struct {
	up       *fakeup.Server
	egress   *launch.Egress
	throttle *launch.Throttle
	control  *launch.Control
	server   *launch.Server
	cluster  *launch.Cluster
	db       *launch.DB
	front    *launch.Front
}

// gap is the wait after each upstream stream event.
const gap = 120 * time.Millisecond

func startStack(ctx context.Context, o options, bin, dir, frontend string) (*stack, error) {
	s := &stack{}
	var err error
	if s.up, err = fakeup.Start(launch.Model); err != nil {
		return nil, err
	}
	if s.throttle, err = launch.StartThrottle(s.up.URL(), gap); err != nil {
		s.close()
		return nil, err
	}
	if s.egress, err = launch.StartEgress(); err != nil {
		s.close()
		return nil, err
	}
	if s.control, err = launch.StartControl(s.up, s.egress); err != nil {
		s.close()
		return nil, err
	}
	if o.Mode == modeSQLite {
		s.server, err = launch.Start(ctx, launch.Options{Bin: bin, Dir: dir, FrontendDir: frontend, Upstream: s.throttle.URL(),
			Env: s.egress.Env()})
		if err != nil {
			s.close()
			return nil, err
		}
		return s, nil
	}
	if s.db, err = launch.CreateDB(ctx, o.AdminDSN, o.Container); err != nil {
		s.close()
		return nil, err
	}
	if o.Mode == modeOld {
		if err := s.startOld(ctx, bin, dir, frontend); err != nil {
			s.close()
			return nil, err
		}
		return s, nil
	}
	s.cluster, err = launch.StartCluster(ctx, launch.ClusterOptions{Bin: bin, Dir: dir, FrontendDir: frontend,
		Upstream: s.throttle.URL(), DSN: s.db.DSN, N: instancesOf[o.Mode], Args: pgTimings, Env: s.egress.Env()})
	if err != nil {
		s.close()
		return nil, err
	}
	s.control.SetCluster(s.cluster)
	return s, nil
}

// startOld starts the old server on the run's database and Front before it.
func (s *stack) startOld(ctx context.Context, bin, dir, frontend string) error {
	var err error
	if s.server, err = launch.StartOld(ctx, bin, dir, s.throttle.URL(), s.db.DSN, s.egress.Env()...); err != nil {
		return err
	}
	s.front, err = launch.StartFront(frontend, s.server.URL())
	return err
}

// url is the origin the browser opens.
func (s *stack) url() string {
	if s.front != nil {
		return s.front.URL()
	}
	if s.cluster != nil {
		return s.cluster.URL()
	}
	return s.server.URL()
}

// logs maps each instance to its log.
func (s *stack) logs() map[string]string {
	if s.cluster != nil {
		return s.cluster.Logs()
	}
	return map[string]string{"i1": s.server.Log}
}

// logFiles names every server-side log the driver slices for a failed flow:
// each instance's log, and the proxy's access log (the admission log) when
// there is a proxy.
func (s *stack) logFiles() map[string]string {
	out := map[string]string{}
	for name, file := range s.logs() {
		out[name] = file
	}
	if a := s.access(); a != "" {
		out["proxy"] = a
	}
	return out
}

// access is the proxy's access log; empty without one.
func (s *stack) access() string {
	if s.cluster == nil {
		return ""
	}
	return s.cluster.Access
}

// hits is the requests each instance got through the proxy; nil without one.
func (s *stack) hits() map[string]int64 {
	if s.cluster == nil {
		return nil
	}
	return s.cluster.Proxy.Hits()
}

func (s *stack) close() {
	if s.front != nil {
		s.front.Close()
	}
	if s.server != nil {
		s.server.Stop()
	}
	if s.cluster != nil {
		s.cluster.Stop()
	}
	if s.db != nil {
		_ = s.db.Drop(context.Background())
	}
	if s.control != nil {
		s.control.Close()
	}
	if s.throttle != nil {
		s.throttle.Close()
	}
	if s.egress != nil {
		s.egress.Close()
	}
	if s.up != nil {
		s.up.Close()
	}
}

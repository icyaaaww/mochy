package store

import "github.com/mochyai/mochy/internal/obs"

// AttachMetrics attaches m to db when its concrete implementation supports
// store operation instrumentation.
func AttachMetrics(db DB, m *obs.Metrics) {
	if o, ok := db.(interface{ SetMetrics(*obs.Metrics) }); ok {
		o.SetMetrics(m)
	}
}

// AttachTracer attaches t to db when its concrete implementation supports
// store operation tracing.
func AttachTracer(db DB, t *obs.Tracer) {
	if o, ok := db.(interface{ SetTracer(*obs.Tracer) }); ok {
		o.SetTracer(t)
	}
}

// PoolStatsOf snapshots connection pool statistics from db when its concrete
// implementation exposes them.
func PoolStatsOf(db DB) []obs.PoolStat {
	if o, ok := db.(interface{ PoolStats() []obs.PoolStat }); ok {
		return o.PoolStats()
	}
	return nil
}

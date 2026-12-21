package obs

import (
	"bytes"
	"runtime"
	rtmetrics "runtime/metrics"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ProcessState snapshots liveness and readiness flags for pull-time gauges.
type ProcessState struct {
	Ready      bool
	Draining   bool
	StoreAlive bool
}

// PoolStat snapshots database connection pool statistics for pull-time metrics.
type PoolStat struct {
	Name         string
	InUse        int
	Idle         int
	WaitCount    int64
	WaitDuration time.Duration
}

func (m *Metrics) writePullMetrics(b *bytes.Buffer) {
	writeHeader(b, "mochy_build_info", "Build and deployment metadata.", "gauge")
	buildLabels := formatLabels([]string{"version", "form", "engine"}, []string{m.version, m.form, m.engine})
	writeIntSample(b, "mochy_build_info", buildLabels, 1)

	if m.now != nil {
		uptime := max(m.now().Sub(m.startedAt).Seconds(), 0)
		writeHeader(b, "mochy_process_uptime_seconds", "Seconds since the metrics registry was created.", "gauge")
		writeFloatSample(b, "mochy_process_uptime_seconds", "", uptime)
	}

	if m.process != nil {
		st := m.process()
		writeHeader(b, "mochy_process_ready", "Whether the process is ready to serve traffic (1=ready, 0=not ready).", "gauge")
		writeIntSample(b, "mochy_process_ready", "", boolToInt64(st.Ready))
		writeHeader(b, "mochy_process_draining", "Whether the process is draining for shutdown (1=draining, 0=active).", "gauge")
		writeIntSample(b, "mochy_process_draining", "", boolToInt64(st.Draining))
		writeHeader(b, "mochy_store_alive", "Whether the store connection is healthy (1=alive, 0=down).", "gauge")
		writeIntSample(b, "mochy_store_alive", "", boolToInt64(st.StoreAlive))
	}

	if m.pools != nil {
		writePoolMetrics(b, m.pools())
	}

	if m.connectedMachines != nil {
		writeHeader(b, "mochy_machine_connected_daemons", "Current number of connected remote machine daemons.", "gauge")
		writeIntSample(b, "mochy_machine_connected_daemons", "", int64(m.connectedMachines()))
	}

	writeRuntimeMetrics(b)
}

func writePoolMetrics(b *bytes.Buffer, raw []PoolStat) {
	if len(raw) == 0 {
		return
	}
	pools := slices.Clone(raw)
	slices.SortFunc(pools, func(a, b PoolStat) int { return strings.Compare(a.Name, b.Name) })

	writeHeader(b, "mochy_store_pool_connections", "Current store pool connections by state.", "gauge")
	for _, p := range pools {
		writeIntSample(b, "mochy_store_pool_connections", formatLabels([]string{"pool", "state"}, []string{p.Name, "idle"}), int64(p.Idle))
		writeIntSample(b, "mochy_store_pool_connections", formatLabels([]string{"pool", "state"}, []string{p.Name, "in_use"}), int64(p.InUse))
	}

	writeHeader(b, "mochy_store_pool_waits_total", "Total number of waits for a store pool connection.", "counter")
	for _, p := range pools {
		writeIntSample(b, "mochy_store_pool_waits_total", formatLabels([]string{"pool"}, []string{p.Name}), p.WaitCount)
	}

	writeHeader(b, "mochy_store_pool_wait_seconds_total", "Total time spent waiting for a store pool connection in seconds.", "counter")
	for _, p := range pools {
		writeFloatSample(b, "mochy_store_pool_wait_seconds_total", formatLabels([]string{"pool"}, []string{p.Name}), max(p.WaitDuration.Seconds(), 0))
	}
}

func writeRuntimeMetrics(b *bytes.Buffer) {
	samples := [5]rtmetrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/memory/classes/heap/unused:bytes"},
		{Name: "/memory/classes/total:bytes"},
		{Name: "/gc/cycles/total:gc-cycles"},
		{Name: "/cpu/classes/gc/total:cpu-seconds"},
	}
	rtmetrics.Read(samples[:])
	heapAlloc := sampleUint64(samples[0])
	heapInuse := heapAlloc + sampleUint64(samples[1])

	writeHeader(b, "mochy_runtime_goroutines", "Current number of goroutines.", "gauge")
	writeIntSample(b, "mochy_runtime_goroutines", "", int64(runtime.NumGoroutine()))

	writeHeader(b, "mochy_runtime_memory_heap_alloc_bytes", "Bytes of allocated heap objects.", "gauge")
	writeUintSample(b, "mochy_runtime_memory_heap_alloc_bytes", "", heapAlloc)

	writeHeader(b, "mochy_runtime_memory_heap_inuse_bytes", "Bytes in in-use heap spans.", "gauge")
	writeUintSample(b, "mochy_runtime_memory_heap_inuse_bytes", "", heapInuse)

	writeHeader(b, "mochy_runtime_memory_sys_bytes", "Total bytes of memory obtained from the OS by the Go runtime.", "gauge")
	writeUintSample(b, "mochy_runtime_memory_sys_bytes", "", sampleUint64(samples[2]))

	writeHeader(b, "mochy_runtime_gc_cycles_total", "Total number of completed GC cycles.", "counter")
	writeUintSample(b, "mochy_runtime_gc_cycles_total", "", sampleUint64(samples[3]))

	writeHeader(b, "mochy_runtime_cpu_gc_seconds_total", "Total CPU seconds spent in garbage collection.", "counter")
	writeFloatSample(b, "mochy_runtime_cpu_gc_seconds_total", "", sampleFloat64(samples[4]))
}

func sampleUint64(s rtmetrics.Sample) uint64 {
	if s.Value.Kind() == rtmetrics.KindUint64 {
		return s.Value.Uint64()
	}
	return 0
}

func sampleFloat64(s rtmetrics.Sample) float64 {
	if s.Value.Kind() == rtmetrics.KindFloat64 {
		return s.Value.Float64()
	}
	return 0
}

func boolToInt64(v bool) int64 {
	if v {
		return 1
	}
	return 0
}

func formatLabels(names, vals []string) string {
	if len(names) == 0 {
		return ""
	}
	var b strings.Builder
	for i, name := range names {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(name)
		b.WriteString(`="`)
		if i < len(vals) {
			writeEscapedLabel(&b, vals[i])
		}
		b.WriteByte('"')
	}
	return b.String()
}

func writeEscapedLabel(b *strings.Builder, v string) {
	for i := range len(v) {
		switch v[i] {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteByte(v[i])
		}
	}
}

func writeHeader(b *bytes.Buffer, name, help, kind string) {
	b.WriteString("# HELP ")
	b.WriteString(name)
	b.WriteByte(' ')
	b.WriteString(help)
	b.WriteString("\n# TYPE ")
	b.WriteString(name)
	b.WriteByte(' ')
	b.WriteString(kind)
	b.WriteByte('\n')
}

func writeMetricPrefix(b *bytes.Buffer, name, labels string) {
	b.WriteString(name)
	if labels != "" {
		b.WriteByte('{')
		b.WriteString(labels)
		b.WriteByte('}')
	}
	b.WriteByte(' ')
}

func writeBucketSample(b *bytes.Buffer, name, labels, le string, val uint64) {
	b.WriteString(name)
	b.WriteByte('{')
	if labels != "" {
		b.WriteString(labels)
		b.WriteByte(',')
	}
	b.WriteString(`le="`)
	b.WriteString(le)
	b.WriteString(`"} `)
	b.WriteString(strconv.FormatUint(val, 10))
	b.WriteByte('\n')
}

func writeIntSample(b *bytes.Buffer, name, labels string, val int64) {
	writeMetricPrefix(b, name, labels)
	b.WriteString(strconv.FormatInt(val, 10))
	b.WriteByte('\n')
}

func writeUintSample(b *bytes.Buffer, name, labels string, val uint64) {
	writeMetricPrefix(b, name, labels)
	b.WriteString(strconv.FormatUint(val, 10))
	b.WriteByte('\n')
}

func writeFloatSample(b *bytes.Buffer, name, labels string, val float64) {
	writeMetricPrefix(b, name, labels)
	b.WriteString(strconv.FormatFloat(val, 'g', -1, 64))
	b.WriteByte('\n')
}

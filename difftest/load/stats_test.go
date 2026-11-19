package load

import (
	"testing"
	"time"
)

func TestPercentile(t *testing.T) {
	hundred := make([]float64, 100)
	for i := range hundred {
		hundred[i] = float64(100 - i) // 100..1, unsorted on purpose
	}
	tests := []struct {
		name string
		xs   []float64
		p    float64
		want float64
	}{
		{"empty", nil, 50, 0},
		{"one sample", []float64{7}, 99, 7},
		{"p50 of 1..100", hundred, 50, 50},
		{"p95 of 1..100", hundred, 95, 95},
		{"p99 of 1..100", hundred, 99, 99},
		{"p100 is the max", hundred, 100, 100},
		{"tiny p is the min", hundred, 0.1, 1},
		{"p50 of four", []float64{4, 1, 3, 2}, 50, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Percentile(tt.xs, tt.p); got != tt.want {
				t.Fatalf("Percentile(%v) = %v, want %v", tt.p, got, tt.want)
			}
		})
	}
	if hundred[0] != 100 {
		t.Fatal("Percentile sorted its input in place")
	}
}

func TestSpreadOf(t *testing.T) {
	tests := []struct {
		name string
		xs   []float64
		want Spread
	}{
		{"empty", nil, Spread{}},
		{"three runs", []float64{30, 10, 20}, Spread{20, 10, 30}},
		{"two runs", []float64{10, 30}, Spread{20, 10, 30}},
		{"equal runs", []float64{5, 5, 5}, Spread{5, 5, 5}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SpreadOf(tt.xs); got != tt.want {
				t.Fatalf("SpreadOf(%v) = %+v, want %+v", tt.xs, got, tt.want)
			}
		})
	}
}

func TestParseCPU(t *testing.T) {
	tests := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"0:00.00", 0, false},
		{"0:01.25", 1250 * time.Millisecond, false},
		{"2:03.50", 2*time.Minute + 3500*time.Millisecond, false},
		{"1:02:03.00", time.Hour + 2*time.Minute + 3*time.Second, false},
		{"1-00:00:01", 24*time.Hour + time.Second, false},
		{"", 0, true},
		{"x:00.00", 0, true},
		{"1:2:3:4", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := parseCPU(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseCPU(%q) err = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Fatalf("parseCPU(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

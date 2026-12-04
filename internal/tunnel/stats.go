package tunnel

import "time"

// Ping statistics: one sample per app ping (every PingInterval while connected),
// the round-trip time on the app's own clock, or "missed" when no pong came
// within PingTimeout. Kept in memory only, for StatsWindow.
//
// Quality band (never from a single ping — no flicker): the average over the
// last BandWindow, where a missed pong counts as PingTimeout (a degraded
// sample): good < 100 ms ≤ fair ≤ 300 ms < poor. Two or more CONSECUTIVE misses
// (the latest samples) → poor + unstable. No samples yet → no band.

const (
	PingInterval = 5 * time.Second
	PingTimeout  = 5 * time.Second
	BandWindow   = 30 * time.Second
	StatsWindow  = 5 * time.Minute

	GoodBelowMs = 100.0
	PoorAboveMs = 300.0
)

// Bands.
const (
	BandGood = "good"
	BandFair = "fair"
	BandPoor = "poor"
)

// Sample is one ping result.
type Sample struct {
	At     time.Time
	RTTMs  float64
	Missed bool
}

// Stats holds the samples of one connection.
type Stats struct {
	samples []Sample
}

// Add records a sample and forgets those older than StatsWindow.
func (s *Stats) Add(x Sample) {
	s.samples = append(s.samples, x)
	cut := 0
	for cut < len(s.samples) && x.At.Sub(s.samples[cut].At) > StatsWindow {
		cut++
	}
	s.samples = s.samples[cut:]
}

// Reset drops every sample (a new connection starts fresh).
func (s *Stats) Reset() { s.samples = nil }

// PingSnapshot is what the UI shows. Nil numbers render as "—".
type PingSnapshot struct {
	CurrentMs *float64   `json:"current_ms"` // the latest sample's RTT (nil when it was missed)
	MinMs     *float64   `json:"min_ms"`     // over StatsWindow, answered pings only
	AvgMs     *float64   `json:"avg_ms"`
	MaxMs     *float64   `json:"max_ms"`
	BandAvgMs *float64   `json:"band_avg_ms"` // the BandWindow average the band is computed from
	Band      string     `json:"band"`        // good | fair | poor | "" (no samples)
	Unstable  bool       `json:"unstable"`    // 2+ consecutive missed pongs
	Missed    int        `json:"missed"`      // missed pongs in StatsWindow
	Spark     []*float64 `json:"spark"`       // StatsWindow, oldest first; nil = missed
}

// Snapshot summarizes the samples as of now.
func (s *Stats) Snapshot(now time.Time) PingSnapshot {
	out := PingSnapshot{Spark: []*float64{}}
	var minV, maxV, sum float64
	answered := 0
	var bandSum float64
	bandN := 0
	for i := range s.samples {
		x := s.samples[i]
		if now.Sub(x.At) > StatsWindow {
			continue
		}
		if x.Missed {
			out.Missed++
			out.Spark = append(out.Spark, nil)
		} else {
			v := x.RTTMs
			out.Spark = append(out.Spark, &v)
			if answered == 0 || v < minV {
				minV = v
			}
			if answered == 0 || v > maxV {
				maxV = v
			}
			sum += v
			answered++
		}
		if now.Sub(x.At) <= BandWindow {
			if x.Missed {
				bandSum += Millis(PingTimeout)
			} else {
				bandSum += x.RTTMs
			}
			bandN++
		}
	}
	if n := len(s.samples); n > 0 && !s.samples[n-1].Missed && now.Sub(s.samples[n-1].At) <= StatsWindow {
		v := s.samples[n-1].RTTMs
		out.CurrentMs = &v
	}
	if answered > 0 {
		avg := sum / float64(answered)
		out.MinMs, out.AvgMs, out.MaxMs = &minV, &avg, &maxV
	}
	out.Unstable = s.consecutiveMisses() >= 2
	if bandN > 0 {
		avg := bandSum / float64(bandN)
		out.BandAvgMs = &avg
		out.Band = BandFor(avg)
	}
	if out.Unstable {
		out.Band = BandPoor
	}
	return out
}

// BandFor maps an average RTT to its band.
func BandFor(avgMs float64) string {
	switch {
	case avgMs < GoodBelowMs:
		return BandGood
	case avgMs <= PoorAboveMs:
		return BandFair
	default:
		return BandPoor
	}
}

func (s *Stats) consecutiveMisses() int {
	n := 0
	for i := len(s.samples) - 1; i >= 0 && s.samples[i].Missed; i-- {
		n++
	}
	return n
}

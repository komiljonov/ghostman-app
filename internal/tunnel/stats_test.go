package tunnel

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

func at(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }

func TestPingStatsWindowsAndBands(t *testing.T) {
	var s Stats
	if snap := s.Snapshot(t0); snap.Band != "" || snap.CurrentMs != nil || snap.AvgMs != nil {
		t.Fatalf("empty: %+v", snap)
	}
	// 5 minutes of 50 ms pings, then a burst: the band follows the 30 s average,
	// not the single latest ping.
	for i := 0; i <= 60; i++ {
		s.Add(Sample{At: at(i * 5), RTTMs: 50})
	}
	s.Add(Sample{At: at(305), RTTMs: 400})
	snap := s.Snapshot(at(305))
	// 30 s window = samples at 275..305: six 50s + one 400 → avg 100 → fair.
	if *snap.CurrentMs != 400 || snap.Band != BandFair || *snap.BandAvgMs != 100 {
		t.Fatalf("burst: current %v band %s avg %v", *snap.CurrentMs, snap.Band, *snap.BandAvgMs)
	}
	// 5-minute stats: the sample at 0 s fell out (now 305 s).
	if *snap.MinMs != 50 || *snap.MaxMs != 400 || len(snap.Spark) != 61 {
		t.Fatalf("stats: min %v max %v spark %d", *snap.MinMs, *snap.MaxMs, len(snap.Spark))
	}
	for _, c := range []struct {
		avg  float64
		band string
	}{{99.9, BandGood}, {100, BandFair}, {300, BandFair}, {300.1, BandPoor}} {
		if got := BandFor(c.avg); got != c.band {
			t.Errorf("BandFor(%v) = %s, want %s", c.avg, got, c.band)
		}
	}
}

func TestMissedPongs(t *testing.T) {
	var s Stats
	for i := 0; i < 6; i++ {
		s.Add(Sample{At: at(i * 5), RTTMs: 20})
	}
	// One miss is a degraded sample (counted as the 5 s timeout), not "unstable".
	s.Add(Sample{At: at(30), Missed: true})
	snap := s.Snapshot(at(30))
	if snap.Unstable || snap.CurrentMs != nil || snap.Missed != 1 || snap.Spark[len(snap.Spark)-1] != nil {
		t.Fatalf("one miss: %+v", snap)
	}
	// avg over 30 s (samples at 0..30): (6*20 + 5000) / 7 = 731 → poor already.
	if snap.Band != BandPoor {
		t.Fatalf("band = %s (%v)", snap.Band, *snap.BandAvgMs)
	}
	// Two consecutive misses → poor + unstable, whatever the average.
	s.Add(Sample{At: at(35), Missed: true})
	if snap = s.Snapshot(at(35)); !snap.Unstable || snap.Band != BandPoor {
		t.Fatalf("two misses: %+v", snap)
	}
	// An answered ping ends the streak.
	s.Add(Sample{At: at(40), RTTMs: 20})
	if snap = s.Snapshot(at(40)); snap.Unstable || *snap.CurrentMs != 20 {
		t.Fatalf("recovered: %+v", snap)
	}
	// Long after: all samples fell out of the windows.
	if snap = s.Snapshot(at(40 + 600)); snap.Band != "" || snap.AvgMs != nil || len(snap.Spark) != 0 {
		t.Fatalf("stale: %+v", snap)
	}
}

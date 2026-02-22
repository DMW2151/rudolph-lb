package main

import (
	"context"
	"fmt"
	"math/rand"
	"net/http/httputil"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

func dummyBackends(n int) []*httputil.ReverseProxy {
	backends := make([]*httputil.ReverseProxy, n)
	for i := range backends {
		backends[i] = &httputil.ReverseProxy{}
	}
	return backends
}

// newTestRudolph builds a rudolphHash with rt=0; cancels ctx so no goroutine runs.
func newTestRudolph(n, c int, lambda float64) *rudolphHash {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return newRudolph(ctx, n, c, time.Hour, lambda, prometheus.NewRegistry())
}

// serverLoads computes per-server load for a given rotation using the assign formula.
func serverLoads(binCts []uint64, n, c, rot int) []uint64 {
	nBins := n * c
	loads := make([]uint64, n)
	for bin := 0; bin < nBins; bin++ {
		srv := ((bin - rot + nBins) % nBins) / c
		loads[srv] += binCts[bin]
	}
	return loads
}

func maxLoad(loads []uint64) uint64 {
	var m uint64
	for _, l := range loads {
		if l > m {
			m = l
		}
	}
	return m
}

// genBinCts fills cts with varied traffic shapes (uniform, hot-block, single-hot-bin, geometric, fully-random).
func genBinCts(rng *rand.Rand, cts []uint64, n, c int) {
	nBins := n * c
	for i := range cts {
		cts[i] = 0
	}
	switch rng.Intn(5) {
	case 0:
		for i := range cts {
			cts[i] = uint64(rng.Intn(200))
		}
	case 1:
		start := rng.Intn(n) * c
		for i := 0; i < c; i++ {
			cts[(start+i)%nBins] = uint64(500 + rng.Intn(500))
		}
		for i := range cts {
			if cts[i] == 0 {
				cts[i] = uint64(rng.Intn(10))
			}
		}
	case 2:
		cts[rng.Intn(nBins)] = uint64(10_000 + rng.Intn(10_000))
		for i := range cts {
			if cts[i] == 0 {
				cts[i] = uint64(rng.Intn(5))
			}
		}
	case 3:
		v := uint64(100_000)
		for i := range cts {
			cts[i] = v
			v = v*3/4 + 1
		}
	case 4:
		for i := range cts {
			cts[i] = uint64(rng.Int63n(1_000_000))
		}
	}
}

// TestProperty_AssignFormula: for all (n, c, rot) and a key sample, assign returns server = ((bin - rt + n*c) % (n*c)) / c.
func TestProperty_AssignFormula(t *testing.T) {
	nOptions := []int{2, 3, 4, 5}
	cOptions := []int{2, 4, 6, 8}
	rng := rand.New(rand.NewSource(42))

	for _, n := range nOptions {
		for _, c := range cOptions {
			nBins := n * c
			backends := dummyBackends(n)
			for rot := 0; rot < c; rot++ {
				r := newTestRudolph(n, c, 0)
				atomic.StoreInt32(&r.rt, int32(rot))
				for i := 0; i < 200; i++ {
					key := fmt.Sprintf("k%d-%d", rng.Int63(), i)
					bin := hashToBin(key, nBins)
					want := ((bin - rot + nBins) % nBins) / c
					_, got := r.assign(key, backends)
					if got != want {
						t.Fatalf("n=%d c=%d rot=%d key=%q bin=%d: want %d got %d",
							n, c, rot, key, bin, want, got)
					}
				}
			}
		}
	}
}

// TestProperty_Recalculate checks two invariants over 5000 random inputs:
// 1. non-load-increasing: maxLoad(newRot) ≤ maxLoad(curRot)
// 2. rotate to globally optimal value when lambda = 0
func TestProperty_Recalculate(t *testing.T) {
	const trials = 5_000
	rng := rand.New(rand.NewSource(0xc0ffee42))

	nOptions := []int{2, 3, 4, 5, 6}
	cOptions := []int{2, 3, 4, 6, 8, 12}
	lambdas := []float64{0, 0.125, 0.5, 1.0, 2.0, 4.0}

	for trial := 0; trial < trials; trial++ {
		n := nOptions[rng.Intn(len(nOptions))]
		c := cOptions[rng.Intn(len(cOptions))]
		lambda := lambdas[rng.Intn(len(lambdas))]
		startRot := rng.Intn(c)

		binCts := make([]uint64, n*c)
		genBinCts(rng, binCts, n, c)

		loadBefore := maxLoad(serverLoads(binCts, n, c, startRot))

		r := newTestRudolph(n, c, lambda)
		atomic.StoreInt32(&r.rt, int32(startRot))
		for i, v := range binCts {
			atomic.StoreUint64(&r.ctrs[i], v)
		}
		r.recalculate()

		newRot := int(atomic.LoadInt32(&r.rt))
		loadAfter := maxLoad(serverLoads(binCts, n, c, newRot))

		if loadAfter > loadBefore {
			t.Errorf("trial %d [A] n=%d c=%d lambda=%.3f startRot=%d→%d: maxLoad %d→%d\n  bins=%v",
				trial, n, c, lambda, startRot, newRot, loadBefore, loadAfter, binCts)
		}

		if lambda == 0 {
			var bruteMin uint64 = 1<<63 - 1
			for rot := 0; rot < c; rot++ {
				if ml := maxLoad(serverLoads(binCts, n, c, rot)); ml < bruteMin {
					bruteMin = ml
				}
			}
			if loadAfter != bruteMin {
				t.Errorf("trial %d [B] n=%d c=%d startRot=%d→%d: got maxLoad=%d, min=%d\n  bins=%v",
					trial, n, c, startRot, newRot, loadAfter, bruteMin, binCts)
			}
		}
	}
}

// TestRecalculate_CountersReset: per-bin counters drain to zero after recalculate.
func TestRecalculate_CountersReset(t *testing.T) {
	r := newTestRudolph(2, 4, 0)
	for i := range r.ctrs {
		atomic.StoreUint64(&r.ctrs[i], 99)
	}
	r.recalculate()
	for i := range r.ctrs {
		if v := atomic.LoadUint64(&r.ctrs[i]); v != 0 {
			t.Errorf("ctrs[%d] = %d after recalculate, want 0", i, v)
		}
	}
}

// TestRecalculate_TieBreakFirstWins: with uniform load all rotations tie; rot=0 selected.
func TestRecalculate_TieBreakFirstWins(t *testing.T) {
	r := newTestRudolph(3, 4, 0)
	atomic.StoreInt32(&r.rt, 3)
	for i := range r.ctrs {
		atomic.StoreUint64(&r.ctrs[i], 100)
	}
	r.recalculate()
	if got := atomic.LoadInt32(&r.rt); got != 0 {
		t.Errorf("uniform load: want rotation=0 (first-wins tie-break), got %d", got)
	}
}

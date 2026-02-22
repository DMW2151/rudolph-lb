package main

import (
	"context"
	"fmt"
	"hash/fnv"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func hashToBin(key string, n int) int {
	h := fnv.New32a()
	h.Write([]byte(key))
	return int(h.Sum32() % uint32(n))
}

type strategy interface {
	assign(key string, servers []*httputil.ReverseProxy) (*httputil.ReverseProxy, int)
}

type proxy struct {
	backends []*httputil.ReverseProxy
	strategy strategy
	latency  *prometheus.HistogramVec
	metrics  http.Handler
}

func newProxy(ctx context.Context, hosts []string, strat string, c int, lambda float64) *proxy {
	backends := make([]*httputil.ReverseProxy, len(hosts))
	for i, h := range hosts {
		target, err := url.Parse(h)
		if err != nil {
			slog.Error(fmt.Sprintf("invalid backend URL %q: %v", h, err))
			os.Exit(1)
		}
		backends[i] = httputil.NewSingleHostReverseProxy(target)
		backends[i].Transport = &http.Transport{
			MaxIdleConns:        256,
			MaxIdleConnsPerHost: 256,
			IdleConnTimeout:     90 * time.Second,
		}
	}

	registry := prometheus.NewRegistry()
	latency := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "proxy_request_duration_ms",
		Help:    "Proxy request latency in milliseconds.",
		Buckets: prometheus.ExponentialBuckets(0.0625, 2, 20),
	}, []string{"backend"})
	registry.MustRegister(latency)

	a := &proxy{backends: backends, latency: latency, metrics: promhttp.HandlerFor(registry, promhttp.HandlerOpts{})}
	switch strat {
	case "rr":
		a.strategy = &roundRobin{}
	case "hash":
		a.strategy = newRudolph(ctx, len(hosts), c, time.Second, 64.0, registry)
	case "rudolph":
		a.strategy = newRudolph(ctx, len(hosts), c, time.Second, lambda, registry)
	default:
		slog.Error(fmt.Sprintf("unknown proxy strategy: %s", strat))
		os.Exit(1)
	}
	return a
}

func (p *proxy) ServeHTTP(rw http.ResponseWriter, req *http.Request) {
	if req.URL.Path == "/__autoshard/metrics" {
		p.metrics.ServeHTTP(rw, req)
		return
	}

	rk := req.URL.Query().Get("request_key")
	if rk == "" {
		http.Error(rw, "missing request_key", http.StatusBadRequest)
		return
	}
	start := time.Now()
	srv, idx := p.strategy.assign(rk, p.backends)
	srv.ServeHTTP(rw, req)
	p.latency.WithLabelValues(strconv.Itoa(idx)).Observe(float64(time.Since(start).Microseconds()) / 1000)
}

type roundRobin struct {
	counter uint64
}

func (r *roundRobin) assign(_ string, servers []*httputil.ReverseProxy) (*httputil.ReverseProxy, int) {
	j := int(atomic.AddUint64(&r.counter, 1) % uint64(len(servers)))
	return servers[j], j
}

type rudolphMetrics struct {
	rotation prometheus.Gauge
	skew     prometheus.Gauge
}

type rudolphHash struct {
	n, c   int      // n servers; c bins/server
	rt     int32    // atomic; current rotation in [0, c)
	lambda float64  // shift-penalty multiplier (0 = disabled)
	ctrs   []uint64 // atomic; per-bin request counts since last recalc
	m      rudolphMetrics
}

func newRudolph(ctx context.Context, n, c int, recalc time.Duration, lambda float64, reg *prometheus.Registry) *rudolphHash {
	m := rudolphMetrics{
		rotation: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "autoshard_rotation",
			Help: "current bin rotation offset.",
		}),
		skew: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "autoshard_skew",
			Help: "max server load / avg. server requests.",
		}),
	}
	reg.MustRegister(m.rotation, m.skew)

	r := &rudolphHash{n: n, c: c, lambda: lambda, ctrs: make([]uint64, n*c), m: m}

	// recalc loop
	go func(ctx context.Context, interval time.Duration) {
		tt := time.NewTicker(interval)
		defer tt.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tt.C:
				r.recalculate()
			}
		}
	}(ctx, recalc)

	return r
}

func (r *rudolphHash) assign(key string, servers []*httputil.ReverseProxy) (*httputil.ReverseProxy, int) {
	nBins := r.n * r.c
	b := hashToBin(key, nBins)
	atomic.AddUint64(&r.ctrs[b], 1)

	// double-mod: mod preserves sign when bin < rotation
	rt := int(atomic.LoadInt32(&r.rt))
	shifted := ((b-rt)%nBins + nBins) % nBins
	j := shifted / r.c
	return servers[j], j
}

func (r *rudolphHash) recalculate() {
	var nBins int = r.n * r.c
	var totalCts uint64

	binCts := make([]uint64, nBins)
	for i := range binCts {
		binCts[i] = atomic.SwapUint64(&r.ctrs[i], 0)
		totalCts += binCts[i]
	}

	curRot := int(atomic.LoadInt32(&r.rt))
	avgLoad := float64(totalCts) / float64(r.n)

	// fully compute load on first iter., then use a sliding window; initial
	// loads at rot=0; srv*c+b stays in [0, nBins) so no mod needed.
	loads := make([]uint64, r.n)
	for srv := 0; srv < r.n; srv++ {
		for b := 0; b < r.c; b++ {
			loads[srv] += binCts[srv*r.c+b]
		}
	}

	bRot := 0
	var bCost, maxCt uint64 = 1<<63 - 1, 0

	// sliding window: each step shifts every server's window by one bin
	for rot := 0; rot < r.c; rot++ {
		if rot > 0 {
			for srv := 0; srv < r.n; srv++ {
				loads[srv] -= binCts[(srv*r.c+rot-1)%nBins]
				loads[srv] += binCts[(srv*r.c+rot-1+r.c)%nBins]
			}
		}

		var maxLoad uint64
		for _, l := range loads {
			if l > maxLoad {
				maxLoad = l
			}
		}

		d := rot - curRot
		if d < 0 {
			d = -d
		}
		if d > r.c/2 {
			d = r.c - d
		}
		cost := maxLoad + uint64(r.lambda*avgLoad*float64(d)/float64(r.c))
		if cost < bCost {
			bCost, bRot, maxCt = cost, rot, maxLoad
		}
	}

	atomic.StoreInt32(&r.rt, int32(bRot))
	if totalCts > 0 {
		skew := float64(r.n) * (float64(maxCt) / float64(totalCts))
		slog.Debug(fmt.Sprintf("rot %2d→%2d total=%d max=%d skew=%.2f", curRot, bRot, totalCts, maxCt, skew))
		r.m.rotation.Set(float64(bRot))
		r.m.skew.Set(skew)
	}
}

func main() {
	backends := strings.Split(os.Getenv("PROXY_BACKENDS"), ",")
	strategy := os.Getenv("PROXY_STRATEGY")

	c := 64
	if v := os.Getenv("PROXY_C"); v != "" {
		c, _ = strconv.Atoi(v)
	}

	lambda := 0.125
	if v := os.Getenv("PROXY_SHIFT_PENALTY"); v != "" {
		lambda, _ = strconv.ParseFloat(v, 64)
	}

	handler := newProxy(context.Background(), backends, strategy, c, lambda)
	if err := http.ListenAndServe(fmt.Sprintf(":%s", os.Getenv("PROXY_PORT")), handler); err != nil {
		slog.Error(err.Error())
		os.Exit(1)
	}
}

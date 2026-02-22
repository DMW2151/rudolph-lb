package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/hashicorp/golang-lru/v2/expirable"
	prom "github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	cache    *expirable.LRU[string, string]
	requests = prom.NewCounter(prom.CounterOpts{Name: "requests_total"})
	hits     = prom.NewCounter(prom.CounterOpts{Name: "cache_hits_total"})
	misses   = prom.NewCounter(prom.CounterOpts{Name: "cache_misses_total"})
	duration = prom.NewHistogram(prom.HistogramOpts{
		Name:    "request_duration_ms",
		Buckets: prom.ExponentialBuckets(0.015625, 2, 20),
	})
)

func setUint64FromEnvVar(envVar string, modVar *uint64) {
	if v := os.Getenv(envVar); v != "" {
		if newVal, err := strconv.ParseUint(v, 10, 64); err == nil {
			*modVar = newVal
		}
	}
}

func handler(w http.ResponseWriter, r *http.Request) {

	start := time.Now()
	requests.Inc()
	defer func() {
		duration.Observe(float64(time.Since(start).Microseconds()) / 1000)
	}()

	key := r.URL.Query().Get("request_key")
	if _, ok := cache.Get(key); ok {
		hits.Inc()
	} else {
		// no DB penalty; counters measure cache efficiency
		misses.Inc()
		cache.Add(key, key)
	}

	// CPU work on every request so load imbalance can't be masked by cache hits
	h := sha256.Sum256([]byte(key))
	for i := 0; i < 4096; i++ {
		h = sha256.Sum256(h[:])
	}

	hashStr := hex.EncodeToString(h[:])
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"key":"` + key + `","hash":"` + hashStr + `"}`))
}

func main() {
	var capacity, port uint64 = 1 << 10, 8080
	setUint64FromEnvVar("SRV_PORT", &port)
	setUint64FromEnvVar("SRV_CACHE_CAPACITY", &capacity)
	prom.MustRegister(requests, hits, misses, duration)

	cache = expirable.NewLRU[string, string](int(capacity), nil, 0)

	http.HandleFunc("/work", handler)
	http.Handle("/metrics", promhttp.Handler())
	log.Printf("Starting server on port %d with cache capacity %d", port, capacity)
	log.Fatal(http.ListenAndServe(fmt.Sprintf(":%d", port), nil))
}

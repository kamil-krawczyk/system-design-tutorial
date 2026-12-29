package main

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// hedgeBudget to token bucket: każde zwykłe wywołanie dokłada ułamek żetonu,
// a każde żądanie zabezpieczające zużywa cały. Przy perCall = 0,10 hedging
// nie doda więcej niż ok. 10% ruchu, nawet gdy zwolni cały klaster.
type hedgeBudget struct {
	mu      sync.Mutex
	tokens  float64
	max     float64
	perCall float64
}

func (b *hedgeBudget) onCall() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tokens = min(b.max, b.tokens+b.perCall)
}

func (b *hedgeBudget) take() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// Symulacja pojedynczego wywołania RPC do shardu z ogonem p99 ~200 ms.
// overloaded = true oznacza klaster, w którym wolne są wszystkie odpowiedzi.
func callShard(ctx context.Context, overloaded bool, rpcCount *atomic.Int64) error {
	rpcCount.Add(1)
	var d time.Duration
	p := rand.Float64()
	if overloaded {
		p = 1
	}
	switch {
	case p < 0.95:
		d = time.Duration(10+rand.IntN(16)) * time.Millisecond // 10-25 ms
	case p < 0.99:
		d = time.Duration(40+rand.IntN(41)) * time.Millisecond // 40-80 ms
	default:
		d = time.Duration(200+rand.IntN(80)) * time.Millisecond // 200-279 ms (ogon p99)
	}

	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func callShardHedged(ctx context.Context, overloaded bool, hedgeAfter time.Duration, budget *hedgeBudget, rpcCount *atomic.Int64) error {
	budget.onCall()
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan error, 2)
	go func() {
		done <- callShard(reqCtx, overloaded, rpcCount)
	}()

	timer := time.NewTimer(hedgeAfter)
	defer timer.Stop()

	select {
	case err := <-done:
		return err
	case <-timer.C:
		if budget.take() {
			go func() {
				done <- callShard(reqCtx, overloaded, rpcCount)
			}()
		}
		return <-done
	}
}

func runExperiment(requests, fanOut int, overloaded bool, hedgeAfter time.Duration) (p50, p95, p99 time.Duration, totalRPCs int64) {
	latencies := make([]time.Duration, requests)
	var rpcCount atomic.Int64
	budget := &hedgeBudget{tokens: 10, max: 10, perCall: 0.10}
	sem := make(chan struct{}, 20)
	var wg sync.WaitGroup

	for i := range requests {
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int) {
			defer wg.Done()
			defer func() { <-sem }()

			start := time.Now()
			var inner sync.WaitGroup
			for range fanOut {
				inner.Add(1)
				go func() {
					defer inner.Done()
					if hedgeAfter > 0 {
						_ = callShardHedged(context.Background(), overloaded, hedgeAfter, budget, &rpcCount)
					} else {
						_ = callShard(context.Background(), overloaded, &rpcCount)
					}
				}()
			}
			inner.Wait()
			latencies[idx] = time.Since(start)
		}(i)
	}
	wg.Wait()

	slices.Sort(latencies)
	pct := func(q float64) time.Duration {
		pos := int(float64(len(latencies)-1) * q)
		return latencies[pos]
	}
	return pct(0.50), pct(0.95), pct(0.99), rpcCount.Load()
}

func main() {
	const requests = 400
	const fanOut = 5

	p50, p95, p99, rpcsNoHedge := runExperiment(requests, fanOut, false, 0)
	fmt.Printf("Bez hedgingu (fan-out=%d):       p50=%v  p95=%v  p99=%v  RPC=%d\n",
		fanOut, p50.Round(time.Millisecond), p95.Round(time.Millisecond), p99.Round(time.Millisecond), rpcsNoHedge)

	p50h, p95h, p99h, rpcsHedge := runExperiment(requests, fanOut, false, 35*time.Millisecond)
	extraPct := float64(rpcsHedge-rpcsNoHedge) / float64(rpcsNoHedge) * 100
	fmt.Printf("Z hedgingiem po 35ms (fan-out=%d): p50=%v  p95=%v  p99=%v  RPC=%d (+%.1f%% ruchu)\n",
		fanOut, p50h.Round(time.Millisecond), p95h.Round(time.Millisecond), p99h.Round(time.Millisecond), rpcsHedge, extraPct)

	_, _, p99o, rpcsOverload := runExperiment(requests, fanOut, true, 35*time.Millisecond)
	extraPct = float64(rpcsOverload-rpcsNoHedge) / float64(rpcsNoHedge) * 100
	fmt.Printf("Cały klaster wolny, z hedgingiem: p99=%v  RPC=%d (+%.1f%% ruchu)\n",
		p99o.Round(time.Millisecond), rpcsOverload, extraPct)
}

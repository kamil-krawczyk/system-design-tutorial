package main

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Uproszczony Circuit Breaker: Closed -> Open. Po upływie resetAfter przepuszcza
// wszystkie żądania, a pierwszy błąd otwiera go ponownie. Pełny wzorzec ma w tym
// miejscu stan Half-Open, który wpuszcza tylko żądania próbne.
type CircuitBreaker struct {
	mu         sync.Mutex
	failures   int
	threshold  int
	openUntil  time.Time
	resetAfter time.Duration
}

func (cb *CircuitBreaker) Allow() bool {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if cb.failures >= cb.threshold && time.Now().Before(cb.openUntil) {
		return false
	}
	return true
}

func (cb *CircuitBreaker) Record(err error) {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if err == nil {
		cb.failures = 0
		return
	}
	cb.failures++
	if cb.failures >= cb.threshold {
		cb.openUntil = time.Now().Add(cb.resetAfter)
	}
}

func callWithRetry(client *http.Client, url string, useJitter bool, cb *CircuitBreaker, attempts *atomic.Int64) error {
	const maxAttempts = 4
	base := 50 * time.Millisecond

	for attempt := range maxAttempts {
		if cb != nil && !cb.Allow() {
			return fmt.Errorf("circuit breaker open")
		}
		attempts.Add(1)
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		resp, err := client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				cancel()
				if cb != nil {
					cb.Record(nil)
				}
				return nil
			}
			err = fmt.Errorf("status %d", resp.StatusCode)
		}
		cancel()
		if cb != nil {
			cb.Record(err)
		}
		if attempt == maxAttempts-1 {
			return err
		}
		backoff := base << attempt // 50ms, 100ms, 200ms
		if useJitter {
			// Full Jitter: losowo z przedziału [0, backoff]
			backoff = time.Duration(rand.Int64N(int64(backoff) + 1))
		}
		time.Sleep(backoff)
	}
	return nil
}

func runWave(name, url string, useJitter bool, cb *CircuitBreaker) {
	client := &http.Client{Timeout: 250 * time.Millisecond}
	var attempts, okCount, failCount atomic.Int64
	start := time.Now()
	var wg sync.WaitGroup
	for range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := callWithRetry(client, url, useJitter, cb, &attempts); err != nil {
				failCount.Add(1)
			} else {
				okCount.Add(1)
			}
		}()
	}
	wg.Wait()
	fmt.Printf("%-38s | ok=%2d fail=%2d | próby_sieciowe=%3d | czas=%v\n",
		name, okCount.Load(), failCount.Load(), attempts.Load(), time.Since(start).Round(time.Millisecond))
}

func main() {
	// Uruchomienie lokalnego backendu (symulacja bazy/usługi docelowej) na :18080.
	mux := http.NewServeMux()
	mux.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("pong"))
	})
	srv := &http.Server{Addr: "127.0.0.1:18080", Handler: mux}
	go func() { _ = srv.ListenAndServe() }()
	defer srv.Close()
	time.Sleep(50 * time.Millisecond)

	proxyURL := "http://127.0.0.1:18081/ping"
	fmt.Println("Test przez Toxiproxy:", proxyURL)
	runWave("1. Bez jittera, bez Circuit Breakera", proxyURL, false, nil)
	cb := &CircuitBreaker{threshold: 5, resetAfter: 2 * time.Second}
	runWave("2. Z Full Jitter + Circuit Breaker", proxyURL, true, cb)
}

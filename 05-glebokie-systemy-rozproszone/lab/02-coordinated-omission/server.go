package main

import (
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Serwer z jednym współdzielonym zasobem, który co 2 sekundy ma 400 ms pauzy
// (symulacja długiego checkpointu, pauzy GC lub blokady tabeli).
func main() {
	var pauseMu sync.RWMutex

	go func() {
		ticker := time.NewTicker(2 * time.Second)
		for range ticker.C {
			pauseMu.Lock()
			time.Sleep(400 * time.Millisecond)
			pauseMu.Unlock()
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("/work", func(w http.ResponseWriter, r *http.Request) {
		pauseMu.RLock()
		defer pauseMu.RUnlock()
		time.Sleep(10 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})

	fmt.Println("Serwer nasłuchuje na :18090")
	if err := http.ListenAndServe(":18090", mux); err != nil {
		panic(err)
	}
}

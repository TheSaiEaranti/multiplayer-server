// Command arena-shooter-server — entrypoint.
//
// Run: go run ./cmd/server -addr :8080
//
// Starts a single Room running on its own goroutine and a HTTP server that
// upgrades /ws connections into game clients. Graceful shutdown on SIGINT.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/yourusername/arena-shooter/internal/metrics"
	"github.com/yourusername/arena-shooter/internal/network"
	"github.com/yourusername/arena-shooter/internal/room"
)

func main() {
	addr := flag.String("addr", ":8080", "HTTP listen address")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	rootCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Single room for the demo. In production you'd have a RoomManager.
	defaultRoom := room.NewRoom("arena-1", logger)
	go defaultRoom.Run(rootCtx)

	hub := network.NewHub(defaultRoom, logger)
	met := metrics.New()

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", hub.Handle)
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/stats", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"server_time": time.Now().Format(time.RFC3339),
			"rooms":       []any{defaultRoom.Stats()},
		})
	})
	mux.Handle("/metrics", met.Handler())

	// Serve the static client at /
	mux.Handle("/", http.FileServer(http.Dir("client")))

	srv := &http.Server{
		Addr:              *addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Graceful shutdown
	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		<-sigCh
		logger.Info("shutdown signal received")
		cancel()
		shutdownCtx, c := context.WithTimeout(context.Background(), 10*time.Second)
		defer c()
		srv.Shutdown(shutdownCtx)
	}()

	logger.Info("server starting", "addr", *addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logger.Error("server error", "err", err)
		os.Exit(1)
	}

	// Wait for room to finish
	<-defaultRoom.Done()
	logger.Info("server stopped cleanly")
}

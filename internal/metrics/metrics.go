// Package metrics — minimal Prometheus-compatible metrics exposition.
//
// We don't pull in the full prom client lib for a portfolio project — a
// hand-rolled exposition is more honest about what's actually being measured.
package metrics

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"time"
)

type Metrics struct {
	startTime         time.Time
	totalConnections  atomic.Uint64
	currentPlayers    atomic.Int64
	messagesReceived  atomic.Uint64
	messagesSent      atomic.Uint64
	bytesReceived     atomic.Uint64
	bytesSent         atomic.Uint64
}

func New() *Metrics {
	return &Metrics{startTime: time.Now()}
}

func (m *Metrics) ConnectionOpened() {
	m.totalConnections.Add(1)
	m.currentPlayers.Add(1)
}
func (m *Metrics) ConnectionClosed() { m.currentPlayers.Add(-1) }
func (m *Metrics) RecordRecv(bytes int) {
	m.messagesReceived.Add(1)
	m.bytesReceived.Add(uint64(bytes))
}
func (m *Metrics) RecordSent(bytes int) {
	m.messagesSent.Add(1)
	m.bytesSent.Add(uint64(bytes))
}

func (m *Metrics) Handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		uptime := time.Since(m.startTime).Seconds()
		fmt.Fprintf(w, "# HELP arena_uptime_seconds Server uptime\n")
		fmt.Fprintf(w, "# TYPE arena_uptime_seconds gauge\n")
		fmt.Fprintf(w, "arena_uptime_seconds %f\n", uptime)

		fmt.Fprintf(w, "# HELP arena_connections_total Total connections opened\n")
		fmt.Fprintf(w, "# TYPE arena_connections_total counter\n")
		fmt.Fprintf(w, "arena_connections_total %d\n", m.totalConnections.Load())

		fmt.Fprintf(w, "# HELP arena_players_current Current connected players\n")
		fmt.Fprintf(w, "# TYPE arena_players_current gauge\n")
		fmt.Fprintf(w, "arena_players_current %d\n", m.currentPlayers.Load())

		fmt.Fprintf(w, "# HELP arena_messages_received_total Total messages received\n")
		fmt.Fprintf(w, "# TYPE arena_messages_received_total counter\n")
		fmt.Fprintf(w, "arena_messages_received_total %d\n", m.messagesReceived.Load())

		fmt.Fprintf(w, "# HELP arena_messages_sent_total Total messages sent\n")
		fmt.Fprintf(w, "# TYPE arena_messages_sent_total counter\n")
		fmt.Fprintf(w, "arena_messages_sent_total %d\n", m.messagesSent.Load())

		fmt.Fprintf(w, "# HELP arena_bytes_received_total Total bytes received\n")
		fmt.Fprintf(w, "# TYPE arena_bytes_received_total counter\n")
		fmt.Fprintf(w, "arena_bytes_received_total %d\n", m.bytesReceived.Load())

		fmt.Fprintf(w, "# HELP arena_bytes_sent_total Total bytes sent\n")
		fmt.Fprintf(w, "# TYPE arena_bytes_sent_total counter\n")
		fmt.Fprintf(w, "arena_bytes_sent_total %d\n", m.bytesSent.Load())
	}
}

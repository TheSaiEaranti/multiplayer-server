// Load test — spawns N concurrent fake clients that connect, join, and send
// random input. Measures connection success rate, end-to-end latency, and
// message throughput.
//
// Run: go run ./tests/loadtest -clients 500 -duration 60s -addr ws://localhost:8080/ws
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/yourusername/arena-shooter/internal/protocol"
)

type stats struct {
	connectsAttempted atomic.Uint64
	connectsSucceeded atomic.Uint64
	connectsFailed    atomic.Uint64
	messagesSent      atomic.Uint64
	messagesRecv      atomic.Uint64
	totalLatencyNs    atomic.Int64
	pingsSent         atomic.Uint64
	pingsAcked        atomic.Uint64
}

func main() {
	addr := flag.String("addr", "ws://localhost:8080/ws", "WebSocket address")
	numClients := flag.Int("clients", 100, "Number of concurrent clients")
	duration := flag.Duration("duration", 30*time.Second, "Test duration")
	rampup := flag.Duration("rampup", 5*time.Second, "Time to ramp up clients")
	flag.Parse()

	log.Printf("Load test: %d clients, %s duration, target %s", *numClients, *duration, *addr)

	s := &stats{}
	ctx, cancel := context.WithTimeout(context.Background(), *duration)
	defer cancel()

	var wg sync.WaitGroup
	rampupDelay := *rampup / time.Duration(*numClients)

	startTime := time.Now()
	for i := 0; i < *numClients; i++ {
		wg.Add(1)
		go runClient(ctx, &wg, *addr, fmt.Sprintf("bot%d", i), s)
		time.Sleep(rampupDelay)
	}

	// Periodic stats
	stopReporter := make(chan struct{})
	go reportStats(s, stopReporter)

	wg.Wait()
	close(stopReporter)
	elapsed := time.Since(startTime)

	// Final report
	connected := s.connectsSucceeded.Load()
	failed := s.connectsFailed.Load()
	sent := s.messagesSent.Load()
	recv := s.messagesRecv.Load()
	pings := s.pingsAcked.Load()
	avgLatencyMs := 0.0
	if pings > 0 {
		avgLatencyMs = float64(s.totalLatencyNs.Load()) / float64(pings) / 1e6
	}

	fmt.Println("\n══════════════════════════════════════════════")
	fmt.Println("  Load Test Results")
	fmt.Println("══════════════════════════════════════════════")
	fmt.Printf("  Duration:           %v\n", elapsed.Round(time.Millisecond))
	fmt.Printf("  Clients connected:  %d / %d (%.1f%% success)\n",
		connected, *numClients, float64(connected)*100/float64(*numClients))
	fmt.Printf("  Connect failures:   %d\n", failed)
	fmt.Printf("  Messages sent:      %d (%.0f/s)\n", sent, float64(sent)/elapsed.Seconds())
	fmt.Printf("  Messages received:  %d (%.0f/s)\n", recv, float64(recv)/elapsed.Seconds())
	fmt.Printf("  Pings acked:        %d / %d\n", pings, s.pingsSent.Load())
	fmt.Printf("  Avg ping latency:   %.2f ms\n", avgLatencyMs)
	fmt.Println("══════════════════════════════════════════════")
}

func reportStats(s *stats, stop <-chan struct{}) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			fmt.Printf("[stats] connected=%d sent=%d recv=%d\n",
				s.connectsSucceeded.Load(), s.messagesSent.Load(), s.messagesRecv.Load())
		}
	}
}

func runClient(ctx context.Context, wg *sync.WaitGroup, addr, name string, s *stats) {
	defer wg.Done()
	s.connectsAttempted.Add(1)

	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	ws, _, err := websocket.Dial(dialCtx, addr, &websocket.DialOptions{})
	cancel()
	if err != nil {
		s.connectsFailed.Add(1)
		return
	}
	defer ws.Close(websocket.StatusNormalClosure, "")
	s.connectsSucceeded.Add(1)

	// Send join
	join := &protocol.JoinMessage{Name: name}
	if err := ws.Write(ctx, websocket.MessageBinary, join.Marshal()); err != nil {
		return
	}
	s.messagesSent.Add(1)

	// Receive in a goroutine
	pendingPings := sync.Map{}
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			_, data, err := ws.Read(ctx)
			if err != nil {
				return
			}
			s.messagesRecv.Add(1)
			if len(data) > 0 && data[0] == protocol.MsgPong {
				if len(data) >= 9 {
					clientTime := uint64(data[1]) | uint64(data[2])<<8 | uint64(data[3])<<16 | uint64(data[4])<<24 |
						uint64(data[5])<<32 | uint64(data[6])<<40 | uint64(data[7])<<48 | uint64(data[8])<<56
					if v, ok := pendingPings.LoadAndDelete(clientTime); ok {
						sent := v.(time.Time)
						s.totalLatencyNs.Add(time.Since(sent).Nanoseconds())
						s.pingsAcked.Add(1)
					}
				}
			}
		}
	}()

	// Send random input ~30Hz, ping every second
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	inputTicker := time.NewTicker(33 * time.Millisecond)
	pingTicker := time.NewTicker(time.Second)
	defer inputTicker.Stop()
	defer pingTicker.Stop()

	var seq uint32
	for {
		select {
		case <-ctx.Done():
			return
		case <-readDone:
			return
		case <-inputTicker.C:
			seq++
			input := &protocol.InputMessage{
				Sequence: seq,
				Buttons:  uint8(rng.Intn(32)),
				AimX:     rng.Float32() * 1600,
				AimY:     rng.Float32() * 900,
			}
			if err := ws.Write(ctx, websocket.MessageBinary, input.Marshal()); err != nil {
				return
			}
			s.messagesSent.Add(1)
		case <-pingTicker.C:
			now := uint64(time.Now().UnixMilli())
			pendingPings.Store(now, time.Now())
			ping := &protocol.PingMessage{ClientTime: now}
			if err := ws.Write(ctx, websocket.MessageBinary, ping.Marshal()); err != nil {
				return
			}
			s.pingsSent.Add(1)
			s.messagesSent.Add(1)
		}
	}
}

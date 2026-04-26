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
	connectsSucceeded atomic.Uint64
	connectsFailed    atomic.Uint64
	messagesSent      atomic.Uint64
	messagesRecv      atomic.Uint64
	totalLatencyNs    atomic.Int64
	pingsAcked        atomic.Uint64
}

func main() {
	addr := flag.String("addr", "ws://localhost:8080/ws", "WebSocket address")
	numClients := flag.Int("clients", 100, "Number of concurrent clients")
	duration := flag.Duration("duration", 30*time.Second, "Test duration")
	flag.Parse()

	log.Printf("Load test: %d clients, %s", *numClients, *duration)
	s := &stats{}
	ctx, cancel := context.WithTimeout(context.Background(), *duration)
	defer cancel()

	var wg sync.WaitGroup
	startTime := time.Now()

	for i := 0; i < *numClients; i++ {
		wg.Add(1)
		go runClient(ctx, &wg, *addr, fmt.Sprintf("bot%d", i), s)
		time.Sleep(25 * time.Millisecond)
	}

	wg.Wait()
	elapsed := time.Since(startTime)

	pings := s.pingsAcked.Load()
	avgLatencyMs := 0.0
	if pings > 0 {
		avgLatencyMs = float64(s.totalLatencyNs.Load()) / float64(pings) / 1e6
	}

	fmt.Println("\n=== Load Test Results ===")
	fmt.Printf("Duration:           %v\n", elapsed.Round(time.Millisecond))
	fmt.Printf("Connected:          %d/%d\n", s.connectsSucceeded.Load(), *numClients)
	fmt.Printf("Failed:             %d\n", s.connectsFailed.Load())
	fmt.Printf("Messages sent:      %d (%.0f/s)\n", s.messagesSent.Load(), float64(s.messagesSent.Load())/elapsed.Seconds())
	fmt.Printf("Messages received:  %d (%.0f/s)\n", s.messagesRecv.Load(), float64(s.messagesRecv.Load())/elapsed.Seconds())
	fmt.Printf("Avg ping latency:   %.2f ms\n", avgLatencyMs)
}

func runClient(ctx context.Context, wg *sync.WaitGroup, addr, name string, s *stats) {
	defer wg.Done()

	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	ws, _, err := websocket.Dial(dialCtx, addr, nil)
	cancel()
	if err != nil {
		s.connectsFailed.Add(1)
		return
	}
	defer ws.Close(websocket.StatusNormalClosure, "")
	s.connectsSucceeded.Add(1)

	join := &protocol.JoinMessage{Name: name}
	if err := ws.Write(ctx, websocket.MessageBinary, join.Marshal()); err != nil {
		return
	}
	s.messagesSent.Add(1)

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
			if len(data) > 0 && data[0] == protocol.MsgPong && len(data) >= 9 {
				clientTime := uint64(data[1]) | uint64(data[2])<<8 | uint64(data[3])<<16 | uint64(data[4])<<24 |
					uint64(data[5])<<32 | uint64(data[6])<<40 | uint64(data[7])<<48 | uint64(data[8])<<56
				if v, ok := pendingPings.LoadAndDelete(clientTime); ok {
					s.totalLatencyNs.Add(time.Since(v.(time.Time)).Nanoseconds())
					s.pingsAcked.Add(1)
				}
			}
		}
	}()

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
				Sequence: seq, Buttons: uint8(rng.Intn(32)),
				AimX: rng.Float32() * 1600, AimY: rng.Float32() * 900,
			}
			ws.Write(ctx, websocket.MessageBinary, input.Marshal())
			s.messagesSent.Add(1)
		case <-pingTicker.C:
			now := uint64(time.Now().UnixMilli())
			pendingPings.Store(now, time.Now())
			ping := &protocol.PingMessage{ClientTime: now}
			ws.Write(ctx, websocket.MessageBinary, ping.Marshal())
			s.messagesSent.Add(1)
		}
	}
}

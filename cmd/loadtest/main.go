// Loadtest pretends to be many players of the crowd game and measures how well the server
// copes with them. Start the server with -max-per-ip 0 first.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

var (
	url      = flag.String("url", "ws://localhost:8080/ws/crowd", "")
	count    = flag.Int("players", 1000, "")
	joining  = flag.Duration("joining", 10*time.Second, "time for everybody to join")
	duration = flag.Duration("duration", 40*time.Second, "after everybody joined")
	atOnce   = flag.Bool("at-once", false, "vote in the first moment of a turn, not at a random time")
)

type message struct {
	Type   string
	Phase  string
	Game   int64
	Turn   int
	Team   int
	MsLeft int
	Moves  []string
	Vote   string
	Voted  int
}

var (
	failed, lost, messages, bytes atomic.Int64

	lock     sync.Mutex
	arrivals = map[string][]time.Time{} // when the players got to know about each phase
	answers  []time.Duration            // from voting to the confirmation
	voted    = map[string]int{}         // by turn, the most that was heard of
	sent     = map[string]int{}
)

func main() {
	flag.Parse()
	end := time.Now().Add(*joining + *duration)
	var players sync.WaitGroup
	for i := range *count {
		players.Go(func() {
			time.Sleep(*joining * time.Duration(i) / time.Duration(*count))
			play(end)
		})
	}
	time.Sleep(*joining)
	fmt.Printf("everybody joined, %v couldn't\n", failed.Load())
	before, bytesBefore := messages.Load(), bytes.Load()
	time.Sleep(*duration)
	perSecond := float64(messages.Load()-before) / duration.Seconds()
	megabytes := float64(bytes.Load()-bytesBefore) / duration.Seconds() / 1e6
	players.Wait()

	var spreads []time.Duration
	for _, times := range arrivals {
		if len(times) > *count*9/10 { // without those when they were joining or leaving
			spreads = append(spreads, slices.MaxFunc(times, time.Time.Compare).Sub(slices.MinFunc(times, time.Time.Compare)))
		}
	}
	fmt.Printf("lost connections: %v\n", lost.Load())
	fmt.Printf("received: %.0f messages and %.1f MB per second\n", perSecond, megabytes)
	fmt.Printf("from the first to the last player that got to know about a phase: %v\n", describe(spreads))
	fmt.Printf("from a vote to its confirmation: %v\n", describe(answers))
	for turn, count := range sent {
		if got := voted[turn]; got != count {
			fmt.Printf("game and turn %v: %v votes sent, %v counted\n", turn, count, got)
		}
	}
	if failed.Load()+lost.Load() > 0 {
		os.Exit(1)
	}
}

func play(end time.Time) {
	conn, _, err := websocket.DefaultDialer.Dial(*url, nil)
	if err != nil {
		if failed.Add(1) == 1 {
			fmt.Println("first failure:", err)
		}
		return
	}
	defer conn.Close()
	conn.SetReadDeadline(end.Add(time.Minute))
	leave := time.AfterFunc(time.Until(end), func() { conn.Close() })
	defer leave.Stop()

	var writing sync.Mutex
	var votedAt atomic.Int64
	team, turn := -1, ""
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			if time.Now().Before(end) {
				if lost.Add(1) == 1 {
					fmt.Println("first lost connection:", err)
				}
			}
			return
		}
		now := time.Now()
		messages.Add(1)
		bytes.Add(int64(len(data)))
		var m message
		if err := json.Unmarshal(data, &m); err != nil {
			panic(err)
		}
		switch m.Type {
		case "you":
			team = m.Team
			if at := votedAt.Swap(0); at != 0 && m.Vote != "" {
				lock.Lock()
				answers = append(answers, now.Sub(time.UnixMicro(at)))
				lock.Unlock()
			}
		case "tally":
			lock.Lock()
			voted[turn] = max(voted[turn], m.Voted)
			lock.Unlock()
		case "state":
			next := fmt.Sprint(m.Game, "/", m.Turn)
			lock.Lock()
			key := next + m.Phase
			// The first one is about joining. For voting it can come again, when the turn gets shorter.
			if turn != "" && (m.Phase != "voting" || turn != next) {
				arrivals[key] = append(arrivals[key], now)
			}
			lock.Unlock()
			isNew := turn != next
			turn = next
			if m.Phase != "voting" || m.Team != team || !isNew {
				continue
			}
			delay := time.Duration(0)
			if !*atOnce {
				delay = time.Duration(rand.Float64() * 0.8 * float64(m.MsLeft) * float64(time.Millisecond))
			}
			time.AfterFunc(delay, func() {
				writing.Lock()
				defer writing.Unlock()
				votedAt.Store(time.Now().UnixMicro())
				vote := map[string]any{"turn": m.Turn, "move": m.Moves[rand.IntN(len(m.Moves))]}
				if conn.WriteJSON(vote) == nil {
					lock.Lock()
					sent[next]++
					lock.Unlock()
				}
			})
		}
	}
}

func describe(times []time.Duration) string {
	if len(times) == 0 {
		return "unknown"
	}
	slices.Sort(times)
	at := func(part float64) time.Duration {
		return times[int(part*float64(len(times)-1))].Round(100 * time.Microsecond)
	}
	return fmt.Sprintf("median %v, 99%% %v, max %v (%v times)", at(0.5), at(0.99), at(1), len(times))
}

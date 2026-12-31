package core

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// A game as different from tic-tac-toe as possible: three teams take 1 or 2 stones from a
// pile, and the one that takes the last one wins. Nothing in it is random.
type stones struct {
	pile int
	bot  bool
}

type stonesPosition struct {
	Left int
	team int
}

// The same with a bot that knows that taking 2 is better.
type stonesWithScores struct{ stonesPosition }

func (s stones) Name() string    { return "stones" }
func (s stones) Teams() []string { return []string{"red", "green", "blue"} }
func (s stones) Start(*rand.Rand) Position {
	if s.bot {
		return stonesWithScores{stonesPosition{Left: s.pile}}
	}
	return stonesPosition{Left: s.pile}
}

func (p stonesPosition) Team() int { return p.team }
func (p stonesPosition) Moves() []string {
	if p.Left == 1 {
		return []string{"take 1"}
	}
	return []string{"take 1", "take 2"}
}
func (p stonesPosition) play(move string) stonesPosition {
	var count int
	fmt.Sscanf(move, "take %d", &count)
	return stonesPosition{Left: p.Left - count, team: (p.team + 1) % 3}
}
func (p stonesPosition) Play(move string, _ *rand.Rand) (Position, any) { return p.play(move), nil }
func (p stonesPosition) Result() (int, bool)                            { return (p.team + 2) % 3, p.Left == 0 }

func (p stonesWithScores) Play(move string, _ *rand.Rand) (Position, any) {
	return stonesWithScores{p.play(move)}, nil
}
func (p stonesWithScores) Scores() map[string]float64 {
	return map[string]float64{"take 1": 0.2, "take 2": 0.7}
}

type memory struct {
	sync.Mutex
	games   int64
	turns   []Turn
	winners []int
}

func (m *memory) StartGame(string, Position) (int64, error) {
	m.Lock()
	defer m.Unlock()
	m.games++
	return m.games, nil
}

func (m *memory) SaveTurn(turn Turn) error {
	m.Lock()
	defer m.Unlock()
	m.turns = append(m.turns, turn)
	return nil
}

func (m *memory) EndGame(_ int64, winner int) error {
	m.Lock()
	defer m.Unlock()
	m.winners = append(m.winners, winner)
	return nil
}

func (m *memory) played() []Turn {
	synctest.Wait() // until the room has nothing to do
	m.Lock()
	defer m.Unlock()
	return slices.Clone(m.turns)
}

var testConfig = Config{
	Turn: 10 * time.Second, Hurry: time.Second, Reveal: 3 * time.Second, Over: 5 * time.Second,
	Tally: 500 * time.Millisecond,
}

// Runs in a bubble, where the time goes by itself when everybody waits.
func inRoom(t *testing.T, rules Rules, config Config, test func(t *testing.T, r *Room, m *memory)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		m := &memory{}
		r := NewRoom(rules, config, m)
		ctx, stop := context.WithCancel(t.Context())
		go r.Run(ctx)
		test(t, r, m)
		stop()
		synctest.Wait()
	})
}

type message struct {
	Type   string
	Game   int64
	Turn   int
	Phase  string
	Team   int
	MsLeft int
	Moves  []string
	Last   *struct {
		Team  int
		Move  string
		By    string
		Votes map[string]int
	}
	Winner *int
	Vote   string
	Away   bool
	Online []int
	Voted  int
	Votes  map[string]int
}

type tester struct {
	*Client
	room              *Room
	t                 *testing.T
	you, state, tally message
	left              bool
}

func join(t *testing.T, r *Room, name string) *tester {
	t.Helper()
	p := &tester{Client: r.Join(name), room: r, t: t}
	p.read()
	return p
}

func (p *tester) read() {
	p.t.Helper()
	synctest.Wait()
	for {
		select {
		case data, ok := <-p.Messages():
			if !ok {
				p.left = true
				return
			}
			var m message
			if err := json.Unmarshal(data, &m); err != nil {
				p.t.Fatal(err)
			}
			switch m.Type {
			case "you":
				p.you = m
			case "state":
				p.state = m
			case "tally":
				p.tally = m
			}
		default:
			return
		}
	}
}

// Does what the page does when somebody who was away moves the mouse.
func (p *tester) wakeUp() {
	if p.you.Away {
		p.room.Vote(p.Client, 0, "")
		p.read()
	}
}

func read(players ...*tester) {
	for _, p := range players {
		p.t.Helper()
		p.read()
	}
}

// Joins until there's somebody in every team, gives them in the order of teams.
func joinAll(t *testing.T, r *Room) []*tester {
	players := []*tester{join(t, r, "a"), join(t, r, "b"), join(t, r, "c")}
	slices.SortFunc(players, func(a, b *tester) int { return a.you.Team - b.you.Team })
	for team, p := range players {
		if p.you.Team != team {
			t.Fatalf("the teams aren't equal, somebody got %v instead of %v", p.you.Team, team)
		}
	}
	return players
}

func TestVotesAreSecretBeforeVoting(t *testing.T) {
	inRoom(t, stones{pile: 9}, testConfig, func(t *testing.T, r *Room, m *memory) {
		players := joinAll(t, r)
		var second *tester // of the first team
		for i := range 3 {
			if p := join(t, r, fmt.Sprint("more", i)); p.you.Team == 0 {
				second = p
			}
		}
		r.Vote(players[0].Client, 1, "take 2")
		players[0].read()
		if players[0].tally.Votes["take 2"] != 1 || players[0].you.Vote != "take 2" {
			t.Errorf("the voter doesn't see the votes at once: %+v", players[0].tally)
		}
		time.Sleep(time.Second)
		read(players...)
		second.read()
		if second.tally.Votes != nil {
			t.Errorf("the votes are visible before voting: %+v", second.tally)
		}
		if second.tally.Voted != 1 {
			t.Errorf("the number of voters isn't known: %+v", second.tally)
		}
		if players[1].tally.Votes["take 2"] != 1 {
			t.Errorf("another team doesn't see the votes: %+v", players[1].tally)
		}
		// joining again mustn't be a way to see them
		if again := join(t, r, "more0"); again.you.Team == 0 && again.tally.Votes != nil {
			t.Errorf("the votes are visible after joining again: %+v", again.tally)
		}
		r.Vote(second.Client, 1, "take 1")
		second.read()
		if second.tally.Votes["take 2"] != 1 || second.tally.Votes["take 1"] != 1 {
			t.Errorf("the votes aren't visible after voting: %+v", second.tally)
		}
	})
}

func TestWrongVotesAreIgnored(t *testing.T) {
	inRoom(t, stones{pile: 9}, testConfig, func(t *testing.T, r *Room, m *memory) {
		players := joinAll(t, r)
		r.Vote(players[1].Client, 1, "take 1") // not their turn
		r.Vote(players[0].Client, 2, "take 1") // another turn
		r.Vote(players[0].Client, 1, "take 3") // illegal
		r.Vote(players[0].Client, 1, "")
		r.Vote(players[0].Client, 1, "take 2")
		r.Vote(players[0].Client, 1, "take 1") // the second time
		time.Sleep(2 * time.Second)
		r.Vote(players[0].Client, 1, "take 1") // when the turn is over
		if len(m.played()) != 1 {
			t.Fatalf("%v turns instead of 1", len(m.played()))
		}
		turn := m.played()[0]
		if turn.Move != "take 2" || turn.By != ByVotes || len(turn.Votes) != 1 || turn.Online != 1 {
			t.Errorf("wrong turn: %+v", turn)
		}
	})
}

func TestMostPopularMoveWins(t *testing.T) {
	inRoom(t, stones{pile: 9}, testConfig, func(t *testing.T, r *Room, m *memory) {
		joinAll(t, r)
		var team []*tester
		for i := range 15 {
			if p := join(t, r, fmt.Sprint("more", i)); p.you.Team == 0 {
				team = append(team, p)
			}
		}
		if len(team) != 5 {
			t.Fatalf("%v of 15 are in the first team", len(team))
		}
		for i, move := range []string{"take 1", "take 2", "take 2", "take 1", "take 1"} {
			time.Sleep(time.Second)
			r.Vote(team[i].Client, 1, move)
		}
		time.Sleep(6 * time.Second)
		if turn := m.played()[0]; turn.Move != "take 1" || len(turn.Votes) != 5 || turn.Votes[2].After != 3*time.Second || turn.Online != 6 {
			t.Errorf("wrong turn: %+v", turn)
		}
		team[0].read()
		if last := team[0].state.Last; last == nil || last.Votes["take 1"] != 3 || last.Votes["take 2"] != 2 {
			t.Errorf("wrong last turn: %+v", last)
		}
	})
}

func TestTurnIsShorterWhenEverybodyVoted(t *testing.T) {
	inRoom(t, stones{pile: 9}, testConfig, func(t *testing.T, r *Room, m *memory) {
		players := joinAll(t, r)
		r.Vote(players[0].Client, 1, "take 1")
		read(players...)
		if left := players[1].state.MsLeft; left != 1000 {
			t.Errorf("%v ms left instead of 1000", left)
		}
		time.Sleep(1100 * time.Millisecond)
		read(players...)
		if players[1].state.Phase != "reveal" {
			t.Errorf("it's %v", players[1].state.Phase)
		}
	})
}

func TestNobodyVotes(t *testing.T) {
	inRoom(t, stones{pile: 1000, bot: true}, testConfig, func(t *testing.T, r *Room, m *memory) {
		players := joinAll(t, r)
		for range 200 {
			time.Sleep(13 * time.Second)
			read(players...)
			for _, p := range players {
				p.wakeUp()
			}
		}
		moves := map[string]int{}
		for _, turn := range m.played() {
			moves[turn.Move]++
			if turn.By != ByChance {
				t.Fatalf("chosen by %v", turn.By)
			}
		}
		if moves["take 1"] < 50 || moves["take 2"] < 50 {
			t.Errorf("the moves aren't random: %v", moves)
		}
	})
}

func TestBotPlaysForEmptyTeams(t *testing.T) {
	inRoom(t, stones{pile: 100, bot: true}, testConfig, func(t *testing.T, r *Room, m *memory) {
		p := join(t, r, "alone")
		for range 60 {
			time.Sleep(time.Second)
			p.read()
			p.wakeUp()
		}
		for _, turn := range m.played() {
			if turn.Team == p.you.Team {
				if turn.By != ByChance {
					t.Errorf("the turn of the player was chosen by %v", turn.By)
				}
			} else if turn.By != ByBot || turn.Move != "take 2" || turn.Scores == nil {
				t.Errorf("wrong turn of the bot: %+v", turn)
			}
		}
		// 10+3 seconds for the player, 1+3 for each of the bots, always in the same order
		if len(m.played()) < 7 || len(m.played()) > 10 {
			t.Errorf("%v turns in a minute", len(m.played()))
		}
	})
}

func TestBotWithoutScores(t *testing.T) {
	inRoom(t, stones{pile: 100}, testConfig, func(t *testing.T, r *Room, m *memory) {
		join(t, r, "alone")
		time.Sleep(60 * time.Second)
		if !slices.ContainsFunc(m.played(), func(turn Turn) bool { return turn.By == ByBot }) {
			t.Error("the bot didn't play")
		}
	})
}

func TestWholeGames(t *testing.T) {
	inRoom(t, stones{pile: 3}, testConfig, func(t *testing.T, r *Room, m *memory) {
		players := joinAll(t, r)
		teams := map[int]bool{}
		for range 200 { // seconds
			for _, p := range players {
				p.read()
				if p.state.Phase == "voting" && p.state.Team == p.you.Team {
					r.Vote(p.Client, p.state.Turn, "take 1")
				}
				if p.state.Phase == "over" {
					if p.state.Winner == nil || *p.state.Winner != 2 {
						t.Fatalf("wrong winner: %v", p.state.Winner)
					}
				}
				if p == players[0] {
					teams[p.you.Team] = true
				}
			}
			time.Sleep(time.Second)
		}
		synctest.Wait()
		if len(m.winners) < 8 || m.games < 8 {
			t.Errorf("only %v games", len(m.winners))
		}
		if len(teams) < 2 {
			t.Errorf("a player was always in the same team")
		}
		for i, turn := range m.played() {
			if turn.Number != i%3+1 || turn.Game != int64(i/3+1) {
				t.Fatalf("turn %v is %v in game %v", i, turn.Number, turn.Game)
			}
		}
	})
}

func TestComingBack(t *testing.T) {
	inRoom(t, stones{pile: 9}, testConfig, func(t *testing.T, r *Room, m *memory) {
		players := joinAll(t, r)
		join(t, r, "d")
		join(t, r, "e")
		join(t, r, "f")
		r.Vote(players[0].Client, 1, "take 2")
		players[0].read()
		name := players[0].player.id
		r.Leave(players[0].Client)
		r.Leave(players[0].Client) // the second time changes nothing
		players[0].read()
		if !players[0].left {
			t.Error("the messages aren't closed")
		}
		time.Sleep(time.Second)
		read(players[1:]...)
		if online := players[1].tally.Online; !slices.Equal(online, []int{1, 2, 2}) {
			t.Errorf("wrong number of players: %v", online)
		}
		again, tab := join(t, r, name), join(t, r, name)
		for _, p := range []*tester{again, tab} {
			if p.you.Team != 0 || p.you.Vote != "take 2" || p.tally.Votes["take 2"] != 1 {
				t.Errorf("it isn't the same player: %+v %+v", p.you, p.tally)
			}
		}
		r.Vote(again.Client, 1, "take 1")
		time.Sleep(time.Second)
		read(again, tab)
		if online := tab.tally.Online; !slices.Equal(online, []int{2, 2, 2}) {
			t.Errorf("a player with two tabs isn't counted once: %v", online)
		}
		if tab.tally.Voted != 1 {
			t.Errorf("voted twice: %+v", tab.tally)
		}
	})
}

func TestPausedWithoutPlayers(t *testing.T) {
	inRoom(t, stones{pile: 9}, testConfig, func(t *testing.T, r *Room, m *memory) {
		time.Sleep(time.Hour)
		synctest.Wait()
		if m.games != 0 {
			t.Fatal("it plays before anybody came")
		}
		p := join(t, r, "a")
		if p.state.Phase != "voting" || p.state.Turn != 1 {
			t.Fatalf("it hasn't started: %+v", p.state)
		}
		r.Leave(p.Client)
		time.Sleep(time.Hour)
		turns := len(m.played())
		if turns > 1 {
			t.Errorf("%v turns without players", turns)
		}
		p = join(t, r, "b")
		if p.state.Phase != "voting" || p.state.Turn != turns+1 || p.state.Game != 1 || p.state.MsLeft == 0 {
			t.Errorf("it didn't go on: %+v", p.state)
		}
	})
}

func TestSlowClientIsThrownOut(t *testing.T) {
	inRoom(t, stones{pile: 1000}, testConfig, func(t *testing.T, r *Room, m *memory) {
		slow, other := join(t, r, "slow"), join(t, r, "other")
		for range 600 {
			time.Sleep(time.Second)
			other.read()
			other.wakeUp()
		}
		slow.read()
		if other.left {
			t.Error("the other one was thrown out")
		}
		if !slow.left {
			t.Error("it's still here")
		}
	})
}

func TestJoiningDuringATurnOfTheBot(t *testing.T) {
	inRoom(t, stones{pile: 1000}, testConfig, func(t *testing.T, r *Room, m *memory) {
		p := join(t, r, "a")
		for p.state.Phase != "voting" || p.state.Team == p.you.Team {
			time.Sleep(500 * time.Millisecond)
			p.read()
		}
		other := join(t, r, "b")
		if other.you.Team != p.state.Team {
			other = join(t, r, "c")
		}
		read(p, other)
		for _, p := range []*tester{p, other} {
			if p.state.MsLeft != 10_000 {
				t.Errorf("%v ms for voting", p.state.MsLeft)
			}
		}
	})
}

func TestAwayPlayers(t *testing.T) {
	inRoom(t, stones{pile: 1000, bot: true}, testConfig, func(t *testing.T, r *Room, m *memory) {
		players := joinAll(t, r)
		away, active := players[0], players[1]
		for range 120 {
			time.Sleep(time.Second)
			read(players...)
			players[2].wakeUp()
			if active.state.Phase == "voting" && active.state.Team == active.you.Team {
				r.Vote(active.Client, active.state.Turn, "take 1")
			}
		}
		if !away.you.Away || active.you.Away {
			t.Fatalf("wrong players are away: %+v %+v", away.you, active.you)
		}
		if !slices.Equal(active.tally.Online, []int{0, 1, 1}) {
			t.Errorf("wrong number of players: %v", active.tally.Online)
		}
		var by []ChosenBy
		for _, turn := range m.played() {
			if turn.Team == 0 {
				by = append(by, turn.By)
			}
		}
		if len(by) < 4 || by[0] != ByChance || by[1] != ByChance || by[2] != ByBot || by[3] != ByBot {
			t.Errorf("the moves of a team that is away were chosen by %v", by)
		}
		away.wakeUp()
		time.Sleep(time.Second)
		read(players...)
		if away.you.Away || !slices.Equal(active.tally.Online, []int{1, 1, 1}) {
			t.Errorf("the player didn't come back: %+v %v", away.you, active.tally.Online)
		}
	})
}

func TestOpeningThePageAgainEndsAway(t *testing.T) {
	inRoom(t, stones{pile: 1000}, testConfig, func(t *testing.T, r *Room, m *memory) {
		first := join(t, r, "a")
		for range 200 {
			time.Sleep(time.Second)
			first.read()
		}
		if !first.you.Away || first.state.Phase != "waiting" {
			t.Fatalf("the player isn't away: %+v %+v", first.you, first.state)
		}
		second := join(t, r, "a")
		read(first, second)
		if second.you.Away || second.state.Phase != "voting" || first.state.Phase != "voting" {
			t.Errorf("the game didn't go on: %+v %+v", second.you, second.state)
		}
	})
}

func TestPausedWhenEverybodyIsAway(t *testing.T) {
	for _, pile := range []int{4, 1000} { // one of the games ends in the meantime
		inRoom(t, stones{pile: pile}, testConfig, func(t *testing.T, r *Room, m *memory) {
			p := join(t, r, "a")
			for range 1000 {
				time.Sleep(time.Second)
				p.read()
			}
			if p.state.Phase != "waiting" || !p.you.Away {
				t.Fatalf("it isn't paused: %+v", p.state)
			}
			turns := len(m.played())
			if turns > 20 {
				t.Errorf("%v turns without anybody", turns)
			}
			p.wakeUp()
			if p.state.Phase != "voting" || p.you.Away {
				t.Errorf("it didn't go on: %+v", p.state)
			}
		})
	}
}

func TestLeavingDoesNotCallTheBot(t *testing.T) {
	inRoom(t, stones{pile: 1000, bot: true}, testConfig, func(t *testing.T, r *Room, m *memory) {
		players := joinAll(t, r)
		time.Sleep(9 * time.Second)
		r.Leave(players[0].Client)
		time.Sleep(2 * time.Second)
		if by := m.played()[0].By; by != ByChance {
			t.Errorf("chosen by %v", by)
		}
	})
}

func TestWithoutTimeLimit(t *testing.T) {
	config := testConfig
	config.Turn = 0
	inRoom(t, stones{pile: 100}, config, func(t *testing.T, r *Room, m *memory) {
		p := join(t, r, "alone")
		for range 3 {
			for p.state.Phase != "voting" || p.state.Team != p.you.Team {
				time.Sleep(time.Second)
				p.read()
			}
			turns := len(m.played())
			time.Sleep(time.Hour)
			if len(m.played()) != turns {
				t.Fatal("it didn't wait")
			}
			r.Vote(p.Client, p.state.Turn, "take 1")
			time.Sleep(1100 * time.Millisecond)
			if len(m.played()) != turns+1 {
				t.Fatal("it didn't move after the vote")
			}
			p.read()
		}
	})
}

func TestClosedRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := NewRoom(stones{pile: 9}, testConfig, &memory{})
		ctx, stop := context.WithCancel(t.Context())
		go r.Run(ctx)
		p := join(t, r, "a")
		stop()
		synctest.Wait()
		p.read()
		if !p.left {
			t.Error("the client wasn't thrown out")
		}
		r.Vote(p.Client, 1, "take 1")
		r.Leave(p.Client)
		if r.Join("b") != nil {
			t.Error("somebody could join")
		}
	})
}

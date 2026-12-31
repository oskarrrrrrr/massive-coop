package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/oskarrrrrrr/massive-coop/core"
)

type fakePosition struct {
	core.Position `json:"-"`
	At            int `json:"at"`
}

type fakeOutcome struct {
	Kind string         `json:"kind"`
	Odds map[string]int `json:"odds"`
}

func open(t testing.TB) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "with a space?.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func check(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func votes(moves ...string) (votes []core.Vote) {
	for i, move := range moves {
		votes = append(votes, core.Vote{Player: fmt.Sprint("p", i), Move: move, After: time.Duration(i) * time.Second})
	}
	return votes
}

// Two finished games, one of them without people, and one that goes on.
func play(t *testing.T, s *Store) {
	scores := map[string]float64{"a": 0.6, "b": 0.6 + 1e-9, "c": 0.2}
	odds := map[string]int{"good": 75, "bad": 25}

	first, err := s.StartGame("game", fakePosition{At: 0})
	check(t, err)
	check(t, s.SaveTurn(core.Turn{
		Game: first, Number: 1, Team: 0, Move: "a", By: core.ByVotes, Outcome: fakeOutcome{"good", odds},
		Position: fakePosition{At: 1}, Scores: scores, Online: 5, Votes: votes("a", "b", "c", "a"),
	}))
	check(t, s.SaveTurn(core.Turn{
		Game: first, Number: 2, Team: 1, Move: "c", By: core.ByBot, Outcome: fakeOutcome{"bad", odds},
		Position: fakePosition{At: 2}, Scores: scores,
	}))
	check(t, s.SaveTurn(core.Turn{
		Game: first, Number: 3, Team: 0, Move: "c", By: core.ByVotes, Outcome: fakeOutcome{"good", odds},
		Position: fakePosition{At: 3}, Scores: scores, Online: 1, Votes: votes("c"),
	}))
	check(t, s.EndGame(first, 0))

	second, err := s.StartGame("game", fakePosition{At: 0})
	check(t, err)
	check(t, s.SaveTurn(core.Turn{Game: second, Number: 1, Move: "a", By: core.ByBot, Position: fakePosition{At: 1}}))
	check(t, s.EndGame(second, core.Draw))

	third, err := s.StartGame("game", fakePosition{At: 0})
	check(t, err)
	check(t, s.SaveTurn(core.Turn{ // without scores and chance
		Game: third, Number: 1, Move: "a", By: core.ByVotes, Position: fakePosition{At: 1}, Votes: votes("b", "a", "a"),
	}))

	other, err := s.StartGame("other", fakePosition{At: 0})
	check(t, err)
	check(t, s.SaveTurn(core.Turn{
		Game: other, Number: 1, Move: "a", By: core.ByVotes, Position: fakePosition{At: 1}, Votes: votes("a"),
	}))
	check(t, s.EndGame(other, 1))
}

func TestStats(t *testing.T) {
	s := open(t)
	stats, err := s.Stats(t.Context(), "game", 2)
	check(t, err)
	equal(t, stats, Stats{Wins: []int{0, 0}, Luck: []Luck{}})

	play(t, s)
	stats, err = s.Stats(t.Context(), "game", 2)
	check(t, err)
	equal(t, stats, Stats{
		Games: 1, Wins: []int{1, 0}, Turns: 3, Votes: 8, Players: 4,
		ScoredTurns: 2, BestTurns: 1, ScoredVotes: 5, BestVotes: 3,
		Luck: []Luck{{"bad", 0, 0.5}, {"good", 2, 1.5}},
	})
}

func TestPlayerStats(t *testing.T) {
	s := open(t)
	play(t, s)
	for name, want := range map[string]PlayerStats{
		"p0":     {Games: 1, Wins: 1, Votes: 3, WithCrowd: 2, ScoredVotes: 2, BestVotes: 1},
		"p1":     {Games: 1, Wins: 1, Votes: 2, WithCrowd: 1, ScoredVotes: 1, BestVotes: 1},
		"nobody": {},
	} {
		got, err := s.PlayerStats(t.Context(), "game", name)
		check(t, err)
		equal(t, got, want)
	}
}

func TestLastGames(t *testing.T) {
	s := open(t)
	play(t, s)
	games, err := s.LastGames(t.Context(), "game", 10)
	check(t, err)
	if len(games) != 1 || math.Abs(float64(time.Now().UnixMilli()-games[0].EndedAt)) > 10_000 {
		t.Fatalf("got %+v", games)
	}
	games[0].EndedAt = 0
	equal(t, games[0], Game{ID: 1, Winner: 0, Turns: 3, Votes: 5, Players: 4, Position: json.RawMessage(`{"at":3}`)})
}

func TestReplay(t *testing.T) {
	s := open(t)
	play(t, s)
	replay, err := s.Replay(t.Context(), "game", 1)
	check(t, err)
	if len(replay.Turns) != 3 || string(replay.Start) != `{"at":0}` {
		t.Fatalf("got %+v", replay)
	}
	equal(t, replay.Turns[0].Votes, map[string]int{"a": 2, "b": 1, "c": 1})
	equal(t, replay.Turns[1].Votes, map[string]int{})
	equal(t, string(replay.Turns[1].Position), `{"at":2}`)
	equal(t, replay.Turns[1].By, core.ByBot)
	for _, id := range []int64{3, 4, 100} { // not finished, another game, none
		if _, err := s.Replay(t.Context(), "game", id); !errors.Is(err, ErrNotFound) {
			t.Errorf("game %v: %v", id, err)
		}
	}
}

func TestOpenAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "games.db")
	for range 2 {
		s, err := Open(path)
		check(t, err)
		_, err = s.StartGame("game", fakePosition{})
		check(t, err)
		check(t, s.Close())
	}
	s, err := Open(path)
	check(t, err)
	_, err = s.db.Exec("PRAGMA user_version = 99")
	check(t, err)
	s.Close()
	if _, err := Open(path); err == nil {
		t.Error("it opened a database from the future")
	}
}

func BenchmarkSaveTurn(b *testing.B) {
	s := open(b)
	turn := core.Turn{Position: fakePosition{}, Votes: votes(make([]string, 2500)...)}
	turn.Game, _ = s.StartGame("game", fakePosition{})
	for b.Loop() {
		turn.Number++
		check(b, s.SaveTurn(turn))
	}
}

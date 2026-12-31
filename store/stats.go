package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/oskarrrrrrr/massive-coop/core"
)

type Stats struct {
	Games   int   `json:"games"` // the finished ones
	Wins    []int `json:"wins"`  // of every team
	Draws   int   `json:"draws"`
	Turns   int   `json:"turns"`
	Votes   int   `json:"votes"`
	Players int   `json:"players"` // who voted for the first time in these games

	// These are only about the turns when the best move was known.
	ScoredTurns int `json:"scoredTurns"`
	BestTurns   int `json:"bestTurns"` // when the crowd picked the best move
	ScoredVotes int `json:"scoredVotes"`
	BestVotes   int `json:"bestVotes"`

	Luck []Luck `json:"luck"`
}

// Luck is how often something happened by chance, and how often it should.
type Luck struct {
	Kind     string  `json:"kind"`
	Count    int     `json:"count"`
	Expected float64 `json:"expected"`
}

func (s *Store) Stats(ctx context.Context, rules string, teams int) (Stats, error) {
	sums := totals{}
	err := s.each(ctx, func(rows *sql.Rows) error {
		var name string
		var value float64
		err := rows.Scan(&name, &value)
		sums[name] = value
		return err
	}, "SELECT name, value FROM totals WHERE rules = ?", rules)
	get := func(name string) int { return int(math.Round(sums[name])) }
	stats := Stats{
		Games: get("games"), Draws: get(fmt.Sprint(winsPrefix, core.Draw)), Wins: make([]int, teams),
		Turns: get("turns"), Votes: get("votes"), Players: get("players"),
		ScoredTurns: get("scored turns"), BestTurns: get("best turns"),
		ScoredVotes: get("scored votes"), BestVotes: get("best votes"),
		Luck: []Luck{},
	}
	for team := range teams {
		stats.Wins[team] = get(fmt.Sprint(winsPrefix, team))
	}
	for _, name := range slices.Sorted(maps.Keys(sums)) {
		if kind, ok := strings.CutPrefix(name, luckPrefix); ok {
			stats.Luck = append(stats.Luck, Luck{Kind: kind, Count: get(name), Expected: sums[expectedPrefix+kind]})
		}
	}
	return stats, err
}

type PlayerStats struct {
	Games       int `json:"games"` // the finished ones
	Wins        int `json:"wins"`
	Votes       int `json:"votes"`
	WithCrowd   int `json:"withCrowd"` // votes for the moves that were played
	ScoredVotes int `json:"scoredVotes"`
	BestVotes   int `json:"bestVotes"`
}

func (s *Store) PlayerStats(ctx context.Context, rules, name string) (PlayerStats, error) {
	var stats PlayerStats
	err := s.db.QueryRowContext(ctx, `
		SELECT count(*), ifnull(sum(with_crowd), 0), count(best), ifnull(sum(score > best - 1e-6), 0),
			count(DISTINCT game) FILTER (WHERE finished),
			count(DISTINCT game) FILTER (WHERE won)
		FROM (
			SELECT votes.game, votes.move = turns.move AS with_crowd,
				games.ended_at IS NOT NULL AS finished, games.winner = turns.team AS won,
				(SELECT max(value) FROM json_each(turns.scores)) AS best,
				(SELECT value FROM json_each(turns.scores) WHERE key = votes.move) AS score
			FROM players
			JOIN votes ON votes.player = players.id
			JOIN turns ON turns.game = votes.game AND turns.number = votes.turn
			JOIN games ON games.id = votes.game
			WHERE players.name = ? AND rules = ?
		)`, name, rules,
	).Scan(&stats.Votes, &stats.WithCrowd, &stats.ScoredVotes, &stats.BestVotes, &stats.Games, &stats.Wins)
	return stats, err
}

type Game struct {
	ID       int64           `json:"id"`
	EndedAt  int64           `json:"endedAt"`
	Winner   int             `json:"winner"`
	Turns    int             `json:"turns"`
	Votes    int             `json:"votes"`
	Players  int             `json:"players"`  // those who voted
	Position json.RawMessage `json:"position"` // the last one
}

// LastGames gives the newest first.
func (s *Store) LastGames(ctx context.Context, rules string, limit int) ([]Game, error) {
	games := []Game{}
	err := s.each(ctx, func(rows *sql.Rows) error {
		var game Game
		var position string
		if err := rows.Scan(&game.ID, &game.EndedAt, &game.Winner, &game.Turns, &game.Votes, &game.Players, &position); err != nil {
			return err
		}
		game.Position = json.RawMessage(position)
		games = append(games, game)
		return nil
	}, `
		SELECT id, games.ended_at, winner, number, games.votes, players, position
		FROM games JOIN turns ON game = id AND number = (SELECT max(number) FROM turns WHERE game = id)
		WHERE rules = ? AND games.votes > 0 ORDER BY id DESC LIMIT ?`, rules, limit)
	return games, err
}

type Replay struct {
	ID     int64           `json:"id"`
	Winner int             `json:"winner"`
	Start  json.RawMessage `json:"start"`
	Turns  []ReplayTurn    `json:"turns"`
}

type ReplayTurn struct {
	Team     int             `json:"team"`
	Move     string          `json:"move"`
	By       core.ChosenBy   `json:"by"`
	Outcome  json.RawMessage `json:"outcome"`
	Position json.RawMessage `json:"position"`
	Scores   json.RawMessage `json:"scores"`
	Votes    json.RawMessage `json:"votes"` // by moves
}

var ErrNotFound = errors.New("there's no such finished game")

func (s *Store) Replay(ctx context.Context, rules string, id int64) (Replay, error) {
	replay := Replay{ID: id, Turns: []ReplayTurn{}}
	var start string
	err := s.db.QueryRowContext(ctx,
		"SELECT start, winner FROM games WHERE id = ? AND rules = ? AND ended_at IS NOT NULL", id, rules,
	).Scan(&start, &replay.Winner)
	if errors.Is(err, sql.ErrNoRows) {
		return replay, ErrNotFound
	} else if err != nil {
		return replay, err
	}
	replay.Start = json.RawMessage(start)

	err = s.each(ctx, func(rows *sql.Rows) error {
		var outcome, position, scores, tally string
		var turn ReplayTurn
		if err := rows.Scan(&turn.Team, &turn.Move, &turn.By, &outcome, &position, &scores, &tally); err != nil {
			return err
		}
		turn.Outcome, turn.Position = json.RawMessage(outcome), json.RawMessage(position)
		turn.Scores, turn.Votes = json.RawMessage(scores), json.RawMessage(tally)
		replay.Turns = append(replay.Turns, turn)
		return nil
	}, "SELECT team, move, chosen_by, outcome, position, ifnull(scores, 'null'), tally FROM turns WHERE game = ? ORDER BY number", id)
	return replay, err
}

func (s *Store) each(ctx context.Context, read func(*sql.Rows) error, query string, args ...any) error {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := read(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

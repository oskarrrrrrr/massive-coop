package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/oskarrrrrrr/massive-coop/core"
)

// Only what was played by votes counts in the statistics, without the turns of the bot and
// those when nobody voted.

type Stats struct {
	Games   int   `json:"games"` // the finished ones
	Wins    []int `json:"wins"`  // of every team
	Draws   int   `json:"draws"`
	Turns   int   `json:"turns"`
	Votes   int   `json:"votes"`
	Players int   `json:"players"`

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
	stats := Stats{Wins: make([]int, teams), Luck: []Luck{}}
	err := s.db.QueryRowContext(ctx, `
		SELECT count(*), ifnull(sum(votes), 0), count(scores), ifnull(sum(best_move), 0),
			ifnull(sum(votes) FILTER (WHERE scores IS NOT NULL), 0), ifnull(sum(best_votes), 0)
		FROM turns JOIN games ON games.id = game
		WHERE rules = ? AND chosen_by = 'votes'`, rules,
	).Scan(&stats.Turns, &stats.Votes, &stats.ScoredTurns, &stats.BestTurns, &stats.ScoredVotes, &stats.BestVotes)
	if err != nil {
		return stats, err
	}
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM players").Scan(&stats.Players); err != nil {
		return stats, err
	}

	err = s.each(ctx, func(rows *sql.Rows) error {
		var winner, count int
		if err := rows.Scan(&winner, &count); err != nil {
			return err
		}
		stats.Games += count
		if winner >= 0 && winner < teams {
			stats.Wins[winner] = count
		} else {
			stats.Draws = count
		}
		return nil
	}, "SELECT winner, count(*) FROM games WHERE "+playedByPeople+" GROUP BY winner", rules)
	if err != nil {
		return stats, err
	}

	err = s.each(ctx, func(rows *sql.Rows) error {
		var luck Luck
		if err := rows.Scan(&luck.Kind, &luck.Count, &luck.Expected); err != nil {
			return err
		}
		stats.Luck = append(stats.Luck, luck)
		return nil
	}, `
		SELECT odds.key, sum(outcome ->> 'kind' = odds.key), sum(odds.value) / 100.0
		FROM turns JOIN games ON games.id = game, json_each(outcome, '$.odds') AS odds
		WHERE rules = ? AND chosen_by = 'votes'
		GROUP BY odds.key`, rules)
	return stats, err
}

const playedByPeople = `rules = ? AND ended_at IS NOT NULL AND EXISTS (SELECT 1 FROM votes WHERE game = games.id)`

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
		SELECT id, ended_at, winner,
			(SELECT max(number) FROM turns WHERE game = games.id),
			(SELECT sum(votes) FROM turns WHERE game = games.id),
			(SELECT count(DISTINCT player) FROM votes WHERE game = games.id),
			(SELECT position FROM turns WHERE game = games.id ORDER BY number DESC LIMIT 1)
		FROM games WHERE `+playedByPeople+` ORDER BY id DESC LIMIT ?`, rules, limit)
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
	Votes    map[string]int  `json:"votes"`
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
		var outcome, position, scores string
		turn := ReplayTurn{Votes: map[string]int{}}
		if err := rows.Scan(&turn.Team, &turn.Move, &turn.By, &outcome, &position, &scores); err != nil {
			return err
		}
		turn.Outcome, turn.Position, turn.Scores = json.RawMessage(outcome), json.RawMessage(position), json.RawMessage(scores)
		replay.Turns = append(replay.Turns, turn)
		return nil
	}, "SELECT team, move, chosen_by, outcome, position, ifnull(scores, 'null') FROM turns WHERE game = ? ORDER BY number", id)
	if err != nil {
		return replay, err
	}

	err = s.each(ctx, func(rows *sql.Rows) error {
		var turn, count int
		var move string
		if err := rows.Scan(&turn, &move, &count); err != nil {
			return err
		}
		if turn >= 1 && turn <= len(replay.Turns) {
			replay.Turns[turn-1].Votes[move] = count
		}
		return nil
	}, "SELECT turn, move, count(*) FROM votes WHERE game = ? GROUP BY turn, move", id)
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

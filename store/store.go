// Package store keeps the history of games in SQLite.
package store

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"time"

	_ "modernc.org/sqlite"

	"github.com/oskarrrrrrr/massive-coop/core"
)

//go:embed schema.sql
var schema string

const schemaVersion = 1

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	options := url.Values{
		"_pragma": {"journal_mode(WAL)", "synchronous(NORMAL)", "busy_timeout(5000)", "foreign_keys(1)"},
		"_txlock": {"immediate"},
	}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?"+options.Encode())
	if err != nil {
		return nil, err
	}
	s := &Store{db}
	if err := s.prepare(); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

func (s *Store) prepare() error {
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch version {
	case 0:
		return s.inTransaction(func(tx *sql.Tx) error {
			_, err := tx.Exec(fmt.Sprintf("%s; PRAGMA user_version = %d", schema, schemaVersion))
			return err
		})
	case schemaVersion:
		return nil
	}
	return fmt.Errorf("the database has version %d, only %d is known", version, schemaVersion)
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) StartGame(rules string, start core.Position) (int64, error) {
	position, err := json.Marshal(start)
	if err != nil {
		return 0, err
	}
	result, err := s.db.Exec("INSERT INTO games (rules, start, started_at) VALUES (?, ?, ?)",
		rules, string(position), time.Now().UnixMilli())
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

func (s *Store) EndGame(id int64, winner int) error {
	_, err := s.db.Exec("UPDATE games SET ended_at = ?, winner = ? WHERE id = ?", time.Now().UnixMilli(), winner, id)
	return err
}

func (s *Store) SaveTurn(turn core.Turn) error {
	outcome, err := json.Marshal(turn.Outcome)
	if err != nil {
		return err
	}
	position, err := json.Marshal(turn.Position)
	if err != nil {
		return err
	}
	var scores any
	if turn.Scores != nil {
		data, err := json.Marshal(turn.Scores)
		if err != nil {
			return err
		}
		scores = string(data)
	}
	bestVotes := 0
	for _, vote := range turn.Votes {
		if isBest(turn.Scores, vote.Move) {
			bestVotes++
		}
	}
	now := time.Now().UnixMilli()

	return s.inTransaction(func(tx *sql.Tx) error {
		_, err := tx.Exec(`
			INSERT INTO turns (game, number, team, move, chosen_by, outcome, position, scores,
				online, votes, best_votes, best_move, ended_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			turn.Game, turn.Number, turn.Team, turn.Move, string(turn.By), string(outcome), string(position), scores,
			turn.Online, len(turn.Votes), bestVotes, isBest(turn.Scores, turn.Move), now)
		if err != nil {
			return err
		}
		return saveVotes(tx, turn, now)
	})
}

func saveVotes(tx *sql.Tx, turn core.Turn, now int64) error {
	if len(turn.Votes) == 0 {
		return nil
	}
	player, err := tx.Prepare("INSERT INTO players (name, created_at) VALUES (?, ?) ON CONFLICT DO NOTHING")
	if err != nil {
		return err
	}
	defer player.Close()
	saved, err := tx.Prepare(`
		INSERT INTO votes (game, turn, player, move, after)
		SELECT ?, ?, id, ?, ? FROM players WHERE name = ?`)
	if err != nil {
		return err
	}
	defer saved.Close()
	for _, vote := range turn.Votes {
		if _, err := player.Exec(vote.Player, now); err != nil {
			return err
		}
		if _, err := saved.Exec(turn.Game, turn.Number, vote.Move, vote.After.Milliseconds(), vote.Player); err != nil {
			return err
		}
	}
	return nil
}

// There can be more moves that are equally good, with small errors from the calculations.
func isBest(scores map[string]float64, move string) bool {
	score, ok := scores[move]
	for _, other := range scores {
		if other > score+1e-6 {
			return false
		}
	}
	return ok
}

func (s *Store) inTransaction(run func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() // nothing happens after a commit
	if err := run(tx); err != nil {
		return err
	}
	return tx.Commit()
}

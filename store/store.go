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

const schemaVersion = 2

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
	return s.inTransaction(func(tx *sql.Tx) error {
		var rules string
		var votes int
		err := tx.QueryRow(`
			UPDATE games SET ended_at = ?, winner = ?,
				votes = (SELECT ifnull(sum(votes), 0) FROM turns WHERE game = games.id),
				players = (SELECT count(DISTINCT player) FROM votes WHERE game = games.id)
			WHERE id = ? RETURNING rules, votes`, time.Now().UnixMilli(), winner, id,
		).Scan(&rules, &votes)
		if err != nil || votes == 0 {
			return err
		}
		return addToTotals(tx, rules, totals{"games": 1, fmt.Sprint(winsPrefix, winner): 1})
	})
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
	bestVotes, votes := 0, map[string]int{}
	for _, vote := range turn.Votes {
		votes[vote.Move]++
		if isBest(turn.Scores, vote.Move) {
			bestVotes++
		}
	}
	tally, err := json.Marshal(votes)
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()

	return s.inTransaction(func(tx *sql.Tx) error {
		_, err := tx.Exec(`
			INSERT INTO turns (game, number, team, move, chosen_by, outcome, position, scores,
				online, votes, tally, best_votes, best_move, ended_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			turn.Game, turn.Number, turn.Team, turn.Move, string(turn.By), string(outcome), string(position), scores,
			turn.Online, len(turn.Votes), string(tally), bestVotes, isBest(turn.Scores, turn.Move), now)
		if err != nil || len(turn.Votes) == 0 {
			return err
		}
		newPlayers, err := saveVotes(tx, turn, now)
		if err != nil {
			return err
		}
		added := totals{"turns": 1, "votes": float64(len(turn.Votes)), "players": float64(newPlayers)}
		if turn.Scores != nil {
			added["scored turns"] = 1
			added["scored votes"] = float64(len(turn.Votes))
			added["best votes"] = float64(bestVotes)
			if isBest(turn.Scores, turn.Move) {
				added["best turns"] = 1
			}
		}
		addLuck(added, outcome)
		var rules string
		if err := tx.QueryRow("SELECT rules FROM games WHERE id = ?", turn.Game).Scan(&rules); err != nil {
			return err
		}
		return addToTotals(tx, rules, added)
	})
}

func saveVotes(tx *sql.Tx, turn core.Turn, now int64) (newPlayers int64, err error) {
	player, err := tx.Prepare("INSERT INTO players (name, created_at) VALUES (?, ?) ON CONFLICT DO NOTHING")
	if err != nil {
		return 0, err
	}
	defer player.Close()
	saved, err := tx.Prepare(`
		INSERT INTO votes (game, turn, player, move, after)
		SELECT ?, ?, id, ?, ? FROM players WHERE name = ?`)
	if err != nil {
		return 0, err
	}
	defer saved.Close()
	for _, vote := range turn.Votes {
		result, err := player.Exec(vote.Player, now)
		if err != nil {
			return 0, err
		}
		added, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		newPlayers += added
		if _, err := saved.Exec(turn.Game, turn.Number, vote.Move, vote.After.Milliseconds(), vote.Player); err != nil {
			return 0, err
		}
	}
	return newPlayers, nil
}

type totals map[string]float64

// The rest of these names is the number of a team, or a kind of luck.
const (
	winsPrefix     = "wins "
	luckPrefix     = "luck "
	expectedPrefix = "expected luck "
)

// See Play in core.Position.
func addLuck(added totals, outcome []byte) {
	var luck struct {
		Kind string             `json:"kind"`
		Odds map[string]float64 `json:"odds"`
	}
	if json.Unmarshal(outcome, &luck) != nil {
		return // another game can have anything there
	}
	for kind, percent := range luck.Odds {
		added[expectedPrefix+kind] = percent / 100
		added[luckPrefix+kind] = 0
	}
	if len(luck.Odds) > 0 {
		added[luckPrefix+luck.Kind] = 1
	}
}

func addToTotals(tx *sql.Tx, rules string, added totals) error {
	for name, value := range added {
		_, err := tx.Exec(`
			INSERT INTO totals (rules, name, value) VALUES (?, ?, ?)
			ON CONFLICT DO UPDATE SET value = value + excluded.value`, rules, name, value)
		if err != nil {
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

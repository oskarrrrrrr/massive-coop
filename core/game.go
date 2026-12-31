// Package core runs a game played by crowds: it splits the players into teams, collects
// their votes and plays the most popular move. It knows nothing about the game itself,
// everything it needs is in Rules and Position.
package core

import (
	"math/rand/v2"
	"time"
)

// Rules describe one game.
type Rules interface {
	// Name is kept in the history, and web/static/games/<name>.js draws the game.
	Name() string
	// Teams are the names of the sides. Everywhere else a team is an index in this list.
	Teams() []string
	Start(rng *rand.Rand) Position
}

// Position is a moment of a game. It never changes, a move gives a new one. As JSON it's
// sent to the players and kept in the history.
type Position interface {
	// Team is the one that moves now.
	Team() int
	// Moves are all the legal ones, in any notation, for example "e2e4".
	Moves() []string
	// Play also gives what happened, as something that can be sent as JSON, nil if the
	// move says it all. When it's by chance, there should be "kind" with the name of what
	// happened, and "odds" with the chances of all kinds in percent, by their names. The
	// statistics are made of these.
	Play(move string, rng *rand.Rand) (next Position, outcome any)
	// Result gives Draw when nobody won.
	Result() (winner int, over bool)
}

const Draw = -1

// Advisor is a Position that knows how good the moves are. It's optional. The bot, which
// plays for a team without players, moves at random when it isn't there.
type Advisor interface {
	// Scores are for the team that moves, from 0 for a lost game to 1 for a won one. It
	// has to be fast, let's say below 50 ms, because everybody waits for it in every turn.
	Scores() map[string]float64
}

// Recorder keeps the history.
type Recorder interface {
	StartGame(rules string, start Position) (id int64, err error)
	SaveTurn(turn Turn) error
	EndGame(id int64, winner int) error
}

type Turn struct {
	Game     int64
	Number   int // from 1
	Team     int
	Move     string
	By       ChosenBy
	Outcome  any
	Position Position           // after the move
	Scores   map[string]float64 // before the move, nil without an Advisor
	Online   int                // players in the team
	Votes    []Vote
}

type Vote struct {
	Player string
	Move   string
	After  time.Duration // from the start of the turn
}

type ChosenBy string

const (
	ByVotes  ChosenBy = "votes"
	ByBot    ChosenBy = "bot"    // the team had no players
	ByChance ChosenBy = "chance" // it had some, but nobody voted
)

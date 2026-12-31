// Package tictactoe is tic-tac-toe where every square has its own odds: the mark of the
// team that picks it can land there, but so can the mark of the other team, or none.
package tictactoe

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"

	"github.com/oskarrrrrrr/massive-coop/core"
)

type Rules struct{}

func (Rules) Name() string    { return "probabilistic-tic-tac-toe" }
func (Rules) Teams() []string { return []string{"X", "O"} }

// The better chances of one of the teams at the start are at most that much over a half.
const maxAdvantage = 0.05

func (Rules) Start(rng *rand.Rand) core.Position {
	for {
		var odds [9]Odds
		for i := range odds {
			odds[i] = randomOdds(rng)
		}
		advantage := solve(&odds, [9]mark{}).scores[0][0] - 0.5
		if -maxAdvantage <= advantage && advantage <= maxAdvantage {
			return Position{odds: &odds}
		}
	}
}

// Odds of a square in percent, always a multiple of 5, because it's a die with 20 sides
// that decides.
type Odds struct {
	Good int `json:"good"` // for the team that picks the square
	Meh  int `json:"meh"`  // nothing happens
	Bad  int `json:"bad"`
}

const side = 100 / 20

func randomOdds(rng *rand.Rand) Odds {
	meh := side * (1 + rng.IntN(6))           // 5 to 30
	good := 30 + side*rng.IntN((70-meh)/side) // the bad ones have at least 5
	return Odds{Good: good, Meh: meh, Bad: 100 - meh - good}
}

type mark uint8

const (
	empty mark = iota
	markX      // team 0
	markO      // team 1
)

func markOf(team int) mark { return mark(team + 1) }

type Position struct {
	odds  *[9]Odds // the same during the whole game
	cells [9]mark
	team  int
}

func (p Position) Team() int { return p.team }

// Moves are the numbers of the empty squares, row by row from 0.
func (p Position) Moves() []string {
	var moves []string
	for i, cell := range p.cells {
		if cell == empty {
			moves = append(moves, strconv.Itoa(i))
		}
	}
	return moves
}

type Outcome struct {
	Roll int    `json:"roll"` // from 1 to 20
	Kind string `json:"kind"` // good, meh or bad
	Odds Odds   `json:"odds"` // of the picked square
}

func (p Position) Play(move string, rng *rand.Rand) (core.Position, any) {
	i, err := strconv.Atoi(move)
	if err != nil || i < 0 || i >= len(p.cells) || p.cells[i] != empty {
		panic(fmt.Sprintf("not a legal move: %q", move))
	}
	outcome := p.odds[i].outcome(1 + rng.IntN(20))
	switch outcome.Kind {
	case "good":
		p.cells[i] = markOf(p.team)
	case "bad":
		p.cells[i] = markOf(1 - p.team)
	}
	p.team = 1 - p.team
	return p, outcome
}

func (o Odds) outcome(roll int) Outcome {
	switch {
	case roll*side <= o.Good:
		return Outcome{roll, "good", o}
	case roll*side <= o.Good+o.Meh:
		return Outcome{roll, "meh", o}
	}
	return Outcome{roll, "bad", o}
}

func (p Position) Result() (winner int, over bool) {
	if line := findLine(p.cells); line != nil {
		return int(p.cells[line[0]]) - 1, true
	}
	return core.Draw, !slices.Contains(p.cells[:], empty)
}

// Scores takes a few milliseconds at the start of a game, and then less and less.
func (p Position) Scores() map[string]float64 {
	scores := map[string]float64{}
	solution := solve(p.odds, p.cells)
	for digit, i := range solution.free {
		score := solution.move(p.odds[i], 0, digit, p.team).score(solution.scores[0][1-p.team])
		if p.team == 1 {
			score = 1 - score
		}
		scores[strconv.Itoa(i)] = score
	}
	return scores
}

func (p Position) MarshalJSON() ([]byte, error) {
	var cells [9]string
	for i, cell := range p.cells {
		cells[i] = [...]string{"", "X", "O"}[cell]
	}
	return json.Marshal(struct {
		Cells [9]string `json:"cells"`
		Odds  [9]Odds   `json:"odds"`
		Line  []int     `json:"line"` // the winning one, or null
	}{cells, *p.odds, findLine(p.cells)})
}

var lines = [][]int{
	{0, 1, 2}, {3, 4, 5}, {6, 7, 8},
	{0, 3, 6}, {1, 4, 7}, {2, 5, 8},
	{0, 4, 8}, {2, 4, 6},
}

func findLine(cells [9]mark) []int {
	for _, line := range lines {
		first := cells[line[0]]
		if first != empty && first == cells[line[1]] && first == cells[line[2]] {
			return line
		}
	}
	return nil
}

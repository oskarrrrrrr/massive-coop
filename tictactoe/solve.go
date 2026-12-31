package tictactoe

import "math"

// solution tells how a game that has come to some position ends on average when both teams
// play perfectly: 1 when X wins, 0 when O wins and a half for a draw.
type solution struct {
	free   []int        // the empty squares
	scores [][2]float64 // for all ways to fill them, and both teams that can be moving
}

// A way to fill the empty squares is a number with a digit from 0 to 2 for each of them.
var powersOf3 = [10]int{1, 3, 9, 27, 81, 243, 729, 2187, 6561, 19683}

func solve(odds *[9]Odds, cells [9]mark) solution {
	var s solution
	for i, cell := range cells {
		if cell == empty {
			s.free = append(s.free, i)
		}
	}
	s.scores = make([][2]float64, powersOf3[len(s.free)])
	// A new mark always gives a bigger number, so what comes later is known already.
	for number := len(s.scores) - 1; number >= 0; number-- {
		for digit, i := range s.free {
			cells[i] = mark(number / powersOf3[digit] % 3)
		}
		s.scores[number] = s.solveOne(odds, cells, number)
	}
	return s
}

func (s *solution) solveOne(odds *[9]Odds, cells [9]mark, number int) [2]float64 {
	if winner, over := (Position{cells: cells}).Result(); over {
		score := [...]float64{0.5, 1, 0}[winner+1]
		return [2]float64{score, score}
	}
	var moves [9][2]move // of both teams
	count := 0
	for digit, i := range s.free {
		if cells[i] == empty {
			moves[count] = [2]move{s.move(odds[i], number, digit, 0), s.move(odds[i], number, digit, 1)}
			count++
		}
	}
	// When nothing lands on the board, the other team moves on the same board. So each of
	// these two depends on the other. That happens in at most 30% of the cases, which
	// makes the error at least 3 times smaller with each step.
	x, o := 0.5, 0.5
	for {
		newX, newO := 0.0, 1.0
		for _, m := range moves[:count] {
			newX = max(newX, m[0].score(o))
			newO = min(newO, m[1].score(x))
		}
		change := max(math.Abs(newX-x), math.Abs(newO-o))
		x, o = newX, newO
		if change < 1e-12 {
			return [2]float64{x, o}
		}
	}
}

type move struct {
	landed float64 // the part of the score from both marks
	meh    float64 // the chance for none
}

func (m move) score(meh float64) float64 { return m.landed + m.meh*meh }

// Needs the scores of what comes later.
func (s *solution) move(odds Odds, number, digit, team int) move {
	other := 1 - team
	good := s.scores[number+int(markOf(team))*powersOf3[digit]][other]
	bad := s.scores[number+int(markOf(other))*powersOf3[digit]][other]
	return move{
		landed: (float64(odds.Good)*good + float64(odds.Bad)*bad) / 100,
		meh:    float64(odds.Meh) / 100,
	}
}

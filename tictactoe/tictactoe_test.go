package tictactoe

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/oskarrrrrrr/massive-coop/core"
)

func newRNG() *rand.Rand { return rand.New(rand.NewPCG(1, 2)) }

func position(t *testing.T, cells string, team int, odds Odds) Position {
	t.Helper()
	p := Position{odds: &[9]Odds{}, team: team}
	for i := range p.odds {
		p.odds[i] = odds
	}
	for i, c := range cells {
		p.cells[i] = map[rune]mark{'.': empty, 'X': markX, 'O': markO}[c]
	}
	return p
}

func TestOdds(t *testing.T) {
	rng := newRNG()
	for range 10_000 {
		o := randomOdds(rng)
		if o.Good+o.Meh+o.Bad != 100 || o.Good < 30 || o.Meh < 5 || o.Meh > 30 || o.Bad < 5 {
			t.Fatalf("wrong odds: %+v", o)
		}
		faces := map[string]int{}
		for roll := 1; roll <= 20; roll++ {
			faces[o.outcome(roll).Kind] += side
		}
		if faces["good"] != o.Good || faces["meh"] != o.Meh || faces["bad"] != o.Bad {
			t.Fatalf("the die gives %v for %+v", faces, o)
		}
	}
}

func TestPlay(t *testing.T) {
	for _, test := range []struct {
		odds Odds
		want mark
	}{
		{Odds{Good: 100}, markO},
		{Odds{Meh: 100}, empty},
		{Odds{Bad: 100}, markX},
	} {
		before := Position{odds: &[9]Odds{4: test.odds}, team: 1}
		after, _ := before.Play("4", newRNG())
		if got := after.(Position).cells[4]; got != test.want {
			t.Errorf("%+v: got %v, want %v", test.odds, got, test.want)
		}
		if after.Team() != 0 {
			t.Errorf("%+v: the turn didn't pass", test.odds)
		}
		if before.cells[4] != empty {
			t.Errorf("%+v: the old position has changed", test.odds)
		}
	}
}

func TestResult(t *testing.T) {
	for _, test := range []struct {
		cells  string
		winner int
		over   bool
	}{
		{".........", core.Draw, false},
		{"XX.OO....", core.Draw, false},
		{"XXX......", 0, true},
		{"..O.O.O..", 1, true},
		{"XOXXOOOXX", core.Draw, true},
		{"XXXOOXOXO", 0, true},
	} {
		winner, over := position(t, test.cells, 0, Odds{50, 20, 30}).Result()
		if winner != test.winner || over != test.over {
			t.Errorf("%v: got %v %v", test.cells, winner, over)
		}
	}
}

// One empty square and nothing to choose, so the score can be found by hand. X wins with
// its mark there, and it's a draw with the other one.
func TestScoresAtTheEnd(t *testing.T) {
	// x = 0.6*1 + 0.2*o + 0.2*0.5
	// o = 0.6*0.5 + 0.2*x + 0.2*1
	x := (0.7 + 0.2*0.5) / (1 - 0.04)
	o := 0.5 + 0.2*x

	const cells = ".XXXOOOOX"
	if got := position(t, cells, 0, Odds{60, 20, 20}).Scores()["0"]; math.Abs(got-x) > 1e-9 {
		t.Errorf("X: got %v, want %v", got, x)
	}
	if got := position(t, cells, 1, Odds{60, 20, 20}).Scores()["0"]; math.Abs(got-(1-o)) > 1e-9 {
		t.Errorf("O: got %v, want %v", got, 1-o)
	}
}

// Remembers what's the best in every position, because it's asked about the same ones a lot.
func perfectPlayer() func(Position) string {
	known := map[Position]string{}
	return func(p Position) string {
		if _, ok := known[p]; !ok {
			known[p] = best(p.Scores())
		}
		return known[p]
	}
}

func best(scores map[string]float64) (best string) {
	for move, score := range scores {
		if best == "" || score > scores[best] {
			best = move
		}
	}
	return best
}

// Plays many games and checks if they end as often as the scores say.
func TestScoresAreTrue(t *testing.T) {
	rng := newRNG()
	const games = 10_000
	perfect := perfectPlayer()
	play := func(start core.Position, moveOfO func(Position) string) (sum float64) {
		for range games {
			p := start
			for {
				winner, over := p.Result()
				if over {
					sum += [...]float64{0.5, 1, 0}[winner+1]
					break
				}
				choose := perfect
				if p.Team() == 1 {
					choose = moveOfO
				}
				p, _ = p.Play(choose(p.(Position)), rng)
			}
		}
		return sum / games
	}
	for range 3 {
		start := Rules{}.Start(rng)
		scores := start.(Position).Scores()
		want := scores[best(scores)]
		const tolerance = 0.025 // 5 standard deviations
		if got := play(start, perfect); math.Abs(got-want) > tolerance {
			t.Errorf("X gets %v, but the score is %v", got, want)
		}
		random := func(p Position) string { return p.Moves()[rng.IntN(len(p.Moves()))] }
		if got := play(start, random); got < want+tolerance {
			t.Errorf("X gets only %v against random moves, and %v against perfect ones", got, want)
		}
	}
}

func TestStartIsFair(t *testing.T) {
	rng := newRNG()
	for range 20 {
		p := Rules{}.Start(rng).(Position)
		if score := p.Scores()[best(p.Scores())]; math.Abs(score-0.5) > maxAdvantage {
			t.Errorf("X starts with %v", score)
		}
	}
}

func TestJSON(t *testing.T) {
	data, err := json.Marshal(position(t, "XXX.OO...", 1, Odds{50, 20, 30}))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Cells []string
		Odds  []Odds
		Line  []int
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Cells[0] != "X" || got.Cells[3] != "" || got.Cells[4] != "O" || got.Odds[8] != (Odds{50, 20, 30}) || len(got.Line) != 3 {
		t.Errorf("got %s", data)
	}
}

func BenchmarkStart(b *testing.B) {
	rng := newRNG()
	for b.Loop() {
		Rules{}.Start(rng)
	}
}

func BenchmarkSolve(b *testing.B) {
	odds := Rules{}.Start(newRNG()).(Position).odds
	for b.Loop() {
		solve(odds, [9]mark{})
	}
}

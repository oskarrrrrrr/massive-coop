package core

import (
	"context"
	crand "crypto/rand"
	"encoding/json"
	"log/slog"
	"maps"
	"math/rand/v2"
	"slices"
	"time"
)

type Config struct {
	Turn   time.Duration // for voting, 0 if there's no limit
	Hurry  time.Duration // what's left of it when there's nobody more to wait for
	Reveal time.Duration // for showing what the move did
	Over   time.Duration // between games
	Tally  time.Duration // how often the votes are sent
}

type phase string

const (
	waiting phase = "waiting" // nobody plays, the game is paused
	voting  phase = "voting"
	reveal  phase = "reveal"
	over    phase = "over"
)

// Room is one game with everybody who plays it, and then the next one, and so on.
//
// Only the goroutine of Run touches the fields, the others ask it with do.
type Room struct {
	rules    Rules
	config   Config
	recorder Recorder
	rng      *rand.Rand

	requests chan func()
	done     chan struct{}
	timer    *time.Timer
	length   time.Duration // of the whole phase
	deadline time.Time

	phase    phase
	game     int64
	position Position // nil before the first game
	turn     int
	attended bool      // somebody could vote in this turn
	started  time.Time // the turn
	moves    []string
	last     *lastTurn

	players map[string]*player // also those who left during this game
	online  []int              // in every team, without those who are away

	votes      []Vote
	tally      map[string]int
	tallyStale bool // it has changed since it was sent
}

type player struct {
	id      string
	team    int
	vote    string // in this turn
	missed  int    // turns without a vote, one after another
	clients map[*Client]bool
}

// Somebody can leave the page open and go away. Such players still see everything, but
// nobody waits for their votes, and the bot plays when there's nobody else.
const awayAfter = 2 // missed turns

func (p *player) isAway() bool   { return p.missed >= awayAfter }
func (p *player) isOnline() bool { return len(p.clients) > 0 && !p.isAway() }

// Client is one connection, a player can have many.
type Client struct {
	player   *player
	messages chan []byte
}

// Messages gets closed when the client is thrown out or leaves.
func (c *Client) Messages() <-chan []byte { return c.messages }

// A client that has so many messages waiting is too slow to play.
const maxWaiting = 32

func NewRoom(rules Rules, config Config, recorder Recorder) *Room {
	var seed [32]byte
	crand.Read(seed[:])
	return &Room{
		rules:    rules,
		config:   config,
		recorder: recorder,
		rng:      rand.New(rand.NewChaCha8(seed)),
		requests: make(chan func()),
		done:     make(chan struct{}),
		phase:    waiting,
		players:  map[string]*player{},
		online:   make([]int, len(rules.Teams())),
	}
}

func (r *Room) Run(ctx context.Context) {
	defer close(r.done)
	r.timer = time.NewTimer(time.Hour)
	r.timer.Stop()
	ticker := time.NewTicker(r.config.Tally)
	defer ticker.Stop()
	for {
		select {
		case request := <-r.requests:
			request()
		case <-r.timer.C:
			r.nextPhase()
		case <-ticker.C:
			r.sendTally()
		case <-ctx.Done():
			for _, p := range r.players {
				for c := range p.clients {
					r.remove(c)
				}
			}
			return
		}
	}
}

// Join gives nil when the room is closed.
func (r *Room) Join(player string) (c *Client) {
	r.do(func() { c = r.join(player) })
	return c
}

func (r *Room) Leave(c *Client) {
	r.do(func() { r.remove(c) })
}

// Vote ignores votes that aren't allowed, for example those that came too late. But any
// of them is a sign that the player isn't away.
func (r *Room) Vote(c *Client, turn int, move string) {
	r.do(func() { r.vote(c, turn, move) })
}

func (r *Room) do(request func()) {
	finished := make(chan struct{})
	select {
	case r.requests <- func() { request(); close(finished) }:
		<-finished
	case <-r.done:
	}
}

/* the course of a game */

func (r *Room) nextPhase() {
	switch r.phase {
	case voting:
		r.endTurn()
	case reveal:
		if _, isOver := r.position.Result(); isOver {
			r.phase = over
			r.setTimer(r.config.Over)
			r.broadcast(r.stateMessage())
		} else {
			r.startTurn()
		}
	case over:
		r.startGame()
	}
}

func (r *Room) pause() {
	r.phase = waiting
	r.moves = nil
	r.broadcast(r.stateMessage()) // for those who are away
}

func (r *Room) goOn() {
	if r.position == nil {
		r.startGame()
	} else if _, isOver := r.position.Result(); isOver {
		r.startGame()
	} else {
		r.startTurn()
	}
}

func (r *Room) startGame() {
	if r.nobodyOnline() {
		r.pause()
		return
	}
	r.position = r.rules.Start(r.rng)
	r.turn = 0
	r.last = nil
	var err error
	if r.game, err = r.recorder.StartGame(r.rules.Name(), r.position); err != nil {
		slog.Error("Failed to record a new game.", "error", err)
	}
	r.drawTeams()
	r.startTurn()
}

// Everybody gets a new team for a new game.
func (r *Room) drawTeams() {
	maps.DeleteFunc(r.players, func(_ string, p *player) bool { return len(p.clients) == 0 })
	players := slices.Collect(maps.Values(r.players))
	r.rng.Shuffle(len(players), func(i, j int) { players[i], players[j] = players[j], players[i] })
	clear(r.online)
	next := r.rng.IntN(len(r.online))          // it can get one player more
	for _, away := range []bool{false, true} { // so the teams are equal without those too
		for _, p := range players {
			if p.isAway() != away {
				continue
			}
			p.team = next
			p.vote = ""
			next = (next + 1) % len(r.online)
			if p.isOnline() {
				r.online[p.team]++
			}
			r.sendYou(p)
		}
	}
}

func (r *Room) startTurn() {
	if r.nobodyOnline() {
		r.pause()
		return
	}
	r.phase = voting
	r.turn++
	r.moves = r.position.Moves()
	r.votes = nil
	r.tally = map[string]int{}
	r.tallyStale = true
	for _, p := range r.players {
		p.vote = ""
	}
	r.started = time.Now()
	r.attended = r.online[r.position.Team()] > 0
	if r.attended {
		r.setTimer(r.config.Turn)
	} else {
		r.setTimer(r.config.Hurry) // only the bot will play
	}
	r.broadcast(r.stateMessage())
}

func (r *Room) endTurn() {
	turn := Turn{
		Game:   r.game,
		Number: r.turn,
		Team:   r.position.Team(),
		Online: r.online[r.position.Team()],
		Votes:  r.votes,
	}
	if advisor, ok := r.position.(Advisor); ok {
		turn.Scores = advisor.Scores()
	}
	turn.Move, turn.By = r.chooseMove(turn)
	turn.Position, turn.Outcome = r.position.Play(turn.Move, r.rng)
	r.countMissed(turn.Team)

	r.position = turn.Position
	r.last = &lastTurn{Team: turn.Team, Move: turn.Move, By: turn.By, Outcome: turn.Outcome, Votes: r.tally}
	r.phase = reveal
	r.moves = nil
	r.setTimer(r.config.Reveal)
	r.broadcast(r.stateMessage())

	// after sending, because it can take a while with many votes
	if r.game == 0 {
		return // its start wasn't recorded
	}
	if err := r.recorder.SaveTurn(turn); err != nil {
		slog.Error("Failed to record a turn.", "game", r.game, "turn", r.turn, "error", err)
	}
	if winner, isOver := r.position.Result(); isOver {
		if err := r.recorder.EndGame(r.game, winner); err != nil {
			slog.Error("Failed to record the end of a game.", "game", r.game, "error", err)
		}
	}
}

func (r *Room) chooseMove(turn Turn) (string, ChosenBy) {
	if len(turn.Votes) > 0 {
		return pickBest(r.moves, r.tally, r.rng), ByVotes
	}
	if r.attended {
		// The bot is good, so neither not voting nor leaving can be a way to call it.
		return r.moves[r.rng.IntN(len(r.moves))], ByChance
	}
	return pickBest(r.moves, turn.Scores, r.rng), ByBot
}

// Equally good moves have equal chances.
func pickBest[N int | float64](moves []string, scores map[string]N, rng *rand.Rand) string {
	var best []string
	for _, move := range moves {
		if len(best) > 0 && scores[move] > scores[best[0]] {
			best = best[:0]
		}
		if len(best) == 0 || scores[move] == scores[best[0]] {
			best = append(best, move)
		}
	}
	return best[rng.IntN(len(best))]
}

// When the length is 0 the phase doesn't end by itself.
func (r *Room) setTimer(length time.Duration) {
	r.length = length
	r.setTimeLeft(length)
}

func (r *Room) setTimeLeft(left time.Duration) {
	r.deadline = time.Now().Add(left)
	r.timer.Reset(left)
	if r.length == 0 && left == 0 {
		r.timer.Stop()
	}
}

/* players */

func (r *Room) join(id string) *Client {
	p := r.players[id]
	if p == nil {
		p = &player{id: id, team: r.smallestTeam(), clients: map[*Client]bool{}}
		r.players[id] = p
	}
	wasOnline := p.isOnline()
	p.missed = 0
	c := &Client{player: p, messages: make(chan []byte, maxWaiting)}
	p.clients[c] = true

	// Before the news for everybody, so that the client knows its team.
	r.send(c, r.youMessage(p))
	if p.isOnline() && !wasOnline {
		r.arrive(p)
	}
	r.send(c, r.stateMessage())
	r.send(c, r.tallyMessage(r.phase != voting || r.seesVotes(p)))
	return c
}

// arrive is for those who joined or aren't away anymore.
func (r *Room) arrive(p *player) {
	r.online[p.team]++
	r.tallyStale = true
	if r.phase == waiting {
		r.goOn()
	} else if r.phase == voting && p.team == r.position.Team() && !r.attended {
		// it was a turn of the bot, but not anymore
		r.attended = true
		r.setTimer(r.config.Turn)
		r.broadcast(r.stateMessage())
	}
}

func (r *Room) countMissed(team int) {
	for _, p := range r.players {
		if p.team != team || !p.isOnline() {
			continue
		}
		if p.vote != "" {
			p.missed = 0
		} else if p.missed++; p.isAway() {
			r.online[team]--
			r.tallyStale = true
			r.sendYou(p)
		}
	}
}

func (r *Room) remove(c *Client) {
	p := c.player
	if !p.clients[c] {
		return
	}
	wasOnline := p.isOnline()
	delete(p.clients, c)
	close(c.messages)
	// The turn doesn't get shorter when the rest of the team has voted, because it can be
	// somebody who only refreshes the page.
	if wasOnline && !p.isOnline() {
		r.online[p.team]--
		r.tallyStale = true
	}
}

func (r *Room) smallestTeam() int {
	var smallest []int
	for team, count := range r.online {
		if count == slices.Min(r.online) {
			smallest = append(smallest, team)
		}
	}
	return smallest[r.rng.IntN(len(smallest))]
}

func (r *Room) nobodyOnline() bool { return slices.Max(r.online) == 0 }

/* voting */

func (r *Room) vote(c *Client, turn int, move string) {
	p := c.player
	if p.isAway() && p.clients[c] {
		p.missed = 0
		r.sendYou(p)
		r.arrive(p)
	}
	if r.phase != voting || turn != r.turn || p.team != r.position.Team() || p.vote != "" || !slices.Contains(r.moves, move) {
		return
	}
	p.vote = move
	r.tally[move]++
	r.tallyStale = true
	r.votes = append(r.votes, Vote{Player: p.id, Move: move, After: time.Since(r.started)})
	r.sendYou(p)
	for c := range p.clients {
		r.send(c, r.tallyMessage(true))
	}

	if r.everybodyVoted() && (r.length == 0 || time.Until(r.deadline) > r.config.Hurry) {
		r.setTimeLeft(r.config.Hurry)
		r.broadcast(r.stateMessage())
	}
}

func (r *Room) everybodyVoted() bool {
	team := r.position.Team()
	if len(r.votes) < r.online[team] {
		return false
	}
	// somebody could vote and leave
	for _, p := range r.players {
		if p.team == team && p.vote == "" && p.isOnline() {
			return false
		}
	}
	return true
}

// The votes are a secret only for those who can still be influenced by them.
func (r *Room) seesVotes(p *player) bool {
	return p.team != r.position.Team() || p.vote != ""
}

/* messages */

type stateMessage struct {
	Type     string    `json:"type"`
	Rules    string    `json:"rules"`
	Teams    []string  `json:"teams"`
	Game     int64     `json:"game"`
	Turn     int       `json:"turn"`
	Phase    phase     `json:"phase"`
	MsTotal  int64     `json:"msTotal"` // the length of the phase, 0 if there's no limit
	MsLeft   int64     `json:"msLeft"`  // not a date, because clocks of the players can be wrong
	Team     int       `json:"team"`
	Position Position  `json:"position"`
	Moves    []string  `json:"moves"`
	Last     *lastTurn `json:"last"`   // null in the first turn
	Winner   *int      `json:"winner"` // only when it's over, -1 is a draw
}

type lastTurn struct {
	Team    int            `json:"team"`
	Move    string         `json:"move"`
	By      ChosenBy       `json:"by"`
	Outcome any            `json:"outcome"`
	Votes   map[string]int `json:"votes"`
}

func (r *Room) stateMessage() []byte {
	message := stateMessage{
		Type:     "state",
		Rules:    r.rules.Name(),
		Teams:    r.rules.Teams(),
		Game:     r.game,
		Turn:     r.turn,
		Phase:    r.phase,
		MsTotal:  r.length.Milliseconds(),
		MsLeft:   max(0, time.Until(r.deadline).Milliseconds()),
		Team:     r.position.Team(),
		Position: r.position,
		Moves:    r.moves,
		Last:     r.last,
	}
	if r.phase == over {
		winner, _ := r.position.Result()
		message.Winner = &winner
	}
	return encode(message)
}

func (r *Room) youMessage(p *player) []byte {
	return encode(struct {
		Type string `json:"type"`
		Team int    `json:"team"`
		Turn int    `json:"turn"` // 0 when the state of a new game comes next
		Vote string `json:"vote"` // in this turn, "" before voting
		Away bool   `json:"away"`
	}{"you", p.team, r.turn, p.vote, p.isAway()})
}

func (r *Room) tallyMessage(withVotes bool) []byte {
	message := struct {
		Type   string         `json:"type"`
		Turn   int            `json:"turn"`
		Online []int          `json:"online"`
		Voted  int            `json:"voted"`
		Votes  map[string]int `json:"votes"` // null when they are a secret
	}{Type: "tally", Turn: r.turn, Online: r.online, Voted: len(r.votes)}
	if withVotes {
		message.Votes = r.tally
	}
	return encode(message)
}

func (r *Room) sendYou(p *player) {
	message := r.youMessage(p)
	for c := range p.clients {
		r.send(c, message)
	}
}

func (r *Room) sendTally() {
	if !r.tallyStale || r.phase == waiting {
		return
	}
	r.tallyStale = false
	public, secret := r.tallyMessage(true), r.tallyMessage(false)
	for _, p := range r.players {
		message := secret
		if r.phase != voting || r.seesVotes(p) {
			message = public
		}
		for c := range p.clients {
			r.send(c, message)
		}
	}
}

func (r *Room) broadcast(message []byte) {
	for _, p := range r.players {
		for c := range p.clients {
			r.send(c, message)
		}
	}
}

// Never waits, one slow client would stop the game for everybody.
func (r *Room) send(c *Client, message []byte) {
	select {
	case c.messages <- message:
	default:
		r.remove(c)
	}
}

func encode(message any) []byte {
	data, err := json.Marshal(message)
	if err != nil {
		panic(err) // a mistake in the rules of the game
	}
	return data
}

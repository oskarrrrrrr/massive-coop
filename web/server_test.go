package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/oskarrrrrrr/massive-coop/core"
	"github.com/oskarrrrrrr/massive-coop/store"
	"github.com/oskarrrrrrr/massive-coop/tictactoe"
)

func start(t *testing.T, change func(*Config)) string {
	t.Helper()
	config := Config{
		Rules: tictactoe.Rules{},
		Crowd: core.Config{
			Turn: 100 * time.Millisecond, Hurry: 10 * time.Millisecond, Reveal: 10 * time.Millisecond,
			Over: 10 * time.Millisecond, Tally: 10 * time.Millisecond,
		},
		MaxPerIP: 50,
	}
	config.Solo = config.Crowd
	config.Solo.Turn = 0
	if change != nil {
		change(&config)
	}
	history, err := store.Open(filepath.Join(t.TempDir(), "games.db"))
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(config, history)
	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		server.Run(ctx)
		close(stopped)
	}()
	listener := httptest.NewServer(server)
	t.Cleanup(func() {
		stop()
		<-stopped
		listener.Close()
		history.Close()
	})
	return listener.URL
}

type message struct {
	Type   string
	Phase  string
	Game   int64
	Turn   int
	Team   int
	Moves  []string
	Vote   string
	Winner *int
}

type connection struct {
	*websocket.Conn
	t      *testing.T
	cookie string
	team   int
}

func dial(t *testing.T, url, path string, header http.Header) (*connection, *http.Response) {
	t.Helper()
	conn, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(url, "http")+path, header)
	if err != nil {
		return nil, response
	}
	t.Cleanup(func() { conn.Close() })
	c := &connection{Conn: conn, t: t}
	if cookies := response.Cookies(); len(cookies) > 0 {
		c.cookie = cookies[0].Name + "=" + cookies[0].Value
	}
	return c, response
}

func (c *connection) read() (m message) {
	c.t.Helper()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := c.ReadJSON(&m); err != nil {
		c.t.Fatal(err)
	}
	if m.Type == "you" {
		c.team = m.Team
	}
	return m
}

// Votes for the first move until the game is over.
func (c *connection) playGame() message {
	c.t.Helper()
	for {
		m := c.read()
		if m.Type != "state" {
			continue
		}
		if m.Phase == "over" {
			return m
		}
		if m.Phase == "voting" && m.Team == c.team {
			c.WriteJSON(map[string]any{"turn": m.Turn, "move": m.Moves[0]})
		}
	}
}

func get(t *testing.T, url, cookie string, value any) int {
	t.Helper()
	request, _ := http.NewRequest("GET", url, nil)
	request.Header.Set("Cookie", cookie)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(response.Body)
	if value != nil {
		if err := json.Unmarshal(data, value); err != nil {
			t.Fatalf("%v: %s", err, data)
		}
	}
	return response.StatusCode
}

func TestWholeGameIsInTheHistory(t *testing.T) {
	url := start(t, nil)
	c, _ := dial(t, url, "/ws/crowd", nil)
	over := c.playGame()

	var stats struct {
		store.Stats
		Teams []string
	}
	get(t, url+"/api/stats", "", &stats)
	if stats.Games != 1 || stats.Players != 1 || stats.Votes == 0 || stats.ScoredTurns == 0 || len(stats.Luck) != 3 || len(stats.Teams) != 2 {
		t.Errorf("wrong statistics: %+v", stats)
	}
	var games struct{ Games []store.Game }
	get(t, url+"/api/games", "", &games)
	if len(games.Games) != 1 || games.Games[0].Winner != *over.Winner || games.Games[0].Turns != over.Turn {
		t.Errorf("wrong games: %+v", games)
	}
	var replay store.Replay
	get(t, url+"/api/games/1", "", &replay)
	if len(replay.Turns) != over.Turn || replay.Winner != *over.Winner {
		t.Errorf("wrong replay: %+v", replay)
	}
	var me store.PlayerStats
	get(t, url+"/api/me", c.cookie, &me)
	if me.Games != 1 || me.Votes != stats.Votes || me.WithCrowd != me.Votes || (me.Wins == 1) != (*over.Winner == c.team) {
		t.Errorf("wrong statistics of the player: %+v", me)
	}
	get(t, url+"/api/me", "", &me)
	if me.Games != 0 {
		t.Errorf("wrong statistics of nobody: %+v", me)
	}
	for _, path := range []string{"/api/games/999", "/api/games/x", "/nothing"} {
		if status := get(t, url+path, "", nil); status != 404 {
			t.Errorf("%v: %v", path, status)
		}
	}
}

func TestCookieComesWithThePage(t *testing.T) {
	url := start(t, nil)
	response, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if cookies := response.Cookies(); len(cookies) != 1 || !cookies[0].HttpOnly {
		t.Fatalf("got %v", cookies)
	}
	c, _ := dial(t, url, "/ws/crowd", http.Header{"Cookie": {response.Cookies()[0].String()}})
	if c.cookie != "" {
		t.Error("the player got another one")
	}
}

func TestSoloGame(t *testing.T) {
	url := start(t, nil)
	c, _ := dial(t, url, "/ws/solo", nil)
	c.playGame()
	var m message
	for m.Type != "state" || m.Phase != "voting" || m.Team != c.team {
		m = c.read()
	}
	c.Close()
	// the same game waits, and other players don't see it
	again, _ := dial(t, url, "/ws/solo", http.Header{"Cookie": {c.cookie}})
	if you, state := again.read(), again.read(); you.Team != c.team || state.Turn != m.Turn || state.Phase != "voting" {
		t.Errorf("it's another game: %+v %+v, not %+v", you, state, m)
	}
	other, _ := dial(t, url, "/ws/solo", nil)
	for m = (message{}); m.Type != "state"; {
		m = other.read()
	}
	if m.Turn != 1 {
		t.Error("another player got the same game")
	}
	var stats store.Stats
	get(t, url+"/api/stats", "", &stats)
	if stats.Turns != 0 {
		t.Error("a solo game is in the history")
	}
}

func TestPlayerKeepsTheVote(t *testing.T) {
	url := start(t, func(config *Config) { config.Crowd.Hurry = 5 * time.Second })
	c, _ := dial(t, url, "/ws/crowd", nil)
	other, _ := dial(t, url, "/ws/crowd", nil) // so there's somebody in both teams
	var m message
	for m.Type != "state" {
		m = c.read()
	}
	other.read()
	if m.Team != c.team {
		c = other
	}
	c.WriteJSON(map[string]any{"turn": m.Turn, "move": "4"})
	for m = (message{}); m.Type != "you"; {
		m = c.read()
	}
	cookie := c.cookie
	c.Close()
	again, _ := dial(t, url, "/ws/crowd", http.Header{"Cookie": {cookie}})
	if again.cookie != "" {
		t.Error("the player got a new cookie")
	}
	if you := again.read(); you.Vote != "4" || you.Team != c.team {
		t.Errorf("the vote is forgotten: %+v", you)
	}
}

func TestStrangeMessages(t *testing.T) {
	url := start(t, nil)
	for _, text := range []string{"", "x", "[]", `{"turn":"1"}`, strings.Repeat(" ", 1000)} {
		c, _ := dial(t, url, "/ws/crowd", nil)
		c.WriteMessage(websocket.TextMessage, []byte(text))
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				if !websocket.IsUnexpectedCloseError(err) && !strings.Contains(err.Error(), "reset") {
					t.Errorf("%q: %v", text, err)
				}
				break
			}
		}
	}
	// it still works
	c, _ := dial(t, url, "/ws/crowd", http.Header{"Cookie": {"player=<script>"}})
	if c.cookie == "" {
		t.Error("a wrong cookie wasn't replaced")
	}
	c.playGame()
}

func TestOtherPagesCannotConnect(t *testing.T) {
	url := start(t, nil)
	if c, response := dial(t, url, "/ws/crowd", http.Header{"Origin": {"https://example.com"}}); c != nil || response.StatusCode != 403 {
		t.Error("another page could connect")
	}
	if c, _ := dial(t, url, "/ws/crowd", http.Header{"Origin": {url}}); c == nil {
		t.Error("its own page couldn't connect")
	}
}

func TestTooManyConnections(t *testing.T) {
	url := start(t, func(config *Config) { config.MaxPerIP = 3 })
	from := func(ip string) http.Header { return http.Header{"X-Forwarded-For": {"9.9.9.9, " + ip}} }
	for range 3 {
		if c, _ := dial(t, url, "/ws/crowd", from("1.1.1.1")); c == nil {
			t.Fatal("refused too early")
		}
	}
	refused, _ := dial(t, url, "/ws/solo", from("1.1.1.1"))
	if _, _, err := refused.ReadMessage(); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
		t.Errorf("there's no limit: %v", err)
	}
	if c, _ := dial(t, url, "/ws/crowd", from("1.1.1.2")); c == nil {
		t.Error("another address was refused")
	}
}

func TestLimits(t *testing.T) {
	l := newLimits(2)
	ip := netip.MustParseAddr("1.1.1.1")
	for range 2 {
		if !l.enter(ip) {
			t.Fatal("refused too early")
		}
		l.leave(ip)
	}
	if l.enter(ip) {
		t.Error("connecting again and again is allowed")
	}
	l.visits[ip].updated = time.Now().Add(-time.Hour)
	if !l.enter(ip) {
		t.Error("it's refused after an hour")
	}
	l.leave(ip)
	l.visits[ip].updated = time.Now().Add(-time.Hour)
	l.cleaned = time.Now().Add(-time.Hour)
	l.enter(netip.MustParseAddr("1.1.1.2"))
	if len(l.visits) != 1 {
		t.Errorf("%v addresses are remembered", len(l.visits))
	}
}

func TestFindIP(t *testing.T) {
	for _, test := range []struct{ remote, forwarded, want string }{
		{"1.2.3.4:5", "", "1.2.3.4"},
		{"1.2.3.4:5", "6.6.6.6", "1.2.3.4"}, // made up by the player
		{"127.0.0.1:5", "6.6.6.6, 1.2.3.4", "1.2.3.4"},
		{"127.0.0.1:5", "", "127.0.0.1"},
		{"[::1]:5", "2001:db8:1:234:3:4:5:6", "2001:db8:1:200::"},
		{"[::ffff:10.0.0.1]:5", "::ffff:1.2.3.4", "1.2.3.4"},
		{"127.0.0.1:5", "nonsense", "127.0.0.1"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = test.remote
		r.Header.Set("X-Forwarded-For", test.forwarded)
		if got := findIP(r); got.String() != test.want {
			t.Errorf("%+v: got %v", test, got)
		}
	}
}

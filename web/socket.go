package web

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/gorilla/websocket"

	"github.com/oskarrrrrrr/massive-coop/core"
)

const (
	pingTime     = 10 * time.Second // the page waits a bit more than 2 of them, see play.js
	readTimeout  = 35 * time.Second // there has to be an answer to some of the pings
	writeTimeout = 10 * time.Second
	maxMessage   = 256 // bytes, from a player

	// Nobody clicks that fast.
	timeBetweenMessages = 50 * time.Millisecond
)

// Connections from other pages are refused by default.
var upgrader = websocket.Upgrader{
	HandshakeTimeout: 10 * time.Second,
	ReadBufferSize:   512,
	WriteBufferSize:  1024,
}

func (s *Server) serveCrowd(w http.ResponseWriter, r *http.Request) {
	s.connect(w, r, func(conn *websocket.Conn, player string) { talk(conn, s.crowd, player) })
}

func (s *Server) serveSolo(w http.ResponseWriter, r *http.Request) {
	s.connect(w, r, func(conn *websocket.Conn, player string) {
		room, leave := s.solo.enter(player)
		if room == nil {
			return // the server is stopping
		}
		defer leave()
		talk(conn, room, player)
	})
}

func (s *Server) connect(w http.ResponseWriter, r *http.Request, serve func(conn *websocket.Conn, player string)) {
	ip := findIP(r)
	allowed := s.limits.enter(ip)
	if allowed {
		defer s.limits.leave(ip)
	}

	header := http.Header{}
	player, ok := findPlayer(r)
	if !ok {
		cookie := newPlayer(r)
		player = cookie.Value
		header.Set("Set-Cookie", cookie.String())
	}
	conn, err := upgrader.Upgrade(w, r, header)
	if err != nil {
		slog.Debug("Failed to open a websocket.", "error", err)
		return
	}
	defer conn.Close()
	if !allowed {
		// The page can't know why it's refused before the websocket is open.
		reason := websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "Too many players from your network")
		conn.WriteControl(websocket.CloseMessage, reason, time.Now().Add(writeTimeout))
		return
	}
	serve(conn, player)
}

// talk ends when the player leaves, or gets thrown out of the room.
func talk(conn *websocket.Conn, room *core.Room, player string) {
	client := room.Join(player)
	if client == nil {
		return // the server is stopping
	}
	defer room.Leave(client)
	go write(conn, client)

	conn.SetReadLimit(maxMessage)
	conn.SetReadDeadline(time.Now().Add(readTimeout))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(readTimeout))
	})
	for {
		var vote struct {
			Turn int    `json:"turn"`
			Move string `json:"move"`
		}
		if err := conn.ReadJSON(&vote); err != nil {
			return
		}
		room.Vote(client, vote.Turn, vote.Move)
		time.Sleep(timeBetweenMessages)
	}
}

// Ends the connection when it can't write, that also stops the reading.
func write(conn *websocket.Conn, client *core.Client) {
	defer conn.Close()
	ping := time.NewTicker(pingTime)
	defer ping.Stop()
	for {
		select {
		case message, ok := <-client.Messages():
			conn.SetWriteDeadline(time.Now().Add(writeTimeout))
			if !ok {
				conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseGoingAway, ""))
				return
			}
			if err := conn.WriteMessage(websocket.TextMessage, message); err != nil {
				return
			}
		case <-ping.C:
			conn.SetWriteDeadline(time.Now().Add(writeTimeout))
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
			// pings aren't visible for the page, and it has to know that the connection works
			if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"alive"}`)); err != nil {
				return
			}
		}
	}
}

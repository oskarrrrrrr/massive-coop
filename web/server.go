// Package web serves the page and connects the players with rooms.
package web

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/oskarrrrrrr/massive-coop/core"
	"github.com/oskarrrrrrr/massive-coop/store"
)

//go:embed static
var static embed.FS

type Config struct {
	Rules    core.Rules
	Crowd    core.Config // the game of everybody
	Solo     core.Config // games of one player with the bot
	MaxPerIP int         // connections, 0 if there's no limit
	Static   fs.FS       // nil for the files from the program itself
}

type Server struct {
	config Config
	store  *store.Store
	crowd  *core.Room
	solo   *soloRooms
	limits *limits
	mux    *http.ServeMux
}

func NewServer(config Config, store *store.Store) *Server {
	if config.Static == nil {
		config.Static, _ = fs.Sub(static, "static")
	}
	s := &Server{
		config: config,
		store:  store,
		crowd:  core.NewRoom(config.Rules, config.Crowd, store),
		solo:   newSoloRooms(config.Rules, config.Solo),
		limits: newLimits(config.MaxPerIP),
		mux:    http.NewServeMux(),
	}
	files := http.FileServerFS(config.Static)
	s.mux.Handle("GET /", files)
	s.mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := findPlayer(r); !ok {
			http.SetCookie(w, newPlayer(r))
		}
		files.ServeHTTP(w, r)
	})
	s.mux.HandleFunc("GET /ws/crowd", s.serveCrowd)
	s.mux.HandleFunc("GET /ws/solo", s.serveSolo)
	s.mux.HandleFunc("GET /api/stats", cached(s.stats))
	s.mux.HandleFunc("GET /api/games", cached(s.lastGames))
	s.mux.HandleFunc("GET /api/games/{id}", s.replay)
	s.mux.HandleFunc("GET /api/me", s.playerStats)
	return s
}

// Run plays until the context is done, and then lets everybody go.
func (s *Server) Run(ctx context.Context) {
	s.crowd.Run(ctx)
	s.solo.close()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	header.Set("Content-Security-Policy", "default-src 'self'; connect-src 'self' ws: wss:; frame-ancestors 'none'")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Cache-Control", "no-cache")
	s.mux.ServeHTTP(w, r)
}

/* who it is */

const cookieName = "player"

var cookieFormat = regexp.MustCompile(`^[A-Z2-7]{26}$`) // of rand.Text

func findPlayer(r *http.Request) (name string, ok bool) {
	cookie, err := r.Cookie(cookieName)
	if err != nil || !cookieFormat.MatchString(cookie.Value) {
		return "", false
	}
	return cookie.Value, true
}

func newPlayer(r *http.Request) *http.Cookie {
	return &http.Cookie{
		Name:     cookieName,
		Value:    rand.Text(),
		Path:     "/",
		MaxAge:   int((365 * 24 * time.Hour).Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	}
}

/* history */

type statsMessage struct {
	store.Stats
	Teams []string `json:"teams"`
}

func (s *Server) stats(ctx context.Context) (any, error) {
	teams := s.config.Rules.Teams()
	stats, err := s.store.Stats(ctx, s.config.Rules.Name(), len(teams))
	return statsMessage{stats, teams}, err
}

func (s *Server) lastGames(ctx context.Context) (any, error) {
	games, err := s.store.LastGames(ctx, s.config.Rules.Name(), 24)
	return struct {
		Rules string       `json:"rules"`
		Teams []string     `json:"teams"`
		Games []store.Game `json:"games"`
	}{s.config.Rules.Name(), s.config.Rules.Teams(), games}, err
}

func (s *Server) replay(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, store.ErrNotFound.Error(), http.StatusNotFound)
		return
	}
	replay, err := s.store.Replay(r.Context(), s.config.Rules.Name(), id)
	if err == nil {
		w.Header().Set("Cache-Control", "public, max-age=86400") // it never changes
	}
	sendJSON(w, replay, err)
}

func (s *Server) playerStats(w http.ResponseWriter, r *http.Request) {
	name, ok := findPlayer(r)
	if !ok {
		sendJSON(w, store.PlayerStats{}, nil)
		return
	}
	stats, err := s.store.PlayerStats(r.Context(), s.config.Rules.Name(), name)
	sendJSON(w, stats, err)
}

func sendJSON(w http.ResponseWriter, value any, err error) {
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	var data []byte
	if err == nil {
		data, err = json.Marshal(value)
	}
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			slog.Error("Failed to answer from the history.", "error", err)
		}
		http.Error(w, "it failed, sorry", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}

const cacheTime = 5 * time.Second

// Asks for the value at most once in a few seconds, no matter how many people want it.
func cached(get func(context.Context) (any, error)) http.HandlerFunc {
	var lock sync.Mutex
	var value any
	var err error
	var expires time.Time
	return func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		if time.Now().After(expires) {
			// not the context of the request, others can be waiting for the same
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			value, err = get(ctx)
			expires = time.Now().Add(cacheTime)
			cancel()
		}
		value, err := value, err
		lock.Unlock()
		sendJSON(w, value, err)
	}
}

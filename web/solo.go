package web

import (
	"context"
	"sync"
	"time"

	"github.com/oskarrrrrrr/massive-coop/core"
)

// A game waits that long for a player who left, for example by locking the phone.
const soloWaits = 15 * time.Minute

// soloRooms are games of one player with the bot. They aren't kept in the history.
type soloRooms struct {
	rules  core.Rules
	config core.Config

	lock   sync.Mutex
	closed bool
	rooms  map[string]*soloRoom // by the player
}

type soloRoom struct {
	*core.Room
	stop        context.CancelFunc
	connections int
	expires     *time.Timer // nil when somebody is there
}

func newSoloRooms(rules core.Rules, config core.Config) *soloRooms {
	return &soloRooms{rules: rules, config: config, rooms: map[string]*soloRoom{}}
}

// enter gives nil when the server is stopping.
func (s *soloRooms) enter(player string) (room *core.Room, leave func()) {
	s.lock.Lock()
	defer s.lock.Unlock()
	if s.closed {
		return nil, nil
	}
	solo := s.rooms[player]
	if solo == nil {
		ctx, stop := context.WithCancel(context.Background())
		solo = &soloRoom{Room: core.NewRoom(s.rules, s.config, noHistory{}), stop: stop}
		s.rooms[player] = solo
		go solo.Run(ctx)
	}
	solo.connections++
	if solo.expires != nil {
		solo.expires.Stop()
		solo.expires = nil
	}
	return solo.Room, func() { s.leave(player, solo) }
}

func (s *soloRooms) leave(player string, solo *soloRoom) {
	s.lock.Lock()
	defer s.lock.Unlock()
	solo.connections--
	if solo.connections > 0 || s.closed {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(soloWaits, func() {
		s.lock.Lock()
		defer s.lock.Unlock()
		if solo.expires == timer { // nobody came at the last moment
			solo.stop()
			delete(s.rooms, player)
		}
	})
	solo.expires = timer
}

func (s *soloRooms) close() {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.closed = true
	for _, solo := range s.rooms {
		solo.stop()
	}
}

type noHistory struct{}

func (noHistory) StartGame(string, core.Position) (int64, error) { return 0, nil }
func (noHistory) SaveTurn(core.Turn) error                       { return nil }
func (noHistory) EndGame(int64, int) error                       { return nil }

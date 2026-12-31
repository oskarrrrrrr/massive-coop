package web

import (
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// limits make it harder to vote many times with many connections from one address. They
// have to be big, because a whole school or a mobile network can have one address.
type limits struct {
	max int // open connections, and also new ones at once

	lock    sync.Mutex
	visits  map[netip.Addr]*visits
	cleaned time.Time
}

type visits struct {
	open int
	// New connections that are still allowed. Without this it would be enough to connect
	// again after every vote. It grows by one every second.
	allowed float64
	updated time.Time
}

func newLimits(max int) *limits {
	return &limits{max: max, visits: map[netip.Addr]*visits{}, cleaned: time.Now()}
}

func (l *limits) enter(ip netip.Addr) bool {
	if l.max == 0 {
		return true
	}
	l.lock.Lock()
	defer l.lock.Unlock()
	now := time.Now()
	l.clean(now)
	v := l.visits[ip]
	if v == nil {
		v = &visits{allowed: float64(l.max), updated: now}
		l.visits[ip] = v
	}
	v.update(now, l.max)
	if v.open >= l.max || v.allowed < 1 {
		return false
	}
	v.open++
	v.allowed--
	return true
}

func (l *limits) leave(ip netip.Addr) {
	if l.max == 0 {
		return
	}
	l.lock.Lock()
	defer l.lock.Unlock()
	l.visits[ip].open--
}

func (v *visits) update(now time.Time, max int) {
	v.allowed = min(float64(max), v.allowed+now.Sub(v.updated).Seconds())
	v.updated = now
}

// Forgets the addresses that would be allowed as much as new ones.
func (l *limits) clean(now time.Time) {
	if now.Sub(l.cleaned) < time.Minute {
		return
	}
	l.cleaned = now
	for ip, v := range l.visits {
		v.update(now, l.max)
		if v.open == 0 && v.allowed == float64(l.max) {
			delete(l.visits, ip)
		}
	}
}

func findIP(r *http.Request) netip.Addr {
	address, _ := netip.ParseAddrPort(r.RemoteAddr)
	ip := address.Addr().Unmap()
	if ip.IsLoopback() || ip.IsPrivate() {
		// It's from a proxy on this machine, for example Caddy, which adds the address of
		// the player at the end. The rest of the header can be made up.
		forwarded := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		if last, err := netip.ParseAddr(strings.TrimSpace(forwarded[len(forwarded)-1])); err == nil {
			ip = last.Unmap()
		}
	}
	if ip.Is6() {
		// one person usually has the whole /64
		prefix, _ := ip.WithZone("").Prefix(64)
		ip = prefix.Addr()
	}
	return ip
}

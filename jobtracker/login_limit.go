package main

import (
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
)

// Failed sign-ins are limited per address, and more loosely per account so
// guessing one account from many addresses is slowed too. Counts are kept in
// memory only; a restart clears them.
const (
	loginWindow          = 15 * time.Minute
	loginFailsPerAddress = 10
	loginFailsPerNetwork = 30 // IPv6 /48, which one person can hold.
	loginFailsPerAccount = 50
	loginMaxKeys         = 10000
	loginKnownFor        = 30 * 24 * time.Hour
	passwordCheckWait    = 10 * time.Second
)

type loginLimiter struct {
	mu    sync.Mutex
	tries map[string][]time.Time
	known map[[2]string]time.Time // Address and account of successful sign-ins.
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{tries: make(map[string][]time.Time), known: make(map[[2]string]time.Time)}
}

var loginLimit = newLoginLimiter()

// Password hashing is deliberately slow, so don't let requests use every core.
var passwordChecks = make(chan struct{}, 2)

// remember keeps strangers from locking an owner out: the account limit doesn't
// apply to an address that signed in to that account before.
func (l *loginLimiter) remember(address, account string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, at := range l.known {
		if now.Sub(at) >= loginKnownFor {
			delete(l.known, key)
		}
	}
	l.known[[2]string{address, account}] = now
}

// begin counts an attempt before the password is checked, so parallel requests
// can't pass the limit together. Call undo when the password was right.
func (l *loginLimiter) begin(address, account string, now time.Time) (undo func(), wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	keys := []string{"address:" + address}
	limits := []int{loginFailsPerAddress}
	if prefix, err := netip.ParsePrefix(address); err == nil {
		if network, err := prefix.Addr().Prefix(48); err == nil {
			keys, limits = append(keys, "network:"+network.String()), append(limits, loginFailsPerNetwork)
		}
	}
	if at, ok := l.known[[2]string{address, account}]; !ok || now.Sub(at) >= loginKnownFor {
		keys, limits = append(keys, "account:"+account), append(limits, loginFailsPerAccount)
	}
	for i, key := range keys {
		recent := l.recent(key, now)
		if len(recent) >= limits[i] {
			if left := recent[len(recent)-limits[i]].Add(loginWindow).Sub(now); left > wait {
				wait = left
			}
		}
	}
	if wait > 0 {
		return nil, wait
	}
	if len(l.tries)+len(keys) > loginMaxKeys {
		for key := range l.tries {
			l.recent(key, now)
		}
		// Still full: forget a few at random rather than refuse everyone.
		for key := range l.tries {
			if len(l.tries)+len(keys) <= loginMaxKeys {
				break
			}
			delete(l.tries, key)
		}
	}
	for _, key := range keys {
		l.tries[key] = append(l.tries[key], now)
	}
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		for _, key := range keys {
			for i, at := range l.tries[key] {
				if at.Equal(now) {
					l.tries[key] = append(l.tries[key][:i:i], l.tries[key][i+1:]...)
					break
				}
			}
			if len(l.tries[key]) == 0 {
				delete(l.tries, key)
			}
		}
	}, 0
}

// recent drops expired attempts. Call with the lock held.
func (l *loginLimiter) recent(key string, now time.Time) []time.Time {
	tries := l.tries[key]
	for len(tries) > 0 && now.Sub(tries[0]) >= loginWindow {
		tries = tries[1:]
	}
	if len(tries) == 0 {
		delete(l.tries, key)
	} else {
		l.tries[key] = tries
	}
	return tries
}

// clientAddress is the connecting address. X-Real-Ip is believed only with
// WEB_BEHIND_PROXY=true, because without a proxy any visitor can invent it.
func clientAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if os.Getenv("WEB_BEHIND_PROXY") == "true" {
		if forwarded := strings.TrimSpace(r.Header.Get("X-Real-Ip")); forwarded != "" {
			host = forwarded
		}
	}
	address, err := netip.ParseAddr(host)
	if err != nil {
		return "unknown"
	}
	address = address.Unmap().WithZone("")
	if address.Is6() { // One home or server usually controls a whole /64.
		if network, err := address.Prefix(64); err == nil {
			return network.String()
		}
	}
	return address.String()
}

// sentOverHTTPS also covers a proxy that handles HTTPS for the tracker. A
// visitor who fakes the header only affects their own cookie.
func sentOverHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

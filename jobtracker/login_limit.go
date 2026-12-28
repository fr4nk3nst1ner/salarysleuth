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
	loginFailsPerAccount = 50
	loginMaxKeys         = 10000
)

type loginLimiter struct {
	mu    sync.Mutex
	tries map[string][]time.Time
}

var loginLimit = &loginLimiter{tries: make(map[string][]time.Time)}

// Password hashing is deliberately slow, so don't let requests use every core.
var passwordChecks = make(chan struct{}, 2)

// begin counts an attempt before the password is checked, so parallel requests
// can't pass the limit together. Call undo when the password was right.
func (l *loginLimiter) begin(address, account string, now time.Time) (undo func(), wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	keys := []string{"address:" + address, "account:" + account}
	limits := []int{loginFailsPerAddress, loginFailsPerAccount}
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
	if len(l.tries) >= loginMaxKeys {
		for key := range l.tries {
			l.recent(key, now)
		}
		if len(l.tries) >= loginMaxKeys {
			return nil, time.Minute // Refuse rather than forget who is guessing.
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

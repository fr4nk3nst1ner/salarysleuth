package client

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/net/proxy"
)

const (
	rotateTries     = 4               // Addresses tried for one request that is refused.
	refusedRest     = 2 * time.Minute // Doubled each time an address is refused again.
	refusedRestMost = 16 * time.Minute
	unreachableRest = 10 * time.Minute
	brokenRest      = time.Minute // It connected, but the request failed.
	directDelay     = time.Second // The server's own address needs a slower pace.
)

var (
	errNoProxy = errors.New("no proxy address is available")
	// Together these leave a request time to go direct when addresses hang.
	rotateDialLimit = 3 * time.Second
	rotateDialTotal = 9 * time.Second
	// Replaced in tests.
	lookupIPv4 = func(ctx context.Context, host string) ([]net.IP, error) {
		return net.DefaultResolver.LookupIP(ctx, "ip4", host)
	}
)

// Rotates reports whether requests change address by themselves. An explicit
// proxy always wins.
func Rotates(proxyURL string) bool {
	return proxyURL == "" && os.Getenv("SOCKS_PROXY_HOST") != ""
}

// CreateRotatingHTTPClient returns a client that sends each request from another
// address of the proxy in the environment.
func CreateRotatingHTTPClient() (*http.Client, error) {
	direct, err := CreateHTTPClient("")
	if err != nil {
		return nil, err
	}
	rotating, err := newRotator(direct.Transport.(*http.Transport))
	if err != nil {
		return nil, err
	}
	return &http.Client{Transport: rotating, Timeout: timeout, CheckRedirect: sameSiteOnly}, nil
}

// rotator sends each request through the next address of a SOCKS5 proxy name
// that has many, and rests addresses that are refused or don't answer.
type rotator struct {
	host, port string
	auth       *proxy.Auth
	direct     http.RoundTripper
	proxied    *http.Transport

	mu       sync.Mutex
	addrs    []string
	next     int
	rested   map[string]time.Time
	refusals map[string]int  // In a row.
	down     map[string]bool // Resting because it didn't accept a connection.
	warned   bool
}

type usedAddress struct{ addr string }
type usedAddressKey struct{}

func newRotator(direct *http.Transport) (*rotator, error) {
	host, port, err := net.SplitHostPort(os.Getenv("SOCKS_PROXY_HOST"))
	if err != nil || host == "" || port == "" {
		return nil, errors.New("invalid SOCKS_PROXY_HOST: use host:port")
	}
	r := &rotator{host: host, port: port, direct: direct, rested: make(map[string]time.Time), refusals: make(map[string]int), down: make(map[string]bool)}
	if user := os.Getenv("SOCKS_PROXY_USERNAME"); user != "" {
		r.auth = &proxy.Auth{User: user, Password: os.Getenv("SOCKS_PROXY_PASSWORD")}
	}
	r.proxied = direct.Clone()
	r.proxied.Proxy = nil
	r.proxied.DisableKeepAlives = true // A kept connection would keep its address.
	r.proxied.DialContext = r.dial
	return r, nil
}

func (r *rotator) RoundTrip(req *http.Request) (*http.Response, error) {
	tries := 1
	if req.Method == http.MethodGet && req.Body == nil {
		tries = rotateTries
	}
	for {
		tries--
		used := &usedAddress{}
		resp, err := tracedRequest(req.WithContext(context.WithValue(req.Context(), usedAddressKey{}, used)), r.proxied, func() string { return used.addr })
		if errors.Is(err, errNoProxy) {
			return r.goDirect(req)
		}
		if err != nil {
			if used.addr == "" || req.Context().Err() != nil {
				return nil, err
			}
			if more := r.rest(used.addr, brokenRest); tries <= 0 || !more {
				return nil, err
			}
			continue
		}
		if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != 999 {
			r.accepted(used.addr)
			return resp, nil
		}
		if more := r.rest(used.addr, r.refused(used.addr)); tries <= 0 || !more {
			return resp, nil // Asking again from a refused address prolongs the refusal.
		}
		resp.Body.Close()
	}
}

func (r *rotator) accepted(addr string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.refusals, addr)
}

// refused counts a refusal and returns how long the address should rest.
func (r *rotator) refused(addr string) time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	long := min(refusedRest<<min(r.refusals[addr], 10), refusedRestMost)
	r.refusals[addr]++
	return long
}

// rest sets an address aside and reports whether another is ready.
func (r *rotator) rest(addr string, long time.Duration) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	r.rested[addr] = now.Add(long)
	for _, other := range r.addrs {
		if !r.rested[other].After(now) {
			return true
		}
	}
	return false
}

// goDirect keeps jobs coming while the proxy service is down.
func (r *rotator) goDirect(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	if !r.warned {
		r.warned = true
		fmt.Fprintln(os.Stderr, "Proxy rotation: no address accepted a connection, so requests use this computer's own address")
	}
	r.mu.Unlock()
	select {
	case <-time.After(directDelay):
	case <-req.Context().Done():
		return nil, req.Context().Err()
	}
	return Traced(r.direct).RoundTrip(req)
}

// dial connects through the next working address. It looks up the site itself,
// because some proxies can't.
func (r *rotator) dial(ctx context.Context, _, target string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		return nil, err
	}
	sites, err := lookupIPv4(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(sites) == 0 {
		return nil, fmt.Errorf("no IPv4 address for %s", host)
	}
	site := net.JoinHostPort(sites[0].String(), port)
	started := time.Now()
	for {
		if time.Since(started) >= rotateDialTotal {
			return nil, errNoProxy
		}
		addr := r.pick(ctx)
		if addr == "" {
			return nil, errNoProxy
		}
		dialer, err := proxy.SOCKS5("tcp", addr, r.auth, &net.Dialer{})
		if err != nil {
			return nil, err
		}
		limited, cancel := context.WithTimeout(ctx, rotateDialLimit)
		conn, err := dialer.(proxy.ContextDialer).DialContext(limited, "tcp", site)
		cancel()
		if err == nil {
			if used, ok := ctx.Value(usedAddressKey{}).(*usedAddress); ok {
				used.addr = addr
			}
			return conn, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if siteUnreachable(err) {
			return nil, err
		}
		r.mu.Lock()
		r.rested[addr], r.down[addr] = time.Now().Add(unreachableRest), true
		r.mu.Unlock()
	}
}

// siteUnreachable tells a proxy's answer that the site can't be reached from
// trouble with the proxy itself.
func siteUnreachable(err error) bool {
	var system syscall.Errno // From our own connection to the proxy.
	if errors.As(err, &system) {
		return false
	}
	for _, reply := range []string{"host unreachable", "network unreachable", "connection refused"} {
		if strings.HasSuffix(err.Error(), reply) {
			return true
		}
	}
	return false
}

// pick returns the next address in turn. When every one was refused lately it
// returns the one that has rested longest, and "" when none can be reached.
func (r *rotator) pick(ctx context.Context) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.addrs == nil {
		ips, err := lookupIPv4(ctx, r.host)
		if err != nil {
			return ""
		}
		for _, ip := range ips {
			r.addrs = append(r.addrs, net.JoinHostPort(ip.String(), r.port))
		}
		rand.Shuffle(len(r.addrs), func(i, j int) { r.addrs[i], r.addrs[j] = r.addrs[j], r.addrs[i] })
	}
	now, soonest := time.Now(), ""
	for range r.addrs {
		addr := r.addrs[r.next%len(r.addrs)]
		r.next++
		until := r.rested[addr]
		if !until.After(now) {
			r.down[addr] = false
			return addr
		}
		if !r.down[addr] && (soonest == "" || until.Before(r.rested[soonest])) {
			soonest = addr
		}
	}
	return soonest
}

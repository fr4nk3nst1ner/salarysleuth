package client

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeProxy is a SOCKS5 server that notes each login and connection.
type fakeProxy struct {
	reject bool // Refuses the login.
	hang   bool // Accepts a connection and never answers.
	cut    bool // Connects to the site, then drops the connection.
	mu     sync.Mutex
	used   int
	logins []string
}

func (p *fakeProxy) counts() (used, logins int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.used, len(p.logins)
}

func (p *fakeProxy) serve(listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		go p.handle(conn)
	}
}

func (p *fakeProxy) handle(conn net.Conn) {
	defer conn.Close()
	if p.hang {
		io.Copy(io.Discard, conn)
		return
	}
	read := func(n int) []byte { b := make([]byte, n); io.ReadFull(conn, b); return b }
	read(int(read(2)[1]))
	conn.Write([]byte{5, 2})
	user := read(int(read(2)[1]))
	password := read(int(read(1)[0]))
	p.mu.Lock()
	p.logins = append(p.logins, string(user)+":"+string(password))
	p.mu.Unlock()
	if p.reject {
		conn.Write([]byte{1, 1})
		return
	}
	conn.Write([]byte{1, 0})
	if head := read(4); head[3] != 1 { // Like the real one, it can't look up names.
		conn.Write([]byte{5, 4, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	ip := net.IP(read(4))
	site, err := net.Dial("tcp", net.JoinHostPort(ip.String(), strconv.Itoa(int(binary.BigEndian.Uint16(read(2))))))
	if err != nil {
		conn.Write([]byte{5, 4, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer site.Close()
	p.mu.Lock()
	p.used++
	p.mu.Unlock()
	conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	if p.cut {
		return
	}
	go io.Copy(site, conn)
	io.Copy(conn, site)
}

func rotationFixture(t *testing.T, proxies ...*fakeProxy) *http.Client {
	t.Helper()
	var addrs []string
	for _, p := range proxies {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { listener.Close() })
		go p.serve(listener)
		addrs = append(addrs, listener.Addr().String())
	}
	old := lookupIPv4
	t.Cleanup(func() { lookupIPv4 = old })
	lookupIPv4 = func(context.Context, string) ([]net.IP, error) { return []net.IP{net.IPv4(127, 0, 0, 1)}, nil }
	t.Setenv("SOCKS_PROXY_HOST", "proxies.test:1080")
	t.Setenv("SOCKS_PROXY_USERNAME", "someone")
	t.Setenv("SOCKS_PROXY_PASSWORD", "hidden-word")
	client, err := CreateRotatingHTTPClient()
	if err != nil {
		t.Fatal(err)
	}
	client.Transport.(*rotator).addrs = addrs
	return client
}

func get(t *testing.T, client *http.Client, url string) {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if body, _ := io.ReadAll(resp.Body); resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
}

func okSite(t *testing.T) string {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	t.Cleanup(site.Close)
	return site.URL
}

func TestEachRequestUsesTheNextAddress(t *testing.T) {
	a, b, rejecting := &fakeProxy{}, &fakeProxy{}, &fakeProxy{reject: true}
	client, url := rotationFixture(t, a, b, rejecting), okSite(t)
	for i := 0; i < 6; i++ {
		get(t, client, url)
	}
	usedA, _ := a.counts()
	usedB, _ := b.counts()
	_, rejected := rejecting.counts()
	if usedA != 3 || usedB != 3 || rejected != 1 || a.logins[0] != "someone:hidden-word" {
		t.Fatalf("a %d, b %d, tried the rejecting one %d times", usedA, usedB, rejected)
	}
}

func TestRefusedRequestMovesToAnotherAddress(t *testing.T) {
	var mu sync.Mutex
	requests := 0
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if requests++; requests == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		io.WriteString(w, "ok")
	}))
	defer site.Close()
	refused, other := &fakeProxy{}, &fakeProxy{}
	client := rotationFixture(t, refused, other)
	for i := 0; i < 3; i++ {
		get(t, client, site.URL)
	}
	usedRefused, _ := refused.counts()
	usedOther, _ := other.counts()
	if usedRefused != 1 || usedOther != 3 {
		t.Fatalf("refused address used %d times, the other %d", usedRefused, usedOther)
	}
}

func TestRefusedEverywhereReturnsTheRefusal(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(999) }))
	defer site.Close()
	for addresses, want := range map[int]int{1: 1, 2: 2, rotateTries + 2: rotateTries} {
		proxies := make([]*fakeProxy, addresses)
		for i := range proxies {
			proxies[i] = &fakeProxy{}
		}
		resp, err := rotationFixture(t, proxies...).Get(site.URL)
		if err != nil || resp.StatusCode != 999 {
			t.Fatalf("%v %v", resp, err)
		}
		resp.Body.Close()
		total := 0
		for _, p := range proxies {
			used, _ := p.counts()
			total += used
		}
		if total != want {
			t.Errorf("%d addresses: tried %d times, want %d", addresses, total, want)
		}
	}
}

func TestBrokenConnectionMovesToAnotherAddress(t *testing.T) {
	broken, good := &fakeProxy{cut: true}, &fakeProxy{}
	client, url := rotationFixture(t, broken, good), okSite(t)
	for i := 0; i < 3; i++ {
		get(t, client, url)
	}
	if used, _ := broken.counts(); used != 1 {
		t.Fatalf("broken address used %d times", used)
	}
}

func TestHangingProxiesLeaveTimeToGoDirect(t *testing.T) {
	limit, total := rotateDialLimit, rotateDialTotal
	t.Cleanup(func() { rotateDialLimit, rotateDialTotal = limit, total })
	rotateDialLimit, rotateDialTotal = 50*time.Millisecond, 120*time.Millisecond
	var proxies []*fakeProxy
	for i := 0; i < 40; i++ {
		proxies = append(proxies, &fakeProxy{hang: true})
	}
	client, url := rotationFixture(t, proxies...), okSite(t)
	client.Timeout = directDelay + time.Second // All 40 would take two seconds.
	get(t, client, url)
}

func TestRequestsGoDirectWhenNoProxyWorks(t *testing.T) {
	get(t, rotationFixture(t, &fakeProxy{reject: true}), okSite(t))
}

func TestUnreachableSiteKeepsProxies(t *testing.T) {
	client := rotationFixture(t, &fakeProxy{})
	_, err := client.Get("http://127.0.0.1:1/")
	if err == nil || strings.Contains(err.Error(), "hidden-word") {
		t.Fatalf("%v", err)
	}
	if len(client.Transport.(*rotator).rested) != 0 {
		t.Fatal("a site that is down rested the proxy")
	}
}

func TestExplicitProxyWins(t *testing.T) {
	t.Setenv("SOCKS_PROXY_HOST", "proxies.test:1080")
	if Rotates("http://127.0.0.1:8080") || !Rotates("") {
		t.Fatal("rotation ignores an explicit proxy")
	}
	t.Setenv("SOCKS_PROXY_HOST", "no-port")
	if _, err := CreateRotatingHTTPClient(); err == nil {
		t.Fatal("a bad setting was accepted")
	}
}

func TestRefusedAddressRestsLongerEachTime(t *testing.T) {
	r := &rotator{refusals: make(map[string]int)}
	var got []time.Duration
	for range 5 {
		got = append(got, r.refused("a")/time.Minute)
	}
	r.accepted("a")
	got = append(got, r.refused("a")/time.Minute, r.refused("b")/time.Minute)
	if want := []time.Duration{2, 4, 8, 16, 16, 2, 2}; !slices.Equal(got, want) {
		t.Fatal(got)
	}
	for range 100 {
		if long := r.refused("a"); long <= 0 || long > refusedRestMost {
			t.Fatal(long)
		}
	}
}

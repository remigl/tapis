package server

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/remigl/tapis/internal/input"
	"io"
	"log"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestAvailability(t *testing.T) {
	var v status
	v.Version = "1.106.6-test"
	v.Self.DNSName = "pc.example.ts.net."
	v.Self.ID = "node-pc"
	v.Self.Online = true
	v.CertDomains = []string{"pc.example.ts.net"}
	v.TailscaleIPs = []netip.Addr{netip.MustParseAddr("fd7a:115c:a1e0::5")}
	for _, state := range []string{"", "Starting", "Stopped", "NeedsLogin", "NeedsMachineAuth", "Running"} {
		v.BackendState = state
		if (v.domain() != "") != (state == "Running") {
			t.Fatal(state)
		}
	}
	for _, change := range []func(*status){
		func(s *status) { s.Self.Online = false },
		func(s *status) { s.Self.Expired = true },
		func(s *status) { s.CertDomains = nil },
		func(s *status) { s.Version = "1.90.0" },
		func(s *status) { s.TailscaleIPs = []netip.Addr{netip.MustParseAddr("192.168.1.1")} },
		func(s *status) { s.Self.ID = "" },
	} {
		bad := v
		change(&bad)
		if bad.domain() != "" {
			t.Fatal("unsafe status")
		}
	}
}

func TestServeConfiguration(t *testing.T) {
	var c serveConfig
	if e := json.Unmarshal([]byte(`{"Foreground":{"test":{"TCP":{"47800":{"TerminateTLS":"pc.example.ts.net","TCPForward":"127.0.0.1:32123"}}}}}`), &c); e != nil {
		t.Fatal(e)
	}
	check := func(target string) bool { return c.valid("47800", "pc.example.ts.net", target) }
	if !check("127.0.0.1:32123") || check("") || check("127.0.0.1:11111") {
		t.Fatal("target")
	}
	c.AllowFunnel = map[string]bool{"pc.example.ts.net:47800": true}
	if check("127.0.0.1:32123") {
		t.Fatal("funnel")
	}
}

func TestBindingAndApproval(t *testing.T) {
	for _, approve := range []bool{false, true} {
		s, addr, _ := startServerWith(t, func(c *Config) { c.ConfirmPairing = func(_, _, code string) bool { return len(code) == 6 && approve } })
		_, token, found := strings.Cut(s.NewPairing()[0], "#pair=")
		if !found {
			t.Fatal("fragment")
		}
		c, br, st := wsOpen(addr, "", "https://"+addr)
		if st != 101 {
			t.Fatal(st)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(2 * time.Second))
		c.Write(maskedFrame(1, []byte(fmt.Sprintf(`{"t":"pair","token":%q,"name":"test"}`, token))))
		_, first := readFrame(br)
		_, result := readFrame(br)
		if !strings.Contains(first, "confirm") || strings.Contains(result, `"paired"`) != approve || s.consumePairing(token) {
			t.Fatal("approval or single-use failure")
		}
		ds, e := s.Store.List()
		if e != nil || len(ds) > 1 || (len(ds) == 1) != approve || approve && ds[0].Node != "127.0.0.1" {
			t.Fatal("binding")
		}
	}
}
func TestWrongNodeAndRevocation(t *testing.T) {
	s, addr, _ := startServerWith(t)
	for _, node := range []string{"", "another-node", "127.0.0.1"} {
		d, key, _ := s.Store.AddBound("test", node)
		if node == "127.0.0.1" {
			s.Store.Revoke(d.ID)
		}
		c, br, st := wsOpen(addr, "", "https://"+addr)
		if st != 101 {
			t.Fatal(st)
		}
		c.SetDeadline(time.Now().Add(2 * time.Second))
		c.Write(maskedFrame(1, []byte(fmt.Sprintf(`{"t":"auth","id":%q,"key":%q}`, d.ID, key))))
		_, msg := readFrame(br)
		c.Close()
		if !strings.Contains(msg, `"error"`) {
			t.Fatal("unauthorized device accepted")
		}
	}
}

func TestLossStopsInput(t *testing.T) {
	s, addr, events := startServerWith(t)
	d, key, _ := s.Store.AddBound("test", "127.0.0.1")
	c, _, _ := authed(t, addr, d.ID, key, "session-1")
	defer c.Close()
	c.Write(maskedFrame(1, []byte(`{"t":"keydown","k":"ctrl"}`)))
	c.Write(maskedFrame(1, []byte(`{"t":"btn","b":"left","a":"down"}`)))
	wait := func(word string) {
		t.Helper()
		until := time.Now().Add(2 * time.Second)
		for strings.Count(events.String(), word) < 2 {
			if time.Now().After(until) {
				t.Fatal(word, events.String())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	wait("down")
	s.access.RLock()
	old := s.generation
	s.access.RUnlock()
	s.transition(blocked, "")
	wait("up")
	if s.live(old) || len(s.NewPairing()) != 0 || len(s.URLs()) != 0 {
		t.Fatal("access during outage")
	}
	s.transition(healthy, addr)
	if s.live(old) {
		t.Fatal("stale epoch")
	}
	s.Pause(true)
	if len(s.URLs()) > 0 {
		t.Fatal("paused")
	}
}

func TestLoopbackListener(t *testing.T) {
	ln, e := privateListener()
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	a := ln.Addr().(*net.TCPAddr)
	if !a.IP.Equal(net.IPv4(127, 0, 0, 1)) || a.Port == 0 {
		t.Fatal(a)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := identify(ctx, ln.Addr().String()); err == nil {
		t.Fatal("no identity expected")
	}
}

func TestExpiredPairAndLease(t *testing.T) {
	s, addr, _ := startServerWith(t)
	_, token, _ := strings.Cut(s.NewPairing()[0], "#pair=")
	s.mu.Lock()
	s.pairExpires = time.Now().Add(-time.Second)
	s.mu.Unlock()
	if s.consumePairing(token) {
		t.Fatal("expired QR accepted")
	}
	s.access.Lock()
	s.endpoint = "expired.example.ts.net"
	s.until = time.Now().Add(-time.Second)
	epoch := s.generation
	s.access.Unlock()
	if s.live(epoch) || s.Status() == healthy || len(s.NewPairing()) != 0 {
		t.Fatal("expired status accepted")
	}
	s.transition(healthy, addr)
	if s.live(epoch) {
		t.Fatal("old session became valid")
	}
}

func BenchmarkAuthorizedMove(b *testing.B) {
	s, e := New(Config{Dir: b.TempDir(), Injector: &input.Logger{W: io.Discard}, Log: log.New(io.Discard, "", 0)})
	if e != nil {
		b.Fatal(e)
	}
	dev, _, e := s.Store.AddBound("test", "test")
	if e != nil {
		b.Fatal(e)
	}
	s.transition(healthy, "pc.example.ts.net")
	sess := &session{epoch: s.generation, dev: dev}
	m := message{T: "move", X: 1, Y: 1}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%100 == 0 {
			s.until = time.Now().Add(2500 * time.Millisecond)
		}
		if !s.command(sess, &m) {
			b.Fatal("refused")
		}
	}
}

package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"github.com/remigl/tapis/internal/certs"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"
)

// Only trust the ephemeral CA of this test's server. Never modify OS roots.
var fixtureRoots sync.Map

func rootsFor(addr string) *x509.CertPool {
	if pool, ok := fixtureRoots.Load(addr); ok {
		return pool.(*x509.CertPool)
	}
	return x509.NewCertPool()
}

func startFixture(t *testing.T, s *Server, ctx context.Context) {
	s.lookup = func(_ context.Context, a string) (peer, error) {
		ip, _, _ := net.SplitHostPort(a)
		return peer{ID: ip, IP: ip}, nil
	}
	addr := "127.0.0.1:" + strconv.Itoa(s.cfg.Port)
	id, err := certs.Load(s.cfg.Dir, []net.IP{net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(id.CACert)
	fixtureRoots.Store(addr, roots)
	t.Cleanup(func() { fixtureRoots.Delete(addr) })
	srv, err := s.httpServer()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	s.transition(healthy, addr)
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				s.access.Lock()
				if s.endpoint == addr {
					s.until = time.Now().Add(2500 * time.Millisecond)
				}
				s.access.Unlock()
			}
		}
	}()
	go srv.Serve(tls.NewListener(limited{ln, s}, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{id.TLS}}))
	go func() { <-ctx.Done(); s.transition(blocked, ""); srv.Close() }()
}
func TestPrivateOnly(t *testing.T) {
	s := &Server{mover: &mover{}, lookup: func(context.Context, string) (peer, error) { return peer{}, nil }}
	next := s.guard(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("unauthorized") }))
	for _, ip := range []string{"192.168.1.1", "100.64.1.2", "::1", "fd00::1", "2001:db8::1", "127.0.0.1"} {
		r := httptest.NewRequest("GET", "https://pc.example.ts.net/", nil)
		r.RemoteAddr = net.JoinHostPort(ip, "12345")
		r.Header.Set("Tailscale-User-Login", "fake")
		r.Header.Set("X-Forwarded-For", "100.64.1.2")
		for _, host := range []string{"", "pc.example.ts.net"} {
			s.transition(healthy, host)
			w := httptest.NewRecorder()
			next.ServeHTTP(w, r)
			if w.Code != 403 {
				t.Fatal(ip, w.Code)
			}
		}
	}
}

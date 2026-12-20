package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const waiting = "🟠 En attente de Tailscale"
const blocked = "🔴 Tailscale déconnecté — accès bloqué"
const denied = "🔴 Connexion non autorisée"
const healthy = "🟢 Tapis sécurisé via Tailscale"
const retry = "🟡 Reconnexion en cours"

type peerKey struct{}
type epochKey struct{}
type peer struct{ ID, IP, proxy string }

func cli() string {
	if runtime.GOOS == "windows" {
		return "C:\\Program Files\\Tailscale\\tailscale.exe"
	}
	for _, p := range []string{"/usr/bin/tailscale", "/usr/local/bin/tailscale", "/snap/bin/tailscale"} {
		if _, e := os.Stat(p); e == nil {
			return p
		}
	}
	return ""
}
func query(ctx context.Context, v any, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	c := exec.CommandContext(ctx, cli(), args...)
	hide(c)
	b, e := c.Output()
	if e != nil {
		return e
	}
	return json.Unmarshal(b, v)
}

// Since Tailscale 1.106.6 TCP Serve maps the actual loopback source port
// to the remote node. Never accept a client-supplied forwarding header.
func identify(ctx context.Context, addr string) (peer, error) {
	var w struct {
		Node struct {
			StableID  string
			Addresses []netip.Prefix
			Expired   bool
			User      uint64
		}
		UserProfile struct{ ID uint64 }
	}
	if query(ctx, &w, "whois", "--json", "--proto=tcp", addr) == nil && w.Node.StableID != "" && !w.Node.Expired && w.Node.User != 0 && w.Node.User == w.UserProfile.ID {
		for _, p := range w.Node.Addresses {
			if p.IsSingleIP() && tailIP(p.Addr()) {
				return peer{ID: w.Node.StableID, IP: p.Addr().String()}, nil
			}
		}
	}
	return peer{}, errors.New(denied)
}
func tailIP(ip netip.Addr) bool {
	return netip.MustParsePrefix("100.64.0.0/10").Contains(ip) || netip.MustParsePrefix("fd7a:115c:a1e0::/48").Contains(ip)
}

type status struct {
	Version      string
	BackendState string
	Self         struct {
		ID, DNSName     string
		Online, Expired bool
	}
	CertDomains  []string
	TailscaleIPs []netip.Addr
}

func supported(v string) bool {
	var major, minor, patch int
	n, _ := fmt.Sscanf(v, "%d.%d.%d", &major, &minor, &patch)
	return n == 3 && (major > 1 || major == 1 && (minor > 106 || minor == 106 && patch >= 6))
}
func (v status) domain() string {
	name := strings.TrimSuffix(v.Self.DNSName, ".")
	if !supported(v.Version) || v.BackendState != "Running" || !v.Self.Online || v.Self.Expired || v.Self.ID == "" || !strings.HasSuffix(name, ".ts.net") || !slices.Contains(v.CertDomains, name) || !slices.ContainsFunc(v.TailscaleIPs, tailIP) {
		return ""
	}
	return name
}

type serveConfig struct {
	TCP         map[string]struct{ TCPForward, TerminateTLS string }
	AllowFunnel map[string]bool
	Foreground  map[string]serveConfig
}

func (c serveConfig) valid(port, name, target string) bool {
	if _, used := c.TCP[port]; used || c.AllowFunnel[name+":"+port] {
		return false
	}
	found := false
	for _, f := range c.Foreground {
		if f.AllowFunnel[name+":"+port] {
			return false
		}
		if h, ok := f.TCP[port]; ok {
			if found || target == "" || h.TCPForward != target || h.TerminateTLS != name {
				return false
			}
			found = true
		}
	}
	return found == (target != "")
}
func (s *Server) ready() bool {
	remaining := time.Until(s.until)
	return !s.paused && s.state == healthy && s.endpoint != "" && remaining > 0 && remaining <= 2500*time.Millisecond
}
func (s *Server) live(epoch uint64) bool {
	s.access.RLock()
	defer s.access.RUnlock()
	return s.ready() && s.generation == epoch
}
func (s *Server) Status() string {
	s.access.RLock()
	defer s.access.RUnlock()
	if s.paused {
		return "⏸ Contrôle suspendu"
	}
	if s.state == "" {
		return waiting
	}
	if s.state == healthy && !s.ready() {
		return blocked
	}
	return s.state
}
func (s *Server) Paused() bool { s.access.RLock(); defer s.access.RUnlock(); return s.paused }
func (s *Server) Pause(on bool) {
	s.access.Lock()
	s.paused = on
	if s.stop != nil {
		s.stop()
	}
	s.access.Unlock()
	s.transition(waiting, "")
}
func (s *Server) transition(state, host string) {
	s.access.Lock()
	if s.paused {
		host = ""
		state = waiting
	}
	changed := state != s.state || host != s.endpoint
	if changed || !s.ready() && s.endpoint != "" {
		s.generation++
		s.mu.Lock()
		s.pairToken = ""
		s.mu.Unlock()
		s.Disconnect("")
		s.mover.discard()
	}
	s.endpoint = host
	s.state = state
	s.until = time.Now().Round(0).Add(2500 * time.Millisecond)
	s.access.Unlock()
	if changed && s.cfg.OnAddressChanged != nil {
		s.cfg.OnAddressChanged()
	}
}
func (s *Server) command(sess *session, m *message) bool {
	s.access.RLock()
	defer s.access.RUnlock()
	if !s.ready() || s.generation != sess.epoch || sess.stopped.Load() || !s.Store.Exists(sess.dev.ID) {
		return false
	}
	if err := s.dispatch(sess, m); err != nil {
		s.cfg.Log.Print("Entrée refusée")
	}
	return true
}

func (s *Server) httpServer() (*http.Server, error) {
	site, e := newStaticSite(s.cfg.Web)
	if e != nil {
		return nil, e
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", s.handleWS)
	mux.Handle("/", site)
	return &http.Server{Handler: s.guard(mux), ReadHeaderTimeout: 8 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0)}, nil
}

type limited struct {
	net.Listener
	s *Server
}

func (l limited) Accept() (net.Conn, error) {
	for {
		c, e := l.Listener.Accept()
		if e != nil {
			return nil, e
		}
		ip, _, _ := net.SplitHostPort(c.RemoteAddr().String())
		if !net.ParseIP(ip).IsLoopback() || !l.s.acquireRaw(ip) {
			c.Close()
			continue
		}
		return &countedConn{Conn: c, release: func() { l.s.releaseRaw(ip) }}, nil
	}
}

func (s *Server) Run(ctx context.Context) error {
	if s.cfg.Port < 1 || s.cfg.Port > 65535 {
		return fmt.Errorf("port Tailscale invalide")
	}
	defer s.transition(blocked, "")
	for ctx.Err() == nil {
		if s.Paused() {
			s.transition(waiting, "")
		} else if _, err := os.Stat(cli()); err != nil {
			s.transition("🔴 Tailscale non installé", "")
		} else {
			var v status
			if query(ctx, &v, "status", "--json", "--peers=false") != nil {
				s.transition(blocked, "")
			} else if !supported(v.Version) {
				s.transition("🔴 Mettez Tailscale à jour (1.106.6 ou ultérieur)", "")
			} else if v.domain() == "" {
				if v.BackendState == "Running" && v.Self.Online {
					s.transition("🟠 Vérifiez MagicDNS et les certificats HTTPS", "")
				} else {
					s.transition(blocked, "")
				}
			} else {
				s.servePrivate(ctx, v)
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
	return nil
}
func (s *Server) servePrivate(parent context.Context, v status) {
	name, port := v.domain(), strconv.Itoa(s.cfg.Port)
	var before serveConfig
	if query(parent, &before, "serve", "status", "--json") != nil || !before.valid(port, name, "") {
		s.transition("🔴 Serve indisponible ou port déjà utilisé", "")
		return
	}
	ln, e := privateListener()
	if e != nil {
		s.transition(blocked, "")
		return
	}
	defer ln.Close()
	srv, e := s.httpServer()
	if e != nil {
		s.transition(blocked, "")
		return
	}
	defer srv.Close()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	s.access.Lock()
	s.stop = cancel
	if s.paused {
		cancel()
	}
	s.access.Unlock()
	target := ln.Addr().String()
	cmd := exec.CommandContext(ctx, cli(), "serve", "--tls-terminated-tcp="+port, "tcp://"+target)
	hide(cmd)
	if cmd.Start() != nil {
		s.transition(denied, "")
		return
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); cancel(); close(done) }()
	defer func() { cancel(); <-done }()
	go func() { srv.Serve(limited{ln, s}); cancel() }()
	s.transition(retry, "")
	reason := blocked
	defer func() { s.transition(reason, "") }()
	deadline := time.Now().Add(10 * time.Second)
	active := false
	ticker := time.NewTicker(650 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			if !active {
				reason = denied
			}
			return
		case <-ticker.C:
			var now status
			var config serveConfig
			if query(ctx, &now, "status", "--json", "--peers=false") != nil || now.domain() != name || now.Self.ID != v.Self.ID || query(ctx, &config, "serve", "status", "--json") != nil {
				return
			}
			if !config.valid(port, name, target) {
				if active || time.Now().After(deadline) {
					reason = denied
					return
				}
				continue
			}
			if ctx.Err() != nil {
				return
			}
			host := name
			if port != "443" {
				host += ":" + port
			}
			s.transition(healthy, host)
			active = true
		}
	}
}
func privateListener() (net.Listener, error) { return net.Listen("tcp4", "127.0.0.1:0") }

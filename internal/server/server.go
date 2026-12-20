// Package server is the HTTPS + WebSocket server that the phone talks to.
package server

import (
	"context"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/remigl/tapis/internal/focus"
	"github.com/remigl/tapis/internal/input"
	"github.com/remigl/tapis/internal/media"
	"github.com/remigl/tapis/internal/store"
	"github.com/remigl/tapis/internal/system"
	"github.com/remigl/tapis/internal/ws"
)

// Config configures a Server.
type Config struct {
	Port     int
	Dir      string // configuration directory
	Injector input.Injector
	Web      fs.FS
	Log      *log.Logger
	// Smooth enables pointer motion smoothing.
	Smooth bool
	// ConfirmPairing, if set, is asked to approve each new phone (on the
	// computer's side) before it is paired. It may block for a while.
	// The code is also displayed on the phone, so the user can check that
	// the request really comes from their phone.
	ConfirmPairing func(name, ip, code string) bool
	// OnPairingUsed is called when the current pairing code is consumed.
	OnPairingUsed func()
	// SystemAction performs lock/sleep (defaults to system.Do).
	SystemAction func(system.Action) error
	// MediaWatch reports what is playing (defaults to media.Watch).
	MediaWatch func(context.Context, func(media.Info))
	// Focus tells whether a text field has the focus (nil: unsupported).
	Focus focus.Probe
	// OnSessionsChanged is called when a phone connects or disconnects.
	OnSessionsChanged func()
	// OnAddressChanged is called when the computer's address changes.
	OnAddressChanged func()
}

// Server serves the phone web app and the control WebSocket.
type Server struct {
	cfg      Config
	Store    *store.Store
	hostname string

	mu          sync.Mutex
	mover       *mover
	nowPlaying  media.Info
	mediaStop   context.CancelFunc
	focusStop   context.CancelFunc
	focusKick   chan struct{}
	focusEdit   bool
	pairToken   string
	pairExpires time.Time
	fails       map[string]*failInfo
	pairFails   int
	conns       int
	connsByIP   map[string]int
	seqs        map[string]uint64 // last keystroke number per device/page

	sessions map[*session]struct{}
	rawConns int
	rawByIP  map[string]int

	access     sync.RWMutex
	endpoint   string
	state      string
	generation uint64
	until      time.Time
	paused     bool
	lookup     func(context.Context, string) (peer, error)
	stop       context.CancelFunc
}

type failInfo struct {
	count int
	until time.Time
}

const (
	pairingTTL  = 5 * time.Minute
	maxFailures = 5
	lockout     = time.Minute

	maxPairFailures = 20   // wrong codes before the current code is cancelled
	maxConns        = 16   // simultaneous WebSocket connections
	maxConnsPerIP   = 4    // simultaneous WebSocket connections from one address
	maxTracked      = 1024 // bound on per-address bookkeeping
	confirmTimeout  = 60 * time.Second
	maxRawConns     = 256 // simultaneous TCP connections
	maxRawPerIP     = 32  // simultaneous TCP connections from one address
)

// New prepares the server: loads the device store and TLS identity.
func New(cfg Config) (*Server, error) {
	st, err := store.Open(cfg.Dir)
	if err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	return &Server{cfg: cfg, Store: st, lookup: identify, hostname: host, mover: newMover(cfg.Injector, cfg.Smooth),
		fails: map[string]*failInfo{}, sessions: map[*session]struct{}{}, connsByIP: map[string]int{}, rawByIP: map[string]int{}}, nil
}

// NewPairing returns nothing while remote access is unavailable.
func (s *Server) NewPairing() []string {
	s.access.RLock()
	defer s.access.RUnlock()
	if !s.ready() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pairToken = store.RandomToken(16)
	s.pairExpires = time.Now().Add(pairingTTL)
	s.pairFails = 0
	return []string{"https://" + s.endpoint + "/#pair=" + s.pairToken}
}

func (s *Server) URLs() []string {
	s.access.RLock()
	defer s.access.RUnlock()
	if !s.ready() {
		return nil
	}
	return []string{"https://" + s.endpoint}
}

func (s *Server) acquireRaw(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rawConns >= maxRawConns || s.rawByIP[ip] >= maxRawPerIP {
		return false
	}
	s.rawConns++
	s.rawByIP[ip]++
	return true
}

func (s *Server) releaseRaw(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rawConns--
	if s.rawByIP[ip]--; s.rawByIP[ip] <= 0 {
		delete(s.rawByIP, ip)
	}
}

// countedConn releases its slot exactly once when closed.
type countedConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *countedConn) Close() error {
	c.once.Do(c.release)
	return c.Conn.Close()
}

func remoteIP(r *http.Request) net.IP {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return nil
	}
	return net.ParseIP(host)
}

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.access.RLock()
		epoch, host, ready := s.generation, s.endpoint, s.ready()
		s.access.RUnlock()
		if !ready || !remoteIP(r).IsLoopback() {
			http.Error(w, "indisponible", 403)
			return
		}
		if r.Host != host {
			http.Error(w, "hôte inconnu", 421)
			return
		}
		if r.Method != "GET" || len(r.Header.Values("Origin")) > 1 || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "https://"+host) {
			http.Error(w, "refusé", 403)
			return
		}
		proxy := r.RemoteAddr
		who, err := s.lookup(r.Context(), proxy)
		if err != nil || who.ID == "" || !s.live(epoch) {
			http.Error(w, "connexion non autorisée", 403)
			return
		}

		who.proxy = proxy
		r = r.WithContext(context.WithValue(r.Context(), peerKey{}, who))
		r.RemoteAddr = net.JoinHostPort(who.IP, "0")
		r = r.WithContext(context.WithValue(r.Context(), epochKey{}, epoch))
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; "+
			"img-src 'self' data:; manifest-src 'self'; connect-src 'self' wss://"+r.Host+"; "+
			"base-uri 'none'; form-action 'none'; frame-ancestors 'none'; require-trusted-types-for 'script'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=(), bluetooth=(), interest-cohort=()")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) blocked(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.fails[ip]
	return f != nil && time.Now().Before(f.until)
}

func (s *Server) fail(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.fails[ip]
	if f == nil {
		if len(s.fails) >= maxTracked { // drop stale entries
			for k, v := range s.fails {
				if time.Now().After(v.until) {
					delete(s.fails, k)
				}
			}
		}
		f = &failInfo{}
		s.fails[ip] = f
	}
	f.count++
	if f.count >= maxFailures {
		f.until = time.Now().Add(lockout)
		f.count = 0
		s.cfg.Log.Print("État de session modifié")
	}
}

func (s *Server) succeed(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.fails, ip)
}

func (s *Server) consumePairing(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pairToken == "" || time.Now().After(s.pairExpires) {
		return false
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(s.pairToken)) != 1 {
		// Even across many addresses, a code can only be guessed so often.
		if s.pairFails++; s.pairFails >= maxPairFailures {
			s.pairToken = ""
			s.cfg.Log.Printf("too many wrong pairing codes: the current code was cancelled (type p for a new one)")
		}
		return false
	}
	s.pairToken = ""
	if s.cfg.OnPairingUsed != nil {
		go s.cfg.OnPairingUsed()
	}
	return true
}

// Sessions returns the names of connected devices.
func (s *Server) Sessions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n []string
	for sess := range s.sessions {
		n = append(n, sess.dev.Name+" ("+sess.dev.ID+")")
	}
	sort.Strings(n)
	return n
}

// Connected returns the names of the connected phones, one entry per
// phone (with a count when the same phone has several pages open).
func (s *Server) Connected() []string {
	s.mu.Lock()
	count := map[string]int{}
	names := map[string]string{}
	for sess := range s.sessions {
		count[sess.dev.ID]++
		names[sess.dev.ID] = sess.dev.Name
	}
	s.mu.Unlock()
	var out []string
	for id, n := range count {
		if n > 1 {
			out = append(out, fmt.Sprintf("%s (%d)", names[id], n))
		} else {
			out = append(out, names[id])
		}
	}
	sort.Strings(out)
	return out
}

// Disconnect closes the sessions of a device (after revocation).
func (s *Server) Disconnect(id string) {
	// Closing a counted connection releases its slot under s.mu.
	for _, sess := range s.stopSessions(id) {
		sess.conn.Abort()
	}
}

func cleanName(n string) string {
	n = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, n)
	if r := []rune(strings.TrimSpace(n)); len(r) > 60 {
		n = string(r[:60])
	}
	if n == "" {
		n = "phone"
	}
	return n
}

// message is the JSON protocol between the phone and the server.
type message struct {
	T     string   `json:"t"`
	X     int      `json:"x,omitempty"`
	Y     int      `json:"y,omitempty"`
	B     string   `json:"b,omitempty"`
	A     string   `json:"a,omitempty"`
	K     string   `json:"k,omitempty"`
	M     []string `json:"m,omitempty"`
	N     int      `json:"n,omitempty"`
	S     string   `json:"s,omitempty"`
	Token string   `json:"token,omitempty"`
	ID    string   `json:"id,omitempty"`
	Key   string   `json:"key,omitempty"`
	Name  string   `json:"name,omitempty"`
	Focus bool     `json:"focus,omitempty"`
	// Q numbers keystrokes so that, after a connection loss, the phone can
	// resend what was not acknowledged without anything being typed twice.
	Q   uint64 `json:"q,omitempty"`
	SID string `json:"sid,omitempty"` // identifies the page's keystroke stream
}

type session struct {
	epoch     uint64
	stopped   atomic.Bool
	conn      *ws.Conn
	ip        string
	stream    string       // device/page keystroke stream ("" for old clients)
	lastRx    atomic.Int64 // unix milliseconds of the last message received
	dev       store.Device
	buttons   map[input.Button]bool
	keys      map[string]bool
	wantFocus bool // guarded by Server.mu
}

// The app sends a heartbeat every 2 s while it is used, and every 10 s
// when it is idle (to save network and battery).
const (
	// staleAfter: a session silent for this long is dead if a replacement
	// arrives (the same page reconnecting replaces its session at once).
	staleAfter = 12 * time.Second
	// sessionTimeout: a session silent for this long is closed.
	sessionTimeout = 16 * time.Second
)

// Binary messages (little endian). Pointer motion, scrolling, text and
// the heartbeat are sent this way: 5 bytes for a movement instead of ~25.
const (
	binMove   = 0x01 // int16 dx, int16 dy
	binScroll = 0x02 // int16 dx, int16 dy
	binText   = 0x03 // uint32 keystroke number, UTF-8 text
	binPing   = 0x04 // (nothing)
	binPong   = 0x84 // uint32 last keystroke number received
)

// decodeBinary turns a binary message into its JSON equivalent, which then
// goes through exactly the same checks.
func decodeBinary(b []byte, m *message) bool {
	switch {
	case len(b) == 5 && (b[0] == binMove || b[0] == binScroll):
		m.T = map[byte]string{binMove: "move", binScroll: "scroll"}[b[0]]
		m.X = int(int16(binary.LittleEndian.Uint16(b[1:])))
		m.Y = int(int16(binary.LittleEndian.Uint16(b[3:])))
		return true
	case len(b) >= 5 && b[0] == binText:
		m.T = "text"
		m.Q = uint64(binary.LittleEndian.Uint32(b[1:]))
		m.S = strings.ToValidUTF8(string(b[5:]), "")
		return true
	case len(b) == 1 && b[0] == binPing:
		m.T = "ping"
		return true
	}
	return false
}

// evictStale closes the sessions matching match that have been silent for
// longer than staleAfter, then waits up to wait for them to finish.
func (s *Server) evictStale(match, always func(*session) bool, wait time.Duration) {
	now := time.Now().UnixMilli()
	s.mu.Lock()
	var victims []*session
	for sess := range s.sessions {
		if match(sess) && (now-sess.lastRx.Load() > staleAfter.Milliseconds() || (always != nil && always(sess))) {
			victims = append(victims, sess)
		}
	}
	s.mu.Unlock()
	for _, v := range victims {
		s.cfg.Log.Print("État de session modifié")
		v.stopped.Store(true)
		v.conn.Abort()
	}
	deadline := time.Now().Add(wait)
	for len(victims) > 0 && time.Now().Before(deadline) {
		s.mu.Lock()
		left := 0
		for _, v := range victims {
			if _, ok := s.sessions[v]; ok {
				left++
			}
		}
		s.mu.Unlock()
		if left == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// ackedSeq returns the last keystroke number processed for a stream.
func (s *Server) ackedSeq(stream string) uint64 {
	if stream == "" {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seqs[stream]
}

// acceptSeq records keystroke q of a stream; false if it was already seen.
func (s *Server) acceptSeq(stream string, q uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seqs == nil || len(s.seqs) > maxTracked {
		s.seqs = map[string]uint64{}
	}
	if q <= s.seqs[stream] {
		return false
	}
	s.seqs[stream] = q
	return true
}

func (s *Server) send(c *ws.Conn, v any) {
	b, _ := json.Marshal(v)
	c.WriteText(b)
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	who, ok := r.Context().Value(peerKey{}).(peer)
	epoch, valid := r.Context().Value(epochKey{}).(uint64)
	if !ok || !valid || !s.live(epoch) {
		http.Error(w, "refusé", 403)
		return
	}
	ip := who.ID
	if origin := r.Header.Get("Origin"); origin != "https://"+r.Host {
		s.cfg.Log.Print("Origine refusée")
		http.Error(w, "bad origin", http.StatusForbidden)
		return
	}
	if s.blocked(ip) {
		http.Error(w, "too many attempts, try again later", http.StatusTooManyRequests)
		return
	}
	s.mu.Lock()
	if s.connsByIP[ip] >= maxConnsPerIP || s.conns >= maxConns {
		// A phone that moved to another Wi-Fi repeater leaves dead
		// connections behind: drop those before refusing a new one.
		s.mu.Unlock()
		s.evictStale(func(sess *session) bool { return sess.ip == ip }, nil, time.Second)
		// Their slots are freed when their handlers return.
		for i := 0; i < 50; i++ {
			s.mu.Lock()
			if s.connsByIP[ip] < maxConnsPerIP && s.conns < maxConns {
				break
			}
			s.mu.Unlock()
			time.Sleep(20 * time.Millisecond)
			if i == 49 {
				s.mu.Lock()
			}
		}
	}
	if s.conns >= maxConns || s.connsByIP[ip] >= maxConnsPerIP {
		s.mu.Unlock()
		http.Error(w, "too many connections", http.StatusServiceUnavailable)
		return
	}
	s.conns++
	s.connsByIP[ip]++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.conns--
		if s.connsByIP[ip]--; s.connsByIP[ip] <= 0 {
			delete(s.connsByIP, ip)
		}
		s.mu.Unlock()
	}()
	conn, err := ws.Upgrade(w, r)
	if err != nil {
		return
	}
	defer conn.Close()

	// The first message must authenticate (or pair) within 10 seconds.
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	raw, err := conn.ReadMessage()
	if err != nil {
		return
	}
	var m message
	if json.Unmarshal(raw, &m) != nil {
		return
	}
	var dev store.Device
	switch m.T {
	case "pair":
		if !s.consumePairing(m.Token) {
			s.fail(ip)
			s.send(conn, map[string]string{"t": "error", "code": "pairing"})
			return
		}
		name := cleanName(m.Name)
		if s.cfg.ConfirmPairing == nil {
			return
		}
		{
			code := store.RandomDigits(6)
			s.send(conn, map[string]string{"t": "confirm", "code": code})
			conn.SetReadDeadline(time.Now().Add(confirmTimeout + 5*time.Second))
			deadline := time.Now().Add(confirmTimeout)
			if !s.cfg.ConfirmPairing(name, who.IP, code) || !time.Now().Before(deadline) {
				s.cfg.Log.Print("État de session modifié")
				s.send(conn, map[string]string{"t": "error", "code": "refused"})
				return
			}
		}
		current, err := s.lookup(r.Context(), who.proxy)
		if err != nil || current.ID != who.ID {
			return
		}
		s.access.RLock()
		if !s.ready() || s.generation != epoch {
			s.access.RUnlock()
			return
		}
		d, key, err := s.Store.AddBound(name, who.ID)
		s.access.RUnlock()
		if err != nil {
			s.send(conn, map[string]string{"t": "error", "code": "internal"})
			return
		}
		dev = d
		s.send(conn, map[string]string{"t": "paired", "id": d.ID, "key": key})
		s.cfg.Log.Print("État de session modifié")
	case "auth":
		d, ok := s.Store.Verify(m.ID, m.Key)
		if !ok || d.Node != who.ID {
			s.fail(ip)
			s.send(conn, map[string]string{"t": "error", "code": "auth"})
			return
		}
		dev = d
	default:
		return
	}
	if !s.live(epoch) {
		return
	}
	s.succeed(ip)
	stream := ""
	if sid := m.SID; len(sid) >= 8 && len(sid) <= 32 {
		stream = dev.ID + "/" + sid
	}
	s.send(conn, map[string]any{"t": "ok", "host": s.hostname, "os": runtime.GOOS, "q": s.ackedSeq(stream),
		"focus": s.cfg.Focus != nil})

	// The same phone reconnecting: its previous connection is dead (or
	// about to be), so close it now. This releases anything it held.
	s.evictStale(func(o *session) bool { return o.dev.ID == dev.ID }, func(o *session) bool {
		return stream != "" && o.stream == stream // the same page reconnecting
	}, 0)
	sess := &session{epoch: epoch, conn: conn, ip: ip, dev: dev, stream: stream, buttons: map[input.Button]bool{}, keys: map[string]bool{}}
	sess.lastRx.Store(time.Now().UnixMilli())
	s.access.RLock()
	if !s.ready() || epoch != s.generation {
		s.access.RUnlock()
		return
	}
	s.mu.Lock()
	s.sessions[sess] = struct{}{}
	s.startMediaLocked()
	now := s.nowPlaying
	s.mu.Unlock()
	s.access.RUnlock()
	s.send(conn, mediaMessage(now))
	s.cfg.Log.Print("État de session modifié")
	if s.cfg.OnSessionsChanged != nil {
		go s.cfg.OnSessionsChanged()
	}
	defer func() {
		sess.stopped.Store(true)
		s.mover.discard()
		s.release(sess)
		s.mu.Lock()
		delete(s.sessions, sess)
		s.updateFocusWatchLocked()
		if len(s.sessions) == 0 && s.mediaStop != nil {
			s.mediaStop() // nobody is watching: stop polling the system
			s.mediaStop = nil
			s.nowPlaying = media.Info{}
		}
		s.mu.Unlock()
		s.cfg.Log.Print("État de session modifié")
		if s.cfg.OnSessionsChanged != nil {
			go s.cfg.OnSessionsChanged()
		}
	}()

	stop := make(chan struct{})
	defer close(stop)
	go func() { // keepalive + revocation check
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				// No keepalive needed here: the phone's heartbeat does it.
				current, err := s.lookup(r.Context(), who.proxy)
				if err != nil || current.ID != who.ID || !s.live(epoch) || !s.Store.Exists(dev.ID) {
					sess.stopped.Store(true)
					conn.Abort()
					return
				}
			}
		}
	}()

	for {
		// The app sends a heartbeat every 2 s: 15 s of silence means the
		// connection is dead (phone out of range, Wi-Fi roaming…).
		timeout := sessionTimeout
		for _, held := range sess.keys {
			if held {
				timeout = 6 * time.Second
			}
		}
		for _, held := range sess.buttons {
			if held {
				timeout = 6 * time.Second
			}
		}
		conn.SetReadDeadline(time.Now().Add(timeout))
		raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		sess.lastRx.Store(time.Now().UnixMilli())
		var m message
		if len(raw) > 0 && raw[0] != '{' {
			// Compact binary form of the frequent messages (see decodeBinary).
			if !decodeBinary(raw, &m) {
				continue
			}
			if m.T == "ping" {
				var pong [5]byte
				pong[0] = binPong
				binary.LittleEndian.PutUint32(pong[1:], uint32(s.ackedSeq(sess.stream)))
				sess.conn.WriteBinary(pong[:])
				continue
			}
		} else if json.Unmarshal(raw, &m) != nil {
			continue
		}
		if !s.command(sess, &m) {
			return
		}
	}
}

func mediaMessage(i media.Info) map[string]any {
	return map[string]any{"t": "media", "title": i.Title, "artist": i.Artist, "app": i.App, "playing": i.Playing}
}

// startMediaLocked starts watching what is playing, once. s.mu must be held.
func (s *Server) startMediaLocked() {
	if s.mediaStop != nil {
		return
	}
	watch := s.cfg.MediaWatch
	if watch == nil {
		watch = media.Watch
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.mediaStop = cancel
	go watch(ctx, func(i media.Info) {
		s.mu.Lock()
		if ctx.Err() != nil {
			s.mu.Unlock()
			return
		}
		s.nowPlaying = i
		conns := make([]*ws.Conn, 0, len(s.sessions))
		for sess := range s.sessions {
			conns = append(conns, sess.conn)
		}
		s.mu.Unlock()
		msg := mediaMessage(i)
		for _, c := range conns {
			s.send(c, msg)
		}
	})
}

// updateFocusWatchLocked starts or stops the focus watcher depending on
// whether a connected phone wants it. s.mu must be held.
func (s *Server) updateFocusWatchLocked() {
	want := false
	for sess := range s.sessions {
		want = want || sess.wantFocus
	}
	switch {
	case want && s.focusStop == nil:
		ctx, cancel := context.WithCancel(context.Background())
		s.focusStop = cancel
		s.focusKick = make(chan struct{}, 1)
		go s.watchFocus(ctx, s.focusKick)
	case !want && s.focusStop != nil:
		s.focusStop()
		s.focusStop, s.focusKick = nil, nil
	}
}

// kickFocus asks for a check shortly after a click: the phone is told the
// result even if it did not change (clicking again in a text field should
// open the keyboard again).
func (s *Server) kickFocus() {
	s.mu.Lock()
	k := s.focusKick
	s.mu.Unlock()
	if k != nil {
		select {
		case k <- struct{}{}:
		default:
		}
	}
}

func (s *Server) watchFocus(ctx context.Context, kick chan struct{}) {
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	// Start from the current state: nothing is sent until the focus changes
	// or the phone clicks somewhere.
	initial := s.cfg.Focus.Editable(false)
	s.mu.Lock()
	s.focusEdit = initial
	s.mu.Unlock()
	for {
		var edit, force bool
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			edit = s.cfg.Focus.Editable(false)
		case <-kick:
			// After a click, applications take a variable time to move their
			// focus (Chrome and Word can need half a second). Answer quickly
			// (a text field as soon as it is found, otherwise after 0.4 s),
			// then keep looking a little longer for slow applications.
			force = true
		restart:
			for i, wait := range []time.Duration{120, 250, 400, 500} {
				select {
				case <-ctx.Done():
					return
				case <-kick: // clicked again: start over for the new click
					goto restart
				case <-time.After(wait * time.Millisecond):
				}
				edit = s.cfg.Focus.Editable(true)
				if edit || i == 1 { // a text field, or the quick "no"
					s.broadcastFocus(edit, true)
				}
				if edit {
					break
				}
			}
			s.mu.Lock()
			s.focusEdit = edit
			s.mu.Unlock()
			continue
		}
		s.mu.Lock()
		changed := edit != s.focusEdit
		s.focusEdit = edit
		s.mu.Unlock()
		if changed || force {
			s.broadcastFocus(edit, force)
		}
	}
}

func (s *Server) broadcastFocus(edit, afterClick bool) {
	s.mu.Lock()
	var conns []*ws.Conn
	for sess := range s.sessions {
		if sess.wantFocus {
			conns = append(conns, sess.conn)
		}
	}
	s.mu.Unlock()
	for _, c := range conns {
		s.send(c, map[string]any{"t": "focus", "edit": edit, "click": afterClick})
	}
}

func clamp(v, lim int) int {
	if v > lim {
		return lim
	}
	if v < -lim {
		return -lim
	}
	return v
}

func (s *Server) dispatch(sess *session, m *message) error {
	in := s.cfg.Injector
	if (m.T == "key" || m.T == "text") && m.Q > 0 && sess.stream != "" {
		if !s.acceptSeq(sess.stream, m.Q) {
			return nil // already typed before the connection was lost
		}
	}
	if m.T == "move" {
		return s.mover.Add(clamp(m.X, 4000), clamp(m.Y, 4000))
	}
	s.mover.Flush() // everything else happens where the pointer really is
	switch m.T {
	case "scroll":
		return in.Scroll(clamp(m.X, 12000), clamp(m.Y, 12000))
	case "btn":
		b, ok := input.ParseButton(m.B)
		if !ok {
			return fmt.Errorf("bad button %q", m.B)
		}
		switch m.A {
		case "down", "up":
			down := m.A == "down"
			sess.buttons[b] = down
			return in.Button(b, down)
		case "click":
			if err := in.Button(b, true); err != nil {
				return err
			}
			sess.buttons[b] = false
			err := in.Button(b, false)
			s.kickFocus()
			return err
		}
		return fmt.Errorf("bad button action %q", m.A)
	case "key": // tap a key, with optional modifiers, n times
		if !input.ValidKey(m.K) {
			return fmt.Errorf("bad key %q", m.K)
		}
		var mods []string
		for _, mod := range m.M {
			if input.Modifiers[mod] && !sess.keys[mod] {
				mods = append(mods, mod)
			}
		}
		n := m.N
		if n < 1 {
			n = 1
		}
		if n > 100 {
			n = 100
		}
		for _, mod := range mods {
			if err := in.Key(mod, true); err != nil {
				return err
			}
		}
		var err error
		for i := 0; i < n && err == nil; i++ {
			if err = in.Key(m.K, true); err == nil {
				err = in.Key(m.K, false)
			}
		}
		for i := len(mods) - 1; i >= 0; i-- {
			in.Key(mods[i], false)
		}
		return err
	case "keydown", "keyup": // hold / release (used for locked modifiers)
		if !input.ValidKey(m.K) {
			return fmt.Errorf("bad key %q", m.K)
		}
		down := m.T == "keydown"
		sess.keys[m.K] = down
		return in.Key(m.K, down)
	case "text":
		r := []rune(m.S)
		if len(r) > 4096 {
			r = r[:4096]
		}
		return in.Type(string(r))
	case "ping":
		s.send(sess.conn, map[string]any{"t": "pong", "q": s.ackedSeq(sess.stream)})
		return nil
	case "prefs":
		s.mu.Lock()
		sess.wantFocus = m.Focus && s.cfg.Focus != nil
		s.updateFocusWatchLocked()
		s.mu.Unlock()
		return nil
	case "forget": // the phone forgot this computer: drop its key here too
		if _, err := s.Store.Revoke(sess.dev.ID); err != nil {
			return err
		}
		s.cfg.Log.Print("État de session modifié")
		sess.conn.Abort()
		return nil
	case "sys":
		a := system.Action(m.A)
		if !system.Valid(a) {
			return fmt.Errorf("bad system action %q", m.A)
		}
		s.cfg.Log.Print("État de session modifié")
		s.send(sess.conn, map[string]string{"t": "sys", "a": m.A})
		// Let the reply reach the phone before the screen locks or sleeps.
		{

			do := s.cfg.SystemAction
			if do == nil {
				do = system.Do
			}
			if err := do(a); err != nil {
				s.cfg.Log.Printf("%s failed: %v", a, err)
			}
		}
		return nil
	}
	return nil
}

// release lets go of anything still pressed when a phone disconnects.
func (s *Server) release(sess *session) {
	for b, down := range sess.buttons {
		if down {
			s.cfg.Injector.Button(b, false)
		}
	}
	for k, down := range sess.keys {
		if down {
			s.cfg.Injector.Key(k, false)
		}
	}
}

// SetAddressCallback is configured by the native UI before Run.
func (s *Server) SetAddressCallback(f func()) { s.cfg.OnAddressChanged = f }

// End stops a session without revoking the pairing.
func (s *Server) stopSessions(id string) []*session {
	s.mu.Lock()
	var old []*session
	for sess := range s.sessions {
		if id == "" || sess.dev.ID == id {
			sess.stopped.Store(true)
			old = append(old, sess)
		}
	}
	s.mu.Unlock()
	return old
}
func (s *Server) End(id string) {
	for _, sess := range s.stopSessions(id) {
		s.send(sess.conn, map[string]string{"t": "ended"})
		sess.conn.Close()
	}
}

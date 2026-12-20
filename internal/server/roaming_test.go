package server

// A phone moving between Wi-Fi repeaters leaves "zombie" connections and
// may lose keystrokes in flight. These tests check that the computer
// replaces dead connections at once and types every keystroke exactly once.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/remigl/tapis/internal/input"
)

func startServerWith(t *testing.T, opts ...func(*Config)) (*Server, string, *logBuf) {
	t.Helper()
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	events := &logBuf{}
	cfg := Config{Port: port, Dir: t.TempDir(), Injector: &input.Logger{W: events},
		Web: fstest.MapFS{"index.html": {Data: []byte("ok")}}, Log: log.New(&logBuf{}, "", 0)}
	for _, o := range opts {
		o(&cfg)
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	startFixture(t, s, ctx)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	for i := 0; i < 50; i++ {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	return s, addr, events
}

func authed(t *testing.T, addr, id, key, sid string) (net.Conn, *bufio.Reader, map[string]any) {
	t.Helper()
	c, br, st := wsOpen(addr, "", "https://"+addr)
	if st != 101 {
		t.Fatalf("upgrade status %d", st)
	}
	b, _ := json.Marshal(map[string]string{"t": "auth", "id": id, "key": key, "sid": sid})
	c.Write(maskedFrame(1, b))
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		_, msg := readFrame(br)
		var m map[string]any
		json.Unmarshal([]byte(msg), &m)
		if m["t"] == "ok" {
			return c, br, m
		}
		if m["t"] == "" || m["t"] == nil || m["t"] == "error" {
			t.Fatalf("auth failed: %q", msg)
		}
	}
}

func typedText(events *logBuf) string {
	var out strings.Builder
	for _, m := range regexp.MustCompile(`type "([^"]*)"`).FindAllStringSubmatch(events.String(), -1) {
		out.WriteString(m[1])
	}
	return out.String()
}

func TestRoamingKeepsKeystrokesExactlyOnce(t *testing.T) {
	s, addr, events := startServerWith(t)
	dev, key, _ := s.Store.AddBound("phone", "127.0.0.1")
	const sid = "page-123456"

	c1, br1, ok := authed(t, addr, dev.ID, key, sid)
	if ok["q"] != float64(0) {
		t.Fatalf("new stream should start at 0, got %v", ok["q"])
	}
	for i, txt := range []string{"a", "b"} {
		c1.Write(maskedFrame(1, []byte(fmt.Sprintf(`{"t":"text","s":%q,"q":%d}`, txt, i+1))))
	}
	c1.Write(maskedFrame(1, []byte(`{"t":"ping"}`)))
	c1.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		_, msg := readFrame(br1)
		if strings.Contains(msg, `"pong"`) {
			if !strings.Contains(msg, `"q":2`) {
				t.Fatalf("pong should acknowledge 2: %s", msg)
			}
			break
		}
	}

	// The phone changes repeater: c1 goes silent (not closed), and the same
	// page reconnects: its old session must be replaced at once.
	c2, _, ok := authed(t, addr, dev.ID, key, sid)
	defer c2.Close()
	if ok["q"] != float64(2) {
		t.Fatalf("reconnection should report 2 keystrokes received, got %v", ok["q"])
	}
	// The phone resends what it is unsure about (2) and continues (3).
	c2.Write(maskedFrame(1, []byte(`{"t":"text","s":"b","q":2}`)))
	c2.Write(maskedFrame(1, []byte(`{"t":"text","s":"c","q":3}`)))
	time.Sleep(300 * time.Millisecond)
	if got := typedText(events); got != "abc" {
		t.Fatalf("typed %q, want %q", got, "abc")
	}
	// The dead connection was closed by the computer.
	c1.SetReadDeadline(time.Now().Add(time.Second))
	for i := 0; ; i++ { // skip messages already queued, then expect the close
		op, _ := readFrame(br1)
		if op == 0x88 {
			break
		}
		if op == 0 { // read error: must be "closed", not a timeout
			if _, err := br1.ReadByte(); err != nil && strings.Contains(err.Error(), "timeout") {
				t.Fatal("old connection still open")
			}
			break
		}
		if i > 20 {
			t.Fatal("old connection not closed")
		}
	}
}

func TestDeadConnectionsDoNotBlockReconnection(t *testing.T) {
	s, addr, _ := startServerWith(t)
	dev, key, _ := s.Store.AddBound("phone", "127.0.0.1")
	// Several repeater changes in a row, each leaving a dead connection.
	var zombies []net.Conn
	for i := 0; i < maxConnsPerIP; i++ {
		c, _, _ := authed(t, addr, dev.ID, key, fmt.Sprintf("page-%08d", i))
		zombies = append(zombies, c)
	}
	defer func() {
		for _, c := range zombies {
			c.Close()
		}
	}()
	time.Sleep(staleAfter + 300*time.Millisecond)
	c, _, _ := authed(t, addr, dev.ID, key, "page-final")
	c.Close()
}

func TestBinaryMessages(t *testing.T) {
	s, addr, events := startServerWith(t)
	dev, key, _ := s.Store.AddBound("phone", "127.0.0.1")
	c, br, _ := authed(t, addr, dev.ID, key, "page-binary")
	defer c.Close()
	c.Write(maskedFrame(2, []byte{binMove, 0xFB, 0xFF, 0x07, 0x00}))      // move -5, 7
	c.Write(maskedFrame(2, []byte{binScroll, 0x88, 0xFF, 0x00, 0x00}))    // scroll -120, 0
	c.Write(maskedFrame(2, append([]byte{binText, 1, 0, 0, 0}, "é!"...))) // text #1
	c.Write(maskedFrame(2, append([]byte{binText, 1, 0, 0, 0}, "é!"...))) // duplicate: ignored
	c.Write(maskedFrame(2, []byte{0x7F, 1, 2}))                           // unknown: ignored
	c.Write(maskedFrame(2, []byte{binPing}))
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		op, msg := readFrame(br)
		if op == 0x82 && len(msg) == 5 && msg[0] == binPong {
			if msg[1] != 1 {
				t.Fatalf("pong acknowledges %d, want 1", msg[1])
			}
			break
		}
		if op == 0 {
			t.Fatal("no binary pong")
		}
	}
	time.Sleep(100 * time.Millisecond)
	ev := events.String()
	for _, want := range []string{"move -5 7", "scroll -120 0", `type "é!"`} {
		if !strings.Contains(ev, want) {
			t.Errorf("missing %q in %q", want, ev)
		}
	}
	if strings.Count(ev, "type") != 1 {
		t.Errorf("duplicate text typed: %q", ev)
	}
}

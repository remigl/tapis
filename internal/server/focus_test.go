package server

import (
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"
)

type switchFocus struct{ on atomic.Bool }

func (f *switchFocus) Editable(bool) bool { return f.on.Load() }
func (f *switchFocus) Close()             {}

// After every click the phone learns quickly whether a text field was hit
// (to open or close its keyboard), even for clicks in quick succession.
func TestFocusAfterClicks(t *testing.T) {
	fake := &switchFocus{}
	s, addr, _ := startServerWith(t, func(c *Config) { c.Focus = fake })
	dev, key, _ := s.Store.AddBound("phone", "127.0.0.1")
	c, br, ok := authed(t, addr, dev.ID, key, "page-focus")
	defer c.Close()
	if ok["focus"] != true {
		t.Fatal("server should announce text-field detection")
	}
	c.Write(maskedFrame(1, []byte(`{"t":"prefs","focus":true}`)))
	time.Sleep(100 * time.Millisecond)

	wait := func(want bool, within time.Duration) time.Duration {
		t.Helper()
		start := time.Now()
		c.SetReadDeadline(start.Add(within))
		for {
			_, msg := readFrame(br)
			if msg == "" {
				t.Fatalf("no focus=%v answer within %v", want, within)
			}
			var m map[string]any
			json.Unmarshal([]byte(msg), &m)
			if m["t"] == "focus" && m["edit"] == want && m["click"] == true {
				return time.Since(start)
			}
		}
	}
	click := func() { c.Write(maskedFrame(1, []byte(`{"t":"btn","b":"left","a":"click"}`))) }

	fake.on.Store(true)
	click()
	if d := wait(true, 600*time.Millisecond); d > 400*time.Millisecond {
		t.Errorf("text field reported after %v", d)
	}
	fake.on.Store(false)
	click()
	wait(false, 800*time.Millisecond)
	// Two clicks close together: the second one must be answered too.
	click()
	time.Sleep(300 * time.Millisecond)
	fake.on.Store(true)
	click()
	wait(true, 800*time.Millisecond)
}

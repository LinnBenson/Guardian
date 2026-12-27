package main

import (
	"testing"
	"time"
)

func TestChangeReview(t *testing.T) {
	t0 := time.Now()
	prior := Node{Name: "demo", IP: "192.0.2.2", Port: 7000, Token: "old", Rules: []Rule{{Name: "rdp", Local: 3389, Remote: 13389}}}
	n := prior
	n.Token = "new"
	h := Health{Online: true, RDP: true, Session: true}
	s := State{PID: 2}
	w := changeWatch{started: t0, prior: &prior}
	for _, sec := range []int{2, 17, 32, 47, 62, 77, 92} {
		got := w.decision(t0.Add(time.Duration(sec)*time.Second), s, n, h)
		want := ""
		if sec == 47 {
			want = "retry"
			w.retried = true
			w.failed = 0
		}
		if sec == 92 {
			want = "rollback"
		}
		if got != want {
			t.Fatalf("%d %s", sec, got)
		}
	}
	for _, v := range []State{{PID: 2, Connected: true}, {PID: 2, RDP: true}} {
		w.failed = 5
		if w.decision(t0.Add(110*time.Second), v, n, h) != "" {
			t.Fatal("live connection must survive")
		}
	}
	h.Online = false
	w.failed = 5
	if w.decision(t0.Add(111*time.Second), s, n, h) != "" || w.failed != 0 {
		t.Fatal("offline")
	}
	h.Online = true
	w.failed = 4
	if w.decision(t0.Add(130*time.Second), s, prior, h) != "" {
		t.Fatal("unrelated change rolled back")
	}
	if w.decision(t0.Add(190*time.Second), s, n, h) != "expire" {
		t.Fatal("expired recovery")
	}
	if !safeFallback(prior, n) {
		t.Fatal("token recovery")
	}
	n.Rules = nil
	if safeFallback(prior, n) {
		t.Fatal("removed rule")
	}
	n = prior
	n.Paused = true
	if safeFallback(prior, n) {
		t.Fatal("paused")
	}
	n = prior
	n.IP = "192.0.2.3"
	if safeFallback(prior, n) {
		t.Fatal("changed server")
	}
}
func TestChangeRespectsStop(t *testing.T) {
	old, watch := cfg, changes
	defer func() { cfg = old; changes = watch }()
	for _, maint := range []bool{false, true} {
		cfg = defaults()
		cfg.Stopped = !maint
		changes = map[string]*changeWatch{"demo": {}}
		if reviewChanges(nil, Health{}, maint, time.Now()) || len(changes) != 0 {
			t.Fatal("manual stop ignored")
		}
	}
}

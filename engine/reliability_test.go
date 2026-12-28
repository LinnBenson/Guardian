package main

import (
	"context"
	"errors"
	"golang.org/x/sys/windows"
	"io"
	"net"
	"os"
	"testing"
	"time"
)

func TestHelperRetryWindow(t *testing.T) {
	t.Chdir(t.TempDir())
	if e := os.Mkdir("data", 0700); e != nil {
		t.Fatal(e)
	}
	now := time.Now().Truncate(time.Second)
	r := proxyRule{"v4tov4", "127.0.0.1", "10.0.0.2", 80, 80}
	rules := map[string]proxyRule{r.key(): r}
	row := proxyReport{proxyRule: r, Status: "未监听"}
	held := helperRetries{}
	start := now
	for i, mins := range []int{30, 60, 180, 360, 360, 360} {
		if helperCooldown(now) {
			t.Fatalf("early limit %d", i)
		}
		held.deferRules(rules, now)
		if err := backupHelper(rules, now, held); err != nil {
			t.Fatal(err)
		}
		snap, e := readHelperSnapshot(now)
		if e != nil {
			t.Fatal(e)
		}
		held = snap.Retries
		now = now.Add(time.Duration(mins) * time.Minute)
		if !holdRecovery(held, row, false, now.Add(-time.Second)) || holdRecovery(held, row, false, now) {
			t.Fatal("backoff", i)
		}
	}
	if !helperCooldown(start.Add(23*time.Hour)) || helperCooldown(start.Add(24*time.Hour)) {
		t.Fatal("rolling quota")
	}
	row.Listening = true
	holdRecovery(held, row, false, now)
	if e := saveClearedRetries(held); e != nil {
		t.Fatal(e)
	}
	snap, e := readHelperSnapshot(start.Add(23 * time.Hour))
	if e != nil || len(snap.Retries) != 0 || len(snap.Attempts) != 6 || snap.Rules[r.key()] != r {
		t.Fatal("snapshot", e)
	}
}

func TestAutomaticWiFiEvidence(t *testing.T) {
	t.Chdir(t.TempDir())
	os.Mkdir("data", 0700)
	old, events := wifiHistory, logs
	defer func() { wifiHistory = old; logs = events }()
	wifiHistory = map[string]profileResult{}
	a := wlanTarget{Name: "home"}
	a.ID.Data1 = 5
	b := a
	b.ID.Data1 = 6
	orig := originalProfile(wifiInfo{Current: a.Name, currentID: a.ID}, []wlanTarget{b, a})
	if orig == nil || *orig != a {
		t.Fatal("wrong original adapter")
	}
	for _, mode := range []string{"other", "changed", "verified"} {
		current := "home"
		waited := false
		stopped := runWiFiPlan([]wlanTarget{a}, func() bool { return true }, func() bool { return waited }, func(wlanTarget) bool { return true }, func(wlanTarget) string { return current }, func() { waited = true }, func(wlanTarget) bool {
			if mode == "changed" {
				current = "different"
			}
			return mode != "other"
		})
		if !stopped {
			t.Fatal("unexpected fallback")
		}
		if (wifiHistory[a.Name].Success == 1) != (mode == "verified") {
			t.Fatal(mode)
		}
	}
	calls, ticks := 0, 0
	current := a.Name
	ok := restoreOriginal(a, func() bool { return true }, func(wlanTarget) string { return current }, func(wlanTarget) bool { calls++; current = a.Name; return true }, func() {
		ticks++
		if ticks == 2 {
			current = "late"
		}
	})
	if !ok || calls != 2 || current != a.Name {
		t.Fatal("late association", calls)
	}
}

func TestExitAndWatchGuards(t *testing.T) {
	w := &Worker{endpoint: "test:6000"}
	retiring[w] = "old"
	defer delete(retiring, w)
	if !pendingExit("old", "other") || !pendingExit("new", w.endpoint) || pendingExit("new", "other") {
		t.Fatal("handover")
	}
	if stopRejected(nil) || stopRejected(windows.ERROR_SERVICE_REQUEST_TIMEOUT) || !stopRejected(errors.New("denied")) {
		t.Fatal("watch cooldown")
	}
}
func tcpPair115(t *testing.T) (*net.TCPConn, *net.TCPConn) {
	t.Helper()
	l, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	c, e := net.DialTimeout("tcp4", l.Addr().String(), 2*time.Second)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { c.Close() })
	s, e := l.AcceptTCP()
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	c.SetDeadline(time.Now().Add(3 * time.Second))
	return c.(*net.TCPConn), s
}
func TestRelayLifetime(t *testing.T) {
	for _, mode := range []string{"cancel", "half-close", "reset"} {
		client, a := tcpPair115(t)
		server, b := tcpPair115(t)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); relayTCP(ctx, a, b) }()
		switch mode {
		case "cancel":
			cancel()
		case "reset":
			client.SetLinger(0)
			client.Close()
		case "half-close":
			client.Write([]byte("request"))
			client.CloseWrite()
			body, e := io.ReadAll(server)
			if e != nil || string(body) != "request" {
				t.Fatal(e, string(body))
			}
			server.Write([]byte("reply"))
			server.CloseWrite()
			body, e = io.ReadAll(client)
			if e != nil || string(body) != "reply" {
				t.Fatal(e, string(body))
			}
		}
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			cancel()
			t.Fatal(mode)
		}
		cancel()
	}
}

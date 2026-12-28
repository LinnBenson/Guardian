package main

import (
	"errors"
	"golang.org/x/sys/windows/svc"
	"os"
	"testing"
	"time"
)

func TestPortStages(t *testing.T) {
	p := portPlan{}
	r := proxyRule{"v4tov4", "127.0.0.1", "10.0.0.2", 80, 80}
	s := proxyReport{proxyRule: r, Status: "未监听"}
	now := time.Now()
	check := func(want repairStage) {
		t.Helper()
		if got := p.step(s, now, true, false); got != want {
			t.Fatalf("stage %v want %v", got, want)
		}
		now = now.Add(30 * time.Second)
	}
	check(observeOnly)
	check(applyRule)
	p.advance(r, applyRule, false, now)
	check(observeOnly)
	now = now.Add(3 * time.Minute)
	check(applyRule)
	p.advance(r, applyRule, true, now)
	check(observeOnly)
	check(rebuildRule)
	p.advance(r, rebuildRule, true, now)
	check(observeOnly)
	check(restartHelper)
	if p.step(s, now, true, true) != applyRule {
		t.Fatal("manual escalation")
	}
	s.Dest = "10.0.0.3"
	check(observeOnly)
	for _, status := range []string{"正常", "目标离线", "地址离线", "转发循环", "端口冲突", "仅查看"} {
		s.Status = status
		check(observeOnly)
		s.Status = "未监听"
		check(observeOnly)
	}
	if p.step(s, now, false, true) != observeOnly || len(p) != 0 {
		t.Fatal("disabled")
	}
}

func TestProxyActivity(t *testing.T) {
	rules := map[string]proxyRule{"a": {Bind: "0.0.0.0", Port: 80}, "b": {Bind: "::1", Port: 443}}
	for row, want := range map[string]bool{
		"TCP 127.0.0.1:80 0.0.0.0:0 LISTENING 77":      false,
		"TCP [::1]:443 [::1]:4567 ESTABLISHED 4":       true,
		"TCP 10.0.0.1:80 10.0.0.2:3456 ESTABLISHED 4":  true,
		"TCP 10.0.0.1:81 10.0.0.2:3456 ESTABLISHED 77": true,
		"TCP 10.0.0.1:81 10.0.0.2:3456 ESTABLISHED 4":  false,
		"TCP 10.0.0.1:80 10.0.0.2:3456 TIME_WAIT 0":    false,
		"TCP invalid": true,
	} {
		if activeProxyTCP(row, rules, 77) != want {
			t.Fatal(row)
		}
	}
}

func TestHelperSnapshot(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("data", 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	rules := map[string]proxyRule{"a": {"v6tov4", "::1", "10.0.0.2", 443, 80}}
	if helperCooldown(now) {
		t.Fatal("unexpected cooldown")
	}
	if err := backupHelper(rules, now, nil); err != nil {
		t.Fatal(err)
	}
	if !helperCooldown(now.Add(29*time.Minute)) || helperCooldown(now.Add(30*time.Minute)) {
		t.Fatal("cooldown")
	}
	if err := os.WriteFile(helperBackup, []byte("{"), 0600); err != nil || !helperCooldown(now) {
		t.Fatal("invalid backup")
	}
}

type fakeHelper struct {
	state         svc.State
	stops, starts int
	denied        bool
}

func (f *fakeHelper) Query() (svc.Status, error) {
	return svc.Status{State: f.state, ProcessId: 7}, nil
}
func (f *fakeHelper) Control(cmd svc.Cmd) (svc.Status, error) {
	f.stops++
	if f.denied || cmd != svc.Stop {
		return svc.Status{}, errors.New("denied")
	}
	f.state = svc.Stopped
	return f.Query()
}
func (f *fakeHelper) Start(...string) error { f.starts++; f.state = svc.Running; return nil }
func TestHelperCycle(t *testing.T) {
	f := &fakeHelper{state: svc.Running}
	wait := func() {}
	if cycleHelper(f, 9, wait) == nil || f.stops != 0 {
		t.Fatal("changed PID")
	}
	if cycleHelper(f, 7, wait) != nil || f.stops != 1 || f.starts != 1 {
		t.Fatal("cycle")
	}
	f.denied = true
	if cycleHelper(f, 7, wait) == nil || f.starts != 1 {
		t.Fatal("stop denied")
	}
}
func TestRecoveryVerification(t *testing.T) {
	before := map[string]proxyReport{"a": {Status: "未监听"}}
	if recoveryProblem(before, before) == "" || recoveryProblem(before, nil) == "" {
		t.Fatal("false positive")
	}
	after := map[string]proxyReport{"a": {Status: "目标离线", Listening: true}}
	if recoveryProblem(before, after) != "" {
		t.Fatal("listener recovered")
	}
	if recoveryProblem(after, before) == "" {
		t.Fatal("lost listener")
	}
}

func TestRecoveryHold(t *testing.T) {
	r := proxyRule{"v4tov4", "127.0.0.1", "10.0.0.2", 80, 80}
	s := proxyReport{proxyRule: r, Status: "未监听"}
	now := time.Now()
	held := helperRetries{}
	held.deferRules(map[string]proxyRule{r.key(): r}, now)
	for range 1000 {
		if !holdRecovery(held, s, false, now) {
			t.Fatal("repeated recovery")
		}
	}
	if holdRecovery(held, s, true, now) || len(held) != 1 {
		t.Fatal("manual retry blocked")
	}
	held.deferRules(map[string]proxyRule{r.key(): r}, now)
	s.Listening = true
	s.Status = "目标离线"
	if holdRecovery(held, s, false, now) || len(held) != 0 {
		t.Fatal("recovered listener still blocked")
	}
	held.deferRules(map[string]proxyRule{r.key(): r}, now)
	s.Listening = false
	s.Status = "未监听"
	s.Dest = "10.0.0.3"
	if holdRecovery(held, s, false, now) || len(held) != 0 {
		t.Fatal("new rule blocked")
	}
}

type failingStart struct {
	fakeHelper
	failures int
}

func (f *failingStart) Start(...string) error {
	if f.starts < f.failures {
		f.starts++
		return errors.New("start failed")
	}
	return f.fakeHelper.Start()
}
func TestHelperBackoff(t *testing.T) {
	for _, n := range []int{1, 2, 100} {
		f := &failingStart{fakeHelper{state: svc.Running}, n}
		ticks := 0
		err := cycleHelper(f, 7, func() { ticks++ })
		if (err != nil) != (n >= 3) || ticks > 40 || ticks < 5 || f.starts != min(n+1, 3) || f.stops != 1 {
			t.Fatalf("failures=%d ticks=%d starts=%d err=%v", n, ticks, f.starts, err)
		}
	}
}

func TestManualPortSignal(t *testing.T) {
	for range 100 {
		portSignal(false)
		portSignal(true)
	}
	select {
	case <-fixPorts:
	default:
		t.Fatal("manual request lost")
	}
	select {
	case <-wakePorts:
	default:
		t.Fatal("refresh lost")
	}
	if len(fixPorts)+len(wakePorts) != 0 {
		t.Fatal("requests not coalesced")
	}
}

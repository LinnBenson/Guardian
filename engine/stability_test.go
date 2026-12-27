package main

import (
	"golang.org/x/sys/windows/svc"
	"os"
	"testing"
	"time"
)

func TestMonotonicPolicyClock(t *testing.T) {
	origin := time.Unix(200000, 0)
	now := elapsedClock(origin, 20*time.Second)
	for _, wall := range []int64{8000, 200000, 400000} {
		if wall-displayTime(200000, now, wall) != 20 {
			t.Fatal(wall)
		}
	}
	v := Timers{Internet: 200000, Stamp: 200020, Uptime: 4000}
	v.resume(300000, 4100)
	if v.Internet != 0 {
		t.Fatal("clock discontinuity counted as outage")
	}
}
func TestTransientDrop(t *testing.T) {
	c := defaults()
	c.Opts[10] = "2 小时"
	var v Timers
	run := func(sec int64, on bool) bool { return v.decide(c, 200000+sec, on, 3, 0, false, false) }
	run(0, true)
	run(7190, false)
	if run(7220, true) || v.Remote != 200030 || run(7249, true) || !run(7250, true) {
		t.Fatal(v)
	}
	run(7300, false)
	run(7390, false)
	if v.Remote != 0 {
		t.Fatal("sustained disconnect did not clear remote outage")
	}
}
func TestSustainedRecovery(t *testing.T) {
	c := defaults()
	v := Timers{Blocked: true}
	for i := 0; i < 100; i++ {
		v.decide(c, 200000, true, 3, 1, false, false)
	}
	if !v.Blocked {
		t.Fatal("burst")
	}
	for i := 1; i <= 5; i++ {
		v.decide(c, 200000+int64(60*i), true, 3, 1, false, false)
	}
	if v.Blocked {
		t.Fatal("stable recovery")
	}
	v = Timers{Blocked: true}
	v.decide(c, 200000, true, 1, 1, false, false)
	v.decide(c, 200500, true, 1, 1, false, false)
	if !v.Blocked {
		t.Fatal("gap")
	}
}
func TestRuntimeCopyRepair(t *testing.T) {
	t.Chdir(t.TempDir())
	os.Mkdir("data", 0700)
	c := defaults()
	if e := c.save(); e != nil {
		t.Fatal(e)
	}
	for _, file := range []string{primarySettings, goodSettings} {
		if e := os.WriteFile(file, []byte("bad"), 0600); e != nil {
			t.Fatal(e)
		}
		if ok, msg := checkCopies(c); !ok || msg == "" {
			t.Fatal(msg)
		}
		if ok, msg := checkCopies(c); !ok || msg != "" {
			t.Fatal("not repaired")
		}
	}
	c.Rev++
	if ok, _ := checkCopies(c); ok {
		t.Fatal("accepted stale pair")
	}
}
func TestSystemResources(t *testing.T) {
	r := readResources()
	if r.Handles == 0 || r.Threads == 0 || r.MB == 0 {
		t.Fatal(r)
	}
	var trend resourceTrend
	trend.observe(10, Resources{MB: 30})
	for _, now := range []int64{40, 100, 160} {
		if trend.observe(now, Resources{MB: 550}) {
			t.Fatal("transient")
		}
	}
	if !trend.observe(220, Resources{MB: 550}) || trend.observe(250, r) {
		t.Fatal("trend")
	}
}
func TestWifiStages(t *testing.T) {
	if wifiStage(290, false) != "connect" || wifiStage(300, false) != "renew" || wifiStage(1800, false) != "renew" || wifiStage(1800, true) != "reset" {
		t.Fatal("stages")
	}
}
func TestGuardServiceIdentity(t *testing.T) {
	s := svc.Status{ProcessId: 88, State: svc.StopPending}
	if !sameHungService(88, s) || sameHungService(89, s) {
		t.Fatal("identity")
	}
	s.State = svc.Stopped
	if sameHungService(88, s) {
		t.Fatal("already stopped")
	}
}

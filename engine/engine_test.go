package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestNetworkDiagnosisRefresh(t *testing.T) {
	old := Health{Checked: 10, IP: "192.0.2.1"}
	if networkChanged(Health{}, old) || networkChanged(old, old) {
		t.Fatal("redundant diagnostic run")
	}
	for _, next := range []Health{
		{IP: old.IP, Online: true},
		{IP: old.IP, Wifi: true},
		{IP: "192.0.2.2"},
	} {
		if !networkChanged(old, next) || !networkChanged(Health{Checked: 20, IP: next.IP, Wifi: next.Wifi, Online: next.Online}, old) {
			t.Fatal("missed network transition", next)
		}
	}
}

func TestPolicy(t *testing.T) {
	c := defaults()
	c.Opts[10] = "2 小时"
	c.Opts[11] = "24 小时"
	base := int64(200000)
	var timer Timers
	run := func(delta int64, on bool, total, up int, session, maint, want bool) {
		if timer.decide(c, base+delta, on, total, up, session, maint) != want {
			t.Fatal(delta, timer)
		}
	}
	run(0, true, 2, 0, false, false, false)
	run(7199, true, 2, 0, false, false, false)
	run(7200, true, 2, 0, true, false, false)
	run(7200, true, 2, 0, false, false, true)
	run(7300, true, 2, 1, false, false, false)
	run(7400, true, 2, 0, false, true, false)
	run(7500, false, 0, 0, false, false, false)
	run(7500+86399, false, 0, 0, false, false, false)
	run(7500+86400, false, 0, 0, false, false, true)
	timer.Blocked = true
	run(100000, false, 0, 0, false, false, false)
	c.Stopped = true
	run(100001, false, 2, 0, false, false, false)
	if timer.Internet != 0 || timer.Remote != 0 {
		t.Fatal("manual stop")
	}
}
func TestValidation(t *testing.T) {
	c := defaults()
	if c.validate() != nil {
		t.Fatal("empty")
	}
	c.Forwards = []Forward{{"A", "127.0.0.1", 1111, "127.0.0.1", 2222, true}, {"B", "127.0.0.1", 2222, "127.0.0.1", 1111, true}}
	if c.validate() == nil {
		t.Fatal("loop")
	}
	c.Forwards[1].To = 8080
	if e := c.validate(); e != nil {
		t.Fatal(e)
	}
	c.Nodes = []Node{{"demo", "192.0.2.2", 7000, "example", false, []Rule{{"RDP", 3389, 13389, ""}}}}
	if e := c.validate(); e != nil {
		t.Fatal(e)
	}
	c.Nodes[0].Rules = append(c.Nodes[0].Rules, Rule{"bad", 44, 13389, ""})
	if c.validate() == nil {
		t.Fatal("duplicate")
	}
}
func TestFrpc(t *testing.T) {
	binaryPath, _ = filepath.Abs("../dist/frpc.exe")
	t.Chdir(t.TempDir())
	os.Mkdir("data", 0700)
	if e := verify(Node{"demo", "192.0.2.2", 7000, "example", false, []Rule{{"RDP", 3389, 13389, ""}}}); e != nil {
		t.Fatal(e)
	}
	c := defaults()
	if e := c.save(); e != nil {
		t.Fatal(e)
	}
	if e := load(); e != nil {
		t.Fatal(e)
	}
}
func TestForward(t *testing.T) {
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	go func() {
		a, e := l.Accept()
		if e == nil {
			defer a.Close()
			fmt.Fprint(a, "ok")
		}
	}()
	h, _ := net.Listen("tcp4", "127.0.0.1:0")
	p := h.Addr().(*net.TCPAddr).Port
	h.Close()
	cfg = defaults()
	cfg.Forwards = []Forward{{"test", "127.0.0.1", p, "127.0.0.1", l.Addr().(*net.TCPAddr).Port, true}}
	syncForwards()
	c, e := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(p), time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	b, e := io.ReadAll(c)
	if e != nil || string(b) != "ok" {
		t.Fatal(e)
	}
	cfg = defaults()
	syncForwards()
}
func TestNotRDP(t *testing.T) {
	l, _ := net.Listen("tcp4", "127.0.0.1:0")
	defer l.Close()
	go func() { a, _ := l.Accept(); defer a.Close(); fmt.Fprint(a, "HTTP/1.1 200 OK\r\n") }()
	if ok, _ := probe("127.0.0.1", l.Addr().(*net.TCPAddr).Port, true); ok {
		t.Fatal("invalid protocol")
	}
}
func TestStartupBurst(t *testing.T) {
	const k = "boot"
	t.Cleanup(func() { delete(failures, k); delete(failureSample, k) })
	for _, x := range []int64{1, 2, 4, 9} {
		if countFailure(k, x, 30, true) {
			t.Fatal("grace")
		}
	}
	for _, x := range []int64{60, 61, 62, 66, 88, 90, 91, 120} {
		countFailure(k, x, 30, false)
	}
	if failures[k] != 3 {
		t.Fatal(failures[k])
	}
}
func TestLocalHost(t *testing.T) {
	for _, v := range []string{"localhost", "db.intra", "127.0.0.1", "192.0.2.4", "::1", "fd00::15"} {
		if !hostValid(v) {
			t.Fatal(v)
		}
	}
	for _, v := range []string{"0.0.0.0", "::", "999.222.0.1", "224.0.0.1", "a..b", "host:80", "https://test", "foo bar", "[::1]"} {
		if hostValid(v) {
			t.Fatal(v)
		}
	}
	binaryPath, _ = filepath.Abs("../dist/frpc.exe")
	t.Chdir(t.TempDir())
	os.Mkdir("data", 0700)
	n := Node{Name: "host", IP: "192.0.2.33", Port: 7000, Rules: []Rule{{"old", 3389, 6001, ""}, {"web", 80, 6002, "web.lan"}, {"ip6", 8080, 6003, "::1"}, {"other", 3389, 6004, "192.0.2.4"}}}
	if e := verify(n); e != nil {
		t.Fatal(e)
	}
	var out struct{ Proxies []struct{ LocalIP string } }
	if e := json.Unmarshal(n.config(), &out); e != nil {
		t.Fatal(e)
	}
	for i, v := range []string{"127.0.0.1", "web.lan", "::1", "192.0.2.4"} {
		if out.Proxies[i].LocalIP != v {
			t.Fatal(i)
		}
	}
	h := Health{Port: 3389, IP: "192.0.2.100"}
	if !localRDP(n.Rules[0], h) || localRDP(n.Rules[3], h) {
		t.Fatal("RDP classification")
	}
}
func TestPortProxyStates(t *testing.T) {
	r := proxyRule{"v4tov4", "192.0.2.11", "10.42.0.33", 8080, 8000}
	owners := map[string]int{}
	ips := map[string]bool{}
	check := func(want string) {
		if got := classify(r, owners, 77, ips).Status; got != want {
			t.Fatalf("%s != %s", got, want)
		}
	}
	check("地址离线")
	ips[r.Bind] = true
	check("未监听")
	owners["0.0.0.0:8080"] = 42
	check("端口冲突")
	owners["192.0.2.11:8080"] = 888
	check("端口冲突")
	owners["192.0.2.11:8080"] = 77
	check("已监听")
	old, _ := matchWSL(r, wslBinding{}, []wslInfo{{"id1", "Ubuntu", r.Dest}})
	if old.ID != "id1" {
		t.Fatal("initial binding")
	}
	_, target := matchWSL(r, old, []wslInfo{{"id2", "Ubuntu", "10.42.0.1"}})
	if target != "" {
		t.Fatal("wrong instance")
	}
	_, target = matchWSL(r, old, []wslInfo{{"id1", "Ubuntu", "10.42.0.1"}})
	if target != "10.42.0.1" {
		t.Fatal("address change")
	}
	ambiguous, _ := matchWSL(r, wslBinding{}, []wslInfo{{"id1", "Ubuntu", r.Dest}, {"id2", "B", r.Dest}})
	if ambiguous.ID != "" {
		t.Fatal("ambiguous")
	}
	r.Dest = "10.42.0.60"
	_, target = matchWSL(r, old, []wslInfo{{"id1", "Ubuntu", "10.42.0.1"}})
	if target != "" {
		t.Fatal("manual target overwritten")
	}
}
func TestSeparateOutages(t *testing.T) {
	c := defaults()
	c.Opts[10] = "2 小时"
	c.Opts[11] = "24 小时"
	var v Timers
	check := func(delta int64, on, want bool) {
		t.Helper()
		if v.decide(c, 200000+delta, on, 3, 0, false, false) != want {
			t.Fatal(delta, v)
		}
	}
	check(0, true, false)
	check(7100, false, false)
	check(7200, false, false)
	check(7100+86399, false, false)
	check(7100+86400, false, true)
	check(94000, true, false)
	check(101200, true, true)
}
func TestRestartCheck(t *testing.T) {
	var p restartCheck
	now := time.Now()
	for _, s := range []struct {
		sec, rev int64
		bad      bool
		want     string
	}{
		{0, 1, true, "warn"}, {59, 1, true, ""}, {60, 1, false, "cancel"},
		{70, 1, true, "warn"}, {130, 2, true, "cancel"},
		{140, 2, true, "warn"}, {200, 2, true, "confirm"}, {201, 2, false, ""},
	} {
		if got := p.step(now.Add(time.Duration(s.sec)*time.Second), s.rev, s.bad); got != s.want {
			t.Fatal(s, got)
		}
	}
}
func TestWatchdogGuards(t *testing.T) {
	if !maintenanceActive(-100, 200, 100) || maintenanceActive(-100, 500, 400) || maintenanceActive(200, 201, 100) || !maintenanceActive(201, 200, 100) {
		t.Fatal("maintenance")
	}
	t.Chdir(t.TempDir())
	if heartbeatStale(uint32(os.Getpid())) {
		t.Fatal("new process with no heartbeat")
	}
}
func TestEncryptedFallback(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("data", 0700); err != nil {
		t.Fatal(err)
	}
	c := defaults()
	c.Rev = 222
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	c.Rev++
	c.Stopped = true
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(primarySettings, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if loadSettings(true) != nil || !usedMirror || !mirrorOK || cfg.Rev != 223 || !cfg.Stopped {
		t.Fatal("latest configuration not recovered")
	}
	if load() != nil || usedMirror {
		t.Fatal("repair failed")
	}
	for _, f := range []string{primarySettings, goodSettings} {
		if err := os.WriteFile(f, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if loadSettings(true) == nil {
		t.Fatal("corrupt pair accepted")
	}
}
func TestResponseGuard(t *testing.T) {
	if !consecutiveMiss("17 100", 17, 280) || consecutiveMiss("17 100", 17, 120) || consecutiveMiss("17 100", 18, 280) || consecutiveMiss("17 100", 17, 990) || consecutiveMiss("invalid", 17, 320) {
		t.Fatal("stale or isolated ping failure")
	}
}
func TestNetworkWarmup(t *testing.T) {
	if !startupGrace(30*time.Second, true) || !startupGrace(time.Minute, false) || startupGrace(time.Minute, true) || startupGrace(2*time.Minute, false) {
		t.Fatal("boot guard")
	}
}
func TestPostRepair(t *testing.T) {
	t.Chdir(t.TempDir())
	os.Mkdir("data", 0700)
	now := time.Now()
	reviews["unit"] = review{now, "test"}
	reviewResult("unit", now.Add(-time.Second), true)
	if len(reviews) != 1 {
		t.Fatal("premature")
	}
	reviewResult("unit", now, false)
	if len(reviews) != 0 || logs[0][3] != true {
		t.Fatal("failed verification not recorded")
	}
}
func TestWiFiPriority(t *testing.T) {
	names := []string{"家里 5G", "absent", "备用"}
	profiles := []wlanTarget{{Name: "备用"}, {Name: "其他"}, {Name: "家里 5G"}}
	plan := wifiOrder(names, profiles)
	if len(plan) != 2 || plan[0].Name != names[0] || plan[1].Name != names[2] {
		t.Fatal(plan)
	}
	if wifiValid(names) != nil || wifiValid([]string{"A", "A"}) == nil || wifiValid([]string{"A\nB"}) == nil {
		t.Fatal("validation")
	}
	c := defaults()
	c.WiFi = names
	t.Chdir(t.TempDir())
	os.Mkdir("data", 0700)
	if c.save() != nil || load() != nil || len(cfg.WiFi) != 3 || cfg.WiFi[0] != names[0] {
		t.Fatal("order not saved")
	}
}
func TestFailoverStopsOnVerifiedInternet(t *testing.T) {
	t.Chdir(t.TempDir())
	os.Mkdir("data", 0700)
	plan := []wlanTarget{{Name: "not saved anymore"}, {Name: "connected but offline"}, {Name: "online"}, {Name: "unused"}}
	calls, waited := 0, 0
	runWiFiPlan(plan, func() bool { return true }, func() bool { return calls == 3 && waited >= 6 }, func(t wlanTarget) bool { calls++; return calls > 1 }, func(t wlanTarget) string { return t.Name }, func() { waited++ }, func(wlanTarget) bool { return true })
	if calls != 3 || waited != 6 {
		t.Fatal(calls, waited)
	}
	runWiFiPlan(plan, func() bool { return false }, func() bool { return false }, func(t wlanTarget) bool { calls++; return true }, nil, nil, func(wlanTarget) bool { return true })
	if calls != 3 {
		t.Fatal("pause must stop switching")
	}
}
func TestColdBootTimers(t *testing.T) {
	v := Timers{Internet: 100, Remote: 100, Blocked: true, LastBoot: 90, Good: 9}
	v.onStart(200)
	if v.Internet != 0 || v.Remote != 0 || !v.Blocked || v.LastBoot != 90 || v.Good != 0 {
		t.Fatal(v)
	}
	v.Internet = 230
	v.onStart(200)
	if v.Internet != 230 {
		t.Fatal("service restart lost active outage")
	}
}
func TestTCPAcceptanceIsNotInternet(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, e := l.Accept()
		if e == nil {
			defer c.Close()
			io.WriteString(c, "HTTP/1.1 302 Found\r\n\r\n")
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if tlsProbe(ctx, tlsTarget{address: l.Addr().String()}, 0) {
		t.Fatal("portal classified as usable internet")
	}
}
func TestStartupReport(t *testing.T) {
	t.Chdir(t.TempDir())
	os.Mkdir("data", 0700)
	startupLogged = false
	startupWarning = false
	h := Health{Online: true, RDP: true}
	reportStartup(2*time.Minute, h, 1, 2, 1, 2)
	if startupWarning || startupLogged {
		t.Fatal("premature startup verdict")
	}
	reportStartup(4*time.Minute, h, 1, 2, 1, 2)
	if !startupWarning || startupLogged {
		t.Fatal("failure not recorded")
	}
	reportStartup(5*time.Minute, h, 2, 2, 2, 2)
	if !startupLogged {
		t.Fatal("recovery not recorded")
	}
}

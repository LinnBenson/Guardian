package main

import (
	"context"
	"encoding/json"
	"fmt"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"net"
	"net/http"

	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	atom "sync/atomic"
	"time"
	"unsafe"
)

type Health struct {
	ClockUnsafe, ClientMissing                                  bool
	FreeGB                                                      float64
	MemoryLoad                                                  byte
	DirectVia                                                   string
	DirectUnknown                                               bool
	sampled                                                     time.Time
	rdpVerified                                                 bool
	Public, Control, FRP, PathFailure, Guarded                  bool
	Recovery                                                    string
	Resources                                                   Resources
	Warming, Pending, Blocked                                   bool
	Cooldown                                                    int64
	Sleep                                                       string
	Online, RDP, Session, Disk, Task, Admin, Wifi, Auto, Memory bool
	Port                                                        int
	Checked, Heartbeat, NetSince, RemoteSince                   int64
	IP                                                          string
	LastAction                                                  string
}

var health Health
var stats = map[string]State{}

type Timers struct {
	Stamp, Uptime                                                   int64
	Internet, Remote, LastBoot                                      int64
	Blocked                                                         bool
	Good                                                            int
	Stable, LastSample, RemotePause, NetPause, LinkSince, DownSince int64
	Attempts                                                        map[string]int64
}

func (t *Timers) resume(now, up int64) {
	boot := now - up
	if t.Stamp != 0 && t.Uptime > 0 {
		drift := now - t.Stamp - (up - t.Uptime)
		if up < t.Uptime || abs(drift) > 10 {
			t.Internet, t.Remote, t.NetPause, t.RemotePause = 0, 0, 0, 0
			t.Attempts = nil
			if t.LastBoot > 0 && now < t.LastBoot {
				t.LastBoot = now
			}
		}
	}
	t.onStart(boot)
}
func (t *Timers) onStart(boot int64) {
	if t.Internet > 0 && t.Internet < boot {
		t.Internet = 0
	}
	if t.Remote > 0 && t.Remote < boot {
		t.Remote = 0
	}
	t.Good = 0
	t.Stable, t.LastSample, t.LinkSince, t.DownSince = 0, 0, 0, 0
	if t.Remote == 0 {
		t.RemotePause = 0
	}
	if t.Internet == 0 {
		t.NetPause = 0
	}
}

var timers Timers
var failures = map[string]int{}
var failureSample = map[string]int64{}

func countFailure(key string, now, seconds int64, grace bool) bool {
	if grace || (failureSample[key] > 0 && now >= failureSample[key] && now-failureSample[key] < seconds) {
		return false
	}
	failureSample[key] = now
	failures[key]++
	return true
}

var first = time.Now()

func bootID() int64 { return policyNow() - uptimeSeconds() }
func remoteSession() bool {
	var a *windows.WTS_SESSION_INFO
	var n uint32
	if windows.WTSEnumerateSessions(0, 0, 1, &a, &n) != nil {
		return true
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(a)))
	for _, s := range unsafe.Slice(a, n) {
		if s.State == 0 && s.SessionID != 0 && !strings.EqualFold(windows.UTF16PtrToString(s.WindowStationName), "console") {
			return true
		}
	}
	return false
}
func rdpPort() int {
	k, e := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Terminal Server\WinStations\RDP-Tcp`, registry.QUERY_VALUE)
	if e == nil {
		defer k.Close()
		p, _, e := k.GetIntegerValue("PortNumber")
		if e == nil && port(int(p)) {
			return int(p)
		}
	}
	return 3389
}
func inspectLocal(h *Health) {
	h.Resources = readResources()
	h.Sleep = sleepPolicy()
	h.Port = rdpPort()
	h.Session = remoteSession()
	h.RDP, _ = probe("127.0.0.1", h.Port, true)
	h.Admin = windows.GetCurrentProcessToken().IsElevated()
	var free uint64
	if windows.GetDiskFreeSpaceEx(nil, &free, nil, nil) == nil {
		h.FreeGB = float64(free) / (1 << 30)
		h.Disk = free > 1024*1024*1024
	}
	var mem [64]byte
	mem[0] = 64
	ok, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&mem[0])))
	h.MemoryLoad = mem[4]
	h.Memory = ok != 0 && mem[4] < 95
	_, e := os.Stat(filepath.Join(os.Getenv("SystemRoot"), "System32", "Tasks", "GuardianFRP Recovery"))
	h.Task = e == nil
	m, e := mgr.Connect()
	if e == nil {
		defer m.Disconnect()
		s, e := m.OpenService("GuardianFRP")
		if e == nil {
			c, e := s.Config()
			h.Auto = e == nil && c.StartType == mgr.StartAutomatic
			s.Close()
		}
	}
	h.Wifi = wirelessConnected()
	a, _ := net.Interfaces()
	ips := []string{}
	for _, d := range a {
		if d.Flags&net.FlagUp == 0 || d.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := d.Addrs()
		for _, v := range addrs {
			ip, _, _ := net.ParseCIDR(v.String())
			if ip.To4() != nil && !ip.IsLinkLocalUnicast() {
				ips = append(ips, ip.String())
			}
		}
	}
	h.IP = strings.Join(ips, ", ")
}

var web = &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func pulse(u string, until int64, reported bool) {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return
	}
	if until != 0 {
		req.Header.Set("X-Guardian-Maintenance", fmt.Sprint(until))
	}
	if reported {
		req.Header.Set("X-Guardian-Alert", "remote")
	}
	r, e := web.Do(req)
	if r != nil {
		r.Body.Close()
	}
	if e == nil && r.StatusCode/100 == 2 {
		lock.Lock()
		health.Heartbeat = time.Now().Unix()
		lock.Unlock()
	} else {
		record("外部监测", "心跳发送失败", true)
	}
}
func interval(v any) int64                 { var i int64; fmt.Sscanf(fmt.Sprint(v), "%d", &i); return i }
func expired(since, now, hours int64) bool { return hours > 0 && since > 0 && now-since >= hours*3600 }
func mark(since *int64, now int64, bad bool) {
	if !bad {
		*since = 0
	} else if *since == 0 || *since > now {
		*since = now
	}
}

// Policy timestamps advance with elapsed time. Wall time is only for presentation.
func policyNow() int64 { return elapsedClock(first, time.Since(first)) }
func elapsedClock(origin time.Time, elapsed time.Duration) int64 {
	return origin.Unix() + int64(elapsed/time.Second)
}
func displayTime(start, now, wall int64) int64 {
	if start == 0 {
		return 0
	}
	return wall - (now - start)
}

// A brief change pauses the outage. Never count the gap or reboot during it.
func outage(start, pause *int64, now int64, bad bool) {
	if *start > now || *pause > now {
		*start, *pause = 0, 0
	}
	if *pause != 0 && now-*pause >= 90 {
		*start, *pause = 0, 0
	}
	if bad {
		if *pause != 0 {
			*start += now - *pause
			*pause = 0
		}
		mark(start, now, true)
	} else if *start != 0 && *pause == 0 {
		*pause = now
	}
}
func (t *Timers) decide(c Config, now int64, online bool, targets, reachable int, session, maintenance bool) bool {
	if maintenance || c.Stopped {
		t.Internet, t.Remote, t.NetPause, t.RemotePause, t.Stable, t.DownSince, t.LinkSince = 0, 0, 0, 0, 0, 0, 0
		return false
	}
	if now-t.LastSample > 120 || now < t.LastSample {
		t.Stable = 0
	}
	t.LastSample = now
	mark(&t.LinkSince, now, online)
	mark(&t.DownSince, now, !online)
	outage(&t.Internet, &t.NetPause, now, !online)
	if targets == 0 {
		t.Remote, t.RemotePause = 0, 0
	} else {
		outage(&t.Remote, &t.RemotePause, now, online && reachable == 0)
	}
	mark(&t.Stable, now, online && (reachable > 0 || targets == 0))
	if t.Stable > 0 && now-t.Stable >= 300 {
		t.Blocked = false
	}
	remote := online && targets > 0 && reachable == 0 && now-t.LinkSince >= 30 && expired(t.Remote, now, interval(c.Opts[10]))
	offline := !online && now-t.DownSince >= 30 && expired(t.Internet, now, interval(c.Opts[11]))
	return !session && !t.Blocked && now-t.LastBoot >= 86400 && (remote || offline)
}
func cooling(key string, now, seconds int64) bool {
	prev := timers.Attempts[key]
	return prev > 0 && now >= prev && now-prev < seconds
}
func allowed(key string, seconds int64) bool {
	if timers.Attempts == nil {
		timers.Attempts = map[string]int64{}
	}
	now := policyNow()
	if cooling(key, now, seconds) {
		return false
	}
	timers.Attempts[key] = now
	return true
}
func startRDP() {
	m, e := mgr.Connect()
	if e != nil {
		return
	}
	defer m.Disconnect()
	s, e := m.OpenService("TermService")
	if e != nil {
		return
	}
	defer s.Close()
	q, e := s.Query()
	if e == nil && q.State == svc.Stopped && !remoteSession() {
		if s.Start() == nil {
			record("远程桌面", "服务已停止，已请求启动", false)
		} else {
			record("远程桌面", "无法启动，请检查服务启动类型", true)
		}
	}
}
func system(exe string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, filepath.Join(os.Getenv("SystemRoot"), "System32", exe), args...).Run()
}
func localRDP(r Rule, h Health) bool {
	if r.Local != h.Port {
		return false
	}
	host := r.target()
	if strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback() {
		return true
	}
	name, _ := os.Hostname()
	if strings.EqualFold(host, name) {
		return true
	}
	for _, a := range strings.Split(h.IP, ", ") {
		if host == a {
			return true
		}
	}
	return false
}
func check(n Node, s State, h Health, deep bool, links []physicalLink) State {
	s.Tested = true
	s.Local = map[string]bool{}
	s.RDPChecks = map[string]bool{}
	var wg sync.WaitGroup
	var mu sync.Mutex
	slots := make(chan struct{}, 8)
	for _, r := range n.Rules {
		isRDP := localRDP(r, h)
		if !deep && !isRDP {
			continue
		}
		if isRDP {
			s.RDPChecks[r.Name] = false
		}
	}
	for _, r := range n.Rules {
		isRDP := localRDP(r, h)
		if !deep && !isRDP {
			continue
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			local, _ := probe(r.target(), r.Local, false)
			ok, ms := false, 0
			if isRDP && s.Connected && s.Registered[r.Name] {
				ok, ms = remoteProbe(links, n.IP, r.Remote, true)
			}
			mu.Lock()
			defer mu.Unlock()
			s.Local[r.Name] = local
			if ok {
				s.RDP = true
				s.RDPChecks[r.Name] = true
				if s.MS == 0 || ms < s.MS {
					s.MS = ms
				}
			}
		})
	}
	wg.Wait()
	if !s.RDP && s.Connected {
		ok, ms := remoteProbe(links, n.IP, n.Port, false)
		s.MS = ms
		s.Connected = ok
	}
	return s
}

type restartCheck struct {
	due time.Time
	rev int64
}

var pending restartCheck

// Only a probe started after the warning period can confirm a restart.
func (p *restartCheck) step(start time.Time, rev int64, eligible bool) string {
	if !p.due.IsZero() {
		if !eligible || p.rev != rev {
			*p = restartCheck{}
			return "cancel"
		}
		if start.Before(p.due) {
			return ""
		}
		*p = restartCheck{}
		return "confirm"
	}
	if eligible {
		p.rev = rev
		p.due = start.Add(time.Minute)
		return "warn"
	}
	return ""
}

func startupGrace(age time.Duration, online bool) bool {
	return age < 45*time.Second || (!online && age < 2*time.Minute)
}

type review struct {
	when  time.Time
	label string
}

var reviews = map[string]review{}

func reviewLater(key, label string, delay time.Duration) {
	reviews[key] = review{time.Now().Add(delay), label}
	time.AfterFunc(delay, signal)
}
func reviewNetwork(started time.Time, h Health, incomplete bool) {
	reviewResult("/wifi", started, h.Public)
	if !incomplete {
		reviewResult("/wifi-path", started, h.FRP)
	}
}
func reviewResult(key string, started time.Time, ok bool) {
	r, exists := reviews[key]
	if !exists || started.Before(r.when) {
		return
	}
	delete(reviews, key)
	msg := "修复后复检通过"
	if !ok {
		msg = "修复后复检仍未通过，等待下一轮检查"
	}
	finishRepair(key, r.label, msg, ok)
	record(r.label, msg, !ok)
}

var startupLogged, startupWarning bool

func reportStartup(age time.Duration, h Health, connected, total, up, targets int) {
	if startupLogged {
		return
	}
	ready := h.Online && connected == total && up == targets && (targets == 0 || h.RDP)
	if !ready && (age < 3*time.Minute || startupWarning) {
		return
	}
	startupLogged = ready
	startupWarning = !ready
	netState := "正常"
	if !h.Online {
		netState = "尚未确认"
	}
	title := "启动复检通过"
	if !ready {
		title = "启动后仍有异常，将继续恢复"
	}
	record("启动体检", fmt.Sprintf("%s · 耗时 %d 秒，网络%s，节点 %d/%d，RDP 入口通过的节点 %d/%d", title, int(age.Seconds()), netState, connected, total, up, targets), !ready)
}
func measure() {
	started := time.Now()
	lock.Lock()
	c := cfg
	sample := map[string]State{}
	for k, w := range workers {
		sample[k] = w.state()
	}
	generation := map[string]*Worker{}
	for k, w := range workers {
		generation[k] = w
	}
	last := health
	lock.Unlock()
	h := Health{Heartbeat: last.Heartbeat, LastAction: last.LastAction}
	inspectLocal(&h)
	links, known := physicalLinks()
	h.DirectUnknown = !known
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, n := range c.Nodes {
		mu.Lock()
		v, ok := sample[n.Name]
		mu.Unlock()
		if !ok {
			continue
		}
		wg.Go(func() { s := check(n, v, h, c.Opts[8] == true, links); mu.Lock(); sample[n.Name] = s; mu.Unlock() })
	}
	var dateFailure atom.Bool
	via := probeLinks(links, &dateFailure)
	wg.Wait()
	h.DirectVia = via
	internet := via != ""

	h.ClockUnsafe = checkClock(internet, dateFailure.Load(), last.ClockUnsafe)
	h.ClientMissing = !clientReady()
	h.Public = internet
	for _, v := range sample {
		if v.Connected {
			h.Control = true
		}
	}
	if !h.Control && !c.Stopped {
		h.Control = controlReachable(c, links)
	}

	lock.Lock()
	defer lock.Unlock()
	if c.Rev != cfg.Rev {
		return
	}
	incomplete := !known
	for k, w := range generation {
		if w != workers[k] || w.state().PID != sample[k].PID {
			delete(sample, k)
			incomplete = true
		}
	}
	hosts := controlCandidates(c, sample)
	h.FRP = verifiedFRP(sample)
	h.Online = internet || h.FRP
	if incomplete && known {
		time.AfterFunc(5*time.Second, signal)
	}
	now := policyNow()
	timers.Stamp, timers.Uptime = now, uptimeSeconds()
	h.Checked = time.Now().Unix()
	auditRuntime(c, &h, now)
	protectionEvents(last, h)
	maint := leaseActive(c)
	if c.Until != 0 && !maint {
		cfg.Lease = MaintenanceLease{}
		cfg.Until = 0
		policyFlags()
		cfg.Rev++
		cfg.save()
		emit("maint", "维护结束，恢复守护")
		record("维护", "维护已结束，恢复守护", false)
	}
	if networkChanged(last, h) {
		requestLinks()
		requestDiagnosis()
	}
	if last.Checked != 0 && last.Online != h.Online {
		if h.Online {
			record("网络", "联网复检通过，继续检查远程入口", false)
		} else {
			record("网络", "互联网和远程入口暂未通过检测，15 秒后复检", true)
			time.AfterFunc(15*time.Second, signal)
		}
	}
	h.Warming = startupGrace(time.Since(first), h.Online)
	if maint || c.Stopped {
		clear(reviews)
		clear(failures)
		clear(failureSample)
	}
	reviewNetwork(started, h, incomplete)
	reviewResult("/rdp", started, h.RDP)
	var targets, reachable int
	var threshold int
	fmt.Sscanf(c.Heal.Threshold, "连续 %d", &threshold)
	for _, n := range c.Nodes {
		k := n.Name
		s, ok := sample[k]
		if !ok {
			continue
		}
		hasRDP := false
		for _, r := range n.Rules {
			if localRDP(r, h) {
				hasRDP = true
				break
			}
		}
		if hasRDP {
			targets++
			if s.RDP {
				reachable++
			}
		}
		old := stats[k]
		if old.Tested {
			for name, up := range s.Local {
				if prev, ok := old.Local[name]; ok && prev != up {
					msg := " 已恢复本机监听"
					if !up {
						msg = " 本地目标无法连接"
					}
					record(k, name+msg, !up)
				}
			}
		}
		s.History = append(old.History, s.MS)
		if len(s.History) > 76 {
			s.History = s.History[len(s.History)-76:]
		}
		stats[k] = s
		broken := !s.Connected || hasRDP && !s.RDP || len(s.Registered) < len(n.Rules)
		reviewResult("node/"+k, started, !broken && s.PID > 0)
		if broken {
			if !countFailure(k, now, interval(c.Opts[9]), maint || h.Warming || !known) {
				continue
			}
			if failures[k] == threshold {
				msg := "远程入口未通过检查"
				if s.Issue != "" {
					msg = s.Issue
				}
				record(k, msg, true)
				b, _ := json.Marshal(map[string]any{"at": h.Checked, "node": k, "probe": s, "host": h})
				atomic("data/incident-"+n.IP+".json", b)
			}
		} else {
			if failures[k] >= threshold {
				record(k, "远程入口已恢复", false)
			}
			failures[k] = 0
		}
	}
	if !incomplete && !c.Stopped && !maint {
		connected := 0
		for _, v := range sample {
			if v.Connected {
				connected++
			}
		}
		reportStartup(time.Since(first), h, connected, len(sample), reachable, targets)
	}
	if reachable == 1 {
		lastEntrance = now
	} else if reachable > 1 {
		lastEntrance = 0
	}
	if !maint && c.Heal.Forward {
		syncForwards()
	}
	if known && reviewChanges(sample, h, maint, started) {
		signal()
		return
	}
	if !h.ClientMissing && known && !maint && !h.Warming && !wlanActive.Load() && now >= resumeUntil && h.Online && (timers.DownSince == 0 && (timers.LinkSince == 0 || now-timers.LinkSince >= 30)) && !h.Session && c.Opts[6] == true {
		for _, n := range c.Nodes {
			k := n.Name
			v, ok := sample[k]
			if !ok || changes[k] != nil || failures[k] < threshold || v.RDP || strings.Contains(v.Issue, "认证") || v.PID == 0 && c.Opts[7] != true {
				continue
			}
			if !h.RDP && v.Connected && len(v.RDPChecks) > 0 {
				continue
			}
			if len(v.RDPChecks) > 0 && reachable == 0 && protected(now) {
				continue
			}
			if allowed("node/"+k, 300) {
				emit("start", k+" · 单独重连")
				record(k, "连续检测失败，单独重连此节点", true)
				stopWorker(k)
				reconcile()
				reviewLater("node/"+k, k, 25*time.Second)
				break
			}
		}
	}
	if h.RDP {
		failures["/rdp"] = 0
	} else {
		countFailure("/rdp", now, interval(c.Opts[9]), maint || h.Warming)
	}
	if !h.RDP && !maint && !c.Stopped && c.Heal.Rdp && !h.Session && failures["/rdp"] >= threshold && allowed("rdp", interval(c.Heal.Cool)*60) {
		reviewLater("/rdp", "远程桌面", 12*time.Second)
		go startRDP()
	}
	if last.Checked != 0 && last.IP != h.IP {
		record("网络", "本机网络地址发生变化，已复检入口", false)
	}
	if (!h.Disk || !h.Memory) && allowed("resources", 3600) {
		record("资源", "可用磁盘或内存不足", true)

	}
	kind := recoveryKind(internet, h.FRP, hosts)
	if reachable > 0 {
		kind = ""
	}
	unsafeRecovery := h.ClockUnsafe || h.ClientMissing || !mirrorOK
	h.assess(c, now, threshold, kind, unsafeRecovery || h.Warming || maint || c.Stopped || h.Session || incomplete || time.Since(started) > 30*time.Second)

	reboot := false
	if unsafeRecovery {
		timers.decide(c, now, false, 0, 0, h.Session, true)
	} else if known && !h.Warming || maint || c.Stopped {
		if incomplete && !maint && !c.Stopped {
			outage(&timers.Internet, &timers.NetPause, now, !h.Online)
			mark(&timers.DownSince, now, !h.Online)
			mark(&timers.LinkSince, now, h.Online)
			timers.Stable = 0
			outage(&timers.Remote, &timers.RemotePause, now, false)
		} else {
			reboot = timers.decide(c, now, h.Online, targets, reachable, h.Session, maint)
		}
	}
	if timers.RemotePause == 0 {
		h.RemoteSince = displayTime(timers.Remote, now, h.Checked)
	}
	if timers.NetPause == 0 {
		h.NetSince = displayTime(timers.Internet, now, h.Checked)
	}
	if protected(now) || wlanActive.Load() || reachable > 0 {
		reboot = false
	}
	if prev := timers.Attempts["restart-request"]; prev > 0 && now >= prev && now-prev < 900 {
		reboot = false
	}
	switch pending.step(started, cfg.Rev, reboot && time.Since(first) > 3*time.Minute && time.Since(started) < 30*time.Second) {
	case "warn":
		pending.due = time.Now().Add(time.Minute)
		time.AfterFunc(time.Minute, signal)
		record("守护", "持续失联达到阈值，将在一分钟后复检", true)
		reason := "全部远程入口失联"
		since := h.RemoteSince
		if !h.Online {
			reason = "互联网连接中断"
			since = h.NetSince
		}
		if since > 0 {
			reason += " · 已持续 " + (time.Duration(h.Checked-since) * time.Second).String()
		}
		emit("plan", reason+"\n一分钟后复检，仍符合重启条件时将重启电脑")
	case "cancel":
		emit("cancel", "复检条件变化，已取消重启")
		record("守护", "状态已变化，取消自动重启", false)
	case "confirm":
		if !remoteSession() && allowed("restart-request", 900) {
			confirmRestart(now)
		} else {
			emit("cancel", "活动远程会话或重启频率保护生效")
		}
	}
	h.Pending = !pending.due.IsZero()
	h.Blocked = timers.Blocked
	h.Cooldown = max(int64(0), timers.LastBoot+86400-now, timers.Attempts["restart-request"]+900-now)
	if health.Heartbeat > h.Heartbeat {
		h.Heartbeat = health.Heartbeat
	}
	h.sampled = started
	h.rdpVerified = reachable > 0
	health = h
	if !maint && !h.Warming && known && !incomplete {
		observe(c, h, sample, targets, reachable, threshold)
	}
	b, _ := json.Marshal(timers)
	atomic("data/timers.json", b)
	if allowed("clean", 3600) {
		files, _ := filepath.Glob("data/????-??-??.log")
		for _, p := range files {
			if info, e := os.Stat(p); e == nil && time.Since(info.ModTime()) > time.Duration(interval(c.Opts[5]))*24*time.Hour {
				os.Remove(p)
			}
		}
	}
}
func confirmRestart(now int64) {
	previous := timers.LastBoot
	timers.LastBoot = now
	timers.Blocked = true
	b, _ := json.Marshal(timers)
	if atomic("data/timers.json", b) != nil {
		emit("cancel", "无法写入重启保护记录")
		record("守护", "无法保存重启保护记录，本次取消重启", true)
	} else if requestRestart() {
		return
	} else {
		os.Remove("data/reboot.pending")
		emit("failed", "系统未接受重启请求")
		record("守护", "系统未接受重启请求，至少 15 分钟后再复检", true)
	}
	timers.Blocked = false
	timers.LastBoot = previous
}
func requestRestart() bool {
	atomic("data/reboot.pending", []byte(fmt.Sprint(bootID())))
	return system("shutdown.exe", "/r", "/t", "0", "/c", "Guardian 持续失联恢复") == nil
}
func monitor() {
	go func() {
		for {
			lock.Lock()
			u := cfg.Pulse
			until := displayUntil(cfg)
			reported := remoteReported.Load()
			lock.Unlock()
			if u != "" {
				go pulse(u, until, reported)
			}
			time.Sleep(time.Minute)
		}
	}()
	for {
		measure()
		lock.Lock()
		d := interval(cfg.Opts[9])
		watch := cfg.Heal.Watch
		lock.Unlock()
		if watch {
			atomic("data/beat", []byte(fmt.Sprint(uptimeSeconds())))
		} else {
			os.Remove("data/beat")
		}
		select {
		case <-trigger:
		case <-time.After(time.Duration(d) * time.Second):
		}
	}
}

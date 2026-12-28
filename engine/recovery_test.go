package main

import (
	"net"
	"os"
	"testing"
	"time"
)

func TestOutageSampling(t *testing.T) {
	var w failureWindow
	for _, n := range []int64{0, 0, 3, 8, 15, 30, 44} {
		if w.observe("offline", n, 3, 45) {
			t.Fatal("过早切换", n)
		}
	}
	if !w.observe("offline", 45, 3, 45) {
		t.Fatal("持续失联没有触发")
	}
	for _, n := range []int64{46, 61, 76, 91} {
		if w.observe("", n, 3, 45) || w.observe("offline", n, 3, 45) {
			t.Fatal("恢复后未清零")
		}
	}
	if w.observe("offline", 300, 3, 45) || w.Count != 1 {
		t.Fatal("唤醒后沿用旧样本")
	}
	for _, n := range []int64{301, 346, 391, 436, 480} {
		if w.observe("path", n, 5, 180) {
			t.Fatal("线路过早切换")
		}
	}
	if !w.observe("path", 481, 5, 180) {
		t.Fatal("线路未重试")
	}
}
func TestAssociatedWithoutInternet(t *testing.T) {
	t.Chdir(t.TempDir())
	os.Mkdir("data", 0700)
	old := wifiHistory
	wifiHistory = map[string]profileResult{}
	defer func() { wifiHistory = old }()
	plan := []wlanTarget{{Name: "已关联"}, {Name: "弱信号"}, {Name: "备用"}, {Name: "不应切换"}}
	p := profileResult{}.result(false, 100).result(false, 220)
	if p.RetryAfter != 520 {
		t.Fatal(p)
	}
	wifiHistory["弱信号"] = p
	order := eligibleProfiles(plan, wifiHistory, 300, "已关联")
	if len(order) != 2 || order[0].Name != "备用" {
		t.Fatal(order)
	}
	calls, wait := 0, 0
	runWiFiPlan(order, func() bool { return true }, func() bool { return wait >= 4 }, func(wlanTarget) bool { calls++; return true }, func(wlanTarget) string { return "备用" }, func() { wait++ }, func(wlanTarget) bool { return true })
	if calls != 1 || wait != 4 || wifiHistory["备用"].Success != 1 {
		t.Fatal(calls, wait)
	}
	wifiHistory = nil
	loadProfileHistory()
	if wifiHistory["备用"].Success != 1 {
		t.Fatal("历史丢失")
	}
	if len(eligibleProfiles(plan, wifiHistory, 520, "已关联")) != 3 {
		t.Fatal("冷却未释放")
	}
}
func TestRecoveryEvidence(t *testing.T) {
	if recoveryKind(true, false, 1) != "" || recoveryKind(true, false, 2) != "path" || recoveryKind(false, true, 0) != "" || recoveryKind(false, false, 0) != "offline" {
		t.Fatal("故障归因")
	}
	c := Config{Nodes: []Node{{Name: "a", IP: "a"}, {Name: "b", IP: "a"}}}
	m := map[string]State{"a": {}, "b": {}}
	if controlCandidates(c, m) != 1 {
		t.Fatal("重复地址")
	}
	c.Nodes[1].IP = "b"
	m["a"] = State{RDP: true}
	if controlCandidates(c, m) != 0 {
		t.Fatal("最后一个入口")
	}
	old, until := lastEntrance, resumeUntil
	defer func() { lastEntrance = old; resumeUntil = until }()
	lastEntrance = 100
	resumeUntil = 0
	if !protected(189) || protected(190) {
		t.Fatal("入口保护")
	}
	resumeUntil = 300
	if !protected(280) {
		t.Fatal("唤醒保护")
	}
}

func TestConnectionEvidence(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, e := ln.Accept(); e == nil {
			c.Close()
		}
	}()
	c := Config{Nodes: []Node{{IP: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port}}}
	if !controlReachable(c, nil) {
		t.Fatal("回环端口未响应")
	}
	state := State{Tested: true}
	ready := func() bool { return verifiedFRP(map[string]State{"n": state}) }
	if ready() || recoveryKind(false, ready(), 1) != "offline" {
		t.Fatal("TCP 被误判为 FRP")
	}
	state.Connected = true
	if ready() {
		t.Fatal("仅登录")
	}
	state.Registered = map[string]bool{"web": true}
	if !ready() {
		t.Fatal("已注册的非 RDP 节点")
	}
	state.RDPChecks = map[string]bool{"desktop": false}
	if ready() {
		t.Fatal("RDP 回测失败")
	}
	state.RDP = true
	if !ready() {
		t.Fatal("RDP 回测成功")
	}
}
func TestWiFiReviewByCause(t *testing.T) {
	t.Chdir(t.TempDir())
	os.Mkdir("data", 0700)
	before, oldLogs := reviews, logs
	defer func() { reviews = before; logs = oldLogs }()
	logs = nil
	reviews = map[string]review{"/wifi": {label: "public"}, "/wifi-path": {label: "path"}}
	h := Health{Public: true, Control: true, Online: true}
	reviewNetwork(time.Now(), h, true)
	if len(logs) != 1 || logs[0][3] != false || len(reviews) != 1 {
		t.Fatal(logs, reviews)
	}
	reviewNetwork(time.Now(), h, false)
	if len(logs) != 2 || logs[0][1] != "path" || logs[0][3] != true {
		t.Fatal(logs)
	}
}
func TestReturnAfterMissingSample(t *testing.T) {
	t.Chdir(t.TempDir())
	os.Mkdir("data", 0700)
	c := defaults()
	h := Health{Public: true, Online: true, PathFailure: false}
	permitted := func() bool { return canContinueWiFi(c, c.Rev, h, true, false) }
	original := wlanTarget{Name: "原热点"}
	original.ID.Data1 = 123
	current := "备用"
	count := 0
	connect := func(target wlanTarget) bool {
		if target != original {
			t.Fatal("回退网卡错误")
		}
		count++
		if count == 2 {
			current = target.Name
		}
		return true
	}
	read := func(wlanTarget) string { return current }
	if !restoreOriginal(original, permitted, read, connect, func() {}) || count != 2 {
		t.Fatal("未重试回退", count)
	}
	current = "备用"
	h.Session = true
	if restoreOriginal(original, permitted, read, connect, func() {}) || count != 2 {
		t.Fatal("会话保护失效")
	}
	h.Session = false
	if canContinueWiFi(c, c.Rev+1, h, true, false) || canContinueWiFi(c, c.Rev, h, true, true) {
		t.Fatal("配置变化或唤醒保护失效")
	}
	h.FRP = true
	if permitted() {
		t.Fatal("恢复后仍回退")
	}
}
func TestNoEarlyBudget(t *testing.T) {
	old, attempts, rev := loss, timers.Attempts, observedRev
	defer func() { loss = old; timers.Attempts = attempts; observedRev = rev }()
	c := defaults()
	c.WiFi = []string{"主", "备"}
	timers.Attempts = map[string]int64{"wifi": 290}
	observedRev = c.Rev
	loss = failureWindow{Kind: "path", First: 100, Last: 265, Count: 8}
	var h Health
	h.assess(c, 300, 3, "path", false)
	if h.Recovery != "切换冷却中" || timers.Attempts["wifi-path"] != 0 {
		t.Fatal("线路冷却被提前占用", h.Recovery)
	}
	markWiFiAttempt(true, "connect", 420)
	if !cooling("wifi-path", 1319, 900) || cooling("wifi-path", 1320, 900) {
		t.Fatal("冷却边界错误")
	}
}
func TestNativeWiFiState(t *testing.T) {
	cards := []wlanInterface{{State: 4}, {State: 1}}
	if !hasConnectedCard(cards) || hasConnectedCard(cards[:1]) || hasConnectedCard(nil) {
		t.Fatal("无线接口状态错误")
	}
}
func TestJitterSequences(t *testing.T) {
	for mask := 0; mask < 256; mask++ {
		var w failureWindow
		streak := 0
		for j := 0; j < 8; j++ {
			k := ""
			if mask&(1<<j) != 0 {
				k = "offline"
				streak++
			} else {
				streak = 0
			}
			if w.observe(k, int64(j*15), 3, 45) != (streak >= 4) {
				t.Fatal(mask, j)
			}
		}
	}
}

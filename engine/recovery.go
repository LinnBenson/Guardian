package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// 事件通知、手动体检会触发额外采样，不能把同一次抖动累计为连续故障。
type failureWindow struct {
	Kind        string
	First, Last int64
	Count       int
}

func (w *failureWindow) observe(kind string, now int64, limit int, duration int64) bool {
	if kind == "" {
		*w = failureWindow{}
		return false
	}
	if w.Kind != kind || now < w.Last || now-w.Last > 120 {
		*w = failureWindow{kind, now, now, 1}
	} else if now-w.Last >= 15 {
		w.Count++
		w.Last = now
	}
	return w.Count >= limit && now-w.First >= duration
}

var loss failureWindow
var observedRev int64
var lastEntrance int64
var resumeUntil int64

func protected(now int64) bool {
	return now < resumeUntil || lastEntrance > 0 && now-lastEntrance < 90
}

// 仅检测已配置且启用的控制端口。登录成功、端口可达、协议回测通过是三种不同证据。
func controlReachable(c Config, links []physicalLink) bool {
	var wg sync.WaitGroup
	results := make(chan bool, len(c.Nodes))
	for _, n := range c.Nodes {
		if !n.Paused {
			wg.Go(func() { ok, _ := remoteProbe(links, n.IP, n.Port, false); results <- ok })
		}
	}
	wg.Wait()
	close(results)
	for ok := range results {
		if ok {
			return true
		}
	}
	return false
}
func controlCandidates(c Config, samples map[string]State) int {
	hosts := map[string]bool{}
	for _, n := range c.Nodes {
		if n.Paused {
			continue
		}
		s, ok := samples[n.Name]
		if !ok || s.Connected || s.RDP || strings.Contains(s.Issue, "认证") {
			return 0
		}
		hosts[n.IP] = true
	}
	return len(hosts)
}

// 控制端口可接收 TCP 连接不代表已登录。存在本机 RDP 规则时要求协议回测通过。
func verifiedFRP(samples map[string]State) bool {
	for _, s := range samples {
		if s.RDP {
			return true
		}
		if !s.Tested || !s.Connected || len(s.RDPChecks) != 0 {
			continue
		}
		for _, registered := range s.Registered {
			if registered {
				return true
			}
		}
	}
	return false
}
func recoveryKind(public, verified bool, hosts int) string {
	if verified {
		return ""
	}
	if !public {
		return "offline"
	}
	if hosts >= 2 {
		return "path"
	}
	return ""
}
func (h *Health) assess(c Config, now int64, threshold int, kind string, blocked bool) {
	if observedRev != c.Rev {
		loss = failureWindow{}
		observedRev = c.Rev
	}
	if blocked || protected(now) || !c.Heal.Wifi {
		kind = ""
	}
	limit, wait := max(3, threshold), int64(45)
	if kind == "path" {
		limit = max(limit, 5)
		wait = 180
	}
	ready := false
	if !wlanActive.Load() {
		ready = loss.observe(kind, now, limit, wait)
	}
	h.PathFailure = kind == "path"
	h.Guarded = protected(now) || h.Session
	switch {
	case !c.Heal.Wifi:
		h.Recovery = "自动重连已关闭"
	case h.Guarded:
		h.Recovery = "远程入口或唤醒保护"
	case blocked:
		h.Recovery = "等待有效采样或解除暂停"
	case wlanActive.Load():
		h.Recovery = "正在复检候选网络"
	case kind == "":
		h.Recovery = "无需切换"
	default:
		label := "断网"
		if h.PathFailure {
			label = "多台 FRP 不可达"
		}
		h.Recovery = fmt.Sprintf("%s · %d 次 / %d 秒", label, loss.Count, now-loss.First)
		if loss.Count == 1 && now == loss.First {
			record("网络", label+"，等待连续复检，暂不切换 Wi-Fi", true)
		}
		if !ready {
			time.AfterFunc(15*time.Second, signal)
			return
		}
		// 公网仍正常时限制跨线路试探，避免服务器集体维护引发频繁切换。
		if h.PathFailure && (len(c.WiFi) < 2 || cooling("wifi-path", now, 900)) {
			h.Recovery = "等待备用网络或线路冷却"
			return
		}
		if cooling("wifi", now, 120) || !wlanActive.CompareAndSwap(false, true) {
			h.Recovery = "切换冷却中"
			return
		}
		age := int64(0)
		if !h.PathFailure && timers.DownSince > 0 {
			age = now - timers.DownSince
		}
		reset := age >= 1800 && !cooling("wifi-reset", now, 1800)
		loss = failureWindow{}
		go recoverWiFi(c, age, reset, h.PathFailure)
	}
}

// 仅在 Windows 接受请求后开始计时。选择候选、检查权限、提前取消都不占用额度。
func markWiFiAttempt(path bool, mode string, now int64) {
	lock.Lock()
	defer lock.Unlock()
	if timers.Attempts == nil {
		timers.Attempts = map[string]int64{}
	}
	timers.Attempts["wifi"] = now
	if path {
		timers.Attempts["wifi-path"] = now
	}
	if mode == "reset" {
		timers.Attempts["wifi-reset"] = now
	}
}

type profileResult struct {
	Attempts, Success, Failures int
	LastSuccess, RetryAfter     int64
}

var wifiHistory = map[string]profileResult{}

func (p profileResult) result(ok bool, now int64) profileResult {
	p.Attempts++
	if ok {
		p.Success++
		p.LastSuccess = now
		p.Failures = 0
		p.RetryAfter = 0
	} else {
		p.Failures++
		if p.Failures >= 2 {
			p.RetryAfter = now + min(int64(1800), int64(300)<<(min(p.Failures-2, 3)))
		}
	}
	return p
}
func loadProfileHistory() {
	var m map[string]profileResult
	if b, e := os.ReadFile("data/wifi-results.json"); e == nil && json.Unmarshal(b, &m) == nil && m != nil {
		now := time.Now().Unix()
		for k, r := range m {
			if r.RetryAfter > now+1800 {
				r.RetryAfter = 0
				m[k] = r
			}
		}
		wifiHistory = m
	}
}
func rememberProfile(name string, ok bool) {
	lock.Lock()
	wifiHistory[name] = wifiHistory[name].result(ok, time.Now().Unix())
	b, e := json.Marshal(wifiHistory)
	lock.Unlock()
	if e != nil || atomic("data/wifi-results.json", b) != nil {
		record("网络", "无法保存 Wi-Fi 恢复记录，本次仅在内存保留", true)
	}
}
func eligibleProfiles(plan []wlanTarget, history map[string]profileResult, now int64, current string) []wlanTarget {
	var eligible []wlanTarget
	for _, t := range plan {
		if t.Name != current && history[t.Name].RetryAfter <= now {
			eligible = append(eligible, t)
		}
	}
	return eligible
}

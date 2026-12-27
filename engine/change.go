package main

import (
	"slices"
	"strings"
	"time"
)

// Protected by lock. stopWorker invalidates the observation on replacement.
type changeWatch struct {
	started, last time.Time
	failed        int
	prior         *Node
	retried       bool
}

var changes = map[string]*changeWatch{}
var changeTimer *time.Timer

func scheduleChangeReview() {
	if changeTimer == nil {
		changeTimer = time.AfterFunc(15*time.Second, func() {
			lock.Lock()
			changeTimer = nil
			lock.Unlock()
			signal()
		})
	}
}

// Never reopen a removed or re-targeted tunnel, or reconnect to an old server.
func safeFallback(old, next Node) bool {
	if old.Paused || next.Paused || old.Name != next.Name || old.IP != next.IP || old.Port != next.Port {
		return false
	}
	for _, r := range old.Rules {
		if !slices.Contains(next.Rules, r) {
			return false
		}
	}
	return true
}

func watchChange(name string, prior *Node) {
	if cfg.Stopped || cfg.Until != 0 || workers[name] == nil {
		return
	}
	changes[name] = &changeWatch{started: time.Now(), prior: prior}
	scheduleChangeReview()
}

func (w *changeWatch) decision(now time.Time, s State, n Node, h Health) string {
	if now.Sub(w.started) > 3*time.Minute {
		return "expire"
	}
	if s.Connected && s.PID > 0 && len(s.Registered) == len(n.Rules) && (len(s.RDPChecks) == 0 || s.RDP) {
		return "ok"
	}
	if !h.Online || h.Warming || !h.RDP && len(s.RDPChecks) > 0 || s.Connected || s.RDP {
		w.failed = 0
		return ""
	}
	if now.Sub(w.last) < 10*time.Second {
		return ""
	}
	w.last = now
	w.failed++
	if w.failed < 3 {
		return ""
	}
	age := now.Sub(w.started)
	if strings.Contains(s.Issue, "认证") {
		if w.prior != nil && n.Token != w.prior.Token && age >= 45*time.Second {
			return "rollback"
		}
		return ""
	}
	if age >= 90*time.Second && w.prior != nil && n.Token != w.prior.Token {
		return "rollback"
	}
	if age >= 35*time.Second && !w.retried && s.PID != 0 {
		return "retry"
	}
	return ""
}

func reviewChanges(sample map[string]State, h Health, maint bool, started time.Time) bool {
	if maint || cfg.Stopped {
		clear(changes)
		return false
	}
	for i, n := range cfg.Nodes {
		k := n.Name
		w := changes[k]
		if w == nil {
			continue
		}
		worker := workers[k]
		if worker == nil || n.Paused {
			delete(changes, k)
			continue
		}
		s, ok := sample[k]
		if !ok || started.Before(w.started) {
			continue
		}
		action := w.decision(started, s, n, h)
		switch action {
		case "ok":
			record(k, "变更复检通过，节点已连接，隧道已注册", false)
			delete(changes, k)
			continue
		case "expire":
			record(k, "变更后未完全恢复，请检查节点和隧道状态，常规守护继续运行", true)
			delete(changes, k)
			continue
		case "retry", "rollback":
			current := worker.state()
			if cfg.Opts[6] != true || current.Connected || current.PID != s.PID || current.PID == 0 && cfg.Opts[7] != true {
				continue
			}
			if action == "rollback" {
				if !safeFallback(*w.prior, n) {
					delete(changes, k)
					continue
				}
				next := cfg
				next.Nodes = slices.Clone(cfg.Nodes)
				next.Nodes[i] = *w.prior
				next.Rev++
				if err := next.save(); err != nil {
					record(k, "无法保存回退配置，继续按当前配置守护", true)
					delete(changes, k)
					continue
				}
				cfg = next
				record(k, "变更后持续无法登录，已恢复该节点之前可用的配置", true)
				reconcile()
				reviewLater("node/"+k, k, 25*time.Second)
			} else {
				record(k, "变更后多次检查仍未登录，仅重连此节点一次", true)
				stopWorker(k)
				reconcile()
				w.retried = true
				w.failed = 0
				changes[k] = w
				scheduleChangeReview()
			}
			return true
		}
	}
	if len(changes) > 0 {
		scheduleChangeReview()
	}
	return false
}

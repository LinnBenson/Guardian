package main

import (
	"context"
	"encoding/json"
	"fmt"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type proxyRule struct {
	Kind, Bind, Dest string
	Port, To         int
}
type proxyReport struct {
	proxyRule
	Status, WSL          string
	PID                  int
	Listening, Reachable bool
}
type wslInfo struct{ ID, Name, IP string }
type wslBinding struct {
	ID, Name, IP string
	To           int
}

var reports = map[string]proxyReport{}
var wakePorts = make(chan bool, 1)

func portSignal(force bool) {
	select {
	case wakePorts <- force:
	default:
	}
}
func (r proxyRule) key() string { return fmt.Sprintf("%s|%s|%d", r.Kind, r.Bind, r.Port) }
func winOutput(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	b, e := exec.CommandContext(ctx, filepath.Join(os.Getenv("SystemRoot"), "System32", name), args...).Output()
	return string(b), e
}
func readKind(mode string) (map[string]proxyRule, error) {
	out, e := winOutput("netsh.exe", "interface", "portproxy", "show", mode)
	if e != nil {
		return nil, e
	}
	rules := map[string]proxyRule{}
	for _, l := range strings.Split(out, "\n") {
		c := strings.Fields(l)
		if len(c) != 4 {
			continue
		}
		p, _ := strconv.Atoi(c[1])
		to, _ := strconv.Atoi(c[3])
		if !port(p) || !port(to) {
			continue
		}
		if c[0] == "*" {
			c[0] = "0.0.0.0"
			if mode[1] == '6' {
				c[0] = "::"
			}
		}
		r := proxyRule{mode, c[0], c[2], p, to}
		rules[r.key()] = r
	}
	return rules, nil
}
func tcpOwners() (map[string]int, error) {
	out, e := winOutput("netstat.exe", "-ano", "-p", "tcp")
	if e != nil {
		return nil, e
	}
	v, e := winOutput("netstat.exe", "-ano", "-p", "tcpv6")
	if e != nil {
		return nil, e
	}
	owners := map[string]int{}
	for _, l := range strings.Split(out+"\n"+v, "\n") {
		f := strings.Fields(l)
		if len(f) != 5 || f[0] != "TCP" || (f[2] != "0.0.0.0:0" && f[2] != "[::]:0") {
			continue
		}
		if pid, _ := strconv.Atoi(f[4]); pid > 0 {
			owners[f[1]] = pid
		}
	}
	return owners, nil
}
func helperPID(start bool) int {
	m, e := mgr.Connect()
	if e != nil {
		return 0
	}
	defer m.Disconnect()
	h, e := m.OpenService("iphlpsvc")
	if e != nil {
		return 0
	}
	defer h.Close()
	q, e := h.Query()
	if e != nil {
		return 0
	}
	if start && q.State == svc.Stopped {
		if h.Start() == nil {
			record("端口转发", "已启动 IP Helper 服务", false)
			time.Sleep(time.Second)
			q, _ = h.Query()
		}
	}
	return int(q.ProcessId)
}
func classify(r proxyRule, owners map[string]int, helper int, ips map[string]bool) proxyReport {
	s := proxyReport{proxyRule: r}
	b := net.ParseIP(r.Bind)
	d := net.ParseIP(r.Dest)
	if b == nil || d == nil || d.IsUnspecified() || d.IsMulticast() || r.Kind[1] == '4' != (b.To4() != nil) || r.Kind[5] == '4' != (d.To4() != nil) {
		s.Status = "仅查看"
		return s
	}
	if !b.IsUnspecified() && !b.IsLoopback() && !ips[r.Bind] {
		s.Status = "地址离线"
		return s
	}
	if r.Port == r.To && (r.Dest == r.Bind || b.IsUnspecified() && (d.IsLoopback() || ips[r.Dest])) {
		s.Status = "转发循环"
		return s
	}
	wildcard := "0.0.0.0"
	if b.To4() == nil {
		wildcard = "::"
	}
	s.PID = owners[addr(r.Bind, r.Port)]
	switch {
	case s.PID != 0 && (s.PID == helper || s.PID == 4):
		s.Listening = true
		s.Status = "已监听"
	case s.PID != 0:
		s.Status = "端口冲突"
	case owners[addr(wildcard, r.Port)] != 0:
		s.PID = owners[addr(wildcard, r.Port)]
		s.Status = "端口冲突"
	default:
		s.Status = "未监听"
	}
	return s
}
func setProxy(old, next proxyRule) bool {
	if old.key() != next.key() || net.ParseIP(next.Dest) == nil || net.ParseIP(next.Bind) == nil {
		return false
	}
	fresh, e := readKind(old.Kind)
	if e != nil || fresh[old.key()] != old {
		return false
	}
	e = system("netsh.exe", "interface", "portproxy", "set", next.Kind, "listenaddress="+next.Bind, "listenport="+strconv.Itoa(next.Port), "connectaddress="+next.Dest, "connectport="+strconv.Itoa(next.To), "protocol=tcp")
	if e != nil {
		return false
	}
	fresh, e = readKind(old.Kind)
	return e == nil && fresh[next.key()] == next
}

// Recover an interrupted rebind without overwriting a replacement made by the user.
const journal = "data/port-rebind.json"

func restorePending() bool {
	b, e := os.ReadFile(journal)
	if os.IsNotExist(e) {
		return true
	}
	if e != nil {
		return false
	}
	var r proxyRule
	if json.Unmarshal(b, &r) != nil || !port(r.Port) || !port(r.To) || net.ParseIP(r.Bind) == nil || net.ParseIP(r.Dest) == nil {
		return false
	}
	switch r.Kind {
	case "v4tov4", "v4tov6", "v6tov4", "v6tov6":
	default:
		return false
	}
	for i := 0; i < 3; i++ {
		current, e := readKind(r.Kind)
		if e != nil {
			return false
		}
		if v, ok := current[r.key()]; ok {
			if v != r {
				record("端口转发", addr(r.Bind, r.Port)+" 已被修改，保留新规则", true)
			}
			return os.Remove(journal) == nil
		}
		system("netsh.exe", "interface", "portproxy", "add", r.Kind, "listenaddress="+r.Bind, "listenport="+strconv.Itoa(r.Port), "connectaddress="+r.Dest, "connectport="+strconv.Itoa(r.To), "protocol=tcp")
		time.Sleep(300 * time.Millisecond)
	}
	return false
}
func rebindMissing(r proxyRule, helper int, ips map[string]bool) bool {
	if !restorePending() || remoteSession() {
		return false
	}
	owners, e := tcpOwners()
	if e != nil || classify(r, owners, helper, ips).Status != "未监听" {
		return false
	}
	current, e := readKind(r.Kind)
	if e != nil || current[r.key()] != r {
		return false
	}
	b, _ := json.Marshal(r)
	if atomic(journal, b) != nil {
		return false
	}
	system("netsh.exe", "interface", "portproxy", "delete", r.Kind, "listenaddress="+r.Bind, "listenport="+strconv.Itoa(r.Port), "protocol=tcp")
	time.Sleep(500 * time.Millisecond)
	if !restorePending() {
		record("端口转发", addr(r.Bind, r.Port)+" 待恢复原规则，将继续重试", true)
		return false
	}
	result, e := readKind(r.Kind)
	return e == nil && result[r.key()] == r
}
func readWSL() []wslInfo {
	const path = "admin-profile/wsl.json"
	info, e := os.Stat(path)
	if e != nil || info.Size() > 32768 || time.Since(info.ModTime()) > 100*time.Second {
		return nil
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return nil
	}
	var rows []wslInfo
	if json.Unmarshal(b, &rows) != nil {
		return nil
	}
	return rows
}
func matchWSL(r proxyRule, old wslBinding, rows []wslInfo) (wslBinding, string) {
	if r.Kind != "v4tov4" {
		return wslBinding{}, ""
	}
	if old.IP != r.Dest || old.To != r.To {
		old = wslBinding{}
	}
	for _, w := range rows {
		if w.ID == "" || !ipv4(w.IP) || !net.ParseIP(w.IP).IsPrivate() {
			continue
		}
		if old.ID != "" && w.ID == old.ID {
			return old, w.IP
		}
	}
	if old.ID != "" {
		return old, ""
	}
	var match wslBinding
	for _, w := range rows {
		if w.IP == r.Dest && w.ID != "" && net.ParseIP(w.IP).IsPrivate() {
			if match.ID != "" {
				return wslBinding{}, ""
			}
			match = wslBinding{w.ID, w.Name, w.IP, r.To}
		}
	}
	return match, ""
}
func currentPolicy() (bool, bool, bool) {
	lock.Lock()
	defer lock.Unlock()
	return cfg.Heal.Windows, cfg.Heal.WSL, cfg.Until < 0 || cfg.Until > time.Now().Unix()
}
func watchPorts() {
	links := map[string]wslBinding{}
	b, _ := os.ReadFile("data/wsl-bindings.json")
	json.Unmarshal(b, &links)
	if links == nil {
		links = map[string]wslBinding{}
	}
	last := map[string]time.Time{}
	miss := map[string]int{}
	force := false
	firstScan := true
	for {
		auto, follow, paused := currentPolicy()
		if !paused {
			restorePending()
		}
		rules := map[string]proxyRule{}
		valid := true
		for _, k := range []string{"v4tov4", "v4tov6", "v6tov4", "v6tov6"} {
			list, e := readKind(k)
			if e != nil {
				valid = false
				break
			}
			for id, r := range list {
				rules[id] = r
			}
		}
		if valid {
			fix := (auto || force) && !paused && len(rules) > 0
			helper := helperPID(fix)
			owners, e := tcpOwners()
			if e == nil {
				all, _ := net.InterfaceAddrs()
				ips := map[string]bool{}
				for _, a := range all {
					ip, _, _ := net.ParseCIDR(a.String())
					ips[ip.String()] = true
				}
				ws := readWSL()
				next := map[string]proxyReport{}
				attempted := map[string]bool{}
				changed := false
				for id := range links {
					if _, ok := rules[id]; !ok {
						delete(links, id)
						changed = true
					}
				}
				for id, r := range rules {
					s := classify(r, owners, helper, ips)
					link, target := matchWSL(r, links[id], ws)
					if link != links[id] {
						links[id] = link
						changed = true
					}
					s.WSL = link.Name
					if s.Status == "未监听" {
						miss[id]++
					} else {
						miss[id] = 0
					}
					move := follow && target != "" && target != r.Dest
					rebind := s.Status == "未监听" && (force || miss[id] >= 2)
					if fix && helper > 0 && (move || rebind) && (s.Status == "未监听" || s.Listening) && (force || time.Since(last[id]) > 3*time.Minute) {
						enabled, tracking, maintenance := currentPolicy()
						if !maintenance && (enabled || force) && (!move || tracking) {
							desired := r
							if move {
								desired.Dest = target
							}
							if classify(desired, owners, helper, ips).Status != "转发循环" && (!move || !remoteSession()) {
								last[id] = time.Now()
								attempted[id] = true
								if setProxy(r, desired) {
									if move {
										record("端口转发", fmt.Sprintf("%s · %d 目标已更新为 %s", link.Name, r.Port, target), false)
										link.IP = target
										links[id] = link
										changed = true
									}
									r = desired
									time.Sleep(350 * time.Millisecond)
									if latest, e := tcpOwners(); e == nil {
										owners = latest
									}
									s = classify(r, owners, helper, ips)
									if rebind && !move && s.Status == "未监听" {
										_, _, hold := currentPolicy()
										if !hold && rebindMissing(r, helper, ips) {
											time.Sleep(400 * time.Millisecond)
											if fresh, err := tcpOwners(); err == nil {
												owners = fresh
												s = classify(r, owners, helper, ips)
											}
										}
									}
									s.WSL = link.Name
									if rebind {
										if s.Listening {
											record("端口转发", addr(r.Bind, r.Port)+" 已恢复监听", false)
										} else {
											record("端口转发", addr(r.Bind, r.Port)+" 已重新应用，等待监听", true)
										}
									}
								} else {
									record("端口转发", addr(r.Bind, r.Port)+" 规则已变化或重新应用失败", true)
								}
							}
						}
					}
					next[id] = s
				}
				if changed {
					b, _ = json.Marshal(links)
					atomic("data/wsl-bindings.json", b)
				}
				var mu sync.Mutex
				var wg sync.WaitGroup
				slots := make(chan struct{}, 8)
				for id := range rules {
					mu.Lock()
					s := next[id]
					mu.Unlock()
					if !s.Listening {
						continue
					}
					slots <- struct{}{}
					wg.Go(func() {
						defer func() { <-slots }()
						s.Reachable, _ = probe(s.Dest, s.To, false)
						if s.Reachable {
							s.Status = "正常"
						} else {
							s.Status = "目标离线"
						}
						mu.Lock()
						next[id] = s
						mu.Unlock()
					})
				}
				wg.Wait()
				lock.Lock()
				prev := reports
				reports = next
				lock.Unlock()
				for id, s := range next {
					if attempted[id] {
						record("端口转发", addr(s.Bind, s.Port)+" 修复后复检 · "+s.Status, s.Status != "正常")
					} else if prev[id].Status != s.Status {
						record("端口转发", addr(s.Bind, s.Port)+" · "+s.Status, s.Status != "正常")
					}
				}
			}
		}
		d := 30 * time.Second
		if firstScan {
			d = 5 * time.Second
			firstScan = false
		}
		select {
		case force = <-wakePorts:
		case <-time.After(d):
			force = false
		}
	}
}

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
	Status, WSL, Recovery string
	PID                   int
	Listening, Reachable  bool
}
type wslInfo struct{ ID, Name, IP string }
type wslBinding struct {
	ID, Name, IP string
	To           int
}

var reports = map[string]proxyReport{}

// 刷新和手动修复独立合并，避免刷新吞掉手动请求。
var wakePorts = make(chan struct{}, 1)
var fixPorts = make(chan struct{}, 1)

func portSignal(force bool) {
	ch := wakePorts
	if force {
		ch = fixPorts
	}
	select {
	case ch <- struct{}{}:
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
	raw, e := proxyTCP()
	if e != nil {
		return nil, e
	}
	owners := listenerOwners(raw)
	if len(owners) == 0 {
		return nil, fmt.Errorf("未取得 TCP 监听表")
	}
	return owners, nil
}
func proxyTCP() (string, error) {
	out, e := winOutput("netstat.exe", "-ano", "-p", "tcp")
	if e != nil {
		return "", e
	}
	v, e := winOutput("netstat.exe", "-ano", "-p", "tcpv6")
	if e != nil {
		return "", e
	}
	return out + "\n" + v, nil
}
func listenerOwners(raw string) map[string]int {
	owners := map[string]int{}
	for _, l := range strings.Split(raw, "\n") {
		f := strings.Fields(l)
		if len(f) != 5 || f[0] != "TCP" || (f[2] != "0.0.0.0:0" && f[2] != "[::]:0") {
			continue
		}
		if pid, _ := strconv.Atoi(f[4]); pid > 0 {
			owners[f[1]] = pid
		}
	}
	return owners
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
			time.Sleep(time.Second)
			q, e = h.Query()
			if e == nil && q.State == svc.Running {
				record("端口转发", "已启动 IP Helper 服务", false)
			}
		}
	}
	if e != nil || q.State != svc.Running {
		return 0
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
	// 最后一次添加也必须回读，避免误报失败或遗留恢复文件。
	for i := 0; i <= 3; i++ {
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
		if i == 3 {
			break
		}
		system("netsh.exe", "interface", "portproxy", "add", r.Kind, "listenaddress="+r.Bind, "listenport="+strconv.Itoa(r.Port), "connectaddress="+r.Dest, "connectport="+strconv.Itoa(r.To), "protocol=tcp")
		time.Sleep(300 * time.Millisecond)
	}
	return false
}
func rebindMissing(r proxyRule, helper int, manual bool) bool {
	// 未完成的事务由巡检统一恢复，不在每条规则内重复尝试。
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		return false
	}
	current, e := readKind(r.Kind)
	if e != nil || current[r.key()] != r {
		return false
	}
	ips, e := localAddresses()
	if e != nil {
		return false
	}
	raw, e := proxyTCP()
	if e != nil || activeProxyTCP(raw, map[string]proxyRule{r.key(): r}, -1) {
		return false
	}
	owners := listenerOwners(raw)
	if len(owners) == 0 || classify(r, owners, helper, ips).Status != "未监听" || helperPID(false) != helper || remoteSession() || upgrading() {
		return false
	}
	enabled, _, paused := currentPolicy()
	if paused || (!enabled && !manual) {
		return false
	}
	b, _ := json.Marshal(r)
	if atomic(journal, b) != nil {
		return false
	}
	deleteErr := system("netsh.exe", "interface", "portproxy", "delete", r.Kind, "listenaddress="+r.Bind, "listenport="+strconv.Itoa(r.Port), "protocol=tcp")
	time.Sleep(500 * time.Millisecond)
	if !restorePending() {
		record("端口转发", addr(r.Bind, r.Port)+" 待恢复原规则，将继续重试", true)
		return false
	}
	result, e := readKind(r.Kind)
	return deleteErr == nil && e == nil && result[r.key()] == r
}
func recheckRule(r proxyRule, helper int, ips map[string]bool, owners map[string]int, manual bool) (proxyReport, map[string]int) {
	time.Sleep(350 * time.Millisecond)
	latest, err := tcpOwners()
	if err != nil {
		return proxyReport{proxyRule: r, Status: "等待复检"}, owners
	}
	s := classify(r, latest, helper, ips)
	// 自动修复关闭时，手动请求仍可完成一次原有的单条重建。
	if manual && s.Status == "未监听" {
		_, _, hold := currentPolicy()
		if !hold && rebindMissing(r, helper, true) {
			s, latest = recheckRule(r, helper, ips, latest, false)
			if !s.Listening {
				s.Recovery = "已重建，等待复检"
			}
		}
	}
	return s, latest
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
	return cfg.Heal.Windows, cfg.Heal.WSL, leaseActive(cfg)
}
func watchPorts() {
	links := map[string]wslBinding{}
	b, _ := os.ReadFile("data/wsl-bindings.json")
	json.Unmarshal(b, &links)
	if links == nil {
		links = map[string]wslBinding{}
	}
	last := map[string]time.Time{}
	plan := portPlan{}
	snap, _ := readHelperSnapshot(time.Now())
	held := snap.Retries
	if held == nil {
		held = helperRetries{}
	}
	var previousPID int
	var verify map[string]proxyReport
	force := false
	firstScan := true
	for {
		auto, follow, paused := currentPolicy()
		if !paused {
			restorePending()
		}
		rules, err := allProxyRules()
		complete := false
		if err == nil {
			fix := (auto || force) && !paused && len(rules) > 0 && verify == nil
			helper := helperPID(fix)
			if previousPID != helper {
				clear(plan)
				previousPID = helper
			}
			owners, e := tcpOwners()
			ips, ipErr := localAddresses()
			if e == nil && ipErr == nil {
				complete = true
				heldCount := len(held)
				for id, r := range held {
					if rules[id] != r.Rule {
						delete(held, id)
					}
				}
				for id := range plan {
					if _, exists := rules[id]; !exists {
						delete(plan, id)
					}
				}
				candidates := map[string]proxyRule{}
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
					move := follow && target != "" && target != r.Dest
					blocked := holdRecovery(held, s, force, time.Now())
					if blocked {
						s.Recovery = "服务级修复退避至 " + time.Unix(held[id].Until, 0).Format("01-02 15:04") + "，可手动修复规则"
					}
					stage := plan.step(s, time.Now(), fix && !move && helper > 0 && !blocked, force)
					if stage == restartHelper {
						candidates[id] = r
					}
					if stage == observeOnly && plan[id].next != observeOnly {
						s.Recovery = "等待下一轮复检"
					}
					canMove := move && (s.Listening || s.Status == "未监听") && (force || time.Since(last[id]) > 3*time.Minute)
					if fix && helper > 0 && (canMove || stage == applyRule || stage == rebuildRule) {
						enabled, tracking, maintenance := currentPolicy()
						desired := r
						if move {
							desired.Dest = target
						}
						if !maintenance && (enabled || force) && (!move || tracking) && classify(desired, owners, helper, ips).Status != "转发循环" {
							if (move || stage == rebuildRule) && remoteSession() {
								s.Recovery = "远程会话保护中"
							} else {
								attempted[id] = true
								var ok bool
								action := "重新应用"
								if stage == rebuildRule {
									action = "重建"
									ok = rebindMissing(r, helper, force)
								} else {
									ok = setProxy(r, desired)
								}
								if move {
									last[id] = time.Now()
								} else {
									plan.advance(r, stage, ok, time.Now())
								}
								if ok {
									if move {
										record("端口转发", fmt.Sprintf("%s · %d 目标已更新为 %s", link.Name, r.Port, target), false)
										link.IP = target
										links[id] = link
										changed = true
									}
									s, owners = recheckRule(desired, helper, ips, owners, force && !auto && !move)
									s.WSL = link.Name
									if s.Listening {
										delete(held, id)
									}
									if s.Status != "未监听" {
										delete(plan, id)
									}
									if s.Recovery == "" && !move && !s.Listening {
										s.Recovery = "已" + action + "，等待复检"
									}
								} else {
									s.Recovery = action + "失败或规则已变化"
									record("端口转发", addr(r.Bind, r.Port)+" "+s.Recovery, true)
								}
							}
						}
					}
					next[id] = s
				}
				if heldCount != len(held) && saveClearedRetries(held) != nil {
					record("端口转发", "无法保存退避状态，重启后将重新复核", true)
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
					if _, candidate := candidates[id]; !s.Listening && !candidate {
						continue
					}
					slots <- struct{}{}
					wg.Go(func() {
						defer func() { <-slots }()
						s.Reachable, _ = probe(s.Dest, s.To, false)
						// 未监听的入口只记录目标探测结果。
						if s.Listening {
							s.Status = "目标离线"
							if s.Reachable {
								s.Status = "正常"
							}
						}
						mu.Lock()
						next[id] = s
						mu.Unlock()
					})
				}
				wg.Wait()
				if verify != nil {
					verifyHelper(verify, next)
					verify = nil
				} else if len(attempted) == 0 && len(candidates) > 0 {
					for id := range candidates {
						if !next[id].Reachable {
							delete(candidates, id)
							s := next[id]
							s.Recovery = "等待目标可达"
							next[id] = s
						}
					}
					restarted, reason := attemptHelper(rules, candidates, helper, held)
					for id := range candidates {
						s := next[id]
						s.Recovery = reason
						next[id] = s
					}
					if restarted {
						verify = next
						clear(plan)
					}
				}
				lock.Lock()
				prev := reports
				reports = next
				lock.Unlock()
				for id, s := range next {
					if s.Recovery != prev[id].Recovery && s.Recovery != "" {
						if strings.Contains(s.Recovery, "会话") || strings.Contains(s.Recovery, "保护") {
							emit("skip", s.Recovery)
						} else if strings.Contains(s.Recovery, "退避") || strings.Contains(s.Recovery, "限制") {
							emit("limit", s.Recovery)
						}
					}
					if attempted[id] {
						emit("proxyFix", fmt.Sprintf("端口 %d · %s", s.Port, s.Status))
						record("端口转发", addr(s.Bind, s.Port)+" 修复后复检 · "+s.Status, s.Status != "正常")
					} else if prev[id].Status != s.Status {
						if prev[id].Status != "" || s.Status != "正常" {
							emit("proxy", fmt.Sprintf("端口 %d · %s", s.Port, s.Status))
						}
						record("端口转发", addr(s.Bind, s.Port)+" · "+s.Status, s.Status != "正常")
					}
				}
			}
		}
		if !complete {
			clear(plan)
			if verify != nil {
				helperFailure("无法读取规则或监听状态")
				verify = nil
			}
		}
		d := 30 * time.Second
		if verify != nil {
			time.Sleep(5 * time.Second)
			force = false
			continue
		}
		if firstScan {
			d = 5 * time.Second
			firstScan = false
		}
		select {
		case <-fixPorts:
			force = true
		case <-wakePorts:
			force = false
		case <-time.After(d):
			force = false
		}
	}
}

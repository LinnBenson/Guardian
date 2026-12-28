package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

type repairStage int

const (
	observeOnly repairStage = iota
	applyRule
	rebuildRule
	restartHelper
)

type ruleRecovery struct {
	rule  proxyRule
	next  repairStage
	after time.Time
}
type portPlan map[string]ruleRecovery

// 只在下一轮独立复检仍未监听时升级。配置、地址和监听状态变化均使历史失效。
func (p portPlan) step(s proxyReport, now time.Time, enabled, force bool) repairStage {
	id := s.key()
	if !enabled || s.Status != "未监听" {
		delete(p, id)
		return observeOnly
	}
	a, ok := p[id]
	if !ok || a.rule != s.proxyRule {
		a = ruleRecovery{s.proxyRule, applyRule, now.Add(5 * time.Second)}
		p[id] = a
	}
	if force {
		return applyRule
	}
	if now.Before(a.after) {
		return observeOnly
	}
	return a.next
}
func (p portPlan) advance(r proxyRule, stage repairStage, ok bool, now time.Time) {
	next, delay := stage, 3*time.Minute
	if ok {
		next = stage + 1
		delay = 5 * time.Second
	}
	p[r.key()] = ruleRecovery{r, next, now.Add(delay)}
}

type helperRetry struct {
	Rule  proxyRule
	Level int
	Until int64
}
type helperRetries map[string]helperRetry

func (held helperRetries) deferRules(candidates map[string]proxyRule, now time.Time) {
	for id, r := range candidates {
		level := 1
		if old := held[id]; old.Rule == r && old.Level > 0 && old.Level <= 4 {
			level = min(4, old.Level+1)
		}
		delay := []time.Duration{30 * time.Minute, time.Hour, 3 * time.Hour, 6 * time.Hour}[level-1]
		held[id] = helperRetry{r, level, now.Add(delay).Unix()}
	}
}
func holdRecovery(held helperRetries, s proxyReport, manual bool, now time.Time) bool {
	id := s.key()
	a, ok := held[id]
	if !ok {
		return false
	}
	if s.Listening || s.proxyRule != a.Rule {
		delete(held, id)
		return false
	}
	return !manual && s.Status == "未监听" && now.Unix() < a.Until
}
func allProxyRules() (map[string]proxyRule, error) {
	rules := map[string]proxyRule{}
	for _, kind := range []string{"v4tov4", "v4tov6", "v6tov4", "v6tov6"} {
		list, e := readKind(kind)
		if e != nil {
			return nil, e
		}
		maps.Copy(rules, list)
	}
	return rules, nil
}

func localAddresses() (map[string]bool, error) {
	all, e := net.InterfaceAddrs()
	if e != nil {
		return nil, e
	}
	ips := map[string]bool{}
	for _, a := range all {
		ip, _, e := net.ParseCIDR(a.String())
		if e == nil {
			ips[ip.String()] = true
		}
	}
	return ips, nil
}

// 端口代理由同一服务承载，任一规则仍有活动连接都不能重启。
// 不依赖本地化的 TCP 状态文字，PID 为 0 的 TIME_WAIT 已无进程持有。
func activeProxyTCP(output string, rules map[string]proxyRule, helper int) bool {
	for _, line := range strings.Split(output, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != "TCP" {
			continue
		}
		if len(f) != 5 {
			return true
		}
		if f[2] == "0.0.0.0:0" || f[2] == "[::]:0" {
			continue
		}
		pid, e := strconv.Atoi(f[4])
		if e != nil {
			return true
		}
		if pid == 0 {
			continue
		}
		if pid == helper {
			return true
		}
		host, num, e := net.SplitHostPort(f[1])
		if e != nil {
			return true
		}
		portNum, e := strconv.Atoi(num)
		if e != nil {
			return true
		}
		for _, r := range rules {
			if portNum != r.Port {
				continue
			}
			bind := net.ParseIP(r.Bind)
			if bind == nil || bind.IsUnspecified() || bind.Equal(net.ParseIP(strings.Split(host, "%")[0])) {
				return true
			}
		}
	}
	return false
}

const helperBackup = "data/portproxy-before-restart.json"

type helperSnapshot struct {
	At       int64
	Rules    map[string]proxyRule
	Attempts []int64
	Retries  helperRetries
}

// 保留旧版时间戳，升级和重启不能清空滚动窗口。
func readHelperSnapshot(now time.Time) (helperSnapshot, error) {
	var snap helperSnapshot
	b, e := os.ReadFile(helperBackup)
	if os.IsNotExist(e) {
		return snap, nil
	}
	if e != nil || json.Unmarshal(b, &snap) != nil || snap.At <= 0 || len(snap.Rules) == 0 {
		return helperSnapshot{}, errors.New("无法读取 IP Helper 备份")
	}
	if len(snap.Attempts) == 0 {
		snap.Attempts = []int64{snap.At}
	}
	snap.Attempts = slices.DeleteFunc(snap.Attempts, func(at int64) bool { return at <= now.Unix()-86400 })
	return snap, nil
}

// 监听恢复后同步清除旧故障，保留完整规则备份和全局频率限制。
func saveClearedRetries(held helperRetries) error {
	snap, e := readHelperSnapshot(time.Now())
	if e != nil || snap.At == 0 {
		return e
	}
	snap.Retries = held
	b, e := json.Marshal(snap)
	if e != nil {
		return e
	}
	return atomic(helperBackup, b)
}
func helperCooldown(now time.Time) bool {
	snap, e := readHelperSnapshot(now)
	return e != nil || len(snap.Attempts) >= 6 || snap.At > 0 && now.Unix()-snap.At < 1800
}
func backupHelper(rules map[string]proxyRule, now time.Time, held helperRetries) error {
	snap, e := readHelperSnapshot(now)
	if e != nil {
		return e
	}
	snap.At = now.Unix()
	snap.Rules = rules
	snap.Retries = held
	snap.Attempts = append(snap.Attempts, snap.At)
	b, e := json.Marshal(snap)
	if e != nil {
		return e
	}
	if e = atomic(helperBackup, b); e != nil {
		return e
	}
	b, e = os.ReadFile(helperBackup)
	var check helperSnapshot
	if e != nil || json.Unmarshal(b, &check) != nil || check.At != now.Unix() || !maps.Equal(rules, check.Rules) || !slices.Equal(snap.Attempts, check.Attempts) || !maps.Equal(held, check.Retries) {
		return errors.New("规则备份回读失败")
	}
	return nil
}

var helperGate sync.Mutex
var exiting bool

func helperPermitted() bool {
	lock.Lock()
	ok := !exiting && cfg.Heal.Windows && !cfg.Stopped && cfg.Until == 0 && !health.Warming && health.Checked != 0 && !wlanActive.Load() && !health.Session
	lock.Unlock()
	return ok && !upgrading() && !remoteSession()
}

type helperService interface {
	Query() (svc.Status, error)
	Control(svc.Cmd) (svc.Status, error)
	Start(...string) error
}

// 不强停依赖服务，不杀进程。停止请求成功后即使策略改变也必须尝试重新启动。
func cycleHelper(s helperService, pid int, wait func()) error {
	st, e := s.Query()
	if e != nil || st.State != svc.Running || int(st.ProcessId) != pid {
		return errors.New("IP Helper 状态已变化")
	}
	if _, e = s.Control(svc.Stop); e != nil {
		return fmt.Errorf("停止 IP Helper 失败：%w", e)
	}
	started := false
	var startErr error
	attempts, nextTry := 0, 0
	for tick := 0; tick < 40; tick++ {
		wait()
		st, e = s.Query()
		if e != nil {
			continue
		}
		if st.State == svc.Running && st.ProcessId != 0 && (started || int(st.ProcessId) != pid) {
			return nil
		}
		// 启动失败时退避，避免每 250 毫秒都向服务管理器发请求。
		if st.State == svc.Stopped && tick >= nextTry && attempts < 3 {
			attempts++
			nextTry = tick + 4*attempts
			startErr = s.Start()
			if startErr == nil {
				started = true
			}
		}
	}
	if startErr != nil {
		return fmt.Errorf("启动 IP Helper 失败：%w", startErr)
	}
	return errors.New("未能确认 IP Helper 重新启动，请检查服务状态")
}

func helperFailure(reason string) {
	msg := "IP Helper 恢复未完成：" + reason
	record("端口转发", msg, true)
	emit("helper", msg)
}

func attemptHelper(rules, candidates map[string]proxyRule, pid int, held helperRetries) (bool, string) {
	if len(candidates) == 0 || pid <= 0 {
		return false, ""
	}
	if helperCooldown(time.Now()) {
		return false, "IP Helper 冷却中或备份不可读"
	}
	if !helperPermitted() {
		return false, "等待远程会话结束或解除保护"
	}
	if _, e := os.Stat(journal); !os.IsNotExist(e) {
		return false, "等待单条规则恢复"
	}
	// 只有已重建、目标可连且仍然缺少监听的规则，才有资格触发服务级操作。
	fresh, e := allProxyRules()
	if e != nil || !maps.Equal(fresh, rules) {
		return false, "规则发生变化，等待复检"
	}
	m, e := mgr.Connect()
	if e != nil {
		return false, "无法连接服务管理器"
	}
	defer m.Disconnect()
	s, e := m.OpenService("iphlpsvc")
	if e != nil {
		return false, "无法读取 IP Helper"
	}
	defer s.Close()
	ips, e := localAddresses()
	if e != nil {
		return false, "等待网卡状态确认"
	}
	raw, e := proxyTCP()
	if e != nil || activeProxyTCP(raw, fresh, pid) {
		return false, "等待转发连接结束或状态确认"
	}
	owners := listenerOwners(raw)
	eligible := false
	for id, r := range candidates {
		if fresh[id] == r && classify(r, owners, pid, ips).Status == "未监听" {
			eligible = true
			break
		}
	}
	if len(owners) == 0 || !eligible {
		return false, "等待监听状态复检"
	}
	helperGate.Lock()
	defer helperGate.Unlock()
	if !helperPermitted() {
		return false, "等待解除保护"
	}
	now := time.Now()
	pending := maps.Clone(held)
	pending.deferRules(candidates, now)
	if e = backupHelper(fresh, now, pending); e != nil {
		return false, "无法保存规则备份，已取消重启"
	}
	maps.Copy(held, pending)
	emit("start", "正在重启 IP Helper")
	record("端口转发", "规则重新应用、重建后仍未监听，已备份全部规则，尝试重启 IP Helper", true)
	if e = cycleHelper(s, pid, func() { time.Sleep(250 * time.Millisecond) }); e != nil {
		helperFailure(e.Error())
		return false, "服务操作失败，等待复检"
	}
	return true, "等待 IP Helper 重启后复检"
}

func recoveryProblem(before, after map[string]proxyReport) string {
	missing := []string{}
	changed := len(before) != len(after)
	for id, r := range before {
		s, exists := after[id]
		if !exists || s.proxyRule != r.proxyRule {
			changed = true
			continue
		}
		if !s.Listening && (r.Listening || r.Status == "未监听" || s.Status == "未监听") {
			missing = append(missing, addr(r.Bind, r.Port)+" "+s.Status)
		}
	}
	sort.Strings(missing)
	if changed {
		return "复检发现规则变化，已保留当前配置，请核对备份"
	}
	if len(missing) > 0 {
		return "重启后入口异常：" + strings.Join(missing, "、")
	}
	return ""
}
func verifyHelper(before, after map[string]proxyReport) {
	if problem := recoveryProblem(before, after); problem != "" {
		helperFailure(problem)
		return
	}
	emit("helper", "服务重启后已复核监听状态")
	record("端口转发", fmt.Sprintf("IP Helper 重启后已复核 %d 条规则，未发现未监听项", len(after)), false)
}

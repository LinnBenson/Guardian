package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows/svc"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const pipe = `\\.\pipe\GuardianFRP.v1`

var logLock sync.Mutex
var logs = [][]any{}

func record(name, msg string, warn bool) {
	logLock.Lock()
	defer logLock.Unlock()
	row := []any{time.Now().Format("15:04:05"), name, msg, warn}
	logs = append([][]any{row}, logs...)
	if len(logs) > 150 {
		logs = logs[:150]
	}
	b, _ := json.Marshal(logs)
	atomic("data/events.json", b)
	p := "data/" + time.Now().Format("2006-01-02") + ".log"
	if info, e := os.Stat(p); e == nil && info.Size() > 4<<20 {
		return
	}
	f, e := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e == nil {
		fmt.Fprintln(f, row[0], name, msg)
		f.Close()
	}
}

type request struct {
	Previous     string `json:"previous,omitempty"`
	Confirmation string `json:"confirmation"`
	Op           string `json:"op"`
	Data         Config `json:"data"`
	Name         string `json:"name"`
	Minutes      int    `json:"minutes"`
}

type remoteWarning struct {
	token string
	key   [32]byte
	until time.Time
	nodes []string
}

func (w *remoteWarning) Error() string { return "远程会话可能中断，请确认后继续" }

// Serialized by the service lock. Bind consent to one revision and operation.
var pendingWarning *remoteWarning

func confirmRemote(r request, affected []string) error {
	sort.Strings(affected)
	token := r.Confirmation
	r.Confirmation = ""
	body, err := json.Marshal([]any{cfg.Rev, r, affected})
	if err != nil {
		return err
	}
	key := sha256.Sum256(body)
	w := pendingWarning
	if w != nil && token == w.token && key == w.key && time.Now().Before(w.until) {
		pendingWarning = nil
		return nil
	}
	pendingWarning = &remoteWarning{rand.Text(), key, time.Now().Add(2 * time.Minute), affected}
	return pendingWarning
}

func snapshot() map[string]any {
	c := cfg
	c.Nodes = append([]Node{}, cfg.Nodes...)
	for i := range c.Nodes {
		c.Nodes[i].Token = ""
	}
	c.Bot = ""
	c.Chat = ""
	c.Pulse = ""
	m := map[string]State{}
	for name, w := range workers {
		s := stats[name]
		v := w.state()
		s.Connected = v.Connected && (!s.Tested || s.PID != v.PID || s.Connected)
		if s.PID != v.PID {
			s.RDP = false
			s.Tested = false
		}
		s.PID = v.PID
		s.Issue = v.Issue
		s.Registered = v.Registered
		m[name] = s
	}
	logLock.Lock()
	defer logLock.Unlock()
	active := map[int]int{}
	for port, l := range listeners {
		active[port] = len(l.slots)
	}
	return map[string]any{"degraded": degraded, "notices": history.Load(), "activeForwards": active, "ports": reports, "config": c, "states": m, "logs": logs, "health": health, "failures": bindErrors, "telegram": cfg.Bot != "", "heartbeat": cfg.Pulse != "", "maintenance": displayUntil(cfg), "uplink": uplink, "manualWifi": manual, "wifiHistory": wifiHistory, "wireless": wireless, "switching": wlanActive.Load(), "mirror": mirrorOK, "diagnosis": diagnosis}
}

var trigger = make(chan struct{}, 1)

func signal() {
	select {
	case trigger <- struct{}{}:
	default:
	}
}
func apply(r request) error {
	if degraded && r.Op != "get" {
		return errors.New("配置不可用，正在只读诊断，每 30 秒自动重试")
	}
	switch r.Op {
	case "get":
		return nil
	case "repair":
		if remoteSession() || cfg.Stopped || cfg.Until != 0 {
			return errors.New("活动会话、维护或停用期间暂不修复")
		}
		if cfg.Heal.Rdp {
			go startRDP()
		}
		syncForwards()
		for k, w := range workers {
			if w.state().PID == 0 && cfg.Opts[7] == true {
				stopWorker(k)
				reviewLater("node/"+k, k, 25*time.Second)
			}
		}
		reconcile()
		portSignal(true)
		if cfg.Heal.Rdp {
			reviewLater("/rdp", "远程桌面", 12*time.Second)
		}
		record("体检", "已执行安全修复，等待复检", false)
		requestDiagnosis()
		signal()
		return nil
	case "ports":
		portSignal(false)
		return nil
	case "fixPorts":
		if cfg.Until != 0 {
			return errors.New("维护期间暂停自愈")
		}
		portSignal(true)
		return nil
	case "wifiConnect":
		return startManual(r)
	case "wifi":
		requestLinks()
		go refreshWiFi()
		return nil
	case "inspect":
		requestDiagnosis()
		portSignal(false)
		signal()
		return nil
	case "test", "report":
		if cfg.Bot == "" {
			return errors.New("请先配置 Telegram")
		}
		if cfg.Opts[12] != true {
			return errors.New("请先启用 Telegram")
		}
		emit(r.Op, "发送测试成功")
		return nil
	case "retry":
		if workers[r.Name] == nil {
			return errors.New("请先启用节点")
		}
		if remoteSession() {
			if err := confirmRemote(r, []string{r.Name}); err != nil {
				return err
			}
		}
		stopWorker(r.Name)
		reconcile()
		watchChange(r.Name, nil)
		reviewLater("node/"+r.Name, r.Name, 25*time.Second)
		record(r.Name, "已请求重新连接", false)
		signal()
		return nil
	case "maintenance":
		c := cfg
		c.Lease = MaintenanceLease{}
		switch r.Minutes {
		case 0:
			c.Until = 0
		case 15, 60, 240:
			c.Until = time.Now().Add(time.Duration(r.Minutes) * time.Minute).Unix()
			c.Lease = newLease(int64(r.Minutes) * 60)
		case -1:
			c.Until = -bootID()
			c.Lease = newLease(-1)
		default:
			return errors.New("维护时长无效")
		}
		c.Rev++
		if e := c.save(); e != nil {
			return e
		}
		cfg = c
		emit("maint", maintenanceText(c))
		requestLinks()
		policyFlags()
		portSignal(false)
		record("维护", "维护策略已更新", false)
		signal()
		return nil
	case "put":
		c := r.Data
		if c.WiFi == nil {
			c.WiFi = cfg.WiFi
		}
		if c.Rev != cfg.Rev {
			return errors.New("配置已更新，请刷新后重试")
		}
		c.Until = cfg.Until
		c.Lease = cfg.Lease
		c.Rev++
		if c.Bot == "" {
			c.Bot = cfg.Bot
		}
		if c.Chat == "" {
			c.Chat = cfg.Chat
		}
		if c.Pulse == "" {
			c.Pulse = cfg.Pulse
		} else if c.Pulse == "-" {
			c.Pulse = ""
		}
		old := map[string]Node{}
		for _, n := range cfg.Nodes {
			old[n.Name] = n
		}
		for i := range c.Nodes {
			n := &c.Nodes[i]
			p, ok := old[n.Name]
			if n.Token == "" && ok && p.IP == n.IP && p.Port == n.Port {
				n.Token = p.Token
			} else if n.Token == "" {
				return errors.New("新增、更名或修改服务器地址时请重新填写令牌")
			}
		}
		if e := c.validate(); e != nil {
			return e
		}
		if remoteSession() && (!reflect.DeepEqual(c.Nodes, cfg.Nodes) || c.Stopped != cfg.Stopped) {
			var affected []string
			for name, w := range workers {
				found := false
				for _, n := range c.Nodes {
					if n.Name == name && !n.Paused && !c.Stopped && string(n.config()) == w.key {
						found = true
					}
				}
				if !found {
					affected = append(affected, name)
				}
			}
			if len(affected) > 0 {
				r.Data = c
				if err := confirmRemote(r, affected); err != nil {
					return err
				}
			}
		}
		for _, n := range c.Nodes {
			if !reflect.DeepEqual(n, old[n.Name]) {
				if e := verify(n); e != nil {
					return e
				}
			}
		}
		if e := c.save(); e != nil {
			return e
		}
		previous := map[string]*Node{}
		for _, n := range c.Nodes {
			if c.Stopped || n.Paused {
				continue
			}
			w := workers[n.Name]
			if w != nil && w.key == string(n.config()) {
				continue
			}
			previous[n.Name] = nil
			if w != nil && w.state().Connected && stats[n.Name].RDP && safeFallback(old[n.Name], n) {
				prior := old[n.Name]
				previous[n.Name] = &prior
			}
		}
		auditChanges(cfg, c)
		cfg = c
		requestLinks()
		reconcile()
		for name, prior := range previous {
			watchChange(name, prior)
		}
		portSignal(false)
		record("设置", "配置已保存并应用", false)
		signal()
		return nil
	default:
		return errors.New("未知请求")
	}
}
func handle(c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(15 * time.Second))
	var r request
	if json.NewDecoder(io.LimitReader(c, 512<<10)).Decode(&r) != nil {
		return
	}
	lock.Lock()
	if r.Op == "ping" {
		lock.Unlock()
		io.WriteString(c, "pong\n")
		return
	}
	var response any
	if e := apply(r); e != nil {
		response = map[string]string{"error": e.Error()}
		if w, ok := e.(*remoteWarning); ok {
			response = map[string]any{"error": w.Error(), "confirmation": w.token, "affected": w.nodes}
		}
	} else {
		result := snapshot()
		result["replyTo"] = r.Op
		response = result
	}
	// Serialize shared maps while protected, but never hold the supervisor lock during pipe I/O.
	body, err := json.Marshal(response)
	lock.Unlock()
	if err == nil {
		c.Write(append(body, '\n'))
	}
}

type service struct{}

func (service) Execute(_ []string, ch <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	started := false
	defer func() {
		if !started {
			startupResult(true)
		}
	}()
	loadProfileHistory()
	degraded = !bootSettings()
	if degraded {
		cfg = safeSettings()
	}
	owner, e := os.ReadFile("data/owner")
	if e != nil {
		return true, 3
	}
	ln, e := winio.ListenPipe(pipe, &winio.PipeConfig{SecurityDescriptor: "D:P(D;;GA;;;NU)(A;;GA;;;SY)(A;;GA;;;BA)(A;;GRGW;;;" + strings.TrimSpace(string(owner)) + ")"})
	if e != nil {
		return true, 4
	}
	defer ln.Close()
	if _, e := ownJob(); e != nil {
		return true, 5
	}
	if !degraded {
		normalizeMaintenance()
	}
	b, _ := os.ReadFile("data/events.json")
	json.Unmarshal(b, &logs)
	b, _ = os.ReadFile("data/timers.json")
	json.Unmarshal(b, &timers)
	timers.resume(policyNow(), uptimeSeconds())
	files, _ := filepath.Glob("data/node-*.json")
	for _, f := range files {
		os.Remove(f)
	}
	initNotices()
	record("Guardian", "守护服务启动", false)
	started = true
	startupResult(false)
	if degraded {
		msg := "所有可信配置均不可用，已暂停连接和自愈，每 30 秒重试。请检查数据目录权限和备份"
		record("配置", msg, true)
		emit("config", msg)
	} else if fromSnapshot {
		record("配置", "已从最近一次验证快照恢复", true)
		emit("config", "主配置和恢复副本均异常，已恢复最近一次校验通过的快照")
	}
	if usedMirror {
		record("配置", "主配置不可用，已从最近一次有效的加密配置启动", true)
	}
	if !mirrorOK && !degraded {
		record("配置", "未能同步配置副本，请检查数据目录和可用空间", true)
	}
	lock.Lock()
	if degraded {
		go retrySettings()
	} else {
		beginMonitoring()
	}
	lock.Unlock()
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			go handle(c)
		}
	}()
	go deliverLoop()
	go queryLoop()

	running := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown | svc.AcceptPowerEvent}
	status <- running
	for s := range ch {
		switch s.Cmd {
		case svc.PowerEvent:
			if s.EventType == 7 || s.EventType == 18 {
				lock.Lock()
				resumeUntil = policyNow() + 90
				loss = failureWindow{}
				clear(failures)
				lock.Unlock()
				requestLinks()
				requestDiagnosis()
				signal()
			}
		case svc.Interrogate:
			status <- running
		case svc.Stop, svc.Shutdown:
			status <- svc.Status{State: svc.StopPending, WaitHint: 30000}
			lock.Lock()
			exiting = true
			lock.Unlock()
			helperGate.Lock()
			defer helperGate.Unlock()
			lock.Lock()
			for k := range workers {
				stopWorker(k)
			}
			for _, l := range listeners {
				l.stop()
				l.l.Close()
			}
			if s.Cmd == svc.Shutdown {
				record("Guardian", "系统正在关机，已停止节点并关闭转发监听", false)
			} else {
				record("Guardian", "服务已停止", false)
			}
			return false, 0
		}
	}
	return false, 0
}
func abs(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}
func main() {
	p, _ := os.Executable()
	os.Chdir(filepath.Dir(p))
	var e error
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "watchdog":
			e = watchdog()
		case "import":
			e = importConfig()
		case "status":
			var c net.Conn
			t := 3 * time.Second
			c, e = winio.DialPipe(pipe, &t)
			if e == nil {
				c.SetDeadline(time.Now().Add(15 * time.Second))
				fmt.Fprintln(c, `{"op":"get"}`)
				io.Copy(os.Stdout, c)
				c.Close()
			}
		case "rdp":
			if len(os.Args) != 4 {
				os.Exit(1)
			}
			p, _ := strconv.Atoi(os.Args[3])
			links, _ := physicalLinks()
			ok, _ := remoteProbe(links, os.Args[2], p, true)
			if !ok {
				os.Exit(1)
			}
		case "check":
			e = load()
			if e == nil {
				for _, n := range cfg.Nodes {
					if e = verify(n); e != nil {
						break
					}
				}
			}
		default:
			os.Exit(2)
		}
	} else {
		e = svc.Run("GuardianFRP", service{})
	}
	if e != nil {
		fmt.Println(e)
		os.Exit(1)
	}
}

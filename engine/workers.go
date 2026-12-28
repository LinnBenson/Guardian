package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	atom "sync/atomic"
	"time"
	"unsafe"
)

var lock sync.Mutex
var autoRestart atom.Bool
var maintenanceUntil atom.Int64

func policyFlags() { autoRestart.Store(cfg.Opts[7] == true); maintenanceUntil.Store(cfg.Until) }
func pauseRecovery() bool {
	u := maintenanceUntil.Load()
	return !autoRestart.Load() || u != 0
}

var binaryPath string
var workers = map[string]*Worker{}

// 按节点名和服务端地址同时隔离，改名也不能与旧进程并行注册。
var retiring = map[*Worker]string{}

func pendingExit(name, endpoint string) bool {
	for w, k := range retiring {
		if name == k || endpoint == w.endpoint {
			return true
		}
	}
	return false
}

type Worker struct {
	cancel   context.CancelFunc
	done     chan struct{}
	key      string
	endpoint string
	mu       sync.Mutex
	pid      int
	logged   bool
	reg      map[string]bool
	problem  string
}
type State struct {
	PID        int
	Connected  bool
	Registered map[string]bool
	Issue      string
	RDP        bool
	RDPChecks  map[string]bool
	MS         int
	Tested     bool
	Local      map[string]bool
	History    []int
}

func verify(n Node) error {
	if clientDigest != "" && !clientReady() {
		return errors.New("frpc.exe 缺失或校验失败，请检查安装文件")
	}
	p := "data/check.json"
	defer os.Remove(p)
	if e := atomic(p, n.config()); e != nil {
		return e
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if exec.CommandContext(ctx, binaryPath, "verify", "-c", p).Run() != nil {
		return errors.New("frpc 配置校验失败")
	}
	return nil
}
func (w *Worker) state() State {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := State{PID: w.pid, Connected: w.logged, Registered: map[string]bool{}, Issue: w.problem}
	for k, v := range w.reg {
		s.Registered[k] = v
	}
	return s
}
func (w *Worker) line(n Node, v string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case strings.Contains(v, "login to server success"):
		w.logged = true
		time.AfterFunc(2*time.Second, signal)
		w.reg = map[string]bool{}
		w.problem = ""
	case strings.Contains(v, "start proxy success"):
		for _, r := range n.Rules {
			if strings.Contains(v, "["+r.Name+"] start proxy success") {
				if w.reg == nil {
					w.reg = map[string]bool{}
				}
				w.reg[r.Name] = true
			}
		}
	case strings.Contains(v, "start error") || strings.Contains(v, "start proxy error"):
		w.problem = "隧道注册失败，请检查远端端口"
		if strings.Contains(v, "port already used") || strings.Contains(v, "address already in use") {
			w.problem = "远端端口被占用"
		}
		for _, r := range n.Rules {
			if strings.Contains(v, "["+r.Name+"]") {
				delete(w.reg, r.Name)
			}
		}
	case strings.Contains(v, "login to server failed") || strings.Contains(v, "connect to server error") || strings.Contains(v, "try to reconnect") || strings.Contains(v, "login to the server failed"):
		w.logged = false
		w.reg = nil
		w.problem = "控制连接中断"
		if strings.Contains(v, "token") {
			w.problem = "认证失败，请核对令牌"
		}
	}
}
func (w *Worker) run(ctx context.Context, n Node) {
	defer close(w.done)
	p := "data/node-" + rand.Text() + ".json"
	defer os.Remove(p)
	retrying := false
	delay := 3 * time.Second
	for ctx.Err() == nil {
		if !clientReady() {
			w.mu.Lock()
			w.problem = "frpc.exe 缺失或校验失败"
			w.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-time.After(30 * time.Second):
				continue
			}
		}
		start := time.Now()
		e := atomic(p, n.config())
		cmd := exec.CommandContext(ctx, binaryPath, "-c", p)
		var reader io.ReadCloser
		err := e
		if err == nil {
			reader, err = cmd.StdoutPipe()
		}
		if err == nil {
			cmd.Stderr = cmd.Stdout
			err = cmd.Start()
			if err != nil {
				reader.Close()
			}
		}
		if err == nil {
			w.mu.Lock()
			w.pid = cmd.Process.Pid
			w.mu.Unlock()
			if retrying {
				go func() {
					lock.Lock()
					defer lock.Unlock()
					if workers[n.Name] == w {
						reviewLater("node/"+n.Name, n.Name, 20*time.Second)
					}
				}()
			}
			// 子进程的输出句柄可能仍被持有，取消时主动解除读取阻塞，让 Wait 确认退出。
			stopRead := context.AfterFunc(ctx, func() { reader.Close() })
			scan := bufio.NewScanner(reader)
			for scan.Scan() {
				w.line(n, scan.Text())
			}
			if scan.Err() != nil {
				io.Copy(io.Discard, reader)
			}
			stopRead()
			cmd.Wait()
		}
		w.mu.Lock()
		w.pid = 0
		w.logged = false
		w.reg = nil
		w.problem = "进程已退出"
		w.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > time.Minute {
			delay = 3 * time.Second
		}
		msg := "frpc 进程已退出"
		if e != nil {
			msg = "无法写入节点配置，请检查磁盘和数据目录权限"
		} else if err != nil {
			msg = "无法启动 frpc，请检查程序文件和执行权限"
		}
		emit("exit", n.Name+" · "+msg)
		record(n.Name, msg, true)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		for pauseRecovery() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
		retrying = true
		emit("start", n.Name+" · 重启 frpc")
		record(n.Name, "正在重新启动 frpc", false)
		delay = min(delay*2, time.Minute)
	}
}
func stopWorker(k string) {
	delete(changes, k)
	if w := workers[k]; w != nil {
		w.cancel()
		select {
		case <-w.done:
		case <-time.After(4 * time.Second):
			retiring[w] = k
			record(k, "等待旧进程退出后再启动", true)
			go func() {
				<-w.done
				lock.Lock()
				defer lock.Unlock()
				delete(retiring, w)
				if !exiting {
					reconcile()
				}
			}()
		}
		delete(workers, k)
		delete(failures, k)
		delete(failureSample, k)
		delete(stats, k)
		delete(reviews, "node/"+k)
	}
}
func reconcile() {
	policyFlags()
	needed := map[string]Node{}
	for _, n := range cfg.Nodes {
		if !cfg.Stopped && !n.Paused {
			needed[n.Name] = n
		}
	}
	for k, w := range workers {
		n, ok := needed[k]
		if !ok || string(n.config()) != w.key {
			stopWorker(k)
			delete(stats, k)
		}
	}
	for k, n := range needed {
		endpoint := addr(n.IP, n.Port)
		if workers[k] == nil && !pendingExit(k, endpoint) {
			ctx, cancel := context.WithCancel(context.Background())
			w := &Worker{endpoint: endpoint, cancel: cancel, done: make(chan struct{}), key: string(n.config())}
			workers[k] = w
			go w.run(ctx, n)
		}
	}
	syncForwards()
}
func ownJob() (windows.Handle, error) {
	j, e := windows.CreateJobObject(nil, nil)
	if e != nil {
		return 0, e
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, e = windows.SetInformationJobObject(j, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	if e != nil {
		return 0, e
	}
	return j, windows.AssignProcessToJobObject(j, windows.CurrentProcess())
}

type listener struct {
	f     Forward
	l     net.Listener
	ctx   context.Context
	stop  context.CancelFunc
	slots chan struct{}
}

var listeners = map[int]*listener{}
var bindErrors = map[int]string{}

// 不设空闲截止时间。仅在对端失联或传输报错时主动关闭双向连接。
func relayTCP(ctx context.Context, a, b *net.TCPConn) {
	closeBoth := func() { a.Close(); b.Close() }
	defer closeBoth()
	stop := context.AfterFunc(ctx, closeBoth)
	defer stop()
	for _, c := range []*net.TCPConn{a, b} {
		if c.SetKeepAliveConfig(net.KeepAliveConfig{Enable: true, Idle: 60 * time.Second, Interval: 10 * time.Second, Count: 5}) != nil {
			c.SetKeepAlive(true)
		}
	}
	copyHalf := func(dst, src *net.TCPConn) {
		if _, err := io.Copy(dst, src); err != nil || dst.CloseWrite() != nil {
			closeBoth()
		}
	}
	done := make(chan struct{})
	go func() { defer close(done); copyHalf(b, a) }()
	copyHalf(a, b)
	select {
	case <-done:
	case <-time.After(30 * time.Second):
	case <-ctx.Done():
	}
}
func (l *listener) serve() {
	for {
		a, e := l.l.Accept()
		if e != nil {
			if l.ctx.Err() == nil {
				lock.Lock()
				if listeners[l.f.Port] == l {
					delete(listeners, l.f.Port)
					l.stop()
					bindErrors[l.f.Port] = "监听意外结束"
					record("本机", fmt.Sprintf("端口 %d 监听意外结束，等待恢复", l.f.Port), true)
				}
				lock.Unlock()
			}
			return
		}
		select {
		case l.slots <- struct{}{}:
		default:
			a.Close()
			continue
		}
		go func() {
			defer func() { a.Close(); <-l.slots }()
			dial := net.Dialer{Timeout: 5 * time.Second}
			b, e := dial.DialContext(l.ctx, "tcp4", addr(l.f.Dest, l.f.To))
			if e != nil {
				return
			}
			relayTCP(l.ctx, a.(*net.TCPConn), b.(*net.TCPConn))
		}()
	}
}
func syncForwards() {
	wanted := map[int]Forward{}
	for _, f := range cfg.Forwards {
		if f.On {
			wanted[f.Port] = f
		}
	}
	for k, l := range listeners {
		if wanted[k] != l.f {
			l.stop()
			l.l.Close()
			delete(listeners, k)
		}
	}
	for k := range bindErrors {
		if _, ok := wanted[k]; !ok {
			delete(bindErrors, k)
		}
	}
	for k, f := range wanted {
		if listeners[k] != nil {
			continue
		}
		a, e := net.Listen("tcp4", addr(f.Bind, k))
		if e != nil {
			if bindErrors[k] == "" {
				record("本机", "无法监听 "+fmt.Sprint(k)+"，请检查端口占用", true)
			}
			bindErrors[k] = "监听失败"
			continue
		}
		repairing := bindErrors[k] != ""
		delete(bindErrors, k)
		ctx, cancel := context.WithCancel(context.Background())
		l := &listener{f, a, ctx, cancel, make(chan struct{}, 128)}
		listeners[k] = l
		go l.serve()
		if repairing {
			go func() {
				time.Sleep(time.Second)
				owners, err := tcpOwners()
				lock.Lock()
				defer lock.Unlock()
				if listeners[k] != l {
					return
				}
				verified := err == nil && owners[addr(f.Bind, k)] == os.Getpid()
				msg := "监听恢复复检通过"
				if !verified {
					msg = "监听已重新绑定，未能确认端口归属"
				}
				record("本机", fmt.Sprintf("端口 %d · %s", k, msg), !verified)
			}()
		}
	}
}
func probe(host string, p int, rdp bool) (bool, int) {
	return probeOn(host, p, rdp, 0)
}
func probeOn(host string, p int, rdp bool, index int) (bool, int) {
	start := time.Now()
	dial := linkDialer(index)
	dial.Timeout = 2500 * time.Millisecond
	network := "tcp"
	if index > 0 {
		network = "tcp4"
	}
	c, e := dial.Dial(network, addr(host, p))
	if e != nil {
		return false, 0
	}
	defer c.Close()
	if rdp {
		c.SetDeadline(time.Now().Add(3500 * time.Millisecond))
		if _, e = c.Write([]byte{3, 0, 0, 19, 14, 224, 0, 0, 0, 0, 0, 1, 0, 8, 0, 3, 0, 0, 0}); e != nil {
			return false, 0
		}
		var buf [256]byte
		if _, e = io.ReadFull(c, buf[:4]); e != nil || buf[0] != 3 || buf[1] != 0 {
			return false, 0
		}
		size := int(binary.BigEndian.Uint16(buf[2:4]))
		if size < 11 || size > 256 {
			return false, 0
		}
		if _, e = io.ReadFull(c, buf[4:size]); e != nil || buf[5] != 0xd0 || (size >= 19 && buf[11] == 3) {
			return false, 0
		}
	}
	return true, max(1, int(time.Since(start).Milliseconds()))
}
func init() { p, _ := os.Executable(); binaryPath = filepath.Join(filepath.Dir(p), "frpc.exe") }

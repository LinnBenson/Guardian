package main

import (
	"errors"
	"fmt"
	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"io"
	"os"
	"time"
	"unsafe"
)

func maintenanceActive(until, now, boot int64) bool {
	if until < 0 {
		return abs(-until-boot) <= 10
	}
	return until > now
}

func heartbeatStale(pid uint32) bool {
	f, e := os.Stat("data/beat")
	if e == nil && time.Since(f.ModTime()) < 5*time.Minute {
		return false
	}
	if e != nil && !os.IsNotExist(e) {
		return false
	}
	proc, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if e != nil {
		return false
	}
	defer windows.CloseHandle(proc)
	var created, exit, kernel, user windows.Filetime
	if windows.GetProcessTimes(proc, &created, &exit, &kernel, &user) != nil {
		return false
	}
	return time.Since(time.Unix(0, created.Nanoseconds())) >= 5*time.Minute
}

func responds() bool {
	timeout := 4 * time.Second
	c, e := winio.DialPipe(pipe, &timeout)
	if e != nil {
		return false
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(12 * time.Second))
	if _, e = io.WriteString(c, "{\"op\":\"ping\"}\n"); e != nil {
		return false
	}
	var buf [5]byte
	_, e = io.ReadFull(c, buf[:])
	return e == nil && string(buf[:]) == "pong\n"
}
func consecutiveMiss(prev string, pid uint32, now int64) bool {
	var old uint32
	var when int64
	n, _ := fmt.Sscan(prev, &old, &when)
	return n == 2 && old == pid && now-when >= 120 && now-when <= 600
}
func watchdog() error {
	if e := load(); e != nil {
		return e
	}
	if !cfg.Heal.Watch || maintenanceActive(cfg.Until, time.Now().Unix(), bootID()) {
		return nil
	}
	m, e := mgr.Connect()
	if e != nil {
		return e
	}
	defer m.Disconnect()
	s, e := m.OpenService("GuardianFRP")
	if e != nil {
		return e
	}
	defer s.Close()
	v, e := s.Config()
	if e != nil || v.StartType != mgr.StartAutomatic {
		return e
	}
	st, e := s.Query()
	if e != nil {
		return e
	}
	if st.State == svc.Stopped {
		return s.Start()
	}
	if st.State != svc.Running {
		return nil
	}
	const miss = "data/pipe-miss"
	stale := heartbeatStale(st.ProcessId)
	if responds() {
		os.Remove(miss)
		if !stale {
			return nil
		}
	} else if !stale {
		b, _ := os.ReadFile(miss)
		now := time.Now().Unix()
		if !consecutiveMiss(string(b), st.ProcessId, now) {
			return atomic(miss, []byte(fmt.Sprint(st.ProcessId, " ", now)))
		}
	}
	if remoteSession() {
		return nil
	}
	if prev, e := os.Stat("data/rescue"); e == nil && time.Since(prev.ModTime()) < time.Hour {
		return nil
	}
	if e = load(); e != nil {
		return e
	}
	latest, e := s.Query()
	if e != nil {
		return e
	}
	if latest.ProcessId != st.ProcessId || latest.State != svc.Running || !cfg.Heal.Watch || maintenanceActive(cfg.Until, time.Now().Unix(), bootID()) || remoteSession() {
		return nil
	}
	if stale && !heartbeatStale(st.ProcessId) {
		return nil
	}
	if !stale && responds() {
		os.Remove(miss)
		return nil
	}
	if atomic("data/rescue", []byte("recovery")) != nil {
		return errors.New("不能记录恢复状态")
	}
	if _, e = s.Control(svc.Stop); e != nil {
		return e
	}
	for i := 0; i < 25; i++ {
		time.Sleep(time.Second)
		st, e = s.Query()
		if e != nil {
			return e
		}
		if st.State == svc.Stopped {
			return s.Start()
		}
	}
	return errors.New("服务未响应停止请求")
}
func sleepPolicy() string {
	lib := windows.NewLazySystemDLL("powrprof.dll")
	var scheme *windows.GUID
	if code, _, _ := lib.NewProc("PowerGetActiveScheme").Call(0, uintptr(unsafe.Pointer(&scheme))); code != 0 || scheme == nil {
		return "未读取"
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(scheme)))
	group, _ := windows.GUIDFromString("{238C9FA8-0AAD-41ED-83F4-97BE242C8F20}")
	setting, _ := windows.GUIDFromString("{29F6C1DB-86DA-48C5-9FDB-F2B67B1F44DA}")
	var seconds uint32
	code, _, _ := lib.NewProc("PowerReadACValueIndex").Call(0, uintptr(unsafe.Pointer(scheme)), uintptr(unsafe.Pointer(&group)), uintptr(unsafe.Pointer(&setting)), uintptr(unsafe.Pointer(&seconds)))
	if code != 0 {
		return "未读取"
	}
	if seconds == 0 {
		return "接电时不休眠"
	}
	return fmt.Sprintf("接电后 %d 分钟睡眠", seconds/60)
}

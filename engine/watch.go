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
	"path/filepath"
	"strings"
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
	if b, err := os.ReadFile("data/beat"); err == nil {
		var sec int64
		if _, e := fmt.Sscan(string(b), &sec); e == nil && sec > 0 && sec <= uptimeSeconds() && uptimeSeconds()-sec < 300 {
			return false
		}
	}
	f, e := os.Stat("data/beat")
	if e == nil && time.Since(f.ModTime()) >= 0 && time.Since(f.ModTime()) < 5*time.Minute {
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
func upgrading() bool {
	f, e := os.Stat("data/upgrading")
	return e == nil && time.Since(f.ModTime()) >= 0 && time.Since(f.ModTime()) < 10*time.Minute
}
func watchdog() (err error) {
	if upgrading() {
		return nil
	}
	return supervise()
}
func verifyService(s *mgr.Service) error {
	for i := 0; i < 12; i++ {
		time.Sleep(time.Second)
		st, e := s.Query()
		if e != nil {
			return e
		}
		if st.State == svc.Running {
			if responds() {
				return nil
			}
			break
		}
	}
	return errors.New("恢复后服务未响应")
}
func stopRejected(err error) bool {
	// 超时不代表未执行，保留冷却并继续用服务状态确认。
	return err != nil && !errors.Is(err, windows.ERROR_SERVICE_REQUEST_TIMEOUT)
}
func supervise() (err error) {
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
		defer func() {
			msg := "已启动停止的后台服务，响应检查通过"
			if err != nil {
				msg = "后台启动未完成：" + err.Error()
			}
			atomic("data/recovery-result", []byte(msg))
		}()
		if err = s.Start(); err != nil {
			return err
		}
		return verifyService(s)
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
		now := uptimeSeconds()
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
	pid := latest.ProcessId
	if pid == 0 {
		return errors.New("未识别服务进程")
	}
	proc, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
	if e != nil {
		return e
	}
	defer windows.CloseHandle(proc)
	path := make([]uint16, 32768)
	size := uint32(len(path))
	self, e := os.Executable()
	if e != nil || windows.QueryFullProcessImageName(proc, 0, &path[0], &size) != nil || !strings.EqualFold(filepath.Clean(self), windows.UTF16ToString(path)) {
		return errors.New("服务路径不匹配")
	}
	defer func() {
		msg := "后台恢复后已通过响应检查"
		if err != nil {
			msg = "后台恢复未完成：" + err.Error()
		}
		atomic("data/recovery-result", []byte(msg))
	}()
	control, err := m.OpenService("GuardianFRP")
	if err != nil {
		return err
	}
	// 所有准备完成后才预留冷却。明确拒绝停止请求时释放预留。
	latest, e = s.Query()
	if e != nil || latest.ProcessId != pid || latest.State != svc.Running || upgrading() || remoteSession() {
		control.Close()
		return errors.New("恢复前服务或保护状态已变化")
	}
	if atomic("data/rescue", []byte("recovery")) != nil {
		control.Close()
		return errors.New("不能记录恢复状态")
	}
	reserved := true
	stopped := make(chan error, 1)
	go func() { defer control.Close(); _, err := control.Control(svc.Stop); stopped <- err }()
	for i := 0; i < 25; i++ {
		time.Sleep(time.Second)
		st, e = s.Query()
		if e != nil {
			return e
		}
		if st.State == svc.Running && st.ProcessId == pid {
			select {
			case stopErr := <-stopped:
				if stopRejected(stopErr) {
					if e = os.Remove("data/rescue"); e != nil {
						return fmt.Errorf("停止失败且无法清除恢复记录：%w", e)
					}
					// 拒绝停止不等于服务健康，保留原有超时复检与升级恢复路径。
					reserved = false
				}
			default:
			}
		}
		if st.State == svc.Stopped {
			if e = s.Start(); e != nil {
				return e
			}
			return verifyService(s)
		}
	}
	// Hold the original process handle to prevent PID reuse during escalation.
	if e = load(); e != nil {
		return e
	}
	if !cfg.Heal.Watch || maintenanceActive(cfg.Until, time.Now().Unix(), bootID()) || remoteSession() {
		return errors.New("已暂停恢复")
	}
	if upgrading() {
		return errors.New("正在升级")
	}
	if st.State == svc.Running && responds() {
		return nil
	}
	st, e = s.Query()
	if e != nil {
		return e
	}
	if !sameHungService(pid, st) || remoteSession() {
		return errors.New("服务状态已改变")
	}
	if !reserved && atomic("data/rescue", []byte("recovery")) != nil {
		return errors.New("不能记录升级恢复状态")
	}
	if e = windows.TerminateProcess(proc, 1); e != nil {
		if !reserved {
			os.Remove("data/rescue")
		}
		return e
	}
	for i := 0; i < 12; i++ {
		time.Sleep(time.Second)
		st, e = s.Query()
		if e != nil {
			return e
		}
		if st.State == svc.Stopped {
			if e = s.Start(); e != nil {
				return e
			}
			break
		}
		if st.State == svc.Running && st.ProcessId != pid {
			break
		}
	}
	return verifyService(s)
}
func sameHungService(pid uint32, st svc.Status) bool {
	return pid != 0 && st.ProcessId == pid && (st.State == svc.StopPending || st.State == svc.Running)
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

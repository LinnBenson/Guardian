package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"strings"
	"time"
	"unsafe"
)

type Resources struct {
	MB, Handles, Threads uint32
	Warning              bool
}
type memoryInfo struct {
	Size, Faults                                                             uint32
	Peak, Working, PoolPeak, Pool, OtherPeak, Other, Page, PeakPage, Private uintptr
}

var kernel = windows.NewLazySystemDLL("kernel32.dll")
var getMemory = kernel.NewProc("K32GetProcessMemoryInfo")
var getHandles = kernel.NewProc("GetProcessHandleCount")

func readResources() Resources {
	var r Resources
	var mem memoryInfo
	mem.Size = uint32(unsafe.Sizeof(mem))
	self := uintptr(windows.CurrentProcess())
	if ok, _, _ := getMemory.Call(self, uintptr(unsafe.Pointer(&mem)), uintptr(mem.Size)); ok != 0 {
		r.MB = uint32(mem.Private >> 20)
	}
	getHandles.Call(self, uintptr(unsafe.Pointer(&r.Handles)))
	snap, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if e == nil {
		defer windows.CloseHandle(snap)
		t := windows.ThreadEntry32{}
		t.Size = uint32(unsafe.Sizeof(t))
		for e = windows.Thread32First(snap, &t); e == nil; e = windows.Thread32Next(snap, &t) {
			if t.OwnerProcessID == uint32(os.Getpid()) {
				r.Threads++
			}
		}
	}
	return r
}

type resourceTrend struct {
	since, last int64
	baseline    Resources
}

var trend resourceTrend

func (t *resourceTrend) observe(now int64, r Resources) bool {
	if t.last == 0 || now-t.last > 180 {
		t.baseline = r
		t.since = 0
	}
	t.last = now
	b := t.baseline
	high := r.MB >= 512 || r.Handles >= 4096 || r.Threads >= 256 ||
		(b.MB != 0 && r.MB > b.MB+192 && r.MB > 2*b.MB) ||
		(b.Handles != 0 && r.Handles > b.Handles+1000 && r.Handles > 2*b.Handles) ||
		(b.Threads != 0 && r.Threads > b.Threads+80 && r.Threads > 2*b.Threads)
	mark(&t.since, now, high)
	return high && now-t.since >= 180
}

// Never allow a stale copy or a different valid configuration to replace live settings.
func checkCopies(c Config) (bool, string) {
	expected, _ := json.Marshal(c)
	matches := func(b []byte) bool {
		v, e := decodeSettings(b)
		if e != nil {
			return false
		}
		plain, e := json.Marshal(v)
		return e == nil && bytes.Equal(expected, plain)
	}
	primary, e := os.ReadFile(primarySettings)
	backup, f := os.ReadFile(goodSettings)
	if e != nil && !os.IsNotExist(e) || f != nil && !os.IsNotExist(f) {
		return false, "无法读取配置文件"
	}
	p, q := matches(primary), matches(backup)
	if p && q {
		return true, ""
	}
	if !p && !q {
		return false, "配置与恢复副本均未通过校验，保留当前运行配置"
	}
	path, source, label := goodSettings, primary, "恢复副本"
	if !p {
		if _, err := decodeSettings(primary); err == nil {
			return false, "检测到不同的有效主配置，已暂停自动覆盖"
		}
		path, source, label = primarySettings, backup, "主配置"
	}
	if atomic(path, source) == nil {
		if b, err := os.ReadFile(path); err == nil && matches(b) {
			return true, label + "已修复并通过回读校验"
		}
	}
	return false, label + "修复失败"
}
func auditRuntime(c Config, h *Health, now int64) {
	h.Resources.Warning = trend.observe(now, h.Resources)
	if h.Resources.Warning && allowed("engine-resource", 3600) {
		msg := fmt.Sprintf("后台资源持续偏高，私有内存 %d MB，句柄 %d，线程 %d", h.Resources.MB, h.Resources.Handles, h.Resources.Threads)
		record("资源", msg, true)
		emit("engine", msg)
	}
	if allowed("settings-audit", 300) {
		ok, msg := checkCopies(c)
		if msg != "" && (ok || mirrorOK || allowed("bad-settings", 3600)) {
			record("配置", msg, !ok)
			emit("config", msg)
		}
		mirrorOK = ok
	}
	if b, e := os.ReadFile("data/recovery-result"); e == nil && os.Remove("data/recovery-result") == nil {
		if strings.Contains(string(b), "程序") {
			emit("integrity", string(b))
		} else {
			emit("rescue", string(b))
		}
		record("后台守护", string(b), strings.Contains(string(b), "未完成"))
	}
}
func uptimeSeconds() int64 { return int64(windows.DurationSinceBoot() / time.Second) }

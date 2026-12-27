package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"math/bits"
	"net"
	"strings"
	atom "sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var wlan = windows.NewLazySystemDLL("wlanapi.dll")
var wlanFree = wlan.NewProc("WlanFreeMemory")
var wlanActive atom.Bool

type wifiInfo struct {
	Profiles []string
	Current  string
	Status   string
}

var wireless wifiInfo

type wlanInterface struct {
	ID          windows.GUID
	Description [256]uint16
	State       uint32
}
type wlanProfile struct {
	Name  [256]uint16
	Flags uint32
}
type wlanParameters struct {
	Mode         uint32
	Profile      *uint16
	SSID, BSSIDs uintptr
	Type, Flags  uint32
}
type wlanTarget struct {
	ID   windows.GUID
	Name string
}

func openWLAN() uintptr {
	if wlan.Load() != nil {
		return 0
	}
	var h uintptr
	var ver uint32
	e, _, _ := wlan.NewProc("WlanOpenHandle").Call(2, 0, uintptr(unsafe.Pointer(&ver)), uintptr(unsafe.Pointer(&h)))
	if e != 0 {
		return 0
	}
	return h
}
func closeWLAN(h uintptr) { wlan.NewProc("WlanCloseHandle").Call(h, 0) }
func currentProfile(h uintptr, id *windows.GUID) string {
	var size uint32
	var ptr unsafe.Pointer
	e, _, _ := wlan.NewProc("WlanQueryInterface").Call(h, uintptr(unsafe.Pointer(id)), 7, 0, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&ptr)), 0)
	if e != 0 || ptr == nil {
		return ""
	}
	defer wlanFree.Call(uintptr(ptr))
	if size < 520 {
		return ""
	}
	return windows.UTF16ToString((*[256]uint16)(unsafe.Add(ptr, 8))[:])
}
func savedProfiles(h uintptr) (wifiInfo, []wlanTarget) {
	info := wifiInfo{Profiles: []string{}}
	if h == 0 {
		info.Status = "无线服务不可用"
		return info, nil
	}
	var ptr unsafe.Pointer
	e, _, _ := wlan.NewProc("WlanEnumInterfaces").Call(h, 0, uintptr(unsafe.Pointer(&ptr)))
	if e != 0 || ptr == nil {
		info.Status = "无法读取无线网卡"
		return info, nil
	}
	defer wlanFree.Call(uintptr(ptr))
	count := *(*uint32)(ptr)
	if count == 0 || count > 256 {
		info.Status = "未发现可用无线网卡"
		return info, nil
	}
	var targets []wlanTarget
	seen := map[string]bool{}
	for _, card := range unsafe.Slice((*wlanInterface)(unsafe.Add(ptr, 8)), count) {
		if card.State == 1 && info.Current == "" {
			info.Current = currentProfile(h, &card.ID)
		}
		var list unsafe.Pointer
		e, _, _ = wlan.NewProc("WlanGetProfileList").Call(h, uintptr(unsafe.Pointer(&card.ID)), 0, uintptr(unsafe.Pointer(&list)))
		if e != 0 || list == nil {
			info.Status = "部分网卡无法读取配置"
			continue
		}
		n := *(*uint32)(list)
		if n > 0 && n < 65536 {
			for _, p := range unsafe.Slice((*wlanProfile)(unsafe.Add(list, 8)), n) {
				name := windows.UTF16ToString(p.Name[:])
				if name == "" {
					continue
				}
				targets = append(targets, wlanTarget{card.ID, name})
				if !seen[name] {
					seen[name] = true
					info.Profiles = append(info.Profiles, name)
				}
			}
		}
		wlanFree.Call(uintptr(list))
	}
	if len(targets) == 0 && info.Status == "" {
		info.Status = "暂无后台可用的已保存网络"
	}
	return info, targets
}
func refreshWiFi() {
	h := openWLAN()
	if h != 0 {
		defer closeWLAN(h)
	}
	info, _ := savedProfiles(h)
	lock.Lock()
	wireless = info
	lock.Unlock()
}
func wifiValid(list []string) error {
	seen := map[string]bool{}
	if len(list) > 32 {
		return errors.New("最多使用 32 个候选网络")
	}
	for _, name := range list {
		if seen[name] || name == "" || len(name) > 1020 || strings.ContainsAny(name, "\x00\r\n") {
			return errors.New("无线网络名称无效或重复")
		}
		seen[name] = true
	}
	return nil
}
func wifiOrder(names []string, targets []wlanTarget) []wlanTarget {
	var plan []wlanTarget
	for _, name := range names {
		for _, t := range targets {
			if name == t.Name {
				plan = append(plan, t)
			}
		}
	}
	return plan
}
func connectProfile(h uintptr, t wlanTarget) bool {
	p, e := windows.UTF16PtrFromString(t.Name)
	if e != nil {
		return false
	}
	args := wlanParameters{Profile: p, Type: 3}
	code, _, _ := wlan.NewProc("WlanConnect").Call(h, uintptr(unsafe.Pointer(&t.ID)), uintptr(unsafe.Pointer(&args)), 0)
	return code == 0
}
func wifiPermitted(rev int64) bool {
	lock.Lock()
	ok := cfg.Rev == rev && cfg.Heal.Wifi && !cfg.Stopped && cfg.Until == 0 && !health.Online
	lock.Unlock()
	return ok && !remoteSession()
}
func tlsReachable(ctx context.Context, address string) bool {
	return tlsOn(ctx, address, 0)
}
func tlsOn(ctx context.Context, address string, index int) bool {
	dial := &net.Dialer{}
	if index > 0 {
		dial.Control = func(_, _ string, c syscall.RawConn) error {
			var sockErr error
			err := c.Control(func(h uintptr) {
				sockErr = windows.SetsockoptInt(windows.Handle(h), windows.IPPROTO_IP, 31, int(bits.ReverseBytes32(uint32(index))))
			})
			if err != nil {
				return err
			}
			return sockErr
		}
	}
	d := tls.Dialer{NetDialer: dial, Config: &tls.Config{MinVersion: tls.VersionTLS12}}
	c, err := d.DialContext(ctx, "tcp", address)
	if err != nil {
		return false
	}
	c.Close()
	return true
}
func internetOK() bool { return internetOn(0) }
func internetOn(index int) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	targets := []string{"223.5.5.5:443", "1.1.1.1:443", "8.8.8.8:443"}
	results := make(chan bool, len(targets))
	for i, address := range targets {
		go func() {
			if i > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Duration(i) * 350 * time.Millisecond):
				}
			}
			results <- tlsOn(ctx, address, index)
		}()
	}
	for range targets {
		select {
		case ok := <-results:
			if ok {
				return true
			}
		case <-ctx.Done():
			return false
		}
	}
	return false
}
func trySaved(c Config) {

	if !wifiPermitted(c.Rev) || internetOK() {
		return
	}
	h := openWLAN()
	if h == 0 {
		ensureWireless()
		h = openWLAN()
	}
	if h == 0 {
		record("网络", "无线服务暂不可用，稍后复查", true)
		return
	}
	defer closeWLAN(h)
	info, targets := savedProfiles(h)
	names := c.WiFi
	if len(names) == 0 {
		names = info.Profiles
	}
	plan := wifiOrder(names, targets)
	if len(plan) == 0 {
		record("网络", "优先列表没有后台可用的网络，请检查 Windows 保存的配置", true)
		return
	}
	runWiFiPlan(plan, func() bool { return wifiPermitted(c.Rev) }, internetOK, func(t wlanTarget) bool { return connectProfile(h, t) }, func(t wlanTarget) string { return currentProfile(h, &t.ID) }, func() { time.Sleep(3 * time.Second) })
}

func runWiFiPlan(plan []wlanTarget, permitted, online func() bool, connect func(wlanTarget) bool, current func(wlanTarget) string, wait func()) {
	for _, t := range plan {
		if online() || !permitted() {
			return
		}
		if !connect(t) {
			continue
		}
		time.AfterFunc(4*time.Second, requestLinks)
		record("网络", fmt.Sprintf("正在尝试连接 Wi-Fi · %s", t.Name), false)
		for range 5 {
			wait()
			if !permitted() {
				return
			}
			if online() {
				name := current(t)
				if name == "" {
					record("网络", "互联网已恢复，停止切换 Wi-Fi", false)
				} else {
					record("网络", "联网复检通过 · "+name, false)
				}
				return
			}
		}
		record("网络", "联网复检未通过 · "+t.Name, true)
	}
	record("网络", "本轮优先网络均未通过联网检查，冷却后重试", true)
}

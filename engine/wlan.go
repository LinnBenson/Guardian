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
	currentID windows.GUID
	Profiles  []string
	Current   string
	Status    string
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

// 网卡名称可以任意修改。直接使用 WLAN 接口状态，不依赖地址租约或配置读取权限。
func wirelessConnected() bool {
	h := openWLAN()
	if h == 0 {
		return false
	}
	defer closeWLAN(h)
	cards, err := wirelessCards(h)
	return err == nil && hasConnectedCard(cards)
}
func wirelessCards(h uintptr) ([]wlanInterface, error) {
	var ptr unsafe.Pointer
	e, _, _ := wlan.NewProc("WlanEnumInterfaces").Call(h, 0, uintptr(unsafe.Pointer(&ptr)))
	if e != 0 || ptr == nil {
		return nil, errors.New("无法读取无线网卡")
	}
	defer wlanFree.Call(uintptr(ptr))
	count := *(*uint32)(ptr)
	if count == 0 || count > 256 {
		return nil, errors.New("未发现可用无线网卡")
	}
	// 在释放 WLAN API 分配的列表前复制结构体，调用方不持有原生指针。
	return append([]wlanInterface(nil), unsafe.Slice((*wlanInterface)(unsafe.Add(ptr, 8)), count)...), nil
}
func hasConnectedCard(cards []wlanInterface) bool {
	for _, card := range cards {
		if card.State == 1 {
			return true
		}
	}
	return false
}
func savedProfiles(h uintptr) (wifiInfo, []wlanTarget) {
	info := wifiInfo{Profiles: []string{}}
	if h == 0 {
		info.Status = "无线服务不可用"
		return info, nil
	}
	cards, err := wirelessCards(h)
	if err != nil {
		info.Status = err.Error()
		return info, nil
	}
	var targets []wlanTarget
	seen := map[string]bool{}
	for _, card := range cards {
		if card.State == 1 && info.Current == "" {
			info.Current = currentProfile(h, &card.ID)
			info.currentID = card.ID
		}
		var list unsafe.Pointer
		e, _, _ := wlan.NewProc("WlanGetProfileList").Call(h, uintptr(unsafe.Pointer(&card.ID)), 0, uintptr(unsafe.Pointer(&list)))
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

// 原因在开始本轮恢复时固定，后续采样不完整不能抹掉回退资格。
func canContinueWiFi(c Config, rev int64, h Health, path bool, guard bool) bool {
	return c.Rev == rev && c.Heal.Wifi && !c.Stopped && c.Until == 0 && !guard && !h.Session && !h.FRP && (path || !h.Public)
}
func wifiPermitted(rev int64, path bool) bool {
	lock.Lock()
	ok := canContinueWiFi(cfg, rev, health, path, protected(policyNow()))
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
func trySaved(c Config, path bool, online func() bool, accepted func()) {

	if !wifiPermitted(c.Rev, path) || online() {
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
	ordered := wifiOrder(names, targets)
	lock.Lock()
	retryOriginal := wifiHistory[info.Current].RetryAfter <= time.Now().Unix()
	plan := eligibleProfiles(ordered, wifiHistory, time.Now().Unix(), info.Current)
	lock.Unlock()
	// 已关联不代表能上网。先试其他热点，全部失败时最后重连原热点。
	var original *wlanTarget
	for _, t := range ordered {
		if t.Name == info.Current && t.ID == info.currentID {
			original = &t
			break
		}
	}
	if path {
		// 线路试探只切原网卡，避免把同名热点的配置恢复到另一张网卡上。
		same := plan[:0]
		for _, t := range plan {
			if t.ID == info.currentID {
				same = append(same, t)
			}
		}
		plan = same
	}
	if path && (original == nil || len(plan) == 0) {
		return
	}
	if !path && original != nil && retryOriginal {
		plan = append(plan, *original)
	}
	if len(plan) == 0 {
		record("网络", "候选网络不可用或正在冷却，稍后重试", true)
		return
	}
	permitted := func() bool { return wifiPermitted(c.Rev, path) }
	current := func(t wlanTarget) string { return currentProfile(h, &t.ID) }
	wait := func() { time.Sleep(3 * time.Second); signal() }
	switched := false
	connect := func(t wlanTarget) bool {
		if !connectProfile(h, t) {
			return false
		}
		switched = true
		accepted()
		return true
	}
	runWiFiPlan(plan, permitted, online, connect, current, wait)
	if path && switched && !online() && permitted() {
		restoreOriginal(*original, permitted, current, func(t wlanTarget) bool { return connectProfile(h, t) }, wait)
	}
}

// 回退与新一轮候选选择分开处理，不受候选冷却影响。每次动作前保留会话和维护保护。
func restoreOriginal(original wlanTarget, permitted func() bool, current func(wlanTarget) string, connect func(wlanTarget) bool, wait func()) bool {
	for range 2 {
		if current(original) == original.Name {
			return true
		}
		if !permitted() {
			return false
		}
		if !connect(original) {
			wait()
			continue
		}
		for range 5 {
			wait()
			if current(original) == original.Name {
				record("网络", "备用线路未恢复 FRP，已返回原网络", true)
				return true
			}
			if !permitted() {
				return false
			}
		}
	}
	record("网络", "原网络回退未通过复检，请检查无线信号", true)
	return false
}

func runWiFiPlan(plan []wlanTarget, permitted, online func() bool, connect func(wlanTarget) bool, current func(wlanTarget) string, wait func()) {
	for _, t := range plan {
		if !permitted() || online() {
			return
		}
		// 探测可能耗时数秒，发出连接请求前再次检查维护、会话及配置变动。
		if !permitted() {
			return
		}
		if !connect(t) {
			rememberProfile(t.Name, false)
			continue
		}
		time.AfterFunc(4*time.Second, requestLinks)
		record("网络", fmt.Sprintf("正在尝试连接 Wi-Fi · %s", t.Name), false)
		for range 5 {
			wait()
			if !permitted() {
				if current(t) == t.Name && online() {
					rememberProfile(t.Name, true)
				}
				return
			}
			if online() {
				name := current(t)
				if name == t.Name {
					rememberProfile(name, true)
				}
				if name == "" {
					record("网络", "连接检测通过，停止切换 Wi-Fi", false)
				} else {
					record("网络", "连接检测通过 · "+name, false)
				}
				return
			}
		}
		rememberProfile(t.Name, false)
		record("网络", "联网复检未通过 · "+t.Name, true)
	}
	record("网络", "本轮候选网络均未通过恢复检查，稍后重试", true)
}

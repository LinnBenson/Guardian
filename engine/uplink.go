package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"time"
	"unsafe"
)

type adapter struct {
	ID                                         string
	Index, Metric, Route                       int
	Wireless, Disabled, Up, DefaultRoute, Auto bool
}
type metricLease struct {
	Original, Applied int
	Auto              bool
}
type uplinkStatus struct{ Wired, Radio string }

var uplink uplinkStatus
var wakeLinks = make(chan struct{}, 1)

func requestLinks() {
	select {
	case wakeLinks <- struct{}{}:
	default:
	}
}

//go:embed network.ps1
var networkScript string

func networkCommand(mode string, a adapter, value int) ([]byte, error) {
	timeout := 18 * time.Second
	if mode == "renew" || mode == "reset" {
		timeout = 45 * time.Second
	}
	ctx, stop := context.WithTimeout(context.Background(), timeout)
	defer stop()
	exe := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, exe, "-NoProfile", "-NonInteractive", "-Command", strings.TrimPrefix(networkScript, "\ufeff"))
	cmd.Env = append(os.Environ(), "GUARDIAN_ACTION="+mode, "GUARDIAN_INDEX="+strconv.Itoa(a.Index), "GUARDIAN_ID="+a.ID, "GUARDIAN_EXPECTED="+strconv.Itoa(a.Metric), "GUARDIAN_VALUE="+strconv.Itoa(value))
	if mode == "reset" || mode == "renew" {
		cmd.Env = append(cmd.Env, fmt.Sprint("GUARDIAN_RDP=", rdpPort()))
	}
	return cmd.Output()
}
func adapters() ([]adapter, error) {
	b, e := networkCommand("scan", adapter{}, 0)
	if e != nil {
		return nil, e
	}
	var cards []adapter
	e = json.Unmarshal(b, &cards)
	return cards, e
}
func airplane() bool {
	k, e := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\RadioManagement\SystemRadioState`, registry.QUERY_VALUE)
	if e != nil {
		return !os.IsNotExist(e)
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("")
	return err != nil || v != 0
}

type phy struct{ Index, Software, Hardware uint32 }

func radioStates(h uintptr, id *windows.GUID) []phy {
	var n uint32
	var ptr unsafe.Pointer
	code, _, _ := wlan.NewProc("WlanQueryInterface").Call(h, uintptr(unsafe.Pointer(id)), 4, 0, uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&ptr)), 0)
	if code != 0 || ptr == nil {
		return nil
	}
	defer wlanFree.Call(uintptr(ptr))
	if n < 4 {
		return nil
	}
	count := *(*uint32)(ptr)
	if count == 0 || count > 64 || n < 4+12*count {
		return nil
	}
	return append([]phy(nil), unsafe.Slice((*phy)(unsafe.Add(ptr, 4)), count)...)
}
func radioOn(h uintptr, id *windows.GUID, enable bool) string {
	states := radioStates(h, id)
	if len(states) == 0 {
		return "未确认"
	}
	off := false
	for _, p := range states {
		if p.Hardware != 1 {
			continue
		}
		if p.Software == 1 {
			return "已开启"
		}
		if p.Software == 2 {
			off = true
		}
	}
	if !off {
		return "硬件不可用"
	}
	if !enable {
		return "已关闭"
	}
	for _, p := range states {
		if p.Hardware != 1 || p.Software != 2 {
			continue
		}
		req := phy{Index: p.Index, Software: 1}
		wlan.NewProc("WlanSetInterface").Call(h, uintptr(unsafe.Pointer(id)), 4, unsafe.Sizeof(req), uintptr(unsafe.Pointer(&req)), 0)
	}
	time.Sleep(time.Second)
	return radioOn(h, id, false)
}
func linkAllowed(rev int64) bool {
	lock.Lock()
	defer lock.Unlock()
	return health.Checked != 0 && !health.ClockUnsafe && !health.ClientMissing && cfg.Rev == rev && !cfg.Stopped && cfg.Until == 0
}
func checkRadio(cards []adapter, c Config, repair bool) string {
	if airplane() {
		return "飞行模式或状态受限"
	}
	var wifi []adapter
	for _, a := range cards {
		if a.Wireless {
			wifi = append(wifi, a)
		}
	}
	if len(wifi) == 0 {
		return "无无线网卡"
	}
	for _, a := range wifi {
		if a.Up {
			return "已开启"
		}
	}
	if repair && linkAllowed(c.Rev) {
		ensureWireless()
	}
	status := "未确认"
	for _, a := range wifi {
		if a.Disabled {
			status = "无线网卡已禁用"
			if !repair || len(wifi) != 1 || !linkAllowed(c.Rev) {
				continue
			}
			if _, e := networkCommand("enable", a, 0); e != nil {
				record("网络", "未能启用无线网卡，稍后重试", true)
				continue
			}
			record("网络", "无线网卡已重新启用并通过检查", false)
		}
		id, e := windows.GUIDFromString(a.ID)
		if e != nil {
			continue
		}
		h := openWLAN()
		if h == 0 {
			return "无线服务未启动"
		}
		status = radioOn(h, &id, false)
		if status == "已关闭" && repair && linkAllowed(c.Rev) && !airplane() {
			status = radioOn(h, &id, true)
			record("网络", "Wi-Fi 开关恢复复检："+status, status != "已开启")
		}
		closeWLAN(h)
		if status == "已开启" {
			return status
		}
	}
	return status
}
func metricPlan(cards []adapter, leases map[string]metricLease, probe func(int) bool) (map[string]int, string) {
	desired := map[string]int{}
	wired, wireless := []adapter{}, []adapter{}
	state := "网线未连接"
	for _, a := range cards {
		if !a.Up {
			continue
		}
		if !a.Wireless {
			state = "等待有线网关"
		}
		if !a.DefaultRoute || a.Index <= 0 || a.Metric <= 0 {
			continue
		}
		if old, ok := leases[a.ID]; ok && a.Metric == old.Applied && !a.Auto {
			a.Metric = old.Original
		}
		if a.Wireless {
			wireless = append(wireless, a)
		} else {
			wired = append(wired, a)
		}
	}
	if len(wired) == 0 {
		return desired, state
	}
	best := int(^uint(0) >> 1)
	var winner string
	for _, a := range wired {
		if probe(a.Index) && a.Route+a.Metric < best {
			best = a.Route + a.Metric
			winner = a.ID
		}
	}
	state = "有线可用"
	if winner == "" {
		for _, a := range wireless {
			if probe(a.Index) && a.Route+a.Metric < best {
				best = a.Route + a.Metric
				winner = a.ID
			}
		}
		if winner == "" {
			return nil, "有线未通过联网检查"
		}
		state = "有线不可用 · Wi-Fi 备用"
	}
	for _, a := range append(wired, wireless...) {
		if a.ID != winner && a.Route+a.Metric <= best {
			target := best + 10 - a.Route
			if target <= 0 || target > 65535 {
				return nil, "路由优先级超出范围"
			}
			desired[a.ID] = target
		}
	}
	return desired, state
}

const metricFile = "data/route-priority.json"

func saveLeases(leases map[string]metricLease) error {
	b, e := json.Marshal(leases)
	if e != nil {
		return e
	}
	return atomic(metricFile, b)
}
func applyMetrics(cards []adapter, leases map[string]metricLease, plan map[string]int, c Config) bool {
	if plan == nil {
		return true
	}
	ok := true
	for _, a := range cards {
		old, found := leases[a.ID]
		if found && a.Metric <= 0 {
			continue
		}
		if found && (old.Applied != a.Metric || a.Auto) {
			delete(leases, a.ID)
			saveLeases(leases)
			continue
		}
		value, needed := plan[a.ID]
		if !needed && !found || needed && value == a.Metric {
			continue
		}
		lock.Lock()
		hold := health.Guarded || protected(policyNow()) || wlanActive.Load()
		lock.Unlock()
		if hold || !linkAllowed(c.Rev) || remoteSession() {
			return false
		}
		if needed {
			next := old
			if !found {
				next = metricLease{Original: a.Metric, Auto: a.Auto}
			}
			next.Applied = value
			leases[a.ID] = next
			if saveLeases(leases) != nil {
				if found {
					leases[a.ID] = old
				} else {
					delete(leases, a.ID)
				}
				return false
			}
		} else {
			value = old.Original
			if old.Auto {
				value = 0
			}
		}
		if _, e := networkCommand("metric", a, value); e != nil {
			ok = false
			record("网络", "未能确认物理网卡优先级，稍后复查", true)
			continue
		}
		if !needed {
			delete(leases, a.ID)
			saveLeases(leases)
		}
		record("网络", fmt.Sprintf("物理网卡 %d 的 IPv4 优先级已调整并回读确认", a.Index), false)
	}
	return ok
}
func monitorLinks() {
	leases := map[string]metricLease{}
	if b, e := os.ReadFile(metricFile); e == nil {
		json.Unmarshal(b, &leases)
	}
	if leases == nil {
		leases = map[string]metricLease{}
	}
	var lastRadio time.Time
	var fallback failureWindow
	for {
		lock.Lock()
		c := cfg
		lock.Unlock()
		if !c.Stopped && c.Until == 0 {
			cards, err := adapters()
			status := uplinkStatus{Wired: "读取中", Radio: "读取中"}
			if err == nil {
				repair := c.Heal.Radio && time.Since(lastRadio) > 2*time.Minute && !wlanActive.Load()
				status.Radio = checkRadio(cards, c, repair)
				if repair && status.Radio != "已开启" {
					lastRadio = time.Now()
				}
				plan := map[string]int{}
				status.Wired = "跟随系统"
				if c.Heal.Wired {
					plan, status.Wired = metricPlan(cards, leases, internetOn)
					if status.Wired == "有线不可用 · Wi-Fi 备用" {
						if !fallback.observe(fmt.Sprint(plan), policyNow(), 3, 45) {
							plan = nil
							status.Wired = "有线波动 · 等待复检"
						}
					} else {
						fallback = failureWindow{}
					}
				}
				if !applyMetrics(cards, leases, plan, c) {
					status.Wired = "等待复检"
				}
			} else {
				status = uplinkStatus{"检测失败", "检测失败"}
			}
			lock.Lock()
			prev := uplink
			uplink = status
			lock.Unlock()
			if prev != status {
				if err != nil {
					record("网络", "无法读取网卡状态："+err.Error(), true)
				}
				if prev.Wired != "" && prev.Wired != status.Wired {
					record("网络", "有线优先检查："+status.Wired, false)
				}
				go refreshWiFi()
				signal()
			}
		}
		select {
		case <-wakeLinks:
		case <-time.After(30 * time.Second):
		}
	}
}

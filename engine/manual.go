package main

import (
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"slices"
	"time"
	"unsafe"
)

type manualStatus struct {
	Target, Message string
	Active, Failed  bool
	Finished        int64
}

var manual manualStatus

// 只允许从优先列表发起切换。原热点即使未加入优先级，也必须有可回退的系统配置。
func startManual(r request) error {
	if r.Name == "" || r.Previous == "" || r.Name == r.Previous || !slices.Contains(cfg.WiFi, r.Name) || r.Data.Rev != cfg.Rev {
		return errors.New("网络列表已变化，请刷新后再试")
	}
	if !wlanActive.CompareAndSwap(false, true) {
		return errors.New("正在切换 Wi-Fi，请稍候")
	}
	manual = manualStatus{Target: r.Name, Active: true, Message: "正在核对原网络和目标网卡"}
	loss = failureWindow{}
	needRDP := false
	for name, w := range workers {
		s := stats[name]
		if s.PID == w.state().PID && s.RDP {
			needRDP = true
		}
	}
	go manualConnect(r.Previous, r.Name, needRDP, health.FRP, r.Data.Rev)
	return nil
}

func manualTargets(info wifiInfo, targets []wlanTarget, previous, name string) (wlanTarget, wlanTarget, bool) {
	from := wlanTarget{ID: info.currentID, Name: previous}
	to := wlanTarget{ID: info.currentID, Name: name}
	return from, to, previous != "" && previous == info.Current && previous != name && slices.Contains(targets, from) && slices.Contains(targets, to)
}

type manualTrial struct {
	current  func() string
	join     func(string) bool
	internet func() bool
	ready    func(time.Time) bool
	wait     func()
	now      func() time.Time
	progress func(string)
}

// 切换由服务执行，不依赖界面轮询或远程会话存活。必须看到目标配置并从该网卡出网。
func (t manualTrial) verify(name string) string {
	end := t.now().Add(60 * time.Second)
	var associated time.Time
	passed := 0
	for t.now().Before(end) {
		t.wait()
		if t.current() != name {
			if !associated.IsZero() {
				return "目标 Wi-Fi 已断开"
			}
			if end.Sub(t.now()) <= 40*time.Second {
				return "未能连接目标 Wi-Fi"
			}
			continue
		}
		if associated.IsZero() {
			associated = t.now()
			t.progress("正在通过 " + name + " 验证互联网连接")
		}
		if !t.internet() {
			passed = 0
			if t.now().Sub(associated) >= 22*time.Second {
				return "目标 Wi-Fi 未通过联网检查"
			}
			continue
		}
		if t.current() != name {
			return "验证时无线网络已改变"
		}
		passed++
		if passed < 2 {
			continue
		}
		if t.ready(associated) {
			return ""
		}
		t.progress("公网验证通过，等待远程入口恢复")
	}
	if passed < 2 {
		return "目标 Wi-Fi 未通过联网检查"
	}
	return "远程入口未在限定时间内恢复"
}

func (t manualTrial) run(previous, name string) (string, bool) {
	t.progress("正在连接 " + name)
	failure := "Windows 未接受连接请求"
	if t.join(name) {
		failure = t.verify(name)
	} else if t.current() == previous {
		return failure + "，仍连接 " + previous, true
	}
	if failure == "" {
		return "已连接并验证 " + name, false
	}
	t.progress(failure + "，正在返回 " + previous)
	// 即使读到的仍是旧热点，也要覆盖可能尚在排队的异步连接请求。
	for range 2 {
		t.join(previous)
		for range 6 {
			t.wait()
			if t.current() != previous {
				continue
			}
			if t.internet() && t.current() == previous {
				return failure + "，已返回 " + previous + " 并验证联网", true
			}
		}
		if t.current() == previous {
			return failure + "，已返回 " + previous + "，原网络联网待确认", true
		}
	}
	return failure + "，未能返回 " + previous + "，请检查原热点", true
}

// 通过 GUID 解析正在使用的接口索引，绑定 TLS 探测，避免有线网络代替目标 Wi-Fi 通过验证。
func manualInterface(id windows.GUID) int {
	api := windows.NewLazySystemDLL("iphlpapi.dll")
	var luid uint64
	var index uint32
	if code, _, _ := api.NewProc("ConvertInterfaceGuidToLuid").Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&luid))); code != 0 {
		return 0
	}
	if code, _, _ := api.NewProc("ConvertInterfaceLuidToIndex").Call(uintptr(unsafe.Pointer(&luid)), uintptr(unsafe.Pointer(&index))); code != 0 {
		return 0
	}
	return int(index)
}
func manualConnect(previous, name string, needRDP, needFRP bool, rev int64) {
	msg, failed := "未切换，请刷新并确认原热点和目标热点均保存在同一网卡", true
	defer func() {
		refreshWiFi()
		lock.Lock()
		manual = manualStatus{Target: name, Message: msg, Failed: failed, Finished: time.Now().Unix()}
		wlanActive.Store(false)
		lock.Unlock()
		record("手动切换", msg, failed)
		signal()
		requestLinks()
	}()
	if airplane() {
		msg = "无线受限，请检查飞行模式"
		return
	}
	h := openWLAN()
	if h == 0 {
		msg = "无法打开无线服务，未切换"
		return
	}
	defer closeWLAN(h)
	info, targets := savedProfiles(h)
	from, to, ok := manualTargets(info, targets, previous, name)
	if !ok {
		return
	}
	index := manualInterface(from.ID)
	if index <= 0 {
		msg = "无法确认原无线网卡，未切换"
		return
	}
	lock.Lock()
	changed := cfg.Rev != rev
	lock.Unlock()
	current := func() string { return currentProfile(h, &from.ID) }
	if changed || current() != previous {
		msg = "原网络或配置已变化，未切换"
		return
	}
	record("手动切换", fmt.Sprintf("从 %s 尝试连接 %s", previous, name), false)
	trial := manualTrial{
		current: current,
		join: func(n string) bool {
			if n == name {
				return connectProfile(h, to)
			}
			return connectProfile(h, from)
		},
		internet: func() bool { return internetOn(index) },
		ready: func(since time.Time) bool {
			lock.Lock()
			defer lock.Unlock()
			if !needRDP && !needFRP {
				return true
			}
			if health.sampled.Before(since) || time.Since(health.sampled) > 15*time.Second {
				return false
			}
			if needRDP {
				return health.rdpVerified
			}
			return health.FRP
		},
		wait:     func() { time.Sleep(2 * time.Second); signal() },
		now:      time.Now,
		progress: func(step string) { lock.Lock(); manual.Message = step; lock.Unlock() },
	}
	msg, failed = trial.run(previous, name)

}

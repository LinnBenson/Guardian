package main

import (
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"strings"
	"time"
)

func ensureWireless() {
	m, e := mgr.Connect()
	if e != nil {
		return
	}
	defer m.Disconnect()
	s, e := m.OpenService("WlanSvc")
	if e != nil {
		return
	}
	defer s.Close()
	if st, e := s.Query(); e == nil && st.State == svc.Stopped && s.Start() == nil {
		time.Sleep(3 * time.Second)
	}
}
func wifiStage(age int64, reset bool) string {
	if age >= 1800 && reset {
		return "reset"
	}
	if age >= 300 {
		return "renew"
	}
	return "connect"
}
func recoverWiFi(c Config, age int64, reset, path bool) {
	attempted := false
	defer func() {
		lock.Lock()
		if attempted && cfg.Rev == c.Rev {
			if path {
				reviewLater("/wifi-path", "FRP 备用线路", 5*time.Second)
			} else {
				reviewLater("/wifi", "公网连接", 5*time.Second)
			}
		}
		wlanActive.Store(false)
		lock.Unlock()
		signal()
	}()
	defer refreshWiFi()
	online := func() bool {
		lock.Lock()
		verified := health.FRP
		lock.Unlock()
		return verified || !path && internetOK()
	}
	if airplane() || !wifiPermitted(c.Rev, path) || online() {
		return
	}
	ensureWireless()
	// 重置网卡会清除当前关联，必须在操作前记下原配置和网卡。
	var before *wlanTarget
	if h := openWLAN(); h != 0 {
		info, profiles := savedProfiles(h)
		before = originalProfile(info, profiles)
		closeWLAN(h)
	}
	mode := wifiStage(age, reset)
	if mode != "connect" && wifiPermitted(c.Rev, path) {
		out, err := networkCommand(mode, adapter{}, 0)
		if err != nil {
			record("网络", "无线网卡恢复未完成，继续检查可用网络", true)
		} else if strings.Contains(string(out), "applied") {
			attempted = true
			markWiFiAttempt(false, mode, policyNow())
			action := "续租 DHCP 地址"
			if mode == "reset" {
				action = "重启无线网卡"
			}
			time.Sleep(5 * time.Second)
			if internetOK() {
				record("网络", action+"后已恢复联网", false)
				return
			}
			record("网络", action+"后仍未联网", true)
		}
	}
	trySaved(c, path, before, attempted, online, func() { attempted = true; markWiFiAttempt(path, "connect", policyNow()) })
}

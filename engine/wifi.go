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
func recoverWiFi(c Config, age int64, reset bool) {
	defer wlanActive.Store(false)
	defer signal()
	defer refreshWiFi()
	defer func() {
		lock.Lock()
		if cfg.Rev == c.Rev {
			reviewLater("/wifi", "无线网络", 5*time.Second)
		}
		lock.Unlock()
	}()
	if airplane() || !wifiPermitted(c.Rev) || internetOK() {
		return
	}
	ensureWireless()
	mode := wifiStage(age, reset)
	if mode != "connect" && wifiPermitted(c.Rev) {
		out, err := networkCommand(mode, adapter{}, 0)
		if err != nil {
			record("网络", "无线网卡恢复未完成，继续检查可用网络", true)
		} else if strings.Contains(string(out), "applied") {
			action := "续租 DHCP 地址"
			if mode == "reset" {
				action = "重启无线网卡"
			}
			time.Sleep(5 * time.Second)
			ok := internetOK()
			result := "后仍未联网"
			if ok {
				result = "后已恢复联网"
			}
			record("网络", action+result, !ok)
			if ok {
				return
			}
		}
	}
	trySaved(c)
}

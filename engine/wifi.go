package main

import (
	"context"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"os"
	"os/exec"
	"path/filepath"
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
func networkHeal(seconds int64, offline bool) {
	defer wlanActive.Store(false)
	defer signal()
	if remoteSession() || internetOK() {
		return
	}
	mode := "connect"
	if offline && seconds >= 1800 && seconds%1800 < 140 {
		mode = "reset"
	} else if offline && seconds >= 300 {
		mode = "renew"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	exe := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, exe, "-NoProfile", "-NonInteractive", "-File", "network.ps1", mode)
	if err := cmd.Run(); err != nil {
		record("网络", "网络恢复未完成，将稍后重试", true)
	} else {
		record("网络", "已执行无线网络恢复检查", false)
	}
}

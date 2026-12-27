package main

import (
	"strings"
	"testing"
	"time"
)

func TestManualTrial(t *testing.T) {
	for _, tc := range []struct {
		mode, want string
		failed     bool
		attempts   int
	}{
		{"ok", "已连接并验证", false, 0},
		{"reject", "未接受", true, 0},
		{"unavailable", "已返回", true, 1},
		{"noTLS", "联网检查", true, 1},
		{"noRDP", "远程入口未", true, 1},
		{"lateRDP", "已连接并验证", false, 0},
		{"other", "已返回", true, 1},
		{"retry", "已返回", true, 2},
		{"lost", "未能返回", true, 2},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			start := time.Unix(100, 0)
			now := start
			ssid := "old"
			restores, probes := 0, 0
			trial := manualTrial{
				now:      func() time.Time { return now },
				progress: func(string) {},
				wait:     func() { now = now.Add(2 * time.Second) },
				current:  func() string { return ssid },
				join: func(n string) bool {
					if n == "old" {
						restores++
						if tc.mode == "lost" || tc.mode == "retry" && restores == 1 {
							return false
						}
					} else {
						if tc.mode == "reject" {
							return false
						}
						if tc.mode == "unavailable" {
							ssid = ""
							return true
						}
					}
					ssid = n
					return true
				},
				internet: func() bool {
					if ssid == "old" {
						return true
					}
					probes++
					if tc.mode == "other" {
						ssid = "other"
					}
					return tc.mode != "noTLS" && tc.mode != "retry" && tc.mode != "lost"
				},
				ready: func(since time.Time) bool {
					if !since.After(start) {
						t.Fatal("使用了旧样本")
					}
					return tc.mode != "noRDP" && (tc.mode != "lateRDP" || now.Sub(since) >= 30*time.Second)
				},
			}
			msg, failed := trial.run("old", "new")
			if failed != tc.failed || !strings.Contains(msg, tc.want) || restores != tc.attempts || !failed && (ssid != "new" || probes < 2) {
				t.Fatalf("%s failed=%v restores=%d probes=%d", msg, failed, restores, probes)
			}
		})
	}
}
func TestManualCardAndSource(t *testing.T) {
	info := wifiInfo{Current: "old"}
	info.currentID.Data1 = 1
	profiles := []wlanTarget{{ID: info.currentID, Name: "old"}, {ID: info.currentID, Name: "new"}}
	if _, _, ok := manualTargets(info, profiles, "old", "new"); !ok {
		t.Fatal("同网卡切换")
	}
	if _, _, ok := manualTargets(info, profiles, "stale", "new"); ok {
		t.Fatal("原网络已变化")
	}
	profiles[1].ID.Data1 = 2
	if _, _, ok := manualTargets(info, profiles, "old", "new"); ok {
		t.Fatal("跨网卡切换")
	}
}

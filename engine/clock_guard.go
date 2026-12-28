package main

import (
	"crypto/x509"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"syscall"
	"time"
	"unsafe"
)

type MaintenanceLease struct {
	Session        string
	Start, Seconds int64
}

// Windows 的本次启动标识不依赖当前日期。读取失败时仍由运行时长限制维护窗口。
var sessionID = func() string {
	var info [32]byte
	proc := windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQuerySystemInformation")
	status, _, _ := proc.Call(90, uintptr(unsafe.Pointer(&info)), uintptr(len(info)), 0)
	if status != 0 {
		return ""
	}
	return fmt.Sprintf("%x", info[:16])
}()

func newLease(seconds int64) MaintenanceLease {
	return MaintenanceLease{sessionID, uptimeSeconds(), seconds}
}
func remaining(c Config, wall, up int64, session string) int64 {
	l := c.Lease
	if c.Until == 0 {
		return 0
	}
	if l.Seconds == 0 {
		if c.Until < 0 {
			if maintenanceActive(c.Until, wall, wall-up) {
				return -1
			}
			return 0
		}
		return min(max(c.Until-wall, 0), int64(14400))
	}
	if l.Start < 0 || l.Seconds > 14400 || l.Seconds < -1 {
		return 0
	}
	same := up >= l.Start && (session == l.Session || session == "" || l.Session == "")
	if l.Seconds == -1 {
		if same && c.Until < 0 && (l.Session != "" && session != "" || maintenanceActive(c.Until, wall, wall-up)) {
			return -1
		}
		return 0
	}
	if !same {
		return max(int64(0), min(c.Until-wall, l.Seconds-up))
	}
	return max(int64(0), l.Seconds-(up-l.Start))
}
func leaseActive(c Config) bool {
	return remaining(c, time.Now().Unix(), uptimeSeconds(), sessionID) != 0
}
func displayUntil(c Config) int64 {
	now := time.Now().Unix()
	r := remaining(c, now, uptimeSeconds(), sessionID)
	if r > 0 {
		return now + r
	}
	if r < 0 {
		return c.Until
	}
	return 0
}
func normalizeMaintenance() {
	if cfg.Until == 0 {
		return
	}
	now := time.Now().Unix()
	r := remaining(cfg, now, uptimeSeconds(), sessionID)
	if r != 0 && cfg.Lease.Seconds != 0 && cfg.Lease.Session == sessionID && cfg.Lease.Start <= uptimeSeconds() {
		return
	}
	cfg.Lease = MaintenanceLease{}
	if r == 0 {
		cfg.Until = 0
	} else {
		cfg.Lease = newLease(r)
		if r > 0 {
			cfg.Until = now + r
		}
	}
	if cfg.save() != nil {
		record("维护", "无法保存维护计时，请检查配置目录", true)
	}
}

func dateError(e error) bool {
	var cert x509.CertificateInvalidError
	return errors.As(e, &cert) && cert.Reason == x509.Expired || errors.Is(e, syscall.Errno(0x800B0101))
}
func suspectTime(now, baseline int64, valid, dateFailure, previous bool) bool {
	if valid {
		return false
	}
	return previous || dateFailure || now < 1704067200 || now < baseline-300 || now > baseline+300
}

var clockOffset int64

func checkClock(valid, dateFailure, previous bool) bool {
	now := time.Now().Unix()
	// 服务运行时比对单调时间；冷启动时还检查上次成功验证证书的日期。
	if valid {
		clockOffset = now - policyNow()
	}
	bad := suspectTime(now, policyNow()+clockOffset, valid, dateFailure, previous)
	const file = "data/last-tls"
	if valid || !previous {
		var last int64
		if b, e := os.ReadFile(file); e == nil {
			fmt.Sscan(string(b), &last)
		}
		if valid {
			if abs(now-last) > 86400 {
				atomic(file, []byte(fmt.Sprint(now)))
			}
		} else if now < last-300 {
			bad = true
		}
	}
	return bad
}

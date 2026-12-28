package main

import (
	"crypto/sha256"
	"crypto/x509"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestBoundedMaintenanceClock(t *testing.T) {
	c := defaults()
	c.Until = 2000000000
	c.Lease = MaintenanceLease{"same", 100, 900}
	if remaining(c, 1, 999, "same") != 1 || remaining(c, 1, 1000, "same") != 0 || remaining(c, 3000000000, 500, "same") != 500 {
		t.Fatal("系统时间跳变改变维护时长")
	}
	if remaining(c, 1, 901, "new") != 0 {
		t.Fatal("重启后维护超限")
	}
	c.Lease.Seconds = 14401
	if remaining(c, 1, 200, "same") != 0 {
		t.Fatal("非法时长")
	}
	c.Lease = MaintenanceLease{}
	if remaining(c, 1, 200, "same") != 14400 {
		t.Fatal("旧版本迁移上限")
	}
	c.Until = -100
	c.Lease = MaintenanceLease{"same", 10, -1}
	if remaining(c, 1000, 300, "same") != -1 || remaining(c, 1000, 300, "new") != 0 {
		t.Fatal("维护至重启")
	}
}
func TestTimeProtection(t *testing.T) {
	now := time.Now().Unix()
	e := fmt.Errorf("TLS: %w", x509.CertificateInvalidError{Reason: x509.Expired})
	if !dateError(e) || dateError(os.ErrNotExist) {
		t.Fatal("证书错误分类")
	}
	if !suspectTime(now, now, false, true, false) || !suspectTime(now-3600, now, false, false, false) || !suspectTime(now, now, false, false, true) || suspectTime(now, now, true, false, true) || suspectTime(now, now, false, false, false) {
		t.Fatal("时钟保护")
	}
	c := defaults()
	if canContinueWiFi(c, c.Rev, Health{ClockUnsafe: true}, false, false) || canContinueWiFi(c, c.Rev, Health{ClientMissing: true}, true, false) {
		t.Fatal("禁止切网")
	}
}
func TestSnapshotAndDegraded(t *testing.T) {
	t.Chdir(t.TempDir())
	if e := os.Mkdir("data", 0700); e != nil {
		t.Fatal(e)
	}
	prev, mirror, used, snap, deg := cfg, mirrorOK, usedMirror, fromSnapshot, degraded
	defer func() { cfg, mirrorOK, usedMirror, fromSnapshot, degraded = prev, mirror, used, snap, deg }()
	c := defaults()
	c.Rev = 210
	c.Opts[12] = true
	c.Bot = "123:test"
	c.Chat = "555"
	if e := c.save(); e != nil {
		t.Fatal(e)
	}
	old, _ := os.ReadFile(snapshotFile)
	c.Rev++
	c.Stopped = true
	if e := c.save(); e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{primarySettings, goodSettings} {
		if e := atomic(path, []byte("corrupt")); e != nil {
			t.Fatal(e)
		}
	}
	if !bootSettings() || !fromSnapshot || !cfg.Stopped || cfg.Rev != 211 {
		t.Fatal("最近有效快照恢复")
	}
	for _, path := range []string{primarySettings, goodSettings} {
		if b, _ := os.ReadFile(path + ".damaged"); string(b) != "corrupt" {
			t.Fatal("未保留损坏文件")
		}
		atomic(path, []byte("bad"))
	}
	atomic(snapshotFile, old)
	if bootSettings() {
		t.Fatal("回退到过时节点")
	}
	cfg = safeSettings()
	degraded = true
	if !cfg.Stopped || cfg.Heal.Wifi || cfg.Bot != c.Bot || len(cfg.Nodes) != 0 || apply(request{Op: "put"}) == nil || apply(request{Op: "get"}) != nil {
		t.Fatal("降级保护")
	}
	if e := c.save(); e != nil || !bootSettings() {
		t.Fatal("修复后重试失败")
	}
}
func TestMissingClientNoWriteback(t *testing.T) {
	t.Chdir(t.TempDir())
	original, digest := binaryPath, clientDigest
	defer func() { binaryPath = original; clientDigest = digest; clientCache.file = nil }()
	binaryPath = "sample.txt"
	clientDigest = fmt.Sprintf("%x", sha256.Sum256([]byte("valid")))
	if clientReady() {
		t.Fatal("缺失文件")
	}
	if _, e := os.Stat(binaryPath); !os.IsNotExist(e) {
		t.Fatal("不应自动写回")
	}
	os.WriteFile(binaryPath, []byte("unexpected"), 0600)
	if clientReady() {
		t.Fatal("文件摘要不匹配")
	}
	os.WriteFile(binaryPath, []byte("valid"), 0600)
	if !clientReady() {
		t.Fatal("应识别已恢复的文件")
	}
}

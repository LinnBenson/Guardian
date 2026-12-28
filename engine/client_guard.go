package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

// 构建时绑定随包分发的 frpc。只检查文件，不恢复被安全软件隔离的程序。
var clientDigest string
var clientCache struct {
	sync.Mutex
	file    os.FileInfo
	checked time.Time
}

func clientReady() bool {
	clientCache.Lock()
	defer clientCache.Unlock()
	f, err := os.Open(binaryPath)
	if err != nil {
		clientCache.file = nil
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	old := clientCache.file
	if old != nil && os.SameFile(old, info) && old.ModTime() == info.ModTime() && old.Size() == info.Size() && time.Since(clientCache.checked) < 10*time.Minute {
		return true
	}
	clientCache.file = nil
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil || fmt.Sprintf("%x", h.Sum(nil)) != clientDigest {
		return false
	}
	clientCache.file = info
	clientCache.checked = time.Now()
	return true
}
func protectionEvents(prev, h Health) {
	transition := func(k string, old, bad bool, msg, good string) {
		if old == bad {
			return
		}
		if bad {
			record("守护", msg, true)
			emit(k, msg)
		} else {
			record("守护", good, false)
			emit("recover", good)
		}
	}
	transition("clock", prev.ClockUnsafe, h.ClockUnsafe, "系统时间或证书有效期异常，已暂停自动切网和重启。请核对日期与时间同步", "公网证书验证已恢复，重新评估网络状态")
	transition("missing", prev.ClientMissing, h.ClientMissing, "frpc.exe 缺失或校验失败，已暂停自动写回和启动。请检查隔离记录和安装包来源", "frpc.exe 已通过校验，正在重新检查隧道")
}

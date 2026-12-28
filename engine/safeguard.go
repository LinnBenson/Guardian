package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
)

// 只允许自动恢复最近一次提交的配置。上一代快照仅供人工核对。
const (
	snapshotFile  = "data/settings.snapshot"
	previousFile  = "data/settings.previous"
	emergencyFile = "data/emergency.bin"
	savingFile    = "data/settings.saving"
)

type emergency struct {
	Digest                          [32]byte
	Bot, Chat, Alias                string
	Private, Watch, Notify, Startup bool
}

var degraded, fromSnapshot bool

func emergencyInfo() (emergency, error) {
	var v emergency
	if _, err := os.Stat(savingFile); !os.IsNotExist(err) {
		return v, errors.New("配置提交未完成")
	}
	b, err := os.ReadFile(emergencyFile)
	if err != nil {
		return v, err
	}
	b, err = crypt(b, false)
	if err != nil {
		return v, err
	}
	err = json.Unmarshal(b, &v)
	return v, err
}
func archive(c Config, encoded []byte) error {
	info := emergency{Digest: sha256.Sum256(encoded), Watch: c.Heal.Watch, Private: c.Notice.Private, Alias: c.Notice.Alias}
	if enabled(c, "config") || enabled(c, "startup") {
		info.Bot = c.Bot
		info.Chat = c.Chat
		info.Notify = enabled(c, "config")
		info.Startup = enabled(c, "startup")
	}
	data, err := json.Marshal(info)
	if err != nil {
		return err
	}
	data, err = crypt(data, true)
	if err != nil {
		return err
	}
	if err = atomic(emergencyFile, data); err != nil {
		return err
	}
	if old, e := os.ReadFile(snapshotFile); e == nil && sha256.Sum256(old) != info.Digest {
		if _, e = decodeSettings(old); e == nil {
			if e = atomic(previousFile, old); e != nil {
				return e
			}
		}
	}
	if err = atomic(snapshotFile, encoded); err != nil {
		return err
	}
	verify, err := os.ReadFile(snapshotFile)
	if err != nil || sha256.Sum256(verify) != info.Digest {
		return errors.New("快照回读失败")
	}
	if _, err = decodeSettings(verify); err != nil {
		return err
	}
	if err = os.Remove(savingFile); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
func preserveBroken(path string) error {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = decodeSettings(b); err == nil {
		return errors.New("不覆盖已有有效配置")
	}
	return atomic(path+".damaged", b)
}
func recoverLatest() bool {
	info, e := emergencyInfo()
	if e != nil {
		return false
	}
	b, e := os.ReadFile(snapshotFile)
	if e != nil || sha256.Sum256(b) != info.Digest {
		return false
	}
	c, e := decodeSettings(b)
	if e != nil {
		return false
	}
	if preserveBroken(primarySettings) != nil || preserveBroken(goodSettings) != nil {
		return false
	}
	if atomic(primarySettings, b) != nil {
		return false
	}
	mirrorOK = atomic(goodSettings, b) == nil
	cfg = c
	fromSnapshot = true
	return true
}
func bootSettings() bool {
	if loadSettings(true) == nil {
		if b, err := os.ReadFile(primarySettings); err == nil && !usedMirror {
			if err = archive(cfg, b); err != nil {
				record("配置", "无法更新应急通知或历史快照", true)
			}
		}
		return true
	}
	return recoverLatest()
}
func safeSettings() Config {
	c := defaults()
	c.Stopped = true
	c.Heal = Healing{Threshold: "连续 3 次", Cool: "5 分钟"}
	if v, err := emergencyInfo(); err == nil {
		c.Heal.Watch = v.Watch
		c.Notice.Alias = v.Alias
		c.Notice.Private = v.Private
		if v.Notify {
			c.Bot = v.Bot
			c.Chat = v.Chat
			c.Opts[12] = true
		}
	}
	if c.validate() != nil {
		c.Bot = ""
		c.Chat = ""
		c.Opts[12] = false
	}
	return c
}
func beginMonitoring() {
	reconcile()
	go extraChecks()
	go monitorLinks()
	go diagnosticLoop()
	go monitor()
	go watchPorts()
}
func retrySettings() {
	for {
		time.Sleep(30 * time.Second)
		lock.Lock()
		if exiting || !degraded {
			lock.Unlock()
			return
		}
		if bootSettings() {
			degraded = false
			normalizeMaintenance()
			record("配置", "配置通过校验，恢复正常运行", false)
			emit("recover", "配置已恢复，重新启动连接与检查")
			beginMonitoring()
			lock.Unlock()
			return
		}
		lock.Unlock()
	}
}

// 启动失败由独立看门狗计数，避免依赖未能启动的服务。
func startupResult(failed bool) {
	const path = "data/startup-failures"
	b, _ := os.ReadFile(path)
	var count int
	fmt.Sscan(string(b), &count)
	if !failed {
		if count >= 3 {
			emit("recover", "后台服务已恢复启动")
		}
		os.Remove(path)
		return
	}
	count++
	atomic(path, []byte(fmt.Sprint(count)))
	if count != 3 {
		return
	}
	v, e := emergencyInfo()
	if e != nil || v.Bot == "" || !v.Startup {
		return
	}
	c := defaults()
	c.Bot = v.Bot
	c.Chat = v.Chat
	c.Opts[12] = true
	c.Notice.Alias = v.Alias
	c.Notice.Private = v.Private

	if c.validate() != nil {
		return
	}
	var j noticeJournal
	j.add(c, event{Key: "startup", Body: fmt.Sprintf("后台服务已连续 %d 次启动失败，请检查 Windows 事件日志", count), At: time.Now()})
	for len(j.pending) > 0 {
		j.send(c, 0, time.Now())
	}
}

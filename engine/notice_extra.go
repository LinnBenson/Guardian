package main

import (
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// 仅接受配置内的私人会话，群组和话题只能接收推送。
func queryLoop() {
	var offset int64
	var bot string
	var since int64
	for {
		time.Sleep(5 * time.Second)
		c := currentConfig()
		if !c.Notice.Query || c.Opts[12] != true {
			bot = ""
			continue
		}
		if c.Bot != bot {
			bot = c.Bot
			offset = 0
			since = time.Now().Unix()
		}
		var updates []struct {
			ID      int64 `json:"update_id"`
			Message struct {
				Date int64
				Text string
				Chat struct {
					ID   int64
					Type string
				}
				From struct{ ID int64 }
			}
		}
		_, ok := api(bot, "getUpdates", url.Values{"offset": {fmt.Sprint(offset)}, "timeout": {"3"}}, &updates)
		if !ok {
			if time.Now().Unix()-since < 30 {
				record("通知", "只读查询未连接，请检查 Bot 令牌、Webhook 和其他轮询程序", true)
			}
			time.Sleep(time.Minute)
			continue
		}
		current := currentConfig()
		if current.Bot != bot || !current.Notice.Query || current.Opts[12] != true {
			continue
		}
		for _, u := range updates {
			offset = u.ID + 1
			m := u.Message
			id := strconv.FormatInt(m.Chat.ID, 10)
			if m.Date < since || time.Now().Unix()-m.Date > 60 || m.Chat.Type != "private" || m.From.ID != m.Chat.ID || !strings.Contains(","+current.Chat+",", ","+id+",") {
				continue
			}
			k := map[string]string{"/status": "status", "/nodes": "list", "/health": "health"}[m.Text]
			if k != "" {
				enqueue(event{k, "", id, time.Now()})
			}
		}
	}
}
func extraChecks() {
	lastIP := ""
	var next time.Time
	for {
		c := currentConfig()
		until := displayUntil(c)
		if until > 0 && until-time.Now().Unix() <= 300 && expiry != c.Until {
			expiry = c.Until
			shown := c
			shown.Until = until
			emit("expiry", maintenanceText(shown))
		}
		if b, e := os.ReadFile("data/upgrade.result"); e == nil {
			msg := map[string]string{"ok": "升级检查通过", "rollback": "升级失败，已回滚", "failed": "升级未完成，请检查安装日志"}[strings.TrimSpace(string(b))]
			if msg != "" {
				emit("upgrade", msg)
				os.Remove("data/upgrade.result")
			}
		}
		if enabled(c, "public") && time.Now().After(next) && c.Until == 0 {
			next = time.Now().Add(15 * time.Minute)
			if r, e := web.Get("https://api.ipify.org"); e == nil {
				b, _ := io.ReadAll(io.LimitReader(r.Body, 64))
				r.Body.Close()
				ip := strings.TrimSpace(string(b))
				if r.StatusCode == 200 && net.ParseIP(ip) != nil {
					if lastIP != "" && lastIP != ip {
						msg := "公网出口已变化"
						if !c.Notice.Private {
							msg += " · " + ip
						}
						emit("public", msg)
					}
					lastIP = ip
				}
			}
		}
		time.Sleep(30 * time.Second)
	}
}

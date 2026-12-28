package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	atom "sync/atomic"
	"time"
)

//go:embed events.json
var catalog []byte
var titles = map[string]string{"test": "通知测试", "report": "运行报告", "daily": "每日运行报告", "weekly": "每周运行报告", "status": "运行状态", "health": "系统健康", "list": "节点状态"}

func init() {
	var groups map[string]map[string]string
	if json.Unmarshal(catalog, &groups) != nil {
		panic("通知事件目录无效")
	}
	for _, g := range groups {
		for k, v := range g {
			titles[k] = v
		}
	}
}

type Notice struct {
	Alias, Period, At, From, To    string
	Day, Delay                     int
	Events                         map[string]bool
	Quiet, Query, Private, NoMerge bool
}

var chatPattern = regexp.MustCompile("^-?[1-9][0-9]{0,18}(:[1-9][0-9]{0,9})?$")

func validChats(s string) bool {
	seen := map[string]bool{}
	for _, id := range strings.Split(s, ",") {
		if !chatPattern.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return len(seen) <= 10
}
func (n Notice) validate() error {
	bad := errors.New("请检查设备别名、报告周期、时间和告警延迟")
	if n.Alias != "" && !valid(n.Alias) || n.Day < 0 || n.Day > 6 || n.Delay < 0 || n.Delay > 3600 || n.Period != "" && n.Period != "daily" && n.Period != "weekly" {
		return bad
	}
	for _, v := range []string{n.At, n.From, n.To} {
		if v != "" {
			if t, e := time.Parse("15:04", v); e != nil || t.Format("15:04") != v {
				return bad
			}
		}
	}
	if n.Quiet && (n.From == "" || n.To == "" || n.From == n.To) {
		return bad
	}
	return nil
}
func (n Notice) due(t time.Time, last string) bool {
	at := n.At
	if at == "" {
		at = "09:00"
	}
	return n.Period != "" && (n.Period == "daily" || int(t.Weekday()) == n.Day) && t.Format("15:04") == at && last != t.Format("2006-01-02")
}
func (n Notice) silent(t time.Time) bool {
	x := t.Format("15:04")
	return n.Quiet && ((n.From < n.To && x >= n.From && x < n.To) || (n.From > n.To && (x >= n.From || x < n.To)))
}
func enabled(c Config, k string) bool {
	if c.Opts[12] != true {
		return false
	}
	switch k {
	case "test", "report", "daily", "weekly", "status", "list", "health":
		return true
	}
	if v, ok := c.Notice.Events[k]; ok {
		return v
	}
	switch k {
	case "recover":
		return c.Opts[14] == true
	case "plan", "cancel", "failed", "reboot":
		return c.Opts[15] == true
	case "latency", "first", "start", "service", "expiry", "adapter", "ip", "public", "signal", "cpu", "login", "logout", "denied", "nodes", "rules", "forwards":
		return false
	default:
		return c.Opts[13] == true
	}
}

type event struct {
	Key, Body, Target string
	At                time.Time
}

var incoming = make(chan event, 1024)

func emit(k, b string) { enqueue(event{k, b, "", time.Now()}) }
func enqueue(e event) {
	select {
	case incoming <- e:
	default:
		overflow.Store(true)
	}
}

var remoteReported atom.Bool
var overflow atom.Bool
var history atom.Value

type receipt struct{ Time, Title, Body, Result string }
type packet struct {
	Key, Title, Body, Chat string
	At                     time.Time
}
type noticeJournal struct {
	pending []packet
	History []receipt
	Last    string
	Boot    int64
	Counts  []metric
}
type metric struct {
	At      int64
	Key     string
	Seconds int64
}

var book noticeJournal

const spool = "data/notifications.bin"

func initNotices() {
	if b, e := os.ReadFile(spool); e == nil {
		if raw, e := crypt(b, false); e == nil {
			var j noticeJournal
			if json.Unmarshal(raw, &j) == nil {
				book = j
			}
		}
	}
	history.Store(book.History)
	boot := bootID()
	if abs(book.Boot-boot) > 5 {
		if _, err := os.Stat("data/reboot.pending"); err == nil {
			emit("reboot", "系统已重新启动，正在复检远程入口")
			os.Remove("data/reboot.pending")
		} else {
			emit("boot", "正在检查网络和远程入口")
		}
		book.Boot = boot
	}
	emit("service", "后台守护已启动")
	if !degraded && !fromSnapshot && (usedMirror || !mirrorOK) {
		emit("config", "请检查主配置和加密备份")
	}
	persist()
}
func persist() {
	raw, err := json.Marshal(book)
	if err == nil {
		raw, err = crypt(raw, true)
	}
	if err != nil || atomic(spool, raw) != nil {
		record("通知", "无法保存通知历史，请检查数据目录", true)
	}
}
func formatMessage(title, body string, t time.Time) string {
	if r := []rune(body); len(r) > 1800 {
		body = string(r[:1799]) + "…"
	}
	return "<b>" + html.EscapeString(title) + "</b>\n\n" + html.EscapeString(body) + "\n\n<b>时间: " + t.Format("2006.01.02 15:04:05") + "</b>"
}
func api(token, method string, v url.Values, out any) (int, bool) {
	r, err := web.PostForm("https://api.telegram.org/bot"+token+"/"+method, v)
	if err != nil {
		return 0, false
	}
	defer r.Body.Close()
	var reply struct {
		Ok     bool
		Result json.RawMessage
	}
	if json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&reply) != nil {
		return r.StatusCode, false
	}

	return r.StatusCode, r.StatusCode == 200 && reply.Ok && (out == nil || json.Unmarshal(reply.Result, out) == nil)
}
func urgent(k string) bool {
	return strings.Contains(" all remote internet plan failed manual dirty denied clock missing startup config ", " "+k+" ")
}
func heading(k string) string {
	icon := "ℹ️"
	switch {
	case urgent(k):
		icon = "🔴"
	case k == "recover" || k == "boot" || k == "reboot":
		icon = "🟢"
	case strings.Contains(" daily weekly report status list health ", " "+k+" "):
		icon = "📊"
	case strings.Contains(" node auth occupied local rule rdp disk memory cpu task exit integrity conflict dns gateway ", " "+k+" "):
		icon = "🟠"
	}
	return icon + " " + titles[k]
}
func device(c Config) string {
	if c.Notice.Alias != "" {
		return c.Notice.Alias
	}
	if c.Notice.Private {
		return "Guardian"
	}
	name, _ := os.Hostname()
	return name
}
func (j *noticeJournal) add(c Config, e event) {
	if !enabled(c, e.Key) || e.Target != "" && (!c.Notice.Query || !strings.Contains(","+c.Chat+",", ","+e.Target+",")) {
		return
	}
	if e.Key == "report" || e.Key == "daily" || e.Key == "weekly" || e.Target != "" {
		e.Body = report(c, e.Key, j.Counts)
	}
	dest := c.Chat
	if e.Target != "" {
		dest = e.Target
	}
	body := "设备：" + device(c) + "\n" + e.Body
	for _, id := range strings.Split(dest, ",") {
		p := packet{Key: e.Key, Title: heading(e.Key), Body: body, Chat: id, At: e.At}
		if len(j.pending) >= 512 {
			j.pending = j.pending[1:]
			overflow.Store(true)
		}
		j.pending = append(j.pending, p)
	}
}
func (j *noticeJournal) send(c Config, i int, now time.Time) {
	p := j.pending[i]
	id, topic, _ := strings.Cut(p.Chat, ":")
	v := url.Values{"chat_id": {id}, "parse_mode": {"HTML"}, "text": {formatMessage(p.Title, p.Body, p.At)}}
	if topic != "" {
		v.Set("message_thread_id", topic)
	}
	if !urgent(p.Key) && c.Notice.silent(now) {
		v.Set("disable_notification", "true")
	}
	code, ok := api(c.Bot, "sendMessage", v, nil)
	result := "已发送"
	if !ok {
		result = fmt.Sprintf("发送失败 HTTP %d", code)
		if code == 0 {
			result = "网络连接失败"
		}
	}
	if ok && p.Key == "remote" && now.Sub(p.At) < time.Minute {
		remoteReported.Store(true)
	}
	j.pending = append(j.pending[:i], j.pending[i+1:]...)
	if strings.Contains(c.Chat, ",") {
		for index, id := range strings.Split(c.Chat, ",") {
			if id == p.Chat {
				result = fmt.Sprintf("接收方 %d · %s", index+1, result)
				break
			}
		}
	}
	j.History = append([]receipt{{now.Format("01-02 15:04:05"), p.Title, p.Body, result}}, j.History[:min(len(j.History), 99)]...)
	history.Store(j.History)
	record("通知", p.Title+" · "+result, !ok)
}

func currentConfig() Config { lock.Lock(); defer lock.Unlock(); return cfg }
func deliverLoop() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for range tick.C {
		now := time.Now()
		c := currentConfig()
		dirty := false
		if c.Opts[12] == true && c.Notice.due(now, book.Last) {
			book.Last = now.Format("2006-01-02")
			book.add(c, event{Key: c.Notice.Period, At: now})
			dirty = true
		}
		for n := len(incoming); n > 0; n-- {
			e := <-incoming

			if e.Key == "metric" {
				m := metric{At: e.At.Unix(), Key: e.Body}
				if strings.HasPrefix(e.Body, "duration:") {
					m.Key = "duration"
					fmt.Sscanf(e.Body, "duration:%d", &m.Seconds)
				}
				book.Counts = append(book.Counts, m)
				dirty = true
				continue
			}
			if !enabled(c, e.Key) {
				continue
			}
			book.add(c, e)
			dirty = true
		}
		if overflow.Swap(false) {
			record("通知", "通知队列已满，部分消息未保留", true)
		}
		for len(book.Counts) > 0 && book.Counts[0].At < now.Unix()-86400*7 {
			book.Counts = book.Counts[1:]
			dirty = true
		}
		if dirty {
			persist()
		}
		// 仅在内存中分发当前批次。投递前后均不保存待发记录，失败直接记入历史。
		for len(book.pending) > 0 {
			latest := currentConfig()
			if latest.Opts[12] != true || latest.Chat != c.Chat || latest.Bot != c.Bot {
				book.pending = nil
				break
			}
			book.send(c, 0, time.Now())
			persist()
		}
	}
}

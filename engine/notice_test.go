package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestReportSchedule(t *testing.T) {
	d := time.Date(2026, 12, 28, 9, 0, 12, 0, time.FixedZone("device", 8*3600))
	n := Notice{}
	if n.due(d, "") {
		t.Fatal("默认关闭")
	}
	n.Period = "daily"
	if !n.due(d, "") || n.due(d, "2026-12-28") || n.due(d.Add(time.Minute), "") {
		t.Fatal("日程去重")
	}
	n.Period = "weekly"
	n.At = "09:01"
	n.Day = 1
	if !n.due(d.Add(time.Minute), "") || n.due(d.Add(24*time.Hour+time.Minute), "") {
		t.Fatal("星期或分钟")
	}
	n.Quiet = true
	n.From = "22:00"
	n.To = "08:00"
	if !n.silent(d.Add(-10*time.Hour)) || n.silent(d.Add(-time.Hour)) || !n.silent(d.Add(-3*time.Hour)) {
		t.Fatal("跨午夜")
	}
	n.At = "25:00"
	if n.validate() == nil {
		t.Fatal("无效时间")
	}
}
func TestNotificationFormat(t *testing.T) {
	got := formatMessage("A&B", "<b>设备</b>", time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local))
	if got != "<b>A&amp;B</b>\n\n&lt;b&gt;设备&lt;/b&gt;\n\n<b>时间: 2026.01.02 03:04:05</b>" {
		t.Fatal(got)
	}
	if !validChats("23,-10001:7") || validChats("23,23") || validChats("1:0") || validChats("123,") {
		t.Fatal("收件人")
	}
	c := defaults()
	c.Opts[12] = true
	c.Opts[13] = false
	if enabled(c, "node") || !enabled(c, "recover") || enabled(c, "public") {
		t.Fatal("旧设置")
	}
	c.Notice.Events = map[string]bool{"node": true}
	if !enabled(c, "node") || enabled(c, "disk") {
		t.Fatal("独立开关")
	}
}

type noticeTransport func(*http.Request) (*http.Response, error)

func (f noticeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestDeliveryOnce(t *testing.T) {
	t.Chdir(t.TempDir())
	old, oldLogs, oldIn := web, logs, incoming
	incoming = make(chan event, 20)
	defer func() { web = old; logs = oldLogs; incoming = oldIn }()
	calls := 0
	web = &http.Client{Transport: noticeTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 && (r.FormValue("message_thread_id") != "7" || r.FormValue("chat_id") != "-100" || r.FormValue("parse_mode") != "HTML") || calls == 2 && r.FormValue("chat_id") != "23" {
			t.Fatal("话题")
		}
		code, body := 429, `{"ok":false,"parameters":{"retry_after":90}}`
		if calls == 2 {
			code, body = 200, `{"ok":true}`
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	c := defaults()
	c.Opts[12] = true
	c.Chat = "-100:7,23"
	var j noticeJournal
	now := time.Now()
	j.add(c, event{"test", "内容", "", now})
	if len(j.pending) != 2 {
		t.Fatal("多收件人")
	}
	j.send(c, 0, now)
	if calls != 1 || len(j.History) != 1 || len(j.pending) != 1 || j.pending[0].Chat != "23" || !strings.Contains(j.History[0].Result, "429") {
		t.Fatal("失败的会话不得重新投递")
	}
	raw, _ := json.Marshal(j)
	var restored noticeJournal
	json.Unmarshal(raw, &restored)
	if len(restored.pending) != 0 {
		t.Fatal("重启不得补发")
	}
	j.send(c, 0, now)
	if len(j.pending) != 0 || calls != 2 {
		t.Fatal("每个接收方只能发送一次")
	}
}
func TestMergedOutage(t *testing.T) {
	prev, oldIn, oldInc, oldDrops, oldSeen := previousNet, incoming, incidents, drops, seenNode
	defer func() { previousNet = prev; incoming = oldIn; incidents = oldInc; drops = oldDrops; seenNode = oldSeen }()
	incoming = make(chan event, 100)
	incidents = map[string]*incident{}
	drops = map[string][]time.Time{}
	seenNode = map[string]bool{}
	c := defaults()
	c.Opts[12] = true
	c.Nodes = []Node{{Name: "A"}, {Name: "B"}}
	h := Health{Disk: true, RDP: true, Memory: true, Online: true}
	m := map[string]State{"A": {}, "B": {}}
	observe(c, h, m, 0, 0, 1)
	observe(c, h, m, 0, 0, 1)
	m["A"] = State{Connected: true}
	m["B"] = State{Connected: true}
	observe(c, h, m, 0, 0, 1)
	counts := map[string]int{}
	for len(incoming) > 0 {
		e := <-incoming
		counts[e.Key]++
		if e.Key == "metric" {
			counts[e.Body]++
		}
	}
	if counts["all"] != 1 || counts["recover"] != 1 || counts["node"] != 0 || counts["drop"] != 2 {
		t.Fatal(counts)
	}
}

package main

import (
	"fmt"
	"reflect"
	"strings"
	"time"
)

type incident struct {
	Announced bool
	Since     time.Time
	Sent      bool
	Sample    time.Time
	Count     int
}

var incidents = map[string]*incident{}
var previousNet Health
var seenNode = map[string]bool{}
var drops = map[string][]time.Time{}
var repairFailures = map[string]int{}
var lastSSID string
var expiry int64

func maintenanceText(c Config) string {
	if c.Until < 0 {
		return "维护至下次开机"
	}
	if c.Until == 0 {
		return "维护已结束，恢复守护"
	}
	return "维护至 " + time.Unix(c.Until, 0).Format("2006.01.02 15:04:05")
}
func finishRepair(key, label, msg string, ok bool) {
	k := "repair"
	if strings.HasPrefix(key, "node/") {
		k = "restart"
	}
	if strings.HasPrefix(key, "/wifi") {
		k = "switch"
	}
	emit(k, label+" · "+msg)
	if ok {
		delete(repairFailures, key)
		emit("metric", "ok")
	} else {
		emit("metric", "fail")
		repairFailures[key]++
		if repairFailures[key] == 3 {
			emit("manual", label+" · 连续三次修复复检未通过")
		}
	}
}

// 与健康检查共用服务锁，额外手动采样不加速故障计数。
func observe(c Config, h Health, sample map[string]State, targets, reachable, threshold int) {
	now := time.Now()
	suppressNode := false
	visited := map[string]bool{}
	check := func(k, name string, bad bool, detail string) {
		id := k + "/" + name
		visited[id] = true
		a := incidents[id]
		if !bad {
			if a != nil && a.Sent {
				duration := now.Sub(a.Since).Round(time.Second)
				if a.Announced {
					emit("recover", titles[k]+" · "+name+"\n持续时间："+duration.String())
				}
				if k == "node" {
					emit("metric", fmt.Sprintf("duration:%d", int64(duration.Seconds())))
				}
			}
			delete(incidents, id)
			return
		}
		if a == nil {
			a = &incident{Since: now}
			incidents[id] = a
		}
		sampleTime := now
		switch k {
		case "cpu", "gateway", "dns", "signal", "rdpService", "task", "conflict":
			sampleTime = time.Unix(diagnosis.Checked, 0)
		}
		if sampleTime.Sub(a.Sample) >= time.Duration(interval(c.Opts[9]))*time.Second-time.Second {
			a.Count++
			a.Sample = sampleTime
		}
		if a.Count < threshold || now.Sub(a.Since) < time.Duration(c.Notice.Delay)*time.Second {
			return
		}
		if a.Sent && (a.Announced || !enabled(c, k) || k == "node" && suppressNode) {
			return
		}
		if k == "node" && !a.Sent {
			emit("metric", "drop")
			recent := []time.Time{now}
			for _, t := range drops[name] {
				if now.Sub(t) < time.Hour {
					recent = append(recent, t)
				}
			}
			drops[name] = recent
			if len(recent) == 3 {
				emit("flap", name+" · 一小时内已掉线三次")
			}
		}
		a.Sent = true

		if enabled(c, k) && !(k == "node" && suppressNode) {
			a.Announced = true
			emit(k, name+"\n"+detail)
		}
	}
	if !h.ClockUnsafe {
		check("internet", "网络", !h.Online, "未通过联网检查")
	} else {
		visited["internet/网络"] = true
	}
	check("disk", "程序所在磁盘", !h.Disk, "可用空间不足 1 GB")
	check("memory", "系统内存", !h.Memory, "请检查内存占用")
	check("rdp", "本机远程桌面", !h.RDP, "本地 RDP 探测失败")
	d := diagnosis
	if !d.Failed && d.Checked != 0 {
		check("cpu", "处理器", d.CPU >= 95, "CPU 使用率达到 95%")
		if d.Term != "" {
			check("rdpService", "TermService", d.Term != "Running", "服务未运行")
		}
		check("signal", "无线网络", wireless.Signal > 0 && wireless.Signal < 30, "信号低于 30%")
		check("task", "后台恢复任务", !h.Task || d.Task == "disabled" || d.Task == "late" || d.Task == "unknown", "请检查任务计划程序")
		check("dns", "域名解析", d.DNS == "failed", "多个域名未通过解析")
		check("gateway", "默认网关", d.Gateway == "none" || d.Gateway == "silent", "无默认路由或未响应 ICMP")
		check("conflict", "本机地址", d.Conflict != "" && d.Conflict != "clear" && d.Conflict != "unknown", "检测到 IP 地址冲突")
	}
	if previousNet.Checked != 0 {
		if h.IP != previousNet.IP {
			msg := "本地网络地址已变化"
			if !c.Notice.Private {
				msg += "\n当前地址：" + h.IP
			}
			emit("ip", msg)
		}
		if h.Wifi != previousNet.Wifi {
			if h.Wifi {
				emit("wifi", "无线网络已连接")
			} else {
				emit("wifi", "无线网络已断开")
			}
		}
		if h.Session != previousNet.Session {
			if h.Session {
				emit("login", "检测到活动远程桌面会话")
			} else {
				emit("logout", "已无活动远程桌面会话")
			}
		}
	}
	if wireless.Current != "" {
		if lastSSID != "" && lastSSID != wireless.Current {
			msg := "已切换无线网络"
			if !c.Notice.Private {
				msg += " · " + wireless.Current
			}
			emit("ssid", msg)
		}
		lastSSID = wireless.Current
	}
	if h.Recovery != previousNet.Recovery && strings.Contains(h.Recovery, "冷却") {
		emit("limit", h.Recovery)
	}
	if h.Session && (!h.Online || targets > 0 && reachable == 0) && (!previousNet.Session || previousNet.Online && !h.Online || previousNet.rdpVerified) {
		emit("skip", "检测到远程会话，暂停可能中断连接的修复")
	}
	previousNet = h
	online := 0
	for _, s := range sample {
		if s.Connected {
			online++
		}
	}
	if targets == 0 || reachable > 0 || c.Stopped || !enabled(c, "remote") {
		remoteReported.Store(false)
	}
	merged := !c.Notice.NoMerge
	all := len(sample) > 1 && online == 0
	if !c.Stopped && !h.ClientMissing {
		if !merged || h.Online || !enabled(c, "internet") || incidents["all/所有节点"] != nil || incidents["remote/远程桌面"] != nil {
			check("all", "所有节点", all, fmt.Sprintf("%d 个节点均未连接", len(sample)))
			if !merged || !all || !enabled(c, "all") || incidents["remote/远程桌面"] != nil {
				check("remote", "远程桌面", targets > 0 && reachable == 0, fmt.Sprintf("%d 个节点的远程入口均不可用", targets))
			}
		}
		for _, n := range c.Nodes {
			s, ok := sample[n.Name]
			if !ok || n.Paused {
				continue
			}
			if s.Connected && !seenNode[n.Name] {
				seenNode[n.Name] = true
				emit("first", n.Name+" · 本次服务启动后首次连接成功")
			}
			suppressNode = merged && (!h.Online && enabled(c, "internet") || all && enabled(c, "all")) && !s.Connected
			reason := s.Issue
			if reason == "" {
				reason = "控制连接未通过检查"
			}
			check("node", n.Name, !s.Connected, reason)
			if suppressNode && !strings.Contains(reason, "认证") {
				continue
			}
			check("auth", n.Name, strings.Contains(s.Issue, "认证失败"), "请核对服务器令牌")
			check("latency", n.Name, s.MS > 500, fmt.Sprintf("当前延迟 %d ms", s.MS))
			check("occupied", n.Name, strings.Contains(s.Issue, "端口被占用") && len(s.Registered) < len(n.Rules), "请检查远端端口")
			if !s.Connected {
				continue
			}
			for _, r := range n.Rules {
				name := n.Name + " / " + r.Name
				check("rule", name, !s.Registered[r.Name], "未完成注册，请检查远端端口")
				if up, tested := s.Local[r.Name]; tested {
					check("local", name, !up, fmt.Sprintf("目标端口 %d 未响应", r.Local))
				}
				if up, tested := s.RDPChecks[r.Name]; tested && s.Registered[r.Name] && (!merged || reachable > 0 || !enabled(c, "remote")) {
					check("rdp", name, !up, "远端 RDP 协议检查失败")
				}
			}
		}
	}
	for id := range incidents {
		if !visited[id] {
			if !c.Stopped {
				parts := strings.Split(id, "/")
				if len(parts) >= 3 {
					if s, ok := sample[strings.TrimSpace(parts[1])]; ok && !s.Connected {
						continue
					}
				}
			}
			if diagnosis.Failed && strings.Contains(" cpu gateway dns signal rdpService task conflict ", " "+strings.SplitN(id, "/", 2)[0]+" ") {
				continue
			}
			delete(incidents, id)
		}
	}
}
func auditChanges(old, c Config) {
	if old.Stopped != c.Stopped {
		if c.Stopped {
			emit("power", "已手动停止 FRP")
		} else {
			emit("power", "已启动 FRP")
		}
	}
	if old.Heal.Watch && !c.Heal.Watch || old.Opts[6] == true && c.Opts[6] == false || old.Opts[7] == true && c.Opts[7] == false {
		emit("guard", "自动恢复设置已关闭，请检查守护策略")
	}
	if !reflect.DeepEqual(old.Notice, c.Notice) || old.Bot != c.Bot || old.Chat != c.Chat || old.Pulse != c.Pulse || old.Opts[12] != c.Opts[12] {
		emit("settings", "已更新通知设置")
	}
	if !reflect.DeepEqual(old.Forwards, c.Forwards) {
		emit("forwards", fmt.Sprintf("已更新本机转发，共 %d 条", len(c.Forwards)))
	}
	prior := map[string]Node{}
	for _, n := range old.Nodes {
		prior[n.Name] = n
	}
	for _, n := range c.Nodes {
		p, ok := prior[n.Name]
		delete(prior, n.Name)
		if !reflect.DeepEqual(p.Rules, n.Rules) {
			emit("rules", fmt.Sprintf("%s · 当前 %d 条隧道", n.Name, len(n.Rules)))
		}
		p.Rules = nil
		n.Rules = nil
		if !ok {
			emit("nodes", "已添加 "+n.Name)
		} else if !reflect.DeepEqual(p, n) {
			emit("nodes", "已更新 "+n.Name)
		}
	}
	for k := range prior {
		emit("nodes", "已删除 "+k)
	}
}
func report(c Config, k string, counts []metric) string {
	lock.Lock()
	defer lock.Unlock()
	online, total, up, rules, forward, active := 0, 0, 0, 0, 0, 0
	lines := []string{}
	for _, n := range c.Nodes {
		if n.Paused || c.Stopped {
			continue
		}
		total++
		s := stats[n.Name]
		status := "离线"
		if s.Connected {
			online++
			status = "在线"
			for _, r := range n.Rules {
				if s.Registered[r.Name] {
					up++
				}
			}
		}
		rules += len(n.Rules)
		lines = append(lines, n.Name+" · "+status)
	}
	if k == "list" {
		if len(lines) == 0 {
			return "没有启用的节点"
		}
		return strings.Join(lines, "\n")
	}
	for _, f := range c.Forwards {
		if f.On {
			forward++
			if listeners[f.Port] != nil {
				active++
			}
		}
	}
	state := func(ok bool) string {
		if health.Checked == 0 {
			return "待检查"
		}
		if ok {
			return "正常"
		}
		return "异常"
	}
	result := fmt.Sprintf("运行时长：%s\n在线节点：%d / %d\n已注册隧道：%d / %d\n本机转发：%d / %d\n远程桌面：%s\n网络：%s\n磁盘：%s\n内存：%s", time.Duration(uptimeSeconds())*time.Second, online, total, up, rules, active, forward, state(health.RDP), state(health.Online), state(health.Disk), state(health.Memory))
	if health.Checked != 0 {
		result += fmt.Sprintf("\n磁盘剩余：%.1f GB\n内存占用：%d%%", health.FreeGB, health.MemoryLoad)
	}
	if !diagnosis.Failed && diagnosis.Checked != 0 {
		result += fmt.Sprintf("\nCPU：%d%%", diagnosis.CPU)
	}
	if health.Wifi && wireless.Signal > 0 {
		result += fmt.Sprintf("\nWi-Fi 信号：%d%%", wireless.Signal)
	}
	if c.Stopped {
		result += "\nFRP 已停止"
	}
	if c.Until != 0 {
		result += "\n" + maintenanceText(c)
	}
	hours := 24
	if k == "weekly" {
		hours = 168
	}
	sum := map[string]int{}
	var seconds int64
	for _, m := range counts {
		if m.At >= time.Now().Unix()-int64(hours)*3600 {
			sum[m.Key]++
			seconds += m.Seconds
		}
	}
	return result + fmt.Sprintf("\n近 %d 小时节点掉线：%d 次\n已恢复节点累计中断：%s\n修复复检：通过 %d 次，失败 %d 次", hours, sum["drop"], time.Duration(seconds)*time.Second, sum["ok"], sum["fail"])
}

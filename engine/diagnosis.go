package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

type Diagnosis struct {
	Adapter, Term                                                       string
	Dirty, Denied                                                       int64
	CPU                                                                 int
	Power, Standby                                                      string
	Checked                                                             int64
	Card, Gateway, DNS, Task, Desktop, Conflict, Event, EventTime, Peer string
	Failed                                                              bool
}

var diagnosis Diagnosis
var diagWake = make(chan struct{}, 1)

func networkChanged(prev, next Health) bool {
	return prev.Checked != 0 && (prev.Online != next.Online || prev.IP != next.IP || prev.Wifi != next.Wifi)
}

func requestDiagnosis() {
	select {
	case diagWake <- struct{}{}:
	default:
	}
}

// Read-only Windows observations. Command output uses ASCII codes so it also
// works on hosts with a non-UTF8 console. Never execute user-controlled input.
const inspectNetwork = `
$ErrorActionPreference='Stop'
function TaskState($name){
 try{
 $t=Get-ScheduledTask -TaskName $name
 if($t.State -eq 'Disabled'){return 'disabled'}
 if($t.State -eq 'Running'){return 'running'}
 $i=$t|Get-ScheduledTaskInfo
 if($i.LastTaskResult -eq 267011){return 'pending'}
 if($i.LastTaskResult -ne 0){return "err $($i.LastTaskResult)"}
 if($name -eq 'GuardianFRP Recovery' -and $i.LastRunTime -lt (Get-Date).AddMinutes(-10)){return 'late'}
 return 'ok'
 }catch{return 'unknown'}
}
$r=@{Task=TaskState 'GuardianFRP Recovery';Desktop=TaskState 'GuardianFRP Desktop';Card='unknown';Gateway='unknown';DNS='unknown';Conflict='unknown'}
if(Test-Path -LiteralPath 'data\program-check'){
 if((Get-Item -LiteralPath 'data\program-check').LastWriteTime -gt (Get-Date).AddMinutes(-40)){$r.Standby='ok'}else{$r.Standby='late'}
}
try{
 $cards=@(Get-NetAdapter -Physical|Where-Object Status -eq 'Up')
 if($cards.Count){$r.Card='ok'}else{$r.Card='down'}
 $states=@(foreach($card in $cards){
  try{
   $pm=Get-NetAdapterPowerManagement -Name ([WildcardPattern]::Escape($card.Name)) -ErrorAction Stop
   if($null -ne $pm.AllowComputerToTurnOffDevice){[string]$pm.AllowComputerToTurnOffDevice}else{'Unknown'}
  }catch{'Error'}
 })
 if($states -contains 'Enabled'){$r.Power='enabled'}
 elseif($states -contains 'Error'){$r.Power='error'}
 elseif($states -contains 'Disabled'){$r.Power='disabled'}
 elseif($states -contains 'Unsupported' -or $states -contains 'NotSupported'){$r.Power='unsupported'}
 $ips=@(Get-NetIPAddress -AddressFamily IPv4)
 $dup=@($ips|Where-Object AddressState -eq 'Duplicate')
 if($dup.Count){$r.Conflict=$dup[0].IPAddress}else{$r.Conflict='clear'}
 $routes=@(Get-NetRoute -DestinationPrefix '0.0.0.0/0'|Where-Object {$_.NextHop -ne '0.0.0.0' -and $_.InterfaceIndex -in $cards.ifIndex}|Sort-Object {$_.RouteMetric+$_.InterfaceMetric})
 if(!$routes.Count){$r.Gateway='none'}else{
 $r.Gateway='silent'
 $r.Adapter=[string]$routes[0].InterfaceIndex
 foreach($route in ($routes|Select-Object -First 3)){
 $p=New-Object Net.NetworkInformation.Ping
 try{if($p.Send($route.NextHop,750).Status -eq 'Success'){$r.Gateway='ok';break}}catch{}finally{$p.Dispose()}
 }
 }
}catch{}
try{
 $ev=Get-WinEvent -FilterHashtable @{LogName='System';Id=4199;StartTime=(Get-Date).AddHours(-24)} -ErrorAction SilentlyContinue|Where-Object ProviderName -match 'Tcpip'|Select-Object -First 1
 if($ev){
 $r.Event=[string]$ev.RecordId
 $r.EventTime=$ev.TimeCreated.ToString('MM-dd HH:mm')
 $msg=$ev.Message
 if($msg -match '(?i)(?:[a-f0-9]{2}[:-]){5}[a-f0-9]{2}'){$r.Peer=$Matches[0]}
 if($msg -match '\b(?:\d{1,3}\.){3}\d{1,3}\b'){$r.Peer=$Matches[0]+' '+$r.Peer}
 }
}catch{}
try{
 if(Resolve-DnsName www.qq.com -Type A -DnsOnly -QuickTimeout -ErrorAction Stop){$r.DNS='ok'}
 }catch{
 try{if(Resolve-DnsName www.baidu.com -Type A -DnsOnly -QuickTimeout -ErrorAction Stop){$r.DNS='ok'}}catch{$r.DNS='failed'}
 }
try{$r.Term=[string](Get-Service TermService -ErrorAction Stop).Status}catch{}
try{$r.CPU=[int](Get-CimInstance Win32_Processor | Measure-Object LoadPercentage -Average).Average}catch{}
try{$r.Dirty=[long](Get-WinEvent -FilterHashtable @{LogName='System';ProviderName='EventLog';Id=6008;StartTime=(Get-Date).AddHours(-24)} -MaxEvents 1 -ErrorAction SilentlyContinue).RecordId}catch{}
if($auditRemote){
 try{
 $failures=@(Get-WinEvent -FilterHashtable @{LogName='Security';Id=4625;StartTime=(Get-Date).AddMinutes(-5)} -MaxEvents 256 -ErrorAction SilentlyContinue|Where-Object {$_.Properties[10].Value -eq 10})
 if($failures.Count -ge 5){$r.Denied=[long]$failures[0].RecordId}
 }catch{}
}
$r|ConvertTo-Json -Compress
`

func collectDiagnosis() Diagnosis {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	path := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	script := inspectNetwork
	if enabled(currentConfig(), "denied") {
		script = "$auditRemote=$true;" + script
	}
	out, err := exec.CommandContext(ctx, path, "-NoProfile", "-NonInteractive", "-Command", script).Output()
	var d Diagnosis
	if err != nil || json.Unmarshal(out, &d) != nil || d.Task == "" {
		d.Failed = true
	}
	d.Checked = time.Now().Unix()
	return d
}
func diagnosticLoop() {
	var dns failureWindow
	for {
		refreshWiFi()
		d := collectDiagnosis()
		lock.Lock()
		old := diagnosis
		diagnosis = d
		if !d.Failed {
			if old.Adapter != "" && d.Adapter != "" && old.Adapter != d.Adapter {
				emit("adapter", "首选物理网卡已变化")
			}
			if d.Denied > 0 && old.Denied == 0 {
				emit("denied", "5 分钟内至少 5 次远程交互式登录失败")
			}
			if d.Dirty > 0 && old.Dirty != d.Dirty {
				v := fmt.Sprint(d.Dirty)
				if b, _ := os.ReadFile("data/dirty-id"); string(b) != v {
					emit("dirty", "过去 24 小时记录到异常关机")
					atomic("data/dirty-id", []byte(v))
				}
			}
		}
		c := cfg
		kind := ""
		if !d.Failed && d.DNS == "failed" && health.Public && c.Heal.Wifi && !c.Stopped && c.Until == 0 && !health.Session && !wlanActive.Load() {
			kind = "dns"
		}
		flush := dns.observe(kind, policyNow(), 2, 45) && allowed("dns", 1800)
		lock.Unlock()
		if flush && !remoteSession() && linkAllowed(c.Rev) {
			if system("ipconfig.exe", "/flushdns") == nil {
				record("网络", "多个域名持续解析失败，已刷新 DNS 缓存，稍后复检", true)
				time.AfterFunc(20*time.Second, requestDiagnosis)
			} else {
				record("网络", "DNS 缓存刷新失败", true)
			}
		} else if kind != "" && dns.Count < 2 {
			time.AfterFunc(time.Minute, requestDiagnosis)
		}
		if !d.Failed && old.Checked != 0 && d.Task != old.Task && (d.Task == "disabled" || d.Task == "late" || d.Task == "unknown") {
			record("体检", "后台恢复任务不可用或执行超时，请检查任务计划程序", true)
		}
		if d.Failed {
			if !old.Failed {
				record("体检", "系统诊断暂时不可用，稍后自动复查", true)
			}
		} else {
			if d.Conflict != "" && d.Conflict != "clear" && d.Conflict != "unknown" && d.Conflict != old.Conflict {
				msg := "系统检测到 IP 地址冲突：" + d.Conflict
				record("网络", msg, true)
			} else if d.Event != "" && d.Event != old.Event {
				b, _ := os.ReadFile("data/conflict-id")
				if string(b) != d.Event {
					msg := "过去 24 小时有 IP 冲突记录，系统提供的地址信息：" + d.Peer
					record("网络", msg, true)
					if atomic("data/conflict-id", []byte(d.Event)) == nil && old.Checked != 0 {
						emit("conflict", "过去 24 小时记录到 IP 冲突")

					}
				}
			}
			if old.DNS != "" && d.DNS != old.DNS && d.DNS == "failed" {
				record("网络", "DNS 解析未通过，正在等待复检", true)
			}
		}
		select {
		case <-diagWake:
		case <-time.After(3 * time.Minute):
		}
	}
}

using System;
using System.IO;
using System.Diagnostics;
using System.Collections.Generic;
using System.Linq;
using System.Net;
using System.Net.NetworkInformation;
using System.Net.Sockets;
using System.Text.RegularExpressions;
using System.Web.Script.Serialization;

class NativeRule {
 public string kind{get;set;}
 public string bind{get;set;}
 public int port{get;set;}
 public string dest{get;set;}
 public int to{get;set;}
 public bool listening{get;set;}
 public bool SameKey(NativeRule x){return x!=null&&bind==x.bind&&port==x.port&&kind==x.kind;}
 public bool Same(NativeRule x){return SameKey(x)&&dest==x.dest&&to==x.to;}
}
class NativeRequest {
 public string op{get;set;}
 public NativeRule before{get;set;}
 public NativeRule after{get;set;}
}
static class PortProxy {
 static string Wsl(string args,System.Text.Encoding encoding){
 var start=new ProcessStartInfo(Path.Combine(Environment.SystemDirectory,"wsl.exe"),args){UseShellExecute=false,CreateNoWindow=true,RedirectStandardOutput=true,RedirectStandardError=true,StandardOutputEncoding=encoding};
 using(var p=Process.Start(start)){
 var read=p.StandardOutput.ReadToEndAsync();p.StandardError.ReadToEndAsync();
 if(!p.WaitForExit(4500)){p.Kill();return "";}
 return p.ExitCode==0?read.Result:"";
 }}
 public static void Discover(string directory){
 try{
 if(!File.Exists(Path.Combine(Environment.SystemDirectory,"wsl.exe")))return;
 using(var root=Microsoft.Win32.Registry.CurrentUser.OpenSubKey(@"Software\Microsoft\Windows\CurrentVersion\Lxss")){
 if(root==null||root.SubKeyCount==0)return;
 var running=Wsl("--list --running --quiet",System.Text.Encoding.Unicode).TrimStart('\uFEFF').Split(new[]{'\r','\n','\0'},StringSplitOptions.RemoveEmptyEntries);
 var rows=new List<object>();
 foreach(string id in root.GetSubKeyNames()){
 using(var distro=root.OpenSubKey(id)){
 if(distro==null)continue;
 string name=distro.GetValue("DistributionName") as string;
 if(name==null||!Regex.IsMatch(name,@"\A[A-Za-z0-9][A-Za-z0-9_.-]{0,95}\z")||!running.Contains(name)||name.StartsWith("docker-desktop"))continue;
 string text=Wsl("-d "+name+" --exec ip -4 -o addr show dev eth0 scope global",System.Text.Encoding.UTF8);
 var matches=Regex.Matches(text,@"\binet\s+(\d+\.\d+\.\d+\.\d+)/");
 if(matches.Count!=1)continue;
 var ip=matches[0].Groups[1].Value;
 if(IsIP(ip,true,true))rows.Add(new {ID=id,Name=name,IP=ip});
 }}
 string path=Path.Combine(directory,"wsl.json");
 File.WriteAllText(path+".tmp",new JavaScriptSerializer().Serialize(rows),new System.Text.UTF8Encoding(false));
 if(File.Exists(path))File.Replace(path+".tmp",path,null);else File.Move(path+".tmp",path);
 }
 }catch(Exception){/* An unavailable WSL snapshot must never invalidate a working rule. */}
 }
 static string Run(string args){
 var start=new ProcessStartInfo(Path.Combine(Environment.SystemDirectory,"netsh.exe"),"interface portproxy "+args){UseShellExecute=false,CreateNoWindow=true,RedirectStandardOutput=true,RedirectStandardError=true};
 using(var p=Process.Start(start)){
 var read=p.StandardOutput.ReadToEndAsync();var error=p.StandardError.ReadToEndAsync();
 if(!p.WaitForExit(6000)){p.Kill();throw new IOException("Windows 操作超时，请刷新");}
 if(p.ExitCode!=0)throw new IOException("Windows 未接受操作，请检查规则和 IP Helper 服务");
 return read.Result;
 }}
 static bool IsIP(string text,bool v4,bool target){
 IPAddress ip;
 return text!=null&&IPAddress.TryParse(text,out ip)&&ip.ToString()==text&&ip.AddressFamily==(v4?AddressFamily.InterNetwork:AddressFamily.InterNetworkV6)&&
 (!target||!ip.Equals(IPAddress.Any)&&!ip.Equals(IPAddress.IPv6Any))&&!ip.Equals(IPAddress.Broadcast)&&!ip.IsIPv6Multicast;
 }
 static bool Valid(NativeRule r){
 return r!=null&&Regex.IsMatch(r.kind??"", @"\Av[46]tov[46]\z")&&r.port>0&&r.port<=65535&&r.to>0&&r.to<=65535&&IsIP(r.bind,r.kind[1]=='4',false)&&IsIP(r.dest,r.kind[5]=='4',true);
 }
 static bool Clash(string x,string y){return x==y||x=="0.0.0.0"||y=="0.0.0.0"||x=="::"||y=="::";}
 static List<NativeRule> ListRules(){
 var result=new List<NativeRule>();
 var listeners=IPGlobalProperties.GetIPGlobalProperties().GetActiveTcpListeners();
 foreach(var mode in new[]{"v4tov4","v4tov6","v6tov4","v6tov6"}){
 foreach(string line in Run("show "+mode).Split('\n')){
 var c=Regex.Split(line.Trim(),@"\s+");int a,b;
 if(c.Length!=4||!int.TryParse(c[1],out a)||!int.TryParse(c[3],out b))continue;
 string ip=c[0]=="*"?(mode[1]=='4'?"0.0.0.0":"::"):c[0];
 result.Add(new NativeRule{kind=mode,bind=ip,port=a,dest=c[2],to=b,listening=listeners.Any(l=>l.Address.ToString()==ip&&l.Port==a)});
 }}
 return result.OrderBy(x=>x.port).ToList();
 }
 static void Write(string verb,NativeRule r){
 if(!Valid(r))throw new IOException("需要有效的 IP 地址，端口范围为 1–65535");
 var cmd=verb+" "+r.kind+" listenaddress="+r.bind+" listenport="+r.port;
 if(verb!="delete")cmd+=" connectaddress="+r.dest+" connectport="+r.to;
 Run(cmd+" protocol=tcp");
 }
 public static string ProcessRequest(string json){
 var js=new JavaScriptSerializer();
 try{
 var q=js.Deserialize<NativeRequest>(json);
 var list=ListRules();var old=q.before;var next=q.after;
 if(q.op!="list"){
 if(q.op!="add"&&q.op!="delete"&&q.op!="set")throw new IOException("无效操作");
 if(q.op!="add"&&(!Valid(old)||!list.Any(x=>x.Same(old))))throw new IOException("规则已变更或非 IP 规则，请刷新");
 if(q.op=="set"&&!old.SameKey(next))throw new IOException("请保留原监听地址和类型");
 if(q.op!="delete"){
 if(!Valid(next))throw new IOException("检查 IPv4 / IPv6 地址及端口范围");
 var local=NetworkInterface.GetAllNetworkInterfaces().SelectMany(n=>n.GetIPProperties().UnicastAddresses).Select(a=>a.Address.ToString()).ToArray();
 if(next.port==next.to&&(Clash(next.bind,next.dest)&&(local.Contains(next.dest)||IPAddress.IsLoopback(IPAddress.Parse(next.dest)))||next.bind==next.dest))throw new IOException("不能转发到监听地址自身");
 if(q.op=="add"){
 if(list.Any(r=>r.port==next.port&&r.kind[1]==next.kind[1]&&Clash(r.bind,next.bind))||
 IPGlobalProperties.GetIPGlobalProperties().GetActiveTcpListeners().Any(l=>l.Port==next.port&&Clash(l.Address.ToString(),next.bind)))throw new IOException("监听端口已被占用");
 }
 }
 Write(q.op,q.op=="delete"?old:next);
 list=ListRules();
 if(q.op=="delete"?list.Any(x=>x.SameKey(old)):!list.Any(x=>x.Same(next)))throw new IOException("Windows 回读结果不符，请刷新确认");
 }
 return js.Serialize(new {portProxy=true,rules=list,changed=q.op!="list"});
 }catch(IOException ex){return js.Serialize(new {portProxy=true,error=ex.Message});}
 catch{return js.Serialize(new {portProxy=true,error="无法读取或更改 Windows 端口转发"});}
 }
}

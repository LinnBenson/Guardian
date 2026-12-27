using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Net.NetworkInformation;
using System.Runtime.InteropServices;
using System.Web.Script.Serialization;

// 在桌面进程中枚举，服务账户无法看到用户专属配置。只读取 WLAN_PROFILE_INFO。
static class UserWifi {
 [DllImport("wlanapi.dll")] static extern uint WlanOpenHandle(uint version,IntPtr reserved,out uint actual,out IntPtr handle);
 [DllImport("wlanapi.dll")] static extern uint WlanCloseHandle(IntPtr handle,IntPtr reserved);
 [DllImport("wlanapi.dll")] static extern uint WlanEnumInterfaces(IntPtr handle,IntPtr reserved,out IntPtr list);
 [DllImport("wlanapi.dll")] static extern uint WlanGetProfileList(IntPtr handle,ref Guid id,IntPtr reserved,out IntPtr list);
 [DllImport("wlanapi.dll")] static extern void WlanFreeMemory(IntPtr list);
 static readonly IntPtr Zero=IntPtr.Zero;
 static Dictionary<string,List<Guid>> Read(){
  var profiles=new Dictionary<string,List<Guid>>();
  IntPtr handle,cards,list;
  uint version;
  if(WlanOpenHandle(2,Zero,out version,out handle)!=0)throw new IOException();
  try{
   if(WlanEnumInterfaces(handle,Zero,out cards)!=0)throw new IOException();
   try{
    // 两种列表都以两个 DWORD 开头。网卡记录含 GUID、256 个 WCHAR 和状态。
    for(int i=0;i<Marshal.ReadInt32(cards);i++){
     var id=(Guid)Marshal.PtrToStructure(IntPtr.Add(cards,8+i*532),typeof(Guid));
     if(WlanGetProfileList(handle,ref id,Zero,out list)!=0)throw new IOException();
     try{
      for(int j=0;j<Marshal.ReadInt32(list);j++){
       var entry=IntPtr.Add(list,8+j*516);
       if((Marshal.ReadInt32(entry,512)&2)==0)continue; // WLAN_PROFILE_USER
       string name=Marshal.PtrToStringUni(entry,256).TrimEnd('\0');
       if(!profiles.ContainsKey(name))profiles[name]=new List<Guid>();
       profiles[name].Add(id);
      }
     }finally{WlanFreeMemory(list);}
    }
   }finally{WlanFreeMemory(cards);}
  }finally{WlanCloseHandle(handle,Zero);}
  return profiles;
 }
 static void Share(string name,Dictionary<string,List<Guid>> profiles){
  // 重新核对作用范围，拒绝同名多网卡和 netsh 通配符，避免扩大修改范围。
  List<Guid> ids;
  if(!profiles.TryGetValue(name,out ids)||ids.Count!=1||name.IndexOfAny(new[]{'*','?','"','\r','\n','\0'})>=0)throw new IOException();
  foreach(var card in NetworkInterface.GetAllNetworkInterfaces()){
   Guid id;
   if(!Guid.TryParse(card.Id,out id)||id!=ids[0])continue;
   string args="wlan set profiletype name="+Quote(name)+" profiletype=all interface="+Quote(card.Name);
   var start=new ProcessStartInfo(Path.Combine(Environment.SystemDirectory,"netsh.exe"),args);
   start.UseShellExecute=false;start.CreateNoWindow=true;
   using(var proc=Process.Start(start)){
    if(!proc.WaitForExit(15000)){proc.Kill();throw new IOException();}
    if(proc.ExitCode!=0)throw new IOException();
   }
   return;
  }
  throw new IOException();
 }
 static string Quote(string value){
  if(value.IndexOfAny(new[]{'"','*','?'})>=0)throw new IOException();
  return "\""+value+new string('\\',value.Length-value.TrimEnd('\\').Length)+"\"";
 }
 public static string Request(string name){
  var json=new JavaScriptSerializer();
  try{
   var profiles=Read();
   if(name.Length>0){
    Share(name,profiles);
    profiles=Read();
    if(profiles.ContainsKey(name))throw new IOException();
   }
   return json.Serialize(new {userWifi=true,names=profiles.Keys,shared=name});
  }catch{
   return json.Serialize(new {userWifi=true,problem=name.Length==0?"无法读取当前用户的网络，请检查无线服务后刷新":"无法确认共享结果，请刷新并检查同名配置或在 Windows 中设置共享"});
  }
 }
}

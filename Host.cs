using System;
using System.Drawing;
using System.Windows.Forms;
using System.IO;
using System.Runtime.InteropServices;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;
[assembly: System.Reflection.AssemblyProduct("Guardian")]
[assembly: System.Reflection.AssemblyTitle("Guardian")]
[assembly: System.Reflection.AssemblyVersion("1.1.2.0")]
[assembly: System.Reflection.AssemblyFileVersion("1.1.2.0")]
[assembly: System.Reflection.AssemblyInformationalVersion("1.1.2")]
class Guardian : Form {
 [DllImport("user32.dll")] static extern bool ReleaseCapture();
 [DllImport("user32.dll")] static extern IntPtr SendMessage(IntPtr h,int msg,IntPtr a,IntPtr b);
 [DllImport("user32.dll")] static extern bool SetProcessDPIAware();
 readonly string data=Path.Combine(Application.StartupPath,"admin-profile");
 bool remember=true; WebView2 web=new WebView2();
 static readonly string exitPath=Path.Combine(Application.StartupPath,"admin-profile","manual-exit");
 [DllImport("advapi32.dll",SetLastError=true)]static extern bool GetTokenInformation(IntPtr token,int kind,byte[] buffer,int length,out int written);
 static string SessionKey(){
  var bytes=new byte[128];int size;
  using(var id=System.Security.Principal.WindowsIdentity.GetCurrent()){
   return GetTokenInformation(id.Token,10,bytes,bytes.Length,out size)?BitConverter.ToString(bytes,8,8):"session-"+System.Diagnostics.Process.GetCurrentProcess().SessionId;
  }
 }
 [STAThread] static void Main(){
 bool auto=Array.IndexOf(Environment.GetCommandLineArgs(),"--auto")>=0;
 if(auto){
  var marker=Path.Combine(Application.StartupPath,"data","upgrading");
  if(File.Exists(marker)&&DateTime.UtcNow-File.GetLastWriteTimeUtc(marker)<TimeSpan.FromMinutes(10))return;
 }
 if(auto&&File.Exists(exitPath)&&File.ReadAllText(exitPath)==SessionKey())return;
 if(!auto&&File.Exists(exitPath))File.Delete(exitPath);
 SetProcessDPIAware();Application.EnableVisualStyles();bool first;using(var gate=new System.Threading.Mutex(true,@"Local\GuardianFRP.UI",out first)){if(!first){if(auto)return;new System.Threading.EventWaitHandle(false,System.Threading.EventResetMode.AutoReset,@"Local\GuardianFRP.Show").Set();return;}Application.Run(new Guardian());}}
 NotifyIcon tray=new NotifyIcon();
 bool exit=false,toTray=true,automatic=Array.IndexOf(Environment.GetCommandLineArgs(),"--auto")>=0;
 readonly System.Threading.EventWaitHandle wake=new System.Threading.EventWaitHandle(false,System.Threading.EventResetMode.AutoReset,@"Local\GuardianFRP.Show");
 void Reveal(){Show();WindowState=FormWindowState.Normal;Activate();BringToFront();}
 [DllImport("kernel32.dll")]static extern bool GetNamedPipeServerProcessId(Microsoft.Win32.SafeHandles.SafePipeHandle pipe,out uint pid);
 readonly System.Threading.SemaphoreSlim queue=new System.Threading.SemaphoreSlim(1,1);
 readonly System.Threading.SemaphoreSlim proxyLock=new System.Threading.SemaphoreSlim(1,1);
 DateTime lastDiscovery=DateTime.MinValue;bool discovering;
 async void Discover(){
 if(discovering||(DateTime.UtcNow-lastDiscovery).TotalSeconds<55)return;
 discovering=true;lastDiscovery=DateTime.UtcNow;
 try{await System.Threading.Tasks.Task.Run(()=>PortProxy.Discover(data));}finally{discovering=false;}
 }
 async void DesktopWifi(string name){
  await queue.WaitAsync();
  try{
   var result=await System.Threading.Tasks.Task.Run(()=>UserWifi.Request(name));
   if(!IsDisposed)web.CoreWebView2.PostWebMessageAsJson(result);
  }finally{queue.Release();}
 }
 async void NativePorts(string request){
 await proxyLock.WaitAsync();
 try{
 var result=await System.Threading.Tasks.Task.Run(()=>PortProxy.ProcessRequest(request));
 if(!IsDisposed)web.CoreWebView2.PostWebMessageAsJson(result);
 }finally{proxyLock.Release();}
 }
 async void Talk(string request){
 await queue.WaitAsync();
 try{
 var answer=await System.Threading.Tasks.Task.Run(()=>{
 using(var pipe=new System.IO.Pipes.NamedPipeClientStream(".","GuardianFRP.v1",System.IO.Pipes.PipeDirection.InOut,System.IO.Pipes.PipeOptions.Asynchronous,System.Security.Principal.TokenImpersonationLevel.Identification)){
 pipe.Connect(2000);
 uint pid;if(!GetNamedPipeServerProcessId(pipe.SafePipeHandle,out pid)||System.Diagnostics.Process.GetProcessById((int)pid).SessionId!=0)throw new IOException();
 using(var timeout=new System.Threading.Timer(o=>pipe.Dispose(),null,18000,-1)){
 var bytes=System.Text.Encoding.UTF8.GetBytes(request+"\n");pipe.Write(bytes,0,bytes.Length);
 return new StreamReader(pipe,System.Text.Encoding.UTF8).ReadLine();
 }
 }
 });
 if(!IsDisposed)web.CoreWebView2.PostWebMessageAsJson(answer);
 }catch{if(!IsDisposed&&web.CoreWebView2!=null)web.CoreWebView2.PostWebMessageAsJson("{\"error\":\"后台服务未连接\",\"offline\":true}");}finally{queue.Release();}
 }
 Guardian(){
 Text="Guardian";Icon=Icon.ExtractAssociatedIcon(Application.ExecutablePath);
 FormBorderStyle=FormBorderStyle.None;StartPosition=FormStartPosition.CenterScreen;
 BackColor=Color.FromArgb(245,248,253);Padding=Padding.Empty;
 Directory.CreateDirectory(data);
 var area=Screen.PrimaryScreen.WorkingArea;float scale;using(var g=CreateGraphics())scale=g.DpiX/96;
 MinimumSize=new Size(Math.Min(area.Width,(int)(840*scale)),Math.Min(area.Height,(int)(570*scale)));
 Size=new Size(Math.Min(area.Width,(int)(980*scale)),Math.Min(area.Height,(int)(660*scale)));
 var path=Path.Combine(data,"size");
 if(File.Exists(path)){var s=File.ReadAllText(path).Split(',');int w,h;if(s.Length==2&&int.TryParse(s[0],out w)&&int.TryParse(s[1],out h))Size=new Size(Math.Min(area.Width,w),Math.Min(area.Height,h));}
 FormClosing+=(o,e)=>{try{if(!remember)File.Delete(path);else if(WindowState==FormWindowState.Normal)File.WriteAllText(path,Width+","+Height);}catch(IOException){}};
 tray.Text="Guardian";tray.Icon=Icon;tray.Visible=true;
 tray.DoubleClick+=(o,e)=>Reveal();
 var menu=new ContextMenuStrip();menu.Items.Add("打开 Guardian",null,(o,e)=>Reveal());
 foreach(int mins in new int[]{15,60,240,-1,0}){
 int minutes=mins;string label=mins==0?"立即恢复守护":mins==-1?"维护至下次开机":"暂停自愈 "+mins+" 分钟";
 menu.Items.Add(label,null,(o,e)=>Talk("{\"op\":\"maintenance\",\"minutes\":"+minutes+"}"));
 }
 menu.Items.Add(new ToolStripSeparator());menu.Items.Add("退出客户端（保留后台）",null,(o,e)=>{exit=true;Close();});
 tray.ContextMenuStrip=menu;
 FormClosing+=(o,e)=>{if(!exit&&toTray&&e.CloseReason==CloseReason.UserClosing){e.Cancel=true;Hide();}};
 FormClosed+=(o,e)=>{tray.Dispose();if(e.CloseReason==CloseReason.UserClosing)File.WriteAllText(exitPath,SessionKey());};
 System.Threading.ThreadPool.RegisterWaitForSingleObject(wake,(o,t)=>{if(IsHandleCreated)BeginInvoke(new Action(Reveal));},null,-1,false);
 web.Dock=DockStyle.Fill;Controls.Add(web);Shown+=Init;
 }
 [StructLayout(LayoutKind.Sequential)]
 struct Insets { public int left,right,top,bottom; }
 [DllImport("dwmapi.dll")] static extern int DwmExtendFrameIntoClientArea(IntPtr hwnd,ref Insets margins);
 [DllImport("dwmapi.dll")] static extern int DwmSetWindowAttribute(IntPtr hwnd,int attribute,ref int value,int size);
 protected override CreateParams CreateParams{
  get {var p=base.CreateParams;p.Style|=0x40000|0x20000|0x10000;return p;}
 }
 protected override void OnHandleCreated(EventArgs e){
  base.OnHandleCreated(e);
  var margins=new Insets{left=1,right=1,top=1,bottom=1};
  DwmExtendFrameIntoClientArea(Handle,ref margins);
  int rounded=2,border=unchecked((int)0xFFFFFFFE);
  DwmSetWindowAttribute(Handle,33,ref rounded,4);
  DwmSetWindowAttribute(Handle,34,ref border,4);
 }
 protected override void OnSizeChanged(EventArgs e){
  base.OnSizeChanged(e);
  if(web!=null && web.CoreWebView2!=null)web.CoreWebView2.PostWebMessageAsString(WindowState==FormWindowState.Maximized?"full":"window");
 }
 protected override void WndProc(ref Message m){
 // Keep the native resizable frame and let DWM composite the corners and shadow.
 if(m.Msg==0x83 && m.WParam!=IntPtr.Zero){m.Result=IntPtr.Zero;return;}
 base.WndProc(ref m);if(m.Msg==132&&WindowState==FormWindowState.Normal){var p=PointToClient(Cursor.Position);int x=p.X<4?1:p.X>=Width-4?2:0;int y=p.Y<4?1:p.Y>=Height-4?2:0;if(x+y>0)m.Result=(IntPtr)(y==1?12+x:y==2?15+x:9+x);}
 }
 async void Init(object sender,EventArgs e){
 try{
 await web.EnsureCoreWebView2Async(await CoreWebView2Environment.CreateAsync(null,Path.Combine(Application.StartupPath,"profile")));
 var c=web.CoreWebView2;c.Settings.AreDefaultContextMenusEnabled=false;c.Settings.AreDevToolsEnabled=false;c.NewWindowRequested+=(o,n)=>n.Handled=true;
 c.NavigationCompleted+=(o,n)=>{if(automatic)Hide();};c.Settings.IsZoomControlEnabled=false;
 string url=new Uri(Path.Combine(Application.StartupPath,"index.html")).AbsoluteUri;
 c.Settings.AreBrowserAcceleratorKeysEnabled=false;c.NavigationStarting+=(o,n)=>{if(n.Uri!=url)n.Cancel=true;};
 c.WebMessageReceived+=(o,n)=>{if(n.Source!=url)return;string message=n.TryGetWebMessageAsString();
 if(message.StartsWith("userWifi:")){DesktopWifi(message.Substring(9));return;}
 if(message.StartsWith("ports:")){NativePorts(message.Substring(6));return;}
 if(message.StartsWith("rpc:")){Talk(message.Substring(4));return;}
 int edge;
 if(message.StartsWith("size:") && int.TryParse(message.Substring(5),out edge) && edge>=10 && edge<=17){
  if(WindowState==FormWindowState.Normal){ReleaseCapture();SendMessage(Handle,161,(IntPtr)edge,IntPtr.Zero);}
  return;
 }
 switch(message){
 case "autoOff":case "autoHide":case "autoShow":
 if(automatic){automatic=false;if(message=="autoOff"){exit=true;BeginInvoke(new Action(Close));}else if(message=="autoShow")Reveal();else Hide();}break;
 case "discover":Discover();break;
 case "remember":remember=true;break;case "forget":remember=false;break;case "drag":ReleaseCapture();SendMessage(Handle,161,(IntPtr)2,IntPtr.Zero);break;
 case "tray":toTray=true;break;case "windowClose":toTray=false;break;case "min":if(toTray){Hide();break;}WindowState=FormWindowState.Minimized;break;
 case "max":MaximizedBounds=Screen.FromControl(this).WorkingArea;WindowState=WindowState==FormWindowState.Normal?FormWindowState.Maximized:FormWindowState.Normal;break;
 case "close":BeginInvoke(new Action(Close));break;
 }};
 c.Navigate(url);
  }catch(Exception ex){
 exit=true;
 File.WriteAllText(Path.Combine(data,"ui-error.log"),DateTime.Now.ToString("s")+" "+ex.Message);
 if(!automatic)MessageBox.Show("界面初始化失败，后台服务不受影响。\n"+ex.Message,"Guardian");
 Close();
 }
 }
}

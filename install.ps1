param([switch]$AllowRemoteUpgrade)
$ErrorActionPreference='Stop'
$root=Join-Path ([Environment]::GetFolderPath('ProgramFiles')) 'Guardian'
$svc='GuardianFRP'
$task='GuardianFRP Recovery'
$engine=Join-Path $root 'Guardian.Engine.exe'
$report=Join-Path $PSScriptRoot 'install.log'

function Note($m){Add-Content -LiteralPath $report -Value "$(Get-Date -Format s) $m" -Encoding UTF8}
function Ensure($ok,$label){if(!$ok){throw "CHECK $label"}}
function Native($file,$a){& $file @a | Out-Null;Ensure ($LASTEXITCODE -eq 0) "native $file $LASTEXITCODE"}
function ImportSettings($obj){
 $si=New-Object System.Diagnostics.ProcessStartInfo
 $si.FileName=$engine;$si.Arguments='import';$si.UseShellExecute=$false;$si.RedirectStandardInput=$true;$si.CreateNoWindow=$true
 $proc=[Diagnostics.Process]::Start($si)
 $bytes=[Text.Encoding]::UTF8.GetBytes(($obj|ConvertTo-Json -Depth 10 -Compress))
 $proc.StandardInput.BaseStream.Write($bytes,0,$bytes.Length);$proc.StandardInput.Close()
 Ensure ($proc.WaitForExit(30000) -and $proc.ExitCode -eq 0) 'frpc verify'
}
. "$PSScriptRoot\upgrade.ps1"
. "$PSScriptRoot\tasks.ps1"
. "$PSScriptRoot\rescue.ps1"
function QueryStatus{try {Read-GuardianStatus $engine}catch{return $null}}
try{
 [Console]::OutputEncoding=[Text.Encoding]::UTF8
 $Owner=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value
 Ensure ($Owner -match '^S-1-(5-21|12-1)-[0-9-]+$') 'owner'
 Ensure ([Environment]::Is64BitOperatingSystem) 'Windows x64'
 $existing=Get-CimInstance Win32_Service -Filter "Name='GuardianFRP'"
 if($existing){
  Update-Guardian $existing "$PSScriptRoot\dist" -AllowRemoteUpgrade:$AllowRemoteUpgrade
  Note "UPDATE SUCCESS"
  exit 0
 }
 Ensure (!(Get-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue)) 'existing task'
 if(Test-Path $root){Ensure (((Get-Item $root).Attributes -band [IO.FileAttributes]::ReparsePoint) -eq 0) 'root'}
 if((Test-Path $root) -and (Get-ChildItem $root -Force)){throw 'CHECK nonempty target'}
 $wv='HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}'
 if(!(Get-ItemProperty $wv -Name pv -ErrorAction SilentlyContinue)){
  $setup="$PSScriptRoot\WebView2Setup.exe"
  $sig=Get-AuthenticodeSignature $setup
  Ensure ($sig.Status -eq 'Valid' -and $sig.SignerCertificate.Subject -like 'CN=Microsoft Corporation,*') 'webview signature'
  $p=Start-Process $setup -ArgumentList '/silent /install' -WindowStyle Hidden -PassThru -Wait
  Ensure ($p.ExitCode -eq 0 -or (Test-Path $wv)) 'webview installation'
 }
 foreach($d in @($root,"$root\data","$root\admin-profile","$root\profile")){
  if(!(Test-Path $d)){New-Item -ItemType Directory -Path $d | Out-Null}
  Ensure (((Get-Item $d).Attributes -band [IO.FileAttributes]::ReparsePoint) -eq 0) 'directory'
 }
 Ensure (!(Test-Path "$root\data\settings.bin")) 'existing user data'
 $admin='*S-1-5-32-544:(OI)(CI)F';$system='*S-1-5-18:(OI)(CI)F'
 Native icacls.exe @($root,'/inheritance:r','/grant:r',$admin,$system,"*${Owner}:(OI)(CI)RX")
 Native icacls.exe @("$root\data",'/inheritance:r','/grant:r',$admin,$system)
 Native icacls.exe @("$root\admin-profile",'/inheritance:r','/grant:r',$admin,$system)
 Native icacls.exe @("$root\profile",'/grant:r',"*${Owner}:(OI)(CI)M")
 foreach($item in (Get-ChildItem "$PSScriptRoot\dist" -File)){
  Ensure ($item.Name -match '^(Guardian(\.Engine)?\.exe|Microsoft\.Web\.WebView2\.(Core|WinForms)\.dll|WebView2Loader\.dll|app\.js|index\.html|style\.css|frpc\.exe|frp-LICENSE\.txt|icon\.png|icon\.ico|network\.ps1)$') 'package'
  Copy-Item -LiteralPath $item.FullName -Destination $root -Force
 }
 [IO.File]::WriteAllText("$root\data\owner",$Owner)
 Note "files ready"
 $new=@{nodes=@();forwards=@()}
 $prepared=$true
 ImportSettings $new
 Note 'configuration and frpc verified'
 Native $engine @('check')
 New-Service -Name $svc -BinaryPathName ('"'+$engine+'"') -DisplayName 'Guardian' -StartupType Manual -Description 'Guardian 节点、隧道和远程桌面可用性监测'|Out-Null
 $created=$true
 Native sc.exe @('failure',$svc,'reset=','86400','actions=','restart/5000/restart/20000/restart/60000')
 Native sc.exe @('failureflag',$svc,'1')
 Save-GuardianSlot $root $root A
 Set-GuardianSlot $root A
 Register-GuardianTasks $root
 Set-Service $svc -StartupType Automatic
 Start-Service $svc
 Note 'new engine started'
 $ready=$false
 for($i=0;$i -lt 30;$i++){
  Start-Sleep 2
  $v=QueryStatus
  if(!$v){continue}
  if($v.config.nodes.Count -eq 0){$ready=$true;break}
 }
 Ensure $ready 'status or remote validation'

 $ws=New-Object -ComObject WScript.Shell
 foreach($path in @([Environment]::GetFolderPath('Programs'))){
  $lnk=$ws.CreateShortcut("$path\Guardian.lnk");$lnk.TargetPath="$root\Guardian.exe";$lnk.WorkingDirectory=$root
  $lnk.Save()
 }
 Note 'SUCCESS'
 exit 0
}catch{
 $msg=$_.Exception.Message
 if($msg -notlike 'CHECK *'){$msg=$_.Exception.GetType().Name}
 Note ("FAILED "+$msg+" at "+$_.InvocationInfo.ScriptName+" line "+$_.InvocationInfo.ScriptLineNumber)
 if($created){
 $ErrorActionPreference='Continue'
 Set-Service $svc -StartupType Disabled
 Stop-Service $svc -ErrorAction SilentlyContinue
 Unregister-ScheduledTask -TaskName "GuardianFRP Desktop" -Confirm:$false -ErrorAction SilentlyContinue
 Unregister-ScheduledTask -TaskName $task -Confirm:$false -ErrorAction SilentlyContinue
 sc.exe delete $svc|Out-Null

 }
 if($prepared -and !(Get-Service $svc -ErrorAction SilentlyContinue)){Remove-Item -LiteralPath "$root\data\settings.bin" -Force -ErrorAction SilentlyContinue}
 exit 1
}

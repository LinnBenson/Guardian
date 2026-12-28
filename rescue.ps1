# 由现有 SYSTEM 恢复任务调用。只处理固定清单内的程序文件，永不回写用户配置。
function Get-GuardianFiles {
 @('Guardian.exe','Guardian.Engine.exe','app.js','style.css','index.html','icon.png','icon.ico','network.ps1','frpc.exe','frp-LICENSE.txt','Microsoft.Web.WebView2.Core.dll','Microsoft.Web.WebView2.WinForms.dll','WebView2Loader.dll')
}
function Assert-GuardianPath($path){
 if((Get-Item -LiteralPath $path -Force).Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'CHECK unexpected link'}
}
# 发行包可能带有只读许可证。仅在内容变化时临时清除只读位。
function Install-GuardianFile($from,$dest,$backup){
 $hash=(Get-FileHash -LiteralPath $from).Hash
 $exists=[IO.File]::Exists($dest)
 if($exists -and (Get-FileHash -LiteralPath $dest).Hash -eq $hash){return}
 $tmp=Join-Path (Split-Path -Parent $dest) ('update-'+[guid]::NewGuid().ToString('N'))
 $readonly=$exists -and (Get-Item -LiteralPath $dest -Force).IsReadOnly
 try{
  [IO.File]::Copy($from,$tmp)
  (Get-Item -LiteralPath $tmp -Force).IsReadOnly=$false
  if((Get-FileHash -LiteralPath $tmp).Hash -ne $hash){throw 'CHECK copy'}
  if($readonly){(Get-Item -LiteralPath $dest -Force).IsReadOnly=$false}
  if($exists){[IO.File]::Replace($tmp,$dest,$backup)}else{[IO.File]::Move($tmp,$dest)}
  if((Get-FileHash -LiteralPath $dest).Hash -ne $hash){throw 'CHECK replacement'}
 }finally{
  if($readonly -and [IO.File]::Exists($dest)){(Get-Item -LiteralPath $dest -Force).IsReadOnly=$true}
  if([IO.File]::Exists($tmp)){Remove-Item -LiteralPath $tmp -Force}
 }
}
function Set-GuardianSlot($root,$slot){
 if($slot -notin 'A','B'){throw 'CHECK slot'}
 $file=Join-Path $root 'data\release-slot'
 $temp=$file+'.new'
 [IO.File]::WriteAllText($temp,$slot)
 if([IO.File]::Exists($file)){[IO.File]::Replace($temp,$file,$file+'.previous')}else{[IO.File]::Move($temp,$file)}
}
function Save-GuardianSlot($root,$source,$slot){
 if($slot -notin 'A','B'){throw 'CHECK slot'}
 $dir=Join-Path $root "data\release-$slot"
 [void][IO.Directory]::CreateDirectory($dir)
 Assert-GuardianPath $dir
 $hashes=@{}
 foreach($name in Get-GuardianFiles){
  $file=Join-Path $dir $name
  if(Test-Path -LiteralPath $file){Assert-GuardianPath $file;(Get-Item -LiteralPath $file -Force).IsReadOnly=$false}
  $hashes[$name]=(Get-FileHash -LiteralPath "$source\$name" -Algorithm SHA256).Hash
  [IO.File]::Copy("$source\$name",$file,$true)
  if((Get-FileHash -LiteralPath $file).Hash -ne $hashes[$name]){throw 'CHECK standby copy'}
 }
 [IO.File]::WriteAllText("$dir\manifest.json",($hashes|ConvertTo-Json -Compress))
}
function Repair-GuardianFiles($root){
 $slot=[IO.File]::ReadAllText("$root\data\release-slot")
 if($slot -cnotin 'A','B'){throw 'CHECK unknown release'}
 $dir="$root\data\release-$slot"
 Assert-GuardianPath $dir
 $hashes=[IO.File]::ReadAllText("$dir\manifest.json")|ConvertFrom-Json
 # 每个文件独立校验和恢复，界面被占用时不能阻断后台程序的恢复。
 $ErrorActionPreference='Stop'
 $changes=@()
 $issues=@()
 $critical=@('Guardian.Engine.exe')
 foreach($name in ($critical+@((Get-GuardianFiles)|Where-Object {$_ -notin $critical}))){
  # frpc 由服务独立校验并告警，绝不循环写回可能已隔离的程序。
  if($name -eq 'frpc.exe'){continue}
  try{
   $dest=Join-Path $root $name
   $copy=Join-Path $dir $name
   if($hashes.$name -notmatch '^[A-Fa-f0-9]{64}$'){throw 'CHECK manifest'}
   Assert-GuardianPath $copy
   if((Get-FileHash -LiteralPath $copy).Hash -ne $hashes.$name){throw 'CHECK invalid standby'}
   if([IO.File]::Exists($dest)){
    Assert-GuardianPath $dest
    if((Get-FileHash -LiteralPath $dest).Hash -eq $hashes.$name){continue}
   }
   Install-GuardianFile $copy $dest ($dest+'.damaged')
   $changes+=$name
  }catch{$issues+=$name}
 }
 $messages=@()
 if($changes.Count){$messages+='已校验并恢复程序文件 '+($changes -join ', ')}
 if($issues.Count){$messages+='程序文件恢复未完成，将重试 '+($issues -join ', ')}
 if($messages.Count){[IO.File]::WriteAllText("$root\data\recovery-result",($messages -join '。'))}
 if($issues.Count){throw 'CHECK partial recovery'}
}
function Invoke-GuardianRecovery($root){
 $ErrorActionPreference='Stop'
 $failure=$null
 $marker="$root\data\upgrading"
 $interrupted=[IO.File]::Exists($marker)
 try{$guard=[IO.File]::Open($marker,'OpenOrCreate','Write','None')}catch [IO.IOException]{return}
 try{
  $stamp="$root\data\program-check"
  if($interrupted -or (Get-Service GuardianFRP).Status -eq 'Stopped' -or [IO.File]::GetLastWriteTimeUtc($stamp) -lt [DateTime]::UtcNow.AddMinutes(-30)){
   Repair-GuardianFiles $root
   [IO.File]::WriteAllText($stamp,'ok')
  }
 }catch{
  $failure=$_
  if($failure.Exception.Message -ne 'CHECK partial recovery'){
   [IO.File]::WriteAllText("$root\data\recovery-result","程序副本校验或恢复未完成，请检查磁盘和文件占用")
  }
  [IO.File]::Delete($stamp)
  # 其他文件修复失败时，仍允许通过哈希核对的引擎执行原有看门狗检查。
  $slot=[IO.File]::ReadAllText("$root\data\release-slot")
  if($slot -cnotin 'A','B'){throw}
  $m=[IO.File]::ReadAllText("$root\data\release-$slot\manifest.json")|ConvertFrom-Json
  foreach($name in @('Guardian.Engine.exe')){
   Assert-GuardianPath "$root\$name"
   if((Get-FileHash -LiteralPath "$root\$name").Hash -ne $m.$name){throw}
  }
 }finally{$guard.Dispose()}
 [IO.File]::Delete($marker)
 & "$root\Guardian.Engine.exe" watchdog
 if($LASTEXITCODE){throw 'CHECK watchdog'}
 if($failure){throw $failure}
}
if($MyInvocation.InvocationName -ne '.'){Invoke-GuardianRecovery (Split-Path -Parent $PSScriptRoot)}

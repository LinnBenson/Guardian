# In-place updates retain the original directory, service identity and task settings.
function Read-GuardianStatus([string]$EnginePath) {
 $proc=[Diagnostics.Process]::new()
 try {
  $proc.StartInfo.FileName=$EnginePath
  $proc.StartInfo.Arguments='status'
  $proc.StartInfo.UseShellExecute=$false
  $proc.StartInfo.RedirectStandardOutput=$true
  $proc.StartInfo.StandardOutputEncoding=[Text.Encoding]::UTF8
  $proc.StartInfo.CreateNoWindow=$true
  [void]$proc.Start()
  $json=$proc.StandardOutput.ReadToEndAsync()
  if(!$proc.WaitForExit(16000) -or $proc.ExitCode -ne 0){throw 'CHECK service response'}
  return ($json.Result|ConvertFrom-Json)
 } finally {$proc.Dispose()}
}

function Refresh-GuardianDiagnosis {
 $pipe=[IO.Pipes.NamedPipeClientStream]::new('.','GuardianFRP.v1',[IO.Pipes.PipeDirection]::InOut,[IO.Pipes.PipeOptions]::Asynchronous)
 try {
  $pipe.Connect(2000)
  $writer=[IO.StreamWriter]::new($pipe)
  $writer.WriteLine('{"op":"inspect"}')
  $writer.Flush()
  $read=[IO.StreamReader]::new($pipe).ReadLineAsync()
  [void]$read.Wait(5000)
 } catch {
  Write-Verbose 'Guardian will refresh diagnostics at the next scheduled check.'
 } finally {$pipe.Dispose()}
}

function Wait-GuardianReady($bin,$before){
 $deadline=[DateTime]::UtcNow.AddSeconds(70)
 do {
  Start-Sleep -Seconds 2
  try {$after=Read-GuardianStatus $bin} catch {continue}
  if(!$after.health.Checked -or !$after.mirror){continue}
  if($after.config.nodes.Count -ne $before.config.nodes.Count -or $after.config.stopped -ne $before.config.stopped){throw 'CHECK settings changed'}
  $lost=@($before.states.PSObject.Properties|Where-Object {
   $state=$after.states.PSObject.Properties[$_.Name].Value
   ($_.Value.RDP -and !$state.RDP) -or ($_.Value.Connected -and !$state.Connected)
  })
  if(!$lost.Count){return}
 }while([DateTime]::UtcNow -lt $deadline)
 throw 'CHECK post-update health'
}

function Copy-GuardianFile($from,$to){
 Copy-Item -LiteralPath $from -Destination $to -Force
 if((Get-FileHash -LiteralPath $from).Hash -ne (Get-FileHash -LiteralPath $to).Hash){throw 'CHECK file integrity'}
}

function Update-Guardian($service,$source,[switch]$AllowRemoteUpgrade){
 if($service.PathName -notmatch '^"?([A-Za-z]:\\[^"]+\\Guardian\.Engine\.exe)"?$'){throw 'CHECK service path'}
 $bin=[IO.Path]::GetFullPath($Matches[1])
 $dir=Split-Path -Parent $bin
 $ui=Join-Path $dir 'Guardian.exe'
 $dataDir=Join-Path $dir 'data'
 $marker=Join-Path $dataDir 'upgrading'
 $backup=Join-Path $dataDir ('update-'+[guid]::NewGuid().ToString('N'))
 $files=@('Guardian.exe','Guardian.Engine.exe','app.js','style.css','index.html','icon.png','icon.ico','network.ps1','frpc.exe','frp-LICENSE.txt','Microsoft.Web.WebView2.Core.dll','Microsoft.Web.WebView2.WinForms.dll','WebView2Loader.dll')
 foreach($path in @($dir,$dataDir,"$dataDir\settings.bin","$dataDir\settings.good") + @($files|ForEach-Object {Join-Path $dir $_})){
  if((Get-Item -LiteralPath $path -Force).Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'CHECK unexpected link'}
 }
 foreach($name in $files){if(!(Test-Path -LiteralPath "$source\$name" -PathType Leaf)){throw 'CHECK incomplete package'}}
 if([version](Get-Item -LiteralPath $ui).VersionInfo.FileVersion -gt [version](Get-Item -LiteralPath "$source\Guardian.exe").VersionInfo.FileVersion){throw 'CHECK downgrade'}
 if($service.State -ne 'Running'){throw 'CHECK start Guardian before updating'}
 $before=Read-GuardianStatus $bin
 if(!$before.health.Checked -or ([DateTimeOffset]::UtcNow.ToUnixTimeSeconds()-$before.health.Checked -gt 180) -or ($before.health.Session -and !$AllowRemoteUpgrade) -or $before.maintenance -or !$before.mirror -or $before.switching){throw 'CHECK active session, maintenance or configuration'}
 $enabled=@()
 $apps=@(Get-Process -Name Guardian -ErrorAction SilentlyContinue|Where-Object {$_.Path -eq $ui})
 $saved=@()
 $safe=$true
 $stopped=$false
 $changed=$false
 $markerHandle=[IO.File]::Open($marker,'OpenOrCreate','Write','None')
 try {
  $markerHandle.SetLength(0)
  [void][IO.Directory]::CreateDirectory($backup)
  foreach($taskName in 'GuardianFRP Recovery','GuardianFRP Desktop'){
   $taskInfo=Get-ScheduledTask -TaskName $taskName
   if($taskInfo.State -ne 'Disabled'){
    Disable-ScheduledTask -TaskName $taskName|Out-Null
    $enabled+=$taskName
   }
  }
  $before=Read-GuardianStatus $bin
  if(!$before.health.Checked -or ($before.health.Session -and !$AllowRemoteUpgrade) -or $before.maintenance -or $before.switching){throw 'CHECK recovery busy'}
  $apps|Stop-Process -Force
  Start-Sleep -Milliseconds 650
  Stop-Service -Name GuardianFRP
  $stopped=$true
  foreach($name in $files+@('data\settings.bin','data\settings.good','data\timers.json')){
   if(Test-Path -LiteralPath "$dir\$name"){
    $dest=Join-Path $backup $name
    [void][IO.Directory]::CreateDirectory((Split-Path -Parent $dest))
    Copy-GuardianFile "$dir\$name" $dest
    $saved+=$name
   }
  }
  $changed=$true
  foreach($name in $files){Copy-GuardianFile "$source\$name" "$dir\$name"}
  Start-Service -Name GuardianFRP
  Wait-GuardianReady $bin $before
 } catch {
  $failure=$_
  if($stopped){
   $safe=$false
   if($changed){
    Stop-Service -Name GuardianFRP
    foreach($name in $saved){Copy-GuardianFile "$backup\$name" "$dir\$name"}
   }
   Start-Service -Name GuardianFRP
   Wait-GuardianReady $bin $before
   $safe=$true
  }
  throw $failure
 } finally {
  $markerHandle.Dispose()
  Remove-Item -LiteralPath $marker -ErrorAction SilentlyContinue
  foreach($taskName in $enabled){Enable-ScheduledTask -TaskName $taskName -ErrorAction Continue|Out-Null}
  if($safe -and $stopped){Refresh-GuardianDiagnosis}
  if($apps.Count){Start-Process -FilePath $ui -WorkingDirectory $dir -WindowStyle Normal}
  if($safe -and (Split-Path -Parent $backup) -eq $dataDir -and (Split-Path -Leaf $backup) -match '^update-[0-9a-f]{32}$'){
   Remove-Item -LiteralPath $backup -Recurse -Force -ErrorAction SilentlyContinue
  }
 }
}

# 原地升级保留目录和服务身份，恢复任务在升级期间通过独占锁避让。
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

# 回滚也采用同目录替换，逐个处理，避免界面文件被占用时跳过引擎和配置。
function Restore-GuardianUpdate($dir,$backup,$saved){
 $remaining=@($saved)
 for($i=0;$i -lt 3 -and $remaining.Count;$i++){
  $failed=@()
  foreach($name in $remaining){
   try{
    $dest=Join-Path $dir $name
    $copy=Join-Path $backup $name
    if([IO.File]::Exists($dest)){Assert-GuardianPath $dest}
    Install-GuardianFile $copy $dest ($copy+'.rollback')
   }catch{$failed+=$name}
  }
  $remaining=$failed
  if($remaining.Count -and $i -lt 2){Start-Sleep -Milliseconds 500}
 }
 return $remaining
}

function Update-Guardian($service,$source,[switch]$AllowRemoteUpgrade){
 if($service.PathName -notmatch '^"?([A-Za-z]:\\[^"]+\\Guardian\.Engine\.exe)"?$'){throw 'CHECK service path'}
 $bin=[IO.Path]::GetFullPath($Matches[1])
 $dir=Split-Path -Parent $bin
 $ui=Join-Path $dir 'Guardian.exe'
 $dataDir=Join-Path $dir 'data'
 $marker=Join-Path $dataDir 'upgrading'
 $backup=Join-Path $dataDir ('update-'+[guid]::NewGuid().ToString('N'))
 $files=Get-GuardianFiles
 foreach($path in @($dir,$dataDir,"$dataDir\settings.bin","$dataDir\settings.good") + @($files|ForEach-Object {Join-Path $dir $_})){
  if((Get-Item -LiteralPath $path -Force).Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'CHECK unexpected link'}
 }
 foreach($name in $files){if(!(Test-Path -LiteralPath "$source\$name" -PathType Leaf)){throw 'CHECK incomplete package'}}
 if([version](Get-Item -LiteralPath $ui).VersionInfo.FileVersion -gt [version](Get-Item -LiteralPath "$source\Guardian.exe").VersionInfo.FileVersion){throw 'CHECK downgrade'}
 if($service.State -ne 'Running'){throw 'CHECK start Guardian before updating'}
 $before=Read-GuardianStatus $bin
 if(!$before.health.Checked -or ([DateTimeOffset]::UtcNow.ToUnixTimeSeconds()-$before.health.Checked -gt 180) -or ($before.health.Session -and !$AllowRemoteUpgrade) -or $before.maintenance -or !$before.mirror -or $before.switching){throw 'CHECK active session, maintenance or configuration'}
 $previous='A'
 if(Test-Path -LiteralPath "$dataDir\release-slot"){
  $previous=[IO.File]::ReadAllText("$dataDir\release-slot")
  if($previous -cnotin 'A','B'){throw 'CHECK release slot'}
 }
 $next=if($previous -eq 'A'){'B'}else{'A'}
 $apps=@(Get-Process -Name Guardian -ErrorAction SilentlyContinue|Where-Object {$_.Path -eq $ui})
 $saved=@()
 $outcome='ok'
 $safe=$true
 $stopped=$false
 $changed=$false
 $markerHandle=[IO.File]::Open($marker,'OpenOrCreate','Write','None')
 try {
  $markerHandle.SetLength(0)
  [void][IO.Directory]::CreateDirectory($backup)
  if(!(Test-Path -LiteralPath "$dataDir\release-slot")){
   Save-GuardianSlot $dir $dir $previous
   Set-GuardianSlot $dir $previous
  }
  Save-GuardianSlot $dir $source $next
  $oldTask=Get-ScheduledTask -TaskName 'GuardianFRP Recovery' -ErrorAction SilentlyContinue
  if(!$oldTask -or $oldTask.State -ne 'Disabled'){Register-GuardianRecovery $dir}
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
  foreach($name in $files){
   Install-GuardianFile "$dataDir\release-$next\$name" "$dir\$name" "$backup\$name.replaced"
  }
  Start-Service -Name GuardianFRP
  Wait-GuardianReady $bin $before
  # 健康检查通过才切换恢复副本，中断时保留原有已验证版本。
  Native sc.exe @('failureflag','GuardianFRP','1')
  Set-GuardianSlot $dir $next
 } catch {
  $failure=$_
  $outcome='failed'
  if($stopped){
   $safe=$false
   if($changed){
    Stop-Service -Name GuardianFRP
    $remaining=@(Restore-GuardianUpdate $dir $backup $saved)
    if($remaining.Count){
     Note ("ROLLBACK pending "+($remaining -join ', '))
     if(!@($remaining|Where-Object {$_ -in 'Guardian.Engine.exe','frpc.exe' -or $_.StartsWith('data\')}).Count){
      Start-Service -Name GuardianFRP
      Wait-GuardianReady $bin $before
     }
     throw "CHECK rollback incomplete, backup retained $backup"
    }
   }
   Start-Service -Name GuardianFRP
   Wait-GuardianReady $bin $before
   $safe=$true
   $outcome="rollback"
  }
  throw $failure
 } finally {
  $markerHandle.Dispose()
  try{[IO.File]::WriteAllText((Join-Path $dataDir 'upgrade.result'),$outcome)}catch{}
  if($safe){Remove-Item -LiteralPath $marker -ErrorAction SilentlyContinue}

  if($safe -and $stopped){Refresh-GuardianDiagnosis}
  if($apps.Count){Start-Process -FilePath $ui -WorkingDirectory $dir -WindowStyle Normal}
  if($safe -and (Split-Path -Parent $backup) -eq $dataDir -and (Split-Path -Leaf $backup) -match '^update-[0-9a-f]{32}$'){
   Remove-Item -LiteralPath $backup -Recurse -Force -ErrorAction SilentlyContinue
  }
 }
}

function Register-GuardianTasks {
 param([string]$root)
 $engine=Join-Path $root 'Guardian.Engine.exe'
 $user=[Security.Principal.WindowsIdentity]::GetCurrent().Name
 $boot=New-ScheduledTaskTrigger -AtStartup
 $every=New-ScheduledTaskTrigger -Once -At (Get-Date).AddMinutes(3) -RepetitionInterval (New-TimeSpan -Minutes 3)
 $action=New-ScheduledTaskAction -Execute $engine -Argument 'watchdog' -WorkingDirectory $root
 $settings=New-ScheduledTaskSettingsSet -MultipleInstances IgnoreNew -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable -ExecutionTimeLimit (New-TimeSpan -Minutes 2) -RestartCount 2 -RestartInterval (New-TimeSpan -Minutes 1)
 Register-ScheduledTask -TaskName 'GuardianFRP Recovery' -Description 'Check Guardian service and heartbeat at boot and every 3 minutes.' -Action $action -Trigger @($boot,$every) -Settings $settings -User 'SYSTEM' -RunLevel Highest -Force|Out-Null
 $login=New-ScheduledTaskTrigger -AtLogOn -User $user
 $everyUI=New-ScheduledTaskTrigger -Once -At (Get-Date).AddMinutes(2) -RepetitionInterval (New-TimeSpan -Minutes 3)
 $principal=New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Highest
 $ui=New-ScheduledTaskAction -Execute "$root\Guardian.exe" -WorkingDirectory $root -Argument '--auto'
 $opts=New-ScheduledTaskSettingsSet -MultipleInstances IgnoreNew -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
 Register-ScheduledTask -TaskName 'GuardianFRP Desktop' -Description 'Start the administrator GUI at logon; honor explicit user exit.' -Principal $principal -Action $ui -Trigger @($login,$everyUI) -Settings $opts -Force | Out-Null
}

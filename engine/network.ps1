$Mode=$env:GUARDIAN_ACTION
if($Mode -notin 'renew','reset','scan','metric','enable'){exit 1}
$WarningPreference='SilentlyContinue'
$ProgressPreference='SilentlyContinue'
$ErrorActionPreference='Stop'
if($Mode -eq 'scan'){
 $routes=@(Get-NetRoute -AddressFamily IPv4 -DestinationPrefix '0.0.0.0/0' -ErrorAction SilentlyContinue)
 $interfaces=@(Get-NetIPInterface -AddressFamily IPv4 -PolicyStore ActiveStore)
 $items=@(foreach($a in Get-NetAdapter -Physical){
  if($a.InterfaceType -notin 6,71){continue}
  $ip=$interfaces|Where-Object InterfaceIndex -eq $a.ifIndex|Select-Object -First 1
  $route=$routes|Where-Object ifIndex -eq $a.ifIndex|Sort-Object RouteMetric|Select-Object -First 1
  [pscustomobject]@{Id=[string]$a.InterfaceGuid;Index=[int]$a.ifIndex;Wireless=($a.InterfaceType -eq 71);Disabled=($a.Status -eq 'Disabled');Up=($a.Status -eq 'Up');DefaultRoute=($null -ne $route -and $null -ne $ip);Auto=($ip.AutomaticMetric -eq 'Enabled');Metric=[int]$ip.InterfaceMetric;Route=[int]$route.RouteMetric}
 })
 ConvertTo-Json -InputObject $items -Compress
 return
}
if($Mode -in 'metric','enable'){
 [int]$Index=$env:GUARDIAN_INDEX
 $Id=$env:GUARDIAN_ID
 [int]$Expected=$env:GUARDIAN_EXPECTED
 [int]$Value=$env:GUARDIAN_VALUE
 $a=Get-NetAdapter -Physical | Where-Object {$_.InterfaceGuid -eq $Id -and $_.ifIndex -eq $Index -and $_.InterfaceType -in 6,71}
 if(!$a -or @($a).Count -ne 1){exit 2}
 if($Mode -eq 'enable'){
  if($a.InterfaceType -ne 71 -or $a.Status -ne 'Disabled'){exit 3}
  $a|Enable-NetAdapter -Confirm:$false
  Start-Sleep -Seconds 2
  if(!(Get-NetAdapter -Physical|Where-Object {$_.InterfaceGuid -eq $Id -and $_.Status -in 'Up','Disconnected'})){exit 4}
  return
 }
 $params=@{InterfaceIndex=$Index;AddressFamily='IPv4';PolicyStore='ActiveStore'}
 $ip=Get-NetIPInterface @params
 if($ip.InterfaceMetric -ne $Expected){exit 5}
 if($Value -eq 0){Set-NetIPInterface @params -AutomaticMetric Enabled}
 else {Set-NetIPInterface @params -AutomaticMetric Disabled -InterfaceMetric $Value}
 $after=Get-NetIPInterface @params
 if(($Value -eq 0 -and $after.AutomaticMetric -ne 'Enabled') -or ($Value -ne 0 -and $after.InterfaceMetric -ne $Value)){exit 6}
 return
}
$cards=@(Get-NetAdapter -Physical | Where-Object {
 $_.Status -eq 'Up' -and ($_.NdisPhysicalMedium -in 1,9,'Native802_11','WirelessLan' -or $_.InterfaceDescription -match 'Wi-Fi|Wireless|802\.11')
})
if($cards.Count -ne 1){return}
$card=$cards[0]
$nic=Get-CimInstance Win32_NetworkAdapterConfiguration -Filter ('InterfaceIndex='+$card.ifIndex)
if(!$nic.DHCPEnabled){return}
[int]$RdpPort=$env:GUARDIAN_RDP
if($RdpPort -lt 1){exit 1}
if(Get-NetTCPConnection -State Established -LocalPort $RdpPort -ErrorAction SilentlyContinue){return}
if($Mode -eq 'reset'){
 $card | Restart-NetAdapter -Confirm:$false
}else{
 $result=Invoke-CimMethod -InputObject $nic -MethodName RenewDHCPLease
 if($result.ReturnValue -ne 0){exit 2}
}
'applied'

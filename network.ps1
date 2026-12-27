param([ValidateSet("connect","renew","reset")]$Mode)
$ErrorActionPreference='Stop'
$cards=Get-NetAdapter -Physical|Where-Object {$_.NdisPhysicalMedium -in 1,9,'Native802_11','WirelessLan' -or $_.InterfaceDescription -match 'Wi-Fi|Wireless|802\.11'}
if(!$cards){return}
if((Get-Service WlanSvc).Status -eq 'Stopped'){Start-Service WlanSvc}
foreach($card in $cards){
 if($card.Status -eq 'Disabled'){continue}
 if($card.Status -eq 'Disconnected'){
  $profiles=netsh.exe wlan show profiles "interface=$($card.Name)"
  foreach($row in $profiles){
   if($row -match '^\s*(?:所有用户配置文件|All User Profile|所有使用者設定檔)\s*[:：]\s*(.+?)\s*$'){
    $name=$Matches[1]
    netsh.exe wlan connect "name=$name" "interface=$($card.Name)"|Out-Null
    Start-Sleep 5
    if((Get-NetAdapter -InterfaceIndex $card.ifIndex).Status -eq 'Up'){return}
   }
  }
 }elseif($card.Status -eq 'Up' -and $Mode -ne 'connect'){
  if(Get-NetTCPConnection -State Established -LocalPort 3389 -ErrorAction SilentlyContinue){return}
  $nic=Get-CimInstance Win32_NetworkAdapterConfiguration -Filter "InterfaceIndex=$($card.ifIndex)"
  if($nic.DHCPEnabled){
   if($Mode -eq 'reset'){Restart-NetAdapter -InterfaceDescription $card.InterfaceDescription -Confirm:$false}
   else{Invoke-CimMethod -InputObject $nic -MethodName RenewDHCPLease|Out-Null}
  }
 }
}

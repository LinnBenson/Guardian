$ErrorActionPreference='Stop'
Set-Location $PSScriptRoot
$sdk="node_modules\webview"
if(!(Test-Path "$sdk\lib\net462")){
  curl.exe -fsSL https://api.nuget.org/v3-flatcontainer/microsoft.web.webview2/1.0.2903.40/microsoft.web.webview2.1.0.2903.40.nupkg -o sdk.zip
  Expand-Archive sdk.zip -DestinationPath $sdk -Force
  Remove-Item sdk.zip
}
New-Item -ItemType Directory -Force dist | Out-Null
Copy-Item "$sdk\lib\net462\Microsoft.Web.WebView2.Core.dll","$sdk\lib\net462\Microsoft.Web.WebView2.WinForms.dll","$sdk\runtimes\win-x64\native\WebView2Loader.dll",icon.png,index.html,style.css dist -Force
$env:GOARCH="amd64"
$frpcHash=(Get-FileHash -LiteralPath vendor-bin\frpc.exe -Algorithm SHA256).Hash.ToLowerInvariant()
Push-Location engine
try{go build -trimpath -ldflags "-X main.clientDigest=$frpcHash" -o ..\dist\Guardian.Engine.exe .;if($LASTEXITCODE){throw 'engine build failed'}}finally{Pop-Location}
Copy-Item vendor-bin\frpc.exe,vendor-bin\frp-LICENSE.txt,engine\network.ps1 dist -Force
[IO.File]::WriteAllText((Resolve-Path dist\network.ps1).Path,(Get-Content engine\network.ps1 -Raw -Encoding UTF8),[Text.UTF8Encoding]::new($true))
node_modules\.bin\esbuild.cmd app.js --bundle --minify --outfile=dist/app.js
if($LASTEXITCODE){throw 'JS build failed'}
node -e "let f=require('fs'),p=f.readFileSync('icon.png'),b=Buffer.alloc(22);b[2]=1;b[4]=1;b[10]=1;b[12]=32;b.writeUInt32LE(p.length,14);b[18]=22;f.writeFileSync('dist/icon.ico',Buffer.concat([b,p]))"
& "$env:windir\Microsoft.NET\Framework64\v4.0.30319\csc.exe" /nologo /target:winexe /win32manifest:Guardian.manifest /r:System.Web.Extensions.dll /platform:x64 /win32icon:dist/icon.ico /out:dist/Guardian.exe /r:dist/Microsoft.Web.WebView2.Core.dll /r:dist/Microsoft.Web.WebView2.WinForms.dll Host.cs PortProxy.cs UserWifi.cs
if($LASTEXITCODE){throw 'Host build failed'}

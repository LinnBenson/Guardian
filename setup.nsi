Unicode True
!include "x64.nsh"
!include "MUI2.nsh"
Name "Guardian"
VIProductVersion "1.1.2.0"
VIAddVersionKey "ProductName" "Guardian"
VIAddVersionKey "ProductVersion" "1.1.2"
VIAddVersionKey "FileVersion" "1.1.2"
VIAddVersionKey "FileDescription" "Guardian Installer"
OutFile "Guardian-Setup-x64.exe"
RequestExecutionLevel admin
Icon "dist\icon.ico"
SetCompressor /SOLID lzma
ShowInstDetails show
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_TEXT "Guardian 1.1.2 已安装。请从开始菜单打开 Guardian。"
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_LANGUAGE "SimpChinese"
Section "Guardian"
 ${IfNot} ${RunningX64}
 MessageBox MB_ICONSTOP "需要 64 位 Windows 10 或 11。"
 Abort
 ${EndIf}
 InitPluginsDir
 SetOutPath "$PLUGINSDIR"
 File "install.ps1"
 File "upgrade.ps1"
 File "tasks.ps1"
 File "rescue.ps1"
 File "vendor-bin\WebView2Setup.exe"
 SetOutPath "$PLUGINSDIR\dist"
 File "dist\Guardian.exe"
 File "dist\Guardian.Engine.exe"
 File "dist\frpc.exe"
 File "dist\frp-LICENSE.txt"
 File "dist\icon.png"
 File "dist\icon.ico"
 File "dist\WebView2Loader.dll"
 File "dist\Microsoft.Web.WebView2.WinForms.dll"
 File "dist\Microsoft.Web.WebView2.Core.dll"
 File "dist\app.js"
 File "dist\index.html"
 File "dist\style.css"
 File "dist\network.ps1"
 DetailPrint "安装后台服务、WebView2 和启动项"
 ExecWait '"$WINDIR\Sysnative\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -NonInteractive -WindowStyle Hidden -File "$PLUGINSDIR\install.ps1"' $0
 ${If} $0 != 0
 MessageBox MB_ICONSTOP "安装或升级未完成。请检查服务、配置和 WebView2，退出维护模式并结束远程会话后重试。"
 Abort
 ${EndIf}
SectionEnd

Target amd64-unicode
Unicode true
RequestExecutionLevel user
ManifestDPIAware true
SetCompressor /SOLID lzma
!include "MUI2.nsh"
!include "x64.nsh"
!include "WinVer.nsh"

!define APP "AirBridge 随传"
!define VER "1.2.0"
!define UNKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\AirBridge.Desktop"
Name "${APP}"
OutFile "..\dist\AirBridge-${VER}-Setup-x64.exe"
InstallDir "$LOCALAPPDATA\Programs\AirBridge"
VIProductVersion "${VER}.0"
VIAddVersionKey /LANG=2052 "ProductName" "${APP}"
VIAddVersionKey /LANG=2052 "FileDescription" "${APP} 安装程序"
VIAddVersionKey /LANG=2052 "FileVersion" "${VER}.0"
VIAddVersionKey /LANG=2052 "ProductVersion" "${VER}"
VIAddVersionKey /LANG=2052 "LegalCopyright" "AirBridge"

!define MUI_ICON "AirBridge.ico"
!define MUI_UNICON "AirBridge.ico"
!define MUI_WELCOMEFINISHPAGE_BITMAP "wizard.bmp"
!define MUI_WELCOMEPAGE_TITLE "安装 AirBridge 随传"
!define MUI_WELCOMEPAGE_TEXT "安装后，双击桌面的「AirBridge 随传」即可开始传输。$\r$\n$\r$\n如果旧版仍在运行，请先在旧窗口按 Ctrl+C 退出。已有的传输记录和接收文件会保留。$\r$\n$\r$\n仅安装到当前 Windows 账户。使用时请连接可信的专用网络。"
!define MUI_WELCOMEPAGE_NEXTBUTTON_TEXT "安装"
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_TITLE "AirBridge 随传已安装"
!define MUI_FINISHPAGE_TEXT "以后双击桌面的「AirBridge 随传」即可打开。$\r$\n$\r$\n最小化窗口可保持连接。关闭窗口将停止传输。$\r$\n$\r$\n更换网络时，先退出随传，再从开始菜单打开「AirBridge 选择网卡」。"
!define MUI_FINISHPAGE_RUN "$INSTDIR\AirBridge.exe"
!define MUI_FINISHPAGE_RUN_TEXT "打开 AirBridge 随传"
!insertmacro MUI_PAGE_FINISH
!define MUI_UNCONFIRMPAGE_TEXT_TOP "将移除应用和快捷方式。接收文件、历史、配对记录和个人设置会保留。"
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "SimpChinese"

!macro CheckAppClosed
  FindWindow $0 "AirBridge.LocalDesktop.Window"
  ${If} $0 != 0
    MessageBox MB_ICONEXCLAMATION|MB_OK "请先关闭正在运行的 AirBridge 随传，再重试。" /SD IDOK
    Abort
  ${EndIf}
!macroend

Function .onInit
  SetShellVarContext current
  ${IfNot} ${RunningX64}
  ${OrIfNot} ${AtLeastWin10}
    MessageBox MB_ICONEXCLAMATION|MB_OK "此版本需要 Windows 10 或 11 64 位系统。" /SD IDOK
    Abort
  ${EndIf}
  !insertmacro CheckAppClosed
FunctionEnd

Function un.onInit
  SetShellVarContext current
  !insertmacro CheckAppClosed
FunctionEnd

Section
  SetOutPath "$INSTDIR"
  SetOverwrite on
  File "..\dist\desktop\AirBridge.exe"
  File "..\dist\desktop\ThirdPartyNotices.txt"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  CreateDirectory "$SMPROGRAMS\AirBridge"
  CreateShortCut "$SMPROGRAMS\AirBridge\${APP}.lnk" "$INSTDIR\AirBridge.exe" "" "$INSTDIR\AirBridge.exe" 0 SW_SHOWNORMAL "" "在局域网内互传文件与文字"
  CreateShortCut "$SMPROGRAMS\AirBridge\AirBridge 选择网卡.lnk" "$INSTDIR\AirBridge.exe" "-pick" "$INSTDIR\AirBridge.exe" 0 SW_SHOWNORMAL "" "选择并记住用于连接手机的电脑网卡"
  ClearErrors
  CreateShortCut "$DESKTOP\${APP}.lnk" "$INSTDIR\AirBridge.exe" "" "$INSTDIR\AirBridge.exe" 0 SW_SHOWNORMAL "" "在局域网内互传文件与文字"
  IfErrors 0 +2
    MessageBox MB_OK "桌面快捷方式未能创建，请从开始菜单打开 AirBridge 随传。" /SD IDOK
  WriteRegStr HKCU "${UNKEY}" "DisplayName" "${APP}"
  WriteRegStr HKCU "${UNKEY}" "DisplayVersion" "${VER}"
  WriteRegStr HKCU "${UNKEY}" "Publisher" "AirBridge"
  WriteRegStr HKCU "${UNKEY}" "DisplayIcon" "$INSTDIR\AirBridge.exe,0"
  WriteRegStr HKCU "${UNKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNKEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegDWORD HKCU "${UNKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNKEY}" "NoRepair" 1
SectionEnd

Section "Uninstall"
  ClearErrors
  Delete "$INSTDIR\AirBridge.exe"
  IfErrors 0 +3
    MessageBox MB_OK "随传仍在使用中，请关闭窗口后重试。" /SD IDOK
    Abort
  Delete "$DESKTOP\${APP}.lnk"
  Delete "$SMPROGRAMS\AirBridge\${APP}.lnk"
  Delete "$SMPROGRAMS\AirBridge\AirBridge 选择网卡.lnk"
  RMDir "$SMPROGRAMS\AirBridge"
  DeleteRegKey HKCU "${UNKEY}"
  Delete "$INSTDIR\ThirdPartyNotices.txt"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
SectionEnd

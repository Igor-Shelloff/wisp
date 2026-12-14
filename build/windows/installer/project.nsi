Unicode true
RequestExecutionLevel user
ManifestDPIAware true
!include "MUI2.nsh"
!include "x64.nsh"
!ifndef WISP_VERSION
  !define WISP_VERSION "1.0.0-beta"
!endif
!ifndef ARG_WAILS_AMD64_BINARY
  !define ARG_WAILS_AMD64_BINARY "..\..\bin\Wisp-${WISP_VERSION}.exe"
!endif
!define REGKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\Wisp"
Name "Wisp ${WISP_VERSION}"
OutFile "..\..\bin\Wisp-${WISP_VERSION}-setup.exe"
InstallDir "$LOCALAPPDATA\Programs\Wisp"
SetCompressor /SOLID lzma
VIProductVersion "1.0.0.0"
VIAddVersionKey "ProductName" "Wisp"
VIAddVersionKey "FileDescription" "Wisp Setup"
VIAddVersionKey "LegalCopyright" "Igor Shilov"
VIAddVersionKey "FileVersion" "${WISP_VERSION}"
!define MUI_ICON "..\icon.ico"
!define MUI_UNICON "..\icon.ico"
!define MUI_ABORTWARNING
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "Russian"
!insertmacro MUI_LANGUAGE "English"
LangString WebviewMissing ${LANG_RUSSIAN} "Установите Microsoft Edge WebView2 Runtime и запустите установщик снова."
LangString WebviewMissing ${LANG_ENGLISH} "Please install Microsoft Edge WebView2 Runtime and run Setup again."

Function .onInit
  ${IfNot} ${RunningX64}
    MessageBox MB_ICONSTOP "Wisp requires 64-bit Windows." /SD IDOK
    Abort
  ${EndIf}
  SetRegView 32
  ReadRegStr $0 HKLM "Software\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
  ${If} $0 == ""
    ReadRegStr $0 HKCU "Software\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
  ${EndIf}
  ${If} $0 == ""
  ${OrIf} $0 == "0.0.0.0"
    MessageBox MB_ICONSTOP "$(WebviewMissing)" /SD IDOK
    Abort
  ${EndIf}
FunctionEnd

Section
  SetShellVarContext current
  SetRegView 64
  SetOutPath "$INSTDIR"
  File "/oname=Wisp.exe" "${ARG_WAILS_AMD64_BINARY}"
  File "..\..\..\LICENSE"
  File "..\..\..\THIRD_PARTY_NOTICES.txt"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  CreateShortcut "$SMPROGRAMS\Wisp.lnk" "$INSTDIR\Wisp.exe"
  WriteRegStr HKCU "${REGKEY}" "DisplayName" "Wisp"
  WriteRegStr HKCU "${REGKEY}" "DisplayVersion" "${WISP_VERSION}"
  WriteRegStr HKCU "${REGKEY}" "Publisher" "Igor Shilov"
  WriteRegStr HKCU "${REGKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${REGKEY}" "DisplayIcon" "$INSTDIR\Wisp.exe"
  WriteRegStr HKCU "${REGKEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegDWORD HKCU "${REGKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${REGKEY}" "NoRepair" 1
SectionEnd

Section "Uninstall"
  SetShellVarContext current
  SetRegView 64
  Delete "$SMPROGRAMS\Wisp.lnk"
  Delete "$INSTDIR\Wisp.exe"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\THIRD_PARTY_NOTICES.txt"
  Delete "$INSTDIR\Uninstall.exe"
  DeleteRegKey HKCU "${REGKEY}"
  RMDir "$INSTDIR"
SectionEnd

; The setup wizard. build.sh passes VERSION and EXE. Installs for the current
; Windows user only, so it never asks for administrator rights.
Unicode true
!ifndef APP
  !define APP "Headroom" ; the test build uses another name for everything
!endif
!ifndef OUT
  !define OUT "..\Headroom-Setup.exe"
!endif
!define UNKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP}"
!define WV2 "Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"

!include MUI2.nsh
!include LogicLib.nsh
!include WinVer.nsh
!include x64.nsh
!include FileFunc.nsh

Name "${APP}"
OutFile "${OUT}"
InstallDir "$LOCALAPPDATA\Programs\${APP}"
InstallDirRegKey HKCU "${UNKEY}" "InstallLocation"
RequestExecutionLevel user
SetCompressor /SOLID lzma
ManifestDPIAware true
BrandingText "${APP} ${VERSION}"
VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "${APP}"
VIAddVersionKey "FileDescription" "${APP} setup"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "LegalCopyright" ""

!define MUI_ICON "headroom.ico"
!define MUI_UNICON "headroom.ico"
!define MUI_WELCOMEFINISHPAGE_BITMAP "side.bmp"
!define MUI_COMPONENTSPAGE_SMALLDESC
!define MUI_ABORTWARNING

!define MUI_WELCOMEPAGE_TITLE "Install ${APP} ${VERSION}"
!define MUI_WELCOMEPAGE_TEXT "Headroom shows what fills your disk and frees the parts that are safe to free, in Windows and in Linux (WSL).$\r$\n$\r$\nIt installs only for you and doesn't need administrator rights. Nothing is scanned or deleted during setup.$\r$\n$\r$\nChoose Next to continue."
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_TITLE "${APP} is installed"
!define MUI_FINISHPAGE_TEXT "To remove it later, open Installed apps in Windows Settings."
!define MUI_FINISHPAGE_RUN "$INSTDIR\Headroom.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Open ${APP} now"
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_COMPONENTS
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

; A running program can't be replaced or removed. Opening it for writing fails
; exactly then, and leaves it unchanged.
!macro CLOSED un
; The tray icon is asked to leave first. It has nothing to save.
Function ${un}CloseTray
  FindWindow $0 "HeadroomWatch"
  ${If} $0 <> 0
    SendMessage $0 0x10 0 0 /TIMEOUT=3000
    Sleep 1500
  ${EndIf}
FunctionEnd
Function ${un}WaitUntilClosed
  again:
  ${IfNot} ${FileExists} "$INSTDIR\Headroom.exe"
    Return
  ${EndIf}
  ClearErrors
  FileOpen $0 "$INSTDIR\Headroom.exe" a
  ${IfNot} ${Errors}
    FileClose $0
    Return
  ${EndIf}
  MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "${APP} is open. Close it, then choose Retry." /SD IDCANCEL IDRETRY again
  SetErrorLevel 2
  Abort "${APP} is still open, so nothing was changed."
FunctionEnd
!macroend
!insertmacro CLOSED ""
!insertmacro CLOSED "un."

Function .onInit
  ${IfNot} ${AtLeastWin10}
  ${OrIfNot} ${RunningX64}
    MessageBox MB_ICONSTOP "${APP} needs 64-bit Windows 10 or 11." /SD IDOK
    SetErrorLevel 3
    Abort
  ${EndIf}
FunctionEnd

Section "${APP}" SecApp
  SectionIn RO
  Call CloseTray
  Call WaitUntilClosed
  SetOutPath "$INSTDIR"
  SetOverwrite on
  File "/oname=Headroom.exe" "${EXE}"
  File "/oname=Inter-LICENSE.txt" "..\ui\Inter-LICENSE.txt"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  WriteRegStr HKCU "${UNKEY}" "DisplayName" "${APP}"
  WriteRegStr HKCU "${UNKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNKEY}" "DisplayIcon" "$INSTDIR\Headroom.exe"
  WriteRegStr HKCU "${UNKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNKEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "${UNKEY}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNKEY}" "NoRepair" 1
  SectionGetSize ${SecApp} $0
  WriteRegDWORD HKCU "${UNKEY}" "EstimatedSize" $0

  ReadRegStr $0 HKLM "SOFTWARE\WOW6432Node\${WV2}" "pv"
  ${If} $0 == ""
  ${OrIf} $0 == "0.0.0.0"
    ReadRegStr $0 HKCU "Software\${WV2}" "pv"
  ${EndIf}
  ${If} $0 == ""
  ${OrIf} $0 == "0.0.0.0"
    MessageBox MB_YESNO|MB_ICONINFORMATION "${APP} also needs the free WebView2 Runtime from Microsoft, which this PC doesn't have. Open Microsoft's download now?" /SD IDNO IDNO +2
    ExecShell "open" "https://go.microsoft.com/fwlink/p/?LinkId=2124703"
  ${EndIf}
SectionEnd

Section "Start menu shortcut" SecStart
  CreateShortCut "$SMPROGRAMS\${APP}.lnk" "$INSTDIR\Headroom.exe"
SectionEnd

Section /o "Desktop shortcut" SecDesk
  CreateShortCut "$DESKTOP\${APP}.lnk" "$INSTDIR\Headroom.exe"
SectionEnd

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${SecApp} "The program itself."
  !insertmacro MUI_DESCRIPTION_TEXT ${SecStart} "Find ${APP} in the Start menu and in search."
  !insertmacro MUI_DESCRIPTION_TEXT ${SecDesk} "Open ${APP} from the desktop."
!insertmacro MUI_FUNCTION_DESCRIPTION_END

; Removes only the files setup put there, never the folder's other contents.
Section "un.${APP}" UnApp
  SectionIn RO
  Call un.CloseTray
  Call un.WaitUntilClosed
  Delete "$INSTDIR\Headroom.exe"
  Delete "$INSTDIR\Inter-LICENSE.txt"
  Delete "$INSTDIR\Uninstall.exe"
  SetOutPath "$TEMP"
  RMDir "$INSTDIR"
  Delete "$SMPROGRAMS\${APP}.lnk"
  Delete "$DESKTOP\${APP}.lnk"
  DeleteRegKey HKCU "${UNKEY}"
SectionEnd

Section /o "un.Saved scans, history and AI key" UnData
  RMDir /r "$LOCALAPPDATA\${APP}"
  System::Call 'advapi32::CredDeleteW(w "${APP}/Claude API key", i 1, i 0) i'
  ${If} ${FileExists} "$LOCALAPPDATA\${APP}\*.*"
    MessageBox MB_ICONINFORMATION "Some saved data is in use and stayed in $LOCALAPPDATA\${APP}. Close ${APP}, then delete that folder." /SD IDOK
  ${EndIf}
SectionEnd

Function un.onInit
  ; Uninstall.exe /S keeps saved data. Adding /PURGE removes it too.
  ${GetParameters} $0
  ClearErrors
  ${GetOptions} $0 "/PURGE" $1
  ${IfNot} ${Errors}
    !insertmacro SelectSection ${UnData}
  ${EndIf}
FunctionEnd

!insertmacro MUI_UNFUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${UnApp} "The program and its shortcuts."
  !insertmacro MUI_DESCRIPTION_TEXT ${UnData} "Also forget past scans, the cleanup history and your saved Claude key."
!insertmacro MUI_UNFUNCTION_DESCRIPTION_END

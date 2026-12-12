Unicode true

####
## Ghostman setup wizard (CLAUDE.md "Windows installer"; README "Install on Windows").
##
## Built by `task build-installer VERSION=x.y.z` (= `wails build -nsis`) and by the release workflow.
## Wails RE-RENDERS wails_tools.nsh from its own embedded template on EVERY `-nsis` build (that
## file is generated and not tracked — never edit it) and writes tmp\MicrosoftEdgeWebview2Setup.exe;
## THIS file is ours (Wails only writes it when it is missing). Everything Ghostman-specific is
## therefore a !define here, BEFORE the include — wails_tools.nsh only defines what is still
## undefined — plus our own pages, functions and sections below. Wails' macros we use as they are:
## checkArchitecture, files, webview2runtime (the WebView2 bootstrapper when the runtime is
## missing), writeUninstaller / deleteUninstaller (the HKCU "Apps & features" entry) and
## setShellContext.
##
## Per-user, NEVER elevated: %LOCALAPPDATA%\Programs\Ghostman, every registry write under HKCU.
## The in-app updater replaces Ghostman.exe in place, so the install dir must be writable by the
## user without a UAC prompt (Program Files is not).
####

!define INFO_PROJECTNAME   "ghostman"
!define INFO_COMPANYNAME   "Ghostman"
!define INFO_PRODUCTNAME   "Ghostman"
!define INFO_COPYRIGHT     "Copyright (c) Ghostman"
!define PRODUCT_EXECUTABLE "Ghostman.exe"
# The "Apps & features" key: HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\Ghostman.
# The app reads it too (install_windows.go: installed vs portable, DisplayVersion) — keep in step.
!define UNINST_KEY_NAME    "Ghostman"
# The app's local data (app.go databasePath: os.UserConfigDir()\Ghostman = %APPDATA%\Ghostman).
!define GM_DATA_DIR        "$APPDATA\Ghostman"

# Per-user scope. `wails build -nsis -installscope user` passes the same two values with -D,
# hence !ifndef; anything else is refused rather than silently building an admin installer.
!ifndef REQUEST_EXECUTION_LEVEL
  !define REQUEST_EXECUTION_LEVEL "user"
!endif
!ifndef WAILS_INSTALL_SCOPE
  !define WAILS_INSTALL_SCOPE "user"
!endif
!if "${REQUEST_EXECUTION_LEVEL}" != "user"
  !error "Ghostman installs per user: REQUEST_EXECUTION_LEVEL must be user (see the header)"
!endif
!if "${WAILS_INSTALL_SCOPE}" != "user"
  !error "Ghostman installs per user: WAILS_INSTALL_SCOPE must be user (see the header)"
!endif

# The version: ONE source — the binary being packaged reports it (`ghostman.exe --version`, linked
# in with -X main.appVersion by `task build-installer VERSION=…` / the release workflow). A dev
# build ("dev") has no installer.
!ifndef ARG_WAILS_AMD64_BINARY
  !error "No binary: build with `task build-installer VERSION=x.y.z` (wails build -nsis), or makensis -DARG_WAILS_AMD64_BINARY=<path to ghostman.exe> after one"
!endif
!ifndef INFO_PRODUCTVERSION
  !tempfile GM_VERSION_FILE
  !system '"${ARG_WAILS_AMD64_BINARY}" --version > "${GM_VERSION_FILE}"' = 0
  !searchparse /noerrors /file "${GM_VERSION_FILE}" "" GM_V_MAJOR "." GM_V_MINOR "." GM_V_PATCH
  !delfile "${GM_VERSION_FILE}"
  !ifndef GM_V_PATCH
    !error "The binary is not a versioned build (it reports no x.y.z version): use task build-installer VERSION=x.y.z"
  !endif
  !define INFO_PRODUCTVERSION "${GM_V_MAJOR}.${GM_V_MINOR}.${GM_V_PATCH}"
!endif

!include "wails_tools.nsh"
!include "LogicLib.nsh"
!include "FileFunc.nsh"
!include "MUI2.nsh"

# Four parts, numbers only (a non-numeric version fails here, at build time).
VIProductVersion "${INFO_PRODUCTVERSION}.0"
VIFileVersion    "${INFO_PRODUCTVERSION}.0"
VIAddVersionKey "CompanyName"     "${INFO_COMPANYNAME}"
VIAddVersionKey "FileDescription" "${INFO_PRODUCTNAME} Setup"
VIAddVersionKey "ProductVersion"  "${INFO_PRODUCTVERSION}"
VIAddVersionKey "FileVersion"     "${INFO_PRODUCTVERSION}"
VIAddVersionKey "LegalCopyright"  "${INFO_COPYRIGHT}"
VIAddVersionKey "ProductName"     "${INFO_PRODUCTNAME}"

# HiDPI. https://nsis.sourceforge.io/Reference/ManifestDPIAware
ManifestDPIAware true

Name "${INFO_PRODUCTNAME}"
BrandingText "${INFO_PRODUCTNAME} ${INFO_PRODUCTVERSION}"
OutFile "..\..\bin\Ghostman-Setup-${INFO_PRODUCTVERSION}.exe"
InstallDir "$LOCALAPPDATA\Programs\${INFO_PRODUCTNAME}"
# Installing again (an upgrade) goes into the existing install's folder: same files, same
# shortcuts, the same "Apps & features" entry. /D=<dir> on the command line still wins.
InstallDirRegKey HKCU "${UNINST_KEY}" "InstallLocation"
ShowInstDetails show
ShowUninstDetails show

## Pages: welcome · install dir · progress · finish ("Launch Ghostman" + "Create a desktop
## shortcut", both checked). No licence or component page.
!define MUI_ICON   "..\icon.ico"
!define MUI_UNICON "..\icon.ico"
!define MUI_ABORTWARNING

!insertmacro MUI_PAGE_WELCOME
!define MUI_PAGE_CUSTOMFUNCTION_LEAVE gm.directoryLeave
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_RUN "$INSTDIR\${PRODUCT_EXECUTABLE}"
!define MUI_FINISHPAGE_RUN_TEXT "Launch Ghostman"
# The finish page's second checkbox (MUI calls it "show readme") is the desktop shortcut.
!define MUI_FINISHPAGE_SHOWREADME ""
!define MUI_FINISHPAGE_SHOWREADME_TEXT "Create a desktop shortcut"
!define MUI_FINISHPAGE_SHOWREADME_FUNCTION gm.createDesktopShortcut
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "English"

## Authenticode signing goes here once there is a certificate (CLAUDE.md backlog), e.g.:
#!finalize 'signtool sign /fd sha256 /tr http://timestamp.digicert.com /td sha256 /f cert.pfx "%1"'
#!uninstfinalize 'signtool sign /fd sha256 /tr http://timestamp.digicert.com /td sha256 /f cert.pfx "%1"'

## A running Ghostman: Windows keeps a running program's file open, so it cannot be opened for
## writing. That is checked for the exe in $INSTDIR (and the previous version the updater keeps
## next to it, which is the running file after an in-app update until the restart) — never by
## process name: a portable ghostman.exe elsewhere is not in the way and is never touched.
## Retry checks again, Cancel aborts. Nothing is ever killed. /S: Cancel (exit code 2).
!macro GM_ENSURE_NOT_RUNNING_FN PREFIX
Function ${PREFIX}gm.ensureNotRunning
  check:
    StrCpy $R8 ""
    ${If} ${FileExists} "$INSTDIR\${PRODUCT_EXECUTABLE}"
      ClearErrors
      FileOpen $R9 "$INSTDIR\${PRODUCT_EXECUTABLE}" a
      ${If} ${Errors}
        StrCpy $R8 "running"
      ${Else}
        FileClose $R9
      ${EndIf}
    ${EndIf}
    ${If} ${FileExists} "$INSTDIR\${PRODUCT_EXECUTABLE}.old"
      ClearErrors
      FileOpen $R9 "$INSTDIR\${PRODUCT_EXECUTABLE}.old" a
      ${If} ${Errors}
        StrCpy $R8 "running"
      ${Else}
        FileClose $R9
      ${EndIf}
    ${EndIf}
    ${If} $R8 != ""
      MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "Ghostman is running.$\r$\n$\r$\nClose Ghostman, then click Retry." /SD IDCANCEL IDRETRY check
      Abort
    ${EndIf}
FunctionEnd
!macroend
!insertmacro GM_ENSURE_NOT_RUNNING_FN ""
!insertmacro GM_ENSURE_NOT_RUNNING_FN "un."

Function .onInit
  !insertmacro wails.checkArchitecture
FunctionEnd

# Leaving the directory page: the folder is known now. Cancel keeps the wizard on this page.
Function gm.directoryLeave
  Call gm.ensureNotRunning
FunctionEnd

Function gm.createDesktopShortcut
  CreateShortcut "$DESKTOP\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"
FunctionEnd

Section
  !insertmacro wails.setShellContext

  # Again here: silent installs have no directory page, and the app may have been started since.
  Call gm.ensureNotRunning

  !insertmacro wails.webview2runtime

  SetOutPath $INSTDIR
  !insertmacro wails.files

  CreateShortcut "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"
  # Silent installs have no finish page: the desktop shortcut is on by default there too.
  ${If} ${Silent}
    Call gm.createDesktopShortcut
  ${EndIf}

  # uninstall.exe + the HKCU entry: Publisher, DisplayName, DisplayVersion, DisplayIcon,
  # UninstallString, QuietUninstallString, EstimatedSize.
  !insertmacro wails.writeUninstaller
  WriteRegStr   HKCU "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoRepair" 1
SectionEnd

Function un.onInit
  Call un.gm.ensureNotRunning
FunctionEnd

Section "uninstall"
  !insertmacro wails.setShellContext

  Call un.gm.ensureNotRunning

  # Our files only — never RMDir /r $INSTDIR: someone may have installed into a folder that holds
  # other things. The program, the previous version the updater keeps (.old), an update left
  # half-way (selfupdate's .new) and the updater's write probe.
  Delete "$INSTDIR\${PRODUCT_EXECUTABLE}"
  Delete "$INSTDIR\${PRODUCT_EXECUTABLE}.old"
  Delete "$INSTDIR\.${PRODUCT_EXECUTABLE}.new"
  Delete "$INSTDIR\.ghostman-write-test-*"

  Delete "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk"
  Delete "$DESKTOP\${INFO_PRODUCTNAME}.lnk"

  # WebView2's cache for this exe (Wails' default user data folder: %APPDATA%\<exe name>) — a
  # cache, not the app's data.
  RMDir /r "$APPDATA\${PRODUCT_EXECUTABLE}"

  # uninstall.exe and the HKCU entry.
  !insertmacro wails.deleteUninstaller
  RMDir $INSTDIR

  # The app's local data: only on request, default No. /S keeps it unless /DELETEDATA is given.
  ${If} ${FileExists} "${GM_DATA_DIR}\*.*"
    ${If} ${Silent}
      ${un.GetParameters} $R0
      ClearErrors
      ${un.GetOptions} $R0 "/DELETEDATA" $R1
      ${IfNot} ${Errors}
        RMDir /r "${GM_DATA_DIR}"
      ${EndIf}
    ${Else}
      MessageBox MB_YESNO|MB_ICONQUESTION|MB_DEFBUTTON2 "Also delete local data (history, secret values, session)?$\r$\n$\r$\n${GM_DATA_DIR}$\r$\n$\r$\nKeep it to have everything back, still signed in, if you install Ghostman again." IDNO keep
        RMDir /r "${GM_DATA_DIR}"
      keep:
    ${EndIf}
  ${EndIf}
SectionEnd

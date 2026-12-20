; SenBoost minimal self-extracting installer (SFX).
;
; No pages, no prompts: unpack to %TEMP%\SenBoost and hand control to the
; application's setup mode. The GUI manifest stays asInvoker (see
; build/windows/wails.exe.manifest); elevation, if it is ever needed, is the
; application's decision, not the SFX's.
;
; Build (from build/windows/nsis):
;   makensis /DSFX_STAGE=..\..\..\stage\windows sfx.nsi
;
; SFX_STAGE must contain:
;   senboost.exe
;   senboost-helper.exe
;   (optional) senboost.desktop, senboost.png, VERSION, senboost.sha256
;
; The default points at the staging directory used by the packaging stage, not
; at bin/: bin/ also contains server and dev binaries that must not ship.

Unicode true

Icon "..\icon.ico"
WindowIcon on

!include "LogicLib.nsh"

!ifndef SFX_STAGE
  !define SFX_STAGE "..\..\..\stage\windows"
!endif

!ifndef APP_EXE
  !define APP_EXE "senboost.exe"
!endif

!ifndef SFX_NAME
  !define SFX_NAME "SenBoost-Setup"
!endif

Name "SenBoost"
OutFile "${SFX_NAME}.exe"
RequestExecutionLevel user
InstallDir "$TEMP\SenBoost"
SilentInstall silent
AutoCloseWindow true
ShowInstDetails nevershow
SetCompressor /SOLID lzma

Section "Install"
  ; Fresh extraction every run: a stale binary from an earlier attempt would
  ; otherwise be picked up when the payload changes.
  RMDir /r "$TEMP\SenBoost"
  SetOutPath "$TEMP\SenBoost"
  File /r "${SFX_STAGE}\*.*"

  ; --setup is the install mode of the same binary; the app owns elevation and
  ; progress reporting. ExecWait keeps the SFX alive while the GUI runs, so the
  ; extracted files are not deleted underneath it.
  DetailPrint "Starting SenBoost setup"
  ExecWait '"$TEMP\SenBoost\${APP_EXE}" --setup' $0
  DetailPrint "SenBoost setup exited with code $0"

  ; Keep the extraction directory on failure for diagnostics; remove it only
  ; after a clean exit. Exit code 42 means the running app took over this
  ; launch for maintenance (Update / Reinstall) and still needs these new
  ; files; the app deletes the folder after a successful install. (If setup
  ; elevates, it copies what it needs before returning, so this is safe
  ; either way.)
  ${If} $0 == 0
    RMDir /r "$TEMP\SenBoost"
  ${EndIf}

  Quit
SectionEnd

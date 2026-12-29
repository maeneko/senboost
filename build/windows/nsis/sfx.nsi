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
;   (optional) senboost.desktop, senboost.png, senboost.sha256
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

; Bootstrap log helpers. $1 is the primary log handle ("$EXEDIR\installer.log"
; on a first install, "%ProgramData%\SenBoost\installer.log" for existing
; installations, "" when it could not be opened), $5 the temp diagnostic mirror
; handle ($TEMP\SenBoost-installer.log, "" when unavailable) and $2 the log
; path reported in the failure message (primary log preferred, else the temp
; diagnostic log). Every line is appended to both open handles. Lines are
; plain "[sfx] ..." text (timestamped lines come from the app and helper;
; NSIS has no built-in clock).
!macro SFX_LOG line
  ${If} $1 != ""
    FileWrite $1 "[sfx] ${line}$\r$\n"
  ${EndIf}
  ${If} $5 != ""
    FileWrite $5 "[sfx] ${line}$\r$\n"
  ${EndIf}
!macroend

!macro SFX_CLOSE_LOG
  ${If} $1 != ""
    FileClose $1
    StrCpy $1 ""
  ${EndIf}
  ${If} $5 != ""
    FileClose $5
    StrCpy $5 ""
  ${EndIf}
!macroend

; File size in bytes into ${out} (-1 when the file cannot be opened). Uses the
; scratch register $9; writes nothing to disk.
!macro SFX_FILE_SIZE path out
  StrCpy ${out} -1
  FileOpen $9 "${path}" r
  ${If} $9 != ""
    FileSeek $9 0 END ${out}
    FileClose $9
  ${EndIf}
!macroend

; Failure box: never leave the user with a silent no-op. Names the log path
; ($2) when one was opened.
!macro SFX_FAIL_BOX
  ${If} $2 != ""
    MessageBox MB_ICONSTOP "Не удалось запустить установщик SenBoost.$\r$\nПодробности: $2"
  ${Else}
    MessageBox MB_ICONSTOP "Не удалось запустить установщик SenBoost."
  ${EndIf}
!macroend

Section "Install"
  ; Installer log policy: a first install (no %ProgramData%\SenBoost\install.json
  ; yet) keeps installer.log next to SenBoost-Setup.exe ($EXEDIR, e.g. Downloads)
  ; and never writes into the fresh ProgramData target; later installs, updates
  ; and reinstalls log into the target (%ProgramData%\SenBoost\installer.log).
  ; Every mode also mirrors to the temp diagnostic log below. NSIS has no
  ; built-in $PROGRAMDATA variable, so read the standard environment variable.
  StrCpy $1 ""
  StrCpy $2 ""
  StrCpy $5 ""
  StrCpy $6 0
  ReadEnvStr $3 "PROGRAMDATA"
  ${If} $3 == ""
    StrCpy $3 "C:\ProgramData"
  ${EndIf}

  ; Temp diagnostic mirror in the temp root (never inside $TEMP\SenBoost, which
  ; is removed on a clean exit), so diagnostics survive an unwritable primary
  ; log or an install that fails before a target exists. Go and the helper
  ; mirror to the same file via appdir.InstallerDiagLogPath().
  FileOpen $5 "$TEMP\SenBoost-installer.log" a

  ; $6 = 1 for an existing installation (update/reinstall), 0 for a first
  ; install. $1 is the primary log handle: target log or installer-dir log.
  ${If} ${FileExists} "$3\SenBoost\install.json"
    StrCpy $6 1
    CreateDirectory "$3\SenBoost"
    FileOpen $1 "$3\SenBoost\installer.log" a
  ${Else}
    FileOpen $1 "$EXEDIR\installer.log" a
  ${EndIf}

  ; The failure message points at the primary log when it is open, otherwise at
  ; the temp diagnostic mirror.
  ${If} $1 != ""
    ${If} $6 == 1
      StrCpy $2 "$3\SenBoost\installer.log"
    ${Else}
      StrCpy $2 "$EXEDIR\installer.log"
    ${EndIf}
  ${Else}
    ${If} $5 != ""
      StrCpy $2 "$TEMP\SenBoost-installer.log"
    ${EndIf}
  ${EndIf}

  ; Logged before extraction, so even a failed unpack leaves a trace.
  ${If} $2 != ""
    !insertmacro SFX_LOG "start SenBoost SFX"
    !insertmacro SFX_LOG "programdata dir: $3"
    !insertmacro SFX_LOG "installer dir: $EXEDIR"
    !insertmacro SFX_LOG "install.json check: $3\SenBoost\install.json exists=$6"
    ${If} $6 == 1
      !insertmacro SFX_LOG "mode: existing installation (update/reinstall, target log)"
    ${Else}
      !insertmacro SFX_LOG "mode: first install (log next to setup file)"
    ${EndIf}
    !insertmacro SFX_LOG "extract target: $TEMP\SenBoost"
    !insertmacro SFX_LOG "temp diagnostic log: $TEMP\SenBoost-installer.log"
    !insertmacro SFX_LOG "primary log: $2"
    ${If} $1 != ""
      ${If} $6 == 1
        !insertmacro SFX_LOG "target log: writable ($3\SenBoost\installer.log)"
      ${Else}
        !insertmacro SFX_LOG "installer dir writable: yes ($EXEDIR)"
      ${EndIf}
    ${Else}
      ${If} $6 == 1
        !insertmacro SFX_LOG "target log: not writable ($3\SenBoost\installer.log); using temp diagnostic log"
      ${Else}
        !insertmacro SFX_LOG "installer dir writable: no ($EXEDIR); using temp diagnostic log"
      ${EndIf}
    ${EndIf}
  ${EndIf}

  ; Fresh extraction every run: a stale binary from an earlier attempt would
  ; otherwise be picked up when the payload changes.
  RMDir /r "$TEMP\SenBoost"
  SetOutPath "$TEMP\SenBoost"
  File /r "${SFX_STAGE}\*.*"

  ${If} ${FileExists} "$TEMP\SenBoost\${APP_EXE}"
    !insertmacro SFX_FILE_SIZE "$TEMP\SenBoost\${APP_EXE}" $8
    !insertmacro SFX_LOG "${APP_EXE}: found size=$8 bytes"
  ${Else}
    !insertmacro SFX_LOG "${APP_EXE}: MISSING"
  ${EndIf}
  ${If} ${FileExists} "$TEMP\SenBoost\senboost-helper.exe"
    !insertmacro SFX_FILE_SIZE "$TEMP\SenBoost\senboost-helper.exe" $8
    !insertmacro SFX_LOG "senboost-helper.exe: found size=$8 bytes"
  ${Else}
    !insertmacro SFX_LOG "senboost-helper.exe: MISSING"
  ${EndIf}

  ; --setup is the install mode of the same binary; the app owns elevation and
  ; progress reporting. --installer-dir passes the folder holding the setup
  ; file: a first install writes installer.log there (app and elevated helper
  ; follow the same policy), and later installs ignore it for logging.
  ; ExecWait keeps the SFX alive while the GUI runs, so the extracted files are
  ; not deleted underneath it.
  StrCpy $0 0
  StrCpy $4 0
  ${If} ${FileExists} "$TEMP\SenBoost\${APP_EXE}"
    !insertmacro SFX_LOG "launching: $TEMP\SenBoost\${APP_EXE} --setup --installer-dir $EXEDIR"
    DetailPrint "Starting SenBoost setup"
    ClearErrors
    ExecWait '"$TEMP\SenBoost\${APP_EXE}" --setup --installer-dir "$EXEDIR"' $0
    IfErrors 0 +2
      StrCpy $4 1
  ${Else}
    StrCpy $4 1
  ${EndIf}

  ; Never leave the user with a silent no-op: a failed launch or a non-zero,
  ; non-42 setup exit is reported in a message box pointing at the log.
  ${If} $4 != 0
    StrCpy $0 -1
    !insertmacro SFX_LOG "launch failed: ${APP_EXE} missing or could not be started"
    !insertmacro SFX_LOG "result: error: setup could not be started"
    !insertmacro SFX_CLOSE_LOG
    !insertmacro SFX_FAIL_BOX
  ${Else}
    !insertmacro SFX_LOG "setup exited with code $0"
    ; Keep the extraction directory on failure for diagnostics; remove it only
    ; after a clean exit. Exit code 42 means the running app took over this
    ; launch for maintenance (Update / Reinstall) and still needs these new
    ; files; the app deletes the folder after a successful install. (If setup
    ; elevates, it copies what it needs before returning, so this is safe
    ; either way.)
    ${If} $0 == 0
      !insertmacro SFX_LOG "removing extraction dir $TEMP\SenBoost"
      ; Both logs live outside the extraction dir (primary log and
      ; $TEMP\SenBoost-installer.log), so it can be removed with the handles
      ; still open and the outcome logged afterwards.
      RMDir /r "$TEMP\SenBoost"
      ${If} ${FileExists} "$TEMP\SenBoost\*.*"
        !insertmacro SFX_LOG "extraction dir still present after RMDir (files in use?): $TEMP\SenBoost"
      ${Else}
        !insertmacro SFX_LOG "extraction dir removed: $TEMP\SenBoost"
      ${EndIf}
      !insertmacro SFX_LOG "result: ok"
      !insertmacro SFX_CLOSE_LOG
    ${ElseIf} $0 == 42
      !insertmacro SFX_LOG "maintenance handoff (exit 42); keeping extraction dir $TEMP\SenBoost"
      !insertmacro SFX_LOG "result: ok"
      !insertmacro SFX_CLOSE_LOG
    ${Else}
      !insertmacro SFX_LOG "setup failed with exit code $0; keeping extraction dir $TEMP\SenBoost"
      !insertmacro SFX_LOG "result: error: setup exited with code $0"
      !insertmacro SFX_CLOSE_LOG
      !insertmacro SFX_FAIL_BOX
    ${EndIf}
  ${EndIf}

  !insertmacro SFX_CLOSE_LOG
  Quit
SectionEnd

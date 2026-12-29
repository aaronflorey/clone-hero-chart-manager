; Versions up to 1.7 were installed by another installer, by default into the
; folder this one uses, and their uninstaller would later delete that folder.
; Remove such an install before copying any files. It keeps the user's data in
; %APPDATA%\chm. The new install takes its folder and desktop shortcut over.

; The registry key of that install: UUID v5 of com.zipeek.chm in the namespace
; 50e065bc-3134-11e6-9bab-38c9862bdaf3.
!define PREVIOUS_KEY "c0f12327-edfe-5372-a18c-f0f9bf0ef2a7"
!define PREVIOUS_UNINSTALLER "Uninstall Clone Hero Chart Manager.exe"
; windows.installDirName and the shortcut name, both from the name in mygo.config.ts.
!define APP_NAME "Clone Hero Chart Manager"

Var HadDesktopShortcut

; Makes the previous install's folder the default, before the directory page.
; /D= and the folder of an install by this installer win.
!macro customInit
  ; NSIS cuts /D= off $CMDLINE.
  System::Call 'kernel32::GetCommandLine() t .r0'
  ClearErrors
  ${GetOptions} $0 "/D=" $1
  IfErrors 0 keep
  ReadRegStr $0 HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\com.zipeek.chm" "InstallLocation"
  StrCmp $0 "" 0 keep
  ReadRegStr $0 HKCU "Software\${PREVIOUS_KEY}" "InstallLocation"
  StrCmp $0 "" keep
  IfFileExists "$0\${PREVIOUS_UNINSTALLER}" 0 keep
  StrCpy $INSTDIR $0
  ; The uninstaller deletes its whole folder, so it must be the app's own.
  ${GetFileName} $0 $1
  StrCmp $1 "${APP_NAME}" keep
  StrCpy $INSTDIR "$0\${APP_NAME}"
  keep:
!macroend

; A section of the include runs before the one that installs.
Section "-RemovePreviousInstall"
  ReadRegStr $0 HKCU "Software\${PREVIOUS_KEY}" "InstallLocation"
  StrCmp $0 "" done
  IfFileExists "$0\${PREVIOUS_UNINSTALLER}" 0 done
  ; The previous uninstaller deletes it.
  IfFileExists "$DESKTOP\${APP_NAME}.lnk" 0 +2
  StrCpy $HadDesktopShortcut 1
  Push $0
  Call CloseApp
  ; A copy outside the folder, so that the uninstaller can remove all of it
  ; and, with _?=, ExecWait waits for it.
  InitPluginsDir
  CopyFiles /SILENT "$0\${PREVIOUS_UNINSTALLER}" "$PLUGINSDIR\previous-uninstall.exe"
  ClearErrors
  ExecWait '"$PLUGINSDIR\previous-uninstall.exe" /S /KEEP_APP_DATA /currentuser --updated _?=$0' $1
  IfErrors failed
  StrCmp $1 0 done
  failed:
    MessageBox MB_OK|MB_ICONSTOP "The previous version could not be removed. Uninstall it, then run this installer again." /SD IDOK
    SetErrorLevel 2
    Quit
  done:
SectionEnd

!macro customInstall
  StrCmp $HadDesktopShortcut 1 0 +2
  Call CreateDesktopShortcut ; mygo's, as on its finish page
  ; The previous updater's cache. This installer may be running from it: what
  ; is in use stays, without failing the install.
  RMDir /r "$LOCALAPPDATA\chm-updater"
!macroend

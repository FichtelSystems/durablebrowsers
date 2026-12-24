; What is ours in Tauri's installer. The work before and after its files is done by the program itself
; (src/setup), which can be tested; here it is only called, and its words are shown.

!define DB_STEP "$PLUGINSDIR\durablebrowsers-step.exe"
!define MUI_CUSTOMFUNCTION_GUIINIT DbNoQuestions

; What is defined here may use the variables of Tauri's script, which are declared after this file is read.
!macro NSIS_HOOK_PREFINISHPAGE
  Var DbFlags
  Var DbCode
  Var DbSaid

  ; There is nothing to choose: a double click shows the progress, then the window opens.
  Function DbNoQuestions
    StrCpy $PassiveMode 1
    StrCpy $UpdateMode 1
  FunctionEnd

  ; Also when a file could not be written: then the old programs come back.
  Function .onInstFailed
    SetOutPath $TEMP
    ${If} ${FileExists} "${DB_STEP}"
      nsExec::ExecToStack '"${DB_STEP}" --setup undo --dir "$INSTDIR" --version ${VERSION}'
      Pop $DbCode
      Pop $DbSaid
      ${If} $DbCode != 0
        !insertmacro DB_SAY
      ${EndIf}
    ${EndIf}
    RMDir "$INSTDIR"
  FunctionEnd

  !define MUI_UNCONFIRMPAGE_TEXT_TOP "durablebrowsers and its browsers are stopped and removed. Their logins and their history stay in $PROFILE\.${PRODUCTNAME}, unless you choose otherwise."
!macroend

!macro DB_SAY
  DetailPrint "$DbSaid"
  ${If} ${Silent}
    !insertmacro WriteErrorToConsole "$DbSaid$\r$\n"
  ${Else}
    MessageBox MB_OK|MB_ICONEXCLAMATION "$DbSaid"
  ${EndIf}
!macroend

; Runs a step, and stops the installer when it fails: the step has put everything back by then.
!macro DB_RUN _STEP
  nsExec::ExecToStack '"${DB_STEP}" --setup ${_STEP} --dir "$INSTDIR" --version ${VERSION}$DbFlags'
  Pop $DbCode
  Pop $DbSaid
  ${If} $DbCode != 0
    !insertmacro DB_SAY
    SetErrorLevel 1
    Abort "$DbSaid"
  ${EndIf}
!macroend

!macro NSIS_HOOK_PREINSTALL
  ; Claude Code's configuration names this folder. Tauri has made its own choice a line before.
  StrCpy $0 $INSTDIR
  StrCpy $INSTDIR "$LOCALAPPDATA\Programs\${PRODUCTNAME}"
  SetOutPath $INSTDIR
  ${If} $0 != $INSTDIR
    RMDir "$0"
  ${EndIf}

  StrCpy $DbFlags ""
  ClearErrors
  ${GetOptions} $InstallerArgs "/UPDATE" $1
  ${IfNot} ${Errors}
    StrCpy $DbFlags "$DbFlags --update"
  ${EndIf}
  ClearErrors
  ${GetOptions} $InstallerArgs "/OPEN" $1
  ${IfNot} ${Errors}
  ${OrIfNot} ${Silent}
    StrCpy $DbFlags "$DbFlags --open"
  ${EndIf}
  ClearErrors

  InitPluginsDir
  File "/oname=${DB_STEP}" "${MAINBINARYSRCPATH}"
  DetailPrint "Stopping what runs. The browsers write their logins."
  !insertmacro DB_RUN before
  ; Tauri then makes no shortcut: the desktop is the person's, and the Start menu's comes last.
  StrCpy $UpdateMode 1
!macroend

!macro NSIS_HOOK_POSTINSTALL
  DetailPrint "Starting durablebrowsers ${VERSION}"
  !insertmacro DB_RUN after
  ClearErrors
  ${GetOptions} $InstallerArgs "/UPDATE" $1
  ${If} ${Errors}
    ; Over the one of 1.x, which had the same name and started another program.
    CreateShortcut "$SMPROGRAMS\${PRODUCTNAME}.lnk" "$INSTDIR\${MAINBINARYNAME}.exe" "" "" "" SW_SHOWNORMAL "" "Browsers for your agents"
    !insertmacro SetLnkAppUserModelId "$SMPROGRAMS\${PRODUCTNAME}.lnk"
  ${EndIf}
  ClearErrors
!macroend

!macro NSIS_HOOK_PREUNINSTALL
  StrCpy $DbFlags ""
  ${If} $DeleteAppDataCheckboxState = 1
    StrCpy $DbFlags " --delete-data"
  ${EndIf}
  DetailPrint "Stopping what runs. The browsers write their logins."
  nsExec::ExecToStack '"$INSTDIR\${MAINBINARYNAME}.exe" --setup remove --dir "$INSTDIR"$DbFlags'
  Pop $DbCode
  Pop $DbSaid
  DetailPrint "$DbSaid"
  ; What Tauri means by the data is only the window's cache and its place, which always go.
  StrCpy $DeleteAppDataCheckboxState 1
!macroend

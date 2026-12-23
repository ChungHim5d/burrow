; Sandboxed test installer for Burrow's install-folder normalisation and
; uninstaller. It uses the same shared macros as project.nsi but writes only
; into BURROW_TEST_DIR (under reports/step5c) and creates no registry keys,
; shortcuts or scheduled tasks. Run through scripts/test-uninstaller.ps1.
Unicode true
!include "LogicLib.nsh"
!include "FileFunc.nsh"

!define PRODUCT_EXECUTABLE "Burrow.exe"
; Sandboxed icon cache inside the test TEMP folder, never the real %LOCALAPPDATA%.
!define BURROW_ICON_CACHE_DIR "$TEMP\Burrow\icons"
!include "build\windows\installer\burrow_uninstall.nsh"

Name "BurrowUninstallTest"
OutFile "reports\step5c\uninstall-sandbox\uninstall-test.exe"
RequestExecutionLevel user
InstallDir "$TEMP\burrow-uninstall-test"
ShowInstDetails nevershow
SilentInstall silent

Function .onInit
  ReadEnvStr $0 "BURROW_TEST_DIR"
  ${If} $0 != ""
    StrCpy $INSTDIR $0
  ${EndIf}
FunctionEnd

Section
  !insertmacro burrow.normalizeInstallDir
  CreateDirectory $INSTDIR
  SetOutPath $INSTDIR
  FileOpen $0 "$INSTDIR\${PRODUCT_EXECUTABLE}" w
  FileWrite $0 "burrow exe stub"
  FileClose $0
  WriteUninstaller "$INSTDIR\uninstall.exe"
SectionEnd

Section "uninstall"
  !insertmacro burrow.deleteAppFiles
  !insertmacro burrow.deleteIconCache
  Delete "$INSTDIR\uninstall.exe"
  !insertmacro burrow.removeEmptyInstallDir
SectionEnd

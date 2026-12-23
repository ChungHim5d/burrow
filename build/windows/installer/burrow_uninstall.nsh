; Shared Burrow install-folder helpers. Included by project.nsi and by the
; sandboxed uninstaller test (scripts/uninstaller-test.nsi).
!include "LogicLib.nsh"
!include "FileFunc.nsh"

; Always install into Burrow's own "Burrow" subfolder. If the chosen folder's
; last component is not Burrow, append \Burrow.
!macro burrow.normalizeInstallDir
  ${GetFileName} "$INSTDIR" $0
  ${If} $0 != "Burrow"
    StrCpy $1 "$INSTDIR" 1 -1
    ${If} $1 == "\"
      StrCpy $2 "$INSTDIR"
      StrCpy $INSTDIR "$2Burrow"
    ${Else}
      StrCpy $INSTDIR "$INSTDIR\Burrow"
    ${EndIf}
  ${EndIf}
!macroend

; Explicit list of files Burrow itself installed. Add a Delete line here if
; the installer ever starts shipping another file. Never use RMDir /r.
!macro burrow.deleteAppFiles
  Delete "$INSTDIR\${PRODUCT_EXECUTABLE}"
!macroend

; Remove the install folder only when it is empty (RMDir without /r).
!macro burrow.removeEmptyInstallDir
  RMDir "$INSTDIR"
!macroend

; Burrow's icon cache (PNG files only). BURROW_ICON_CACHE_DIR defaults to
; %LOCALAPPDATA%\Burrow\icons; the sandboxed test installer overrides it so
; the test never touches real files. Delete only the known *.png pattern and
; remove the folder only if it is now empty. Never RMDir /r.
!ifndef BURROW_ICON_CACHE_DIR
  !define BURROW_ICON_CACHE_DIR "$LOCALAPPDATA\Burrow\icons"
!endif
!macro burrow.deleteIconCache
  Delete "${BURROW_ICON_CACHE_DIR}\*.png"
  RMDir "${BURROW_ICON_CACHE_DIR}"
!macroend


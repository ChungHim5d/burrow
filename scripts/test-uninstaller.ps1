# Repeatable uninstaller safety test.
#
# Static checks on build\windows\installer\project.nsi plus a sandboxed NSIS
# install/uninstall run in reports\step5c\uninstall-sandbox. The test installer
# reuses burrow_uninstall.nsh (same normalise/delete macros as project.nsi),
# runs as a normal user, writes only inside the sandbox, and has TEMP/TMP and
# LOCALAPPDATA pointed inside the sandbox (so the icon-cache cleanup can never
# touch the real %LOCALAPPDATA%). No registry keys or shortcuts are created.
#
# Usage:  powershell -NoProfile -ExecutionPolicy Bypass -File scripts\test-uninstaller.ps1
param(
    [string]$Nsis = "C:\Program Files (x86)\NSIS\makensis.exe"
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root
$base = Join-Path $root 'reports\step5c\uninstall-sandbox'
$tmp = Join-Path $base 'tmp'
$local = Join-Path $base 'local'
if (Test-Path $base) { Remove-Item -Recurse -Force $base }
New-Item -ItemType Directory -Force $base, $tmp, $local | Out-Null

$failures = New-Object System.Collections.Generic.List[string]
$lines = New-Object System.Collections.Generic.List[string]
function Check([bool]$ok, [string]$msg) {
    if ($ok) { $lines.Add("PASS  $msg") } else { $lines.Add("FAIL  $msg"); $failures.Add($msg) }
}

# ---- 1. Script-level review of the real installer/uninstaller ----
function Strip-Comments([string]$text) {
    (($text -split "`r?`n") | Where-Object { $_ -notmatch '^\s*;' }) -join "`n"
}
$nsi = Strip-Comments (Get-Content (Join-Path $root 'build\windows\installer\project.nsi') -Raw)
$lib = Strip-Comments (Get-Content (Join-Path $root 'build\windows\installer\burrow_uninstall.nsh') -Raw)
Check ($nsi -notmatch '(?i)RMDir\s+/r') 'project.nsi has no RMDir /r'
Check ($lib -notmatch '(?i)RMDir\s+/r') 'burrow_uninstall.nsh has no RMDir /r (comments excluded)'
Check ($lib -match '(?m)^\s*Delete\s+"\$INSTDIR\\\$\{PRODUCT_EXECUTABLE\}"') 'explicit Delete of Burrow.exe in shared macro'
Check ($lib -match '(?i)define\s+BURROW_ICON_CACHE_DIR\s+"\$LOCALAPPDATA\\Burrow\\icons"') 'icon cache dir defaults to %LOCALAPPDATA%\Burrow\icons'
Check ($lib -match '(?m)^\s*Delete\s+"\$\{BURROW_ICON_CACHE_DIR\}\\\*\.png"') 'explicit Delete of cached icons (*.png) in shared macro'
Check ($lib -match '(?m)^\s*RMDir\s+"\$\{BURROW_ICON_CACHE_DIR\}"\s*$') 'non-recursive RMDir of the icons folder only'
Check ($nsi -match '(?s)Section "uninstall".*burrow\.deleteAppFiles.*burrow\.deleteIconCache.*wails\.deleteUninstaller.*burrow\.removeEmptyInstallDir') 'uninstaller deletes listed files, icon cache, own key, then non-recursive RMDir'
Check ($nsi -match '(?s)Section "uninstall".*burrow\.deleteAppFiles.*wails\.deleteUninstaller.*burrow\.removeEmptyInstallDir') 'uninstaller deletes listed files, own key, then non-recursive RMDir'
Check ($nsi -notmatch '(?i)scoop|mo\.exe|\bmo\s') 'installer/uninstaller script has no scoop or mo calls'
Check ($nsi -match 'REQUEST_EXECUTION_LEVEL\s+"user"') 'RequestExecutionLevel user (no admin prompt)'
Check ($nsi -match 'MUI_PAGE_CUSTOMFUNCTION_LEAVE\s+NormalizeDirLeave') 'folder page normalises install dir'
Check ($nsi -match '(?s)Function\s+NormalizeDirLeave.*burrow\.normalizeInstallDir') 'NormalizeDirLeave uses normalize macro'
Check ($nsi -match '(?s)Section\r?\n.*burrow\.normalizeInstallDir') 'silent install also normalises install dir'

# ---- 2. Build the sandbox test installer ----
if (-not (Test-Path $Nsis)) { throw "makensis not found at $Nsis" }
& $Nsis /NOCD (Join-Path $root 'scripts\uninstaller-test.nsi') *> (Join-Path $root 'reports\step5c\uninstall-sandbox\build.log')
if ($LASTEXITCODE -ne 0) { throw "makensis failed; see reports\step5c\uninstall-sandbox\build.log" }
$installer = Join-Path $base 'uninstall-test.exe'
Check (Test-Path $installer) 'sandbox test installer built'

# Keep TEMP/TMP and LOCALAPPDATA inside the sandbox for all install/uninstall runs
# so the icon-cache cleanup only ever touches sandbox files.
$oldTemp = $env:TEMP; $oldTmp = $env:TMP
$env:TEMP = $tmp; $env:TMP = $tmp
function RunSilent([string]$path, [string]$arg) {
    $p = Start-Process -FilePath $path -ArgumentList $arg -Wait -PassThru -WindowStyle Hidden
    return $p.ExitCode
}
function InstallInto([string]$raw) {
    $env:BURROW_TEST_DIR = $raw
    $code = RunSilent $installer '/S'
    if ($code -ne 0) { throw "installer exit $code for $raw" }
}
try {
    # Case A: user picks a folder not named Burrow -> installs into <folder>\Burrow.
    # An extra file in the folder must survive uninstall.
    $rawA = Join-Path $base 'keep-extra'
    InstallInto $rawA
    $dirA = Join-Path $rawA 'Burrow'
    Check (Test-Path (Join-Path $dirA 'Burrow.exe')) 'A: installs into <choice>\Burrow when choice is not Burrow'
    Check (Test-Path (Join-Path $dirA 'uninstall.exe')) 'A: uninstaller installed inside Burrow folder'
    $keep = Join-Path $dirA 'keep-me.txt'
    Set-Content -Path $keep -Value 'user file' -Encoding ascii
    $code = RunSilent (Join-Path $dirA 'uninstall.exe') '/S'
    Check ($code -eq 0) 'A: uninstall exited 0'
    Check (-not (Test-Path (Join-Path $dirA 'Burrow.exe'))) 'A: Burrow.exe removed'
    Check (-not (Test-Path (Join-Path $dirA 'uninstall.exe'))) 'A: uninstall.exe removed'
    Check (Test-Path $keep) 'A: extra user file survived uninstall'
    Check (Test-Path $dirA) 'A: folder kept because it is not empty'

    # Case B: only Burrow files -> uninstaller removes files, icon cache PNGs
    # and the empty folders; unrelated files under %LOCALAPPDATA%\Burrow stay.
    $rawB = Join-Path $base 'clean'
    InstallInto $rawB
    $dirB = Join-Path $rawB 'Burrow'
    Check (Test-Path (Join-Path $dirB 'Burrow.exe')) 'B: installed'
    $iconsB = Join-Path $tmp 'Burrow\icons'
    New-Item -ItemType Directory -Force $iconsB | Out-Null
    Set-Content -Path (Join-Path $iconsB 'app-1-72.png') -Value 'png' -Encoding ascii
    Set-Content -Path (Join-Path $iconsB 'app-2-112.png') -Value 'png' -Encoding ascii
    $siblingB = Join-Path $tmp 'Burrow\keep.txt'
    Set-Content -Path $siblingB -Value 'keep' -Encoding ascii
    $otherPngB = Join-Path $tmp 'Burrow\other.png'
    Set-Content -Path $otherPngB -Value 'keep' -Encoding ascii
    $code = RunSilent (Join-Path $dirB 'uninstall.exe') '/S'
    Check ($code -eq 0) 'B: uninstall exited 0'
    Check (-not (Test-Path $dirB)) 'B: empty Burrow folder removed with non-recursive RMDir'
    Check (Test-Path $rawB) 'B: parent folder still exists'
    Check (-not (Test-Path $iconsB)) 'B: icon cache PNGs and empty icons folder removed'
    Check (Test-Path $siblingB) 'B: other files in %LOCALAPPDATA%\Burrow survive'
    Check (Test-Path $otherPngB) 'B: PNG outside the icons folder survives'

    # Case C: choice already ends in Burrow -> no Burrow\Burrow nesting.
    $rawC = Join-Path $base 'already\Burrow'
    InstallInto $rawC
    Check (Test-Path (Join-Path $rawC 'Burrow.exe')) 'C: folder already named Burrow kept as is'
    Check (-not (Test-Path (Join-Path $rawC 'Burrow\Burrow.exe'))) 'C: no Burrow\Burrow nesting'
    $code = RunSilent (Join-Path $rawC 'uninstall.exe') '/S'
    Check ($code -eq 0) 'C: uninstall exited 0'
    Check (-not (Test-Path $rawC)) 'C: empty folder removed'

    # Case D: icons folder holding a non-PNG file -> only *.png is removed and
    # the folder is kept (never recursive deletion).
    $rawD = Join-Path $base 'keep-icons'
    InstallInto $rawD
    $dirD = Join-Path $rawD 'Burrow'
    $iconsD = Join-Path $tmp 'Burrow\icons'
    New-Item -ItemType Directory -Force $iconsD | Out-Null
    Set-Content -Path (Join-Path $iconsD 'cached-72.png') -Value 'png' -Encoding ascii
    $noteD = Join-Path $iconsD 'note.txt'
    Set-Content -Path $noteD -Value 'user note' -Encoding ascii
    $code = RunSilent (Join-Path $dirD 'uninstall.exe') '/S'
    Check ($code -eq 0) 'D: uninstall exited 0'
    Check (-not (Test-Path (Join-Path $iconsD 'cached-72.png'))) 'D: cached icon PNG removed'
    Check (Test-Path $noteD) 'D: non-PNG file inside icons folder survives'
    Check (Test-Path $iconsD) 'D: icons folder kept while not empty'
} finally {
    $env:TEMP = $oldTemp; $env:TMP = $oldTmp
    Remove-Item Env:\BURROW_TEST_DIR -ErrorAction SilentlyContinue
}

$passed = ($lines | Where-Object { $_ -like 'PASS*' }).Count
$result = @("Uninstaller safety test: $passed passed, $($failures.Count) failed") + $lines
$result | ForEach-Object { Write-Output $_ }
$result | Set-Content (Join-Path $root 'reports\step5c\uninstall-test-result.txt') -Encoding utf8
if ($failures.Count -gt 0) { exit 1 }

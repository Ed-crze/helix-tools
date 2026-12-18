Unicode true

####
## Helix Tools installer (NSIS). Built by `wails3 package` (or
## `wails3 task windows:package`), which needs makensis: `winget install NSIS.NSIS`.
##
## Differences from the Wails template:
##  - installs for the current user (no administrator prompt) into
##    %LOCALAPPDATA%\Programs\Helix Tools, unless INSTALL_SCOPE=machine is asked for;
##  - closes a running Helix Tools first, and offers to open it at the end;
##  - the uninstaller removes exactly what Helix Tools added to Windows
##    (start with Windows, magnet / .torrent registration) and gives magnet
##    links back to the app that had them before;
##  - it asks before deleting the app's own data; downloaded files are never touched.
####

## Per-user install by default. `wails3 task windows:package INSTALL_SCOPE=user`
## passes these too; INSTALL_SCOPE=machine is not supported by this script.
!ifndef WAILS_INSTALL_SCOPE
    !define WAILS_INSTALL_SCOPE "user"
!endif
!ifndef REQUEST_EXECUTION_LEVEL
    !define REQUEST_EXECUTION_LEVEL "user"
!endif

!include "wails_tools.nsh"
!include "StrFunc.nsh"
${UnStrStr}

# The version information for this two must consist of 4 parts
VIProductVersion "${INFO_PRODUCTVERSION}.0"
VIFileVersion    "${INFO_PRODUCTVERSION}.0"

VIAddVersionKey "CompanyName"     "${INFO_COMPANYNAME}"
VIAddVersionKey "FileDescription" "${INFO_PRODUCTNAME} Installer"
VIAddVersionKey "ProductVersion"  "${INFO_PRODUCTVERSION}"
VIAddVersionKey "FileVersion"     "${INFO_PRODUCTVERSION}"
VIAddVersionKey "LegalCopyright"  "${INFO_COPYRIGHT}"
VIAddVersionKey "ProductName"     "${INFO_PRODUCTNAME}"

# Enable HiDPI support. https://nsis.sourceforge.io/Reference/ManifestDPIAware
ManifestDPIAware true

!include "MUI.nsh"

!define MUI_ICON "..\icon.ico"
!define MUI_UNICON "..\icon.ico"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN "$INSTDIR\${PRODUCT_EXECUTABLE}"
!define MUI_FINISHPAGE_RUN_TEXT "Open ${INFO_PRODUCTNAME}"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "English"

Name "${INFO_PRODUCTNAME}"
OutFile "..\..\..\bin\${INFO_PROJECTNAME}-${ARCH}-installer.exe"
!if "${WAILS_INSTALL_SCOPE}" == "user"
    InstallDir "$LOCALAPPDATA\Programs\${INFO_PRODUCTNAME}"
!else
    InstallDir "$PROGRAMFILES64\${INFO_COMPANYNAME}\${INFO_PRODUCTNAME}"
!endif
ShowInstDetails show

# Closes a running Helix Tools: politely first (it pauses and saves its
# downloads), then firmly if it does not answer.
!macro closeRunningAppFn un
Function ${un}closeRunningApp
    nsExec::Exec 'taskkill /IM "${PRODUCT_EXECUTABLE}"'
    Pop $0
    StrCmp $0 "0" 0 done
        Sleep 2500
        nsExec::Exec 'taskkill /F /IM "${PRODUCT_EXECUTABLE}"'
        Pop $0
    done:
FunctionEnd
!macroend
!insertmacro closeRunningAppFn ""
!insertmacro closeRunningAppFn "un."

Function .onInit
    !insertmacro wails.checkArchitecture
FunctionEnd

Section
    !insertmacro wails.setShellContext
    Call closeRunningApp

    !insertmacro wails.webview2runtime

    SetOutPath $INSTDIR
    !insertmacro wails.files

    CreateShortcut "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"
    CreateShortCut "$DESKTOP\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"

    !insertmacro wails.writeUninstaller
SectionEnd

Function un.onInit
    Call un.closeRunningApp
FunctionEnd

Section "uninstall"
    !insertmacro wails.setShellContext

    RMDir /r "$AppData\${PRODUCT_EXECUTABLE}" # the WebView2 data folder
    RMDir /r $INSTDIR

    Delete "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk"
    Delete "$DESKTOP\${INFO_PRODUCTNAME}.lnk"

    ## What Helix Tools added to Windows (Settings > Windows), all for this user only.
    DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "Helix Tools"

    ; magnet: links go back to the app that had them, or are removed if Helix Tools set them
    ReadRegStr $0 HKCU "Software\Classes\magnet\shell\open\command" ""
    ${UnStrStr} $1 $0 "${PRODUCT_EXECUTABLE}"
    StrCmp $1 "" magnet_done
        ReadRegStr $2 HKCU "Software\HelixTools\Previous" "magnet"
        StrCmp $2 "" 0 magnet_restore
            DeleteRegKey HKCU "Software\Classes\magnet"
            Goto magnet_done
        magnet_restore:
            WriteRegStr HKCU "Software\Classes\magnet\shell\open\command" "" $2
            DeleteRegKey HKCU "Software\Classes\magnet\DefaultIcon"
    magnet_done:

    ; .torrent files likewise
    ReadRegStr $0 HKCU "Software\Classes\.torrent" ""
    StrCmp $0 "HelixTools.torrent" 0 torrent_done
        ReadRegStr $2 HKCU "Software\HelixTools\Previous" "torrent"
        StrCmp $2 "" 0 torrent_restore
            DeleteRegValue HKCU "Software\Classes\.torrent" ""
            Goto torrent_done
        torrent_restore:
            WriteRegStr HKCU "Software\Classes\.torrent" "" $2
    torrent_done:
    DeleteRegValue HKCU "Software\Classes\.torrent\OpenWithProgids" "HelixTools.torrent"
    DeleteRegKey HKCU "Software\Classes\HelixTools.magnet"
    DeleteRegKey HKCU "Software\Classes\HelixTools.torrent"
    DeleteRegValue HKCU "Software\RegisteredApplications" "Helix Tools"
    DeleteRegKey HKCU "Software\HelixTools"
    System::Call 'shell32::SHChangeNotify(i 0x08000000, i 0, p 0, p 0)'

    ## The app's own data: settings, the download list, and the helper programs
    ## (yt-dlp, FFmpeg, Deno, aria2). Downloaded files are never removed.
    MessageBox MB_YESNO|MB_ICONQUESTION "Also remove Helix Tools' settings, download list and helper programs?$\n$\nYour downloaded files will not be touched." /SD IDNO IDNO keep_data
        RMDir /r "$APPDATA\HelixTools"
    keep_data:

    !insertmacro wails.deleteUninstaller
SectionEnd

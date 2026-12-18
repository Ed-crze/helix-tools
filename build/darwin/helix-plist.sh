#!/bin/bash
# Adds what Helix Tools needs to the Mac app's Info.plist, after Wails has
# generated it (wails3 task common:update:build-assets rewrites the file, so
# these are added at build time instead of by hand):
#  - magnet: links and .torrent files can be opened with Helix Tools
#    (Settings > macOS makes it the default app for them only when asked)
#  - the reason macOS shows when Helix Tools asks to shut the Mac down after
#    scheduled downloads
# Usage: build/darwin/helix-plist.sh build/darwin/Info.plist
set -euo pipefail
plist="${1:-build/darwin/Info.plist}"
pb() { /usr/libexec/PlistBuddy -c "$1" "$plist"; }
drop() { /usr/libexec/PlistBuddy -c "Delete :$1" "$plist" 2>/dev/null || true; }

drop CFBundleURLTypes
pb "Add :CFBundleURLTypes array"
pb "Add :CFBundleURLTypes:0 dict"
pb "Add :CFBundleURLTypes:0:CFBundleURLName string com.helixtools.app.magnet"
pb "Add :CFBundleURLTypes:0:CFBundleTypeRole string Viewer"
pb "Add :CFBundleURLTypes:0:CFBundleURLSchemes array"
pb "Add :CFBundleURLTypes:0:CFBundleURLSchemes:0 string magnet"

drop UTImportedTypeDeclarations
pb "Add :UTImportedTypeDeclarations array"
pb "Add :UTImportedTypeDeclarations:0 dict"
pb "Add :UTImportedTypeDeclarations:0:UTTypeIdentifier string org.bittorrent.torrent"
pb "Add :UTImportedTypeDeclarations:0:UTTypeDescription string BitTorrent file"
pb "Add :UTImportedTypeDeclarations:0:UTTypeConformsTo array"
pb "Add :UTImportedTypeDeclarations:0:UTTypeConformsTo:0 string public.data"
pb "Add :UTImportedTypeDeclarations:0:UTTypeTagSpecification dict"
pb "Add :UTImportedTypeDeclarations:0:UTTypeTagSpecification:public.filename-extension array"
pb "Add :UTImportedTypeDeclarations:0:UTTypeTagSpecification:public.filename-extension:0 string torrent"
pb "Add :UTImportedTypeDeclarations:0:UTTypeTagSpecification:public.mime-type array"
pb "Add :UTImportedTypeDeclarations:0:UTTypeTagSpecification:public.mime-type:0 string application/x-bittorrent"

drop CFBundleDocumentTypes
pb "Add :CFBundleDocumentTypes array"
pb "Add :CFBundleDocumentTypes:0 dict"
pb "Add :CFBundleDocumentTypes:0:CFBundleTypeName string BitTorrent file"
pb "Add :CFBundleDocumentTypes:0:CFBundleTypeRole string Viewer"
# Alternate: listed under "Open With", never taking .torrent files from
# another app unless the user turns the option on in Settings.
pb "Add :CFBundleDocumentTypes:0:LSHandlerRank string Alternate"
pb "Add :CFBundleDocumentTypes:0:LSItemContentTypes array"
pb "Add :CFBundleDocumentTypes:0:LSItemContentTypes:0 string org.bittorrent.torrent"

drop NSAppleEventsUsageDescription
pb "Add :NSAppleEventsUsageDescription string Helix Tools asks macOS to shut down after scheduled downloads, only when you choose that."
drop LSApplicationCategoryType
pb "Add :LSApplicationCategoryType string public.app-category.utilities"

plutil -lint "$plist"

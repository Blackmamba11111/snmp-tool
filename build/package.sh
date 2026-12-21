#!/usr/bin/env bash
# Build distributables: macOS .app + .dmg, Windows x64/arm64 portable .exe.
set -euo pipefail

cd "$(dirname "$0")/.."
ROOT=$(pwd)
VERSION="1.0.2"
OUT="$ROOT/dist"
GO="${GO:-go}"
RSRC="${RSRC:-$HOME/go/bin/rsrc}"

export GOPROXY=https://goproxy.cn,direct
export GOFLAGS=-mod=mod

echo "==> clean"
rm -rf "$OUT" "$ROOT/build/bin" "$ROOT/build/dmg"
mkdir -p "$OUT" "$ROOT/build/bin" "$ROOT/build/dmg"

echo "==> icons"
python3 assets/make_icons.py

echo "==> macOS binaries (universal)"
CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 "$GO" build -trimpath -ldflags "-s -w" \
  -o build/bin/snmptool-arm64 .
CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 "$GO" build -trimpath -ldflags "-s -w" \
  -o build/bin/snmptool-amd64 .
lipo -create -output build/bin/snmptool-universal \
  build/bin/snmptool-arm64 build/bin/snmptool-amd64

APP="$OUT/SNMP Tool.app"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp build/bin/snmptool-universal "$APP/Contents/MacOS/SNMPTool"
chmod +x "$APP/Contents/MacOS/SNMPTool"
cp assets/icon.icns "$APP/Contents/Resources/icon.icns"

cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
  <key>CFBundleName</key><string>SNMP Tool</string>
  <key>CFBundleDisplayName</key><string>SNMP Tool</string>
  <key>CFBundleIdentifier</key><string>com.panchao.snmptool</string>
  <key>CFBundleVersion</key><string>${VERSION}</string>
  <key>CFBundleShortVersionString</key><string>${VERSION}</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleExecutable</key><string>SNMPTool</string>
  <key>CFBundleIconFile</key><string>icon.icns</string>
  <key>LSMinimumSystemVersion</key><string>11.0</string>
  <key>LSApplicationCategoryType</key><string>public.app-category.developer-tools</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSHumanReadableCopyright</key><string>SNMP Tool ${VERSION}</string>
</dict>
</plist>
PLIST

echo "==> code sign (ad-hoc)"
codesign --force --deep --sign - "$APP" >/dev/null 2>&1 || echo "    (ad-hoc signing skipped)"

echo "==> dmg"
STAGE="$ROOT/build/dmg"
cp -R "$APP" "$STAGE/"
ln -s /Applications "$STAGE/Applications"
hdiutil create -quiet -volname "SNMP Tool" -srcfolder "$STAGE" -ov -format UDZO \
  "$OUT/SNMPTool-${VERSION}-macOS-universal.dmg"

echo "==> windows binaries"
if [ -x "$RSRC" ]; then
  "$RSRC" -arch amd64 -manifest build/app.manifest -ico assets/icon.ico \
    -o rsrc_windows_amd64.syso
  "$RSRC" -arch arm64 -manifest build/app.manifest -ico assets/icon.ico \
    -o rsrc_windows_arm64.syso
else
  echo "    rsrc not found, building without icon"
fi

CGO_ENABLED=0 GOOS=windows GOARCH=amd64 "$GO" build -trimpath \
  -ldflags "-H windowsgui -s -w" -o "$OUT/SNMPTool-${VERSION}-windows-x64.exe" .
CGO_ENABLED=0 GOOS=windows GOARCH=arm64 "$GO" build -trimpath \
  -ldflags "-H windowsgui -s -w" -o "$OUT/SNMPTool-${VERSION}-windows-arm64.exe" .

echo "==> checksums"
( cd "$OUT" && shasum -a 256 ./*.dmg ./*.exe > SHA256SUMS.txt && cat SHA256SUMS.txt )

echo
echo "==> artifacts"
ls -lh "$OUT"

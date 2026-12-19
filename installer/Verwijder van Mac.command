#!/bin/bash
# Verwijdert ScanDrop. Je scans en je instellingen blijven bewaard.
LABEL="nl.farcon.scandrop"
APP="$HOME/Applications/ScanDrop.app"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"

launchctl bootout "gui/$(id -u)/$LABEL" 2>/dev/null || true
sleep 1
[ -x "$APP/Contents/MacOS/scandrop" ] && "$APP/Contents/MacOS/scandrop" afmelden || true
rm -f "$PLIST"
rm -rf "$APP"
echo "ScanDrop is verwijderd. Scans en instellingen zijn bewaard:"
echo "  $HOME/Scans"
echo "  $HOME/Library/Application Support/ScanDrop"

# Verwijdert ScanDrop. Je scans en je instellingen blijven bewaard.
$dest = Join-Path $env:LOCALAPPDATA 'ScanDrop'
$exe  = Join-Path $dest 'scandrop.exe'

Stop-ScheduledTask -TaskName 'ScanDrop' -ErrorAction SilentlyContinue
Unregister-ScheduledTask -TaskName 'ScanDrop' -Confirm:$false -ErrorAction SilentlyContinue
Get-Process scandrop -ErrorAction SilentlyContinue | Stop-Process -Force
Start-Sleep -Seconds 1
if (Test-Path $exe) { Start-Process -FilePath $exe -ArgumentList 'afmelden' -Wait -NoNewWindow }
Remove-Item (Join-Path ([Environment]::GetFolderPath('Startup')) 'ScanDrop.lnk') -ErrorAction SilentlyContinue
Remove-Item $dest -Recurse -Force -ErrorAction SilentlyContinue
Write-Host 'ScanDrop is verwijderd. Scans en instellingen zijn bewaard:'
Write-Host "  $env:USERPROFILE\Scans"
Write-Host "  $env:APPDATA\ScanDrop"

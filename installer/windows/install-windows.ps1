# Installeert ScanDrop voor deze gebruiker: de pc verschijnt dan op het
# scherm van de HP-printer onder "Scannen naar computer".
$ErrorActionPreference = 'Stop'
$here = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
$dest = Join-Path $env:LOCALAPPDATA 'ScanDrop'
$exe  = Join-Path $dest 'scandrop.exe'
$task = 'ScanDrop'

if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') {
    $src = Join-Path $here 'bin\scandrop-arm64.exe'
} else {
    $src = Join-Path $here 'bin\scandrop.exe'
}
if (-not (Test-Path $src)) { throw "Programmabestand niet gevonden: $src" }

Write-Host 'ScanDrop installeren...'
Stop-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue
Get-Process scandrop -ErrorAction SilentlyContinue | Stop-Process -Force
Start-Sleep -Seconds 1

New-Item -ItemType Directory -Force -Path $dest | Out-Null
Copy-Item $src $exe -Force
Unblock-File $exe -ErrorAction SilentlyContinue

# Configuratie aanmaken bij de eerste installatie; daarna blijft die staan.
$config = Join-Path $env:APPDATA 'ScanDrop\config.json'
if (Test-Path $config) {
    Start-Process -FilePath $exe -ArgumentList 'init' -Wait -NoNewWindow
} else {
    # Eerst zelf zoeken; lukt dat niet, dan het adres vragen.
    $p = Start-Process -FilePath $exe -ArgumentList 'init' -Wait -NoNewWindow -PassThru
    if ($p.ExitCode -ne 0) {
        $printer = Read-Host 'IP-adres van de printer (te vinden op het printerscherm onder Netwerk)'
        $p = Start-Process -FilePath $exe -ArgumentList @('init', $printer) -Wait -NoNewWindow -PassThru
        if ($p.ExitCode -ne 0) { throw 'De printer kon niet worden ingesteld.' }
    }
}

# Starten bij aanmelden, en opnieuw starten als het programma onverwacht stopt.
$ok = $false
try {
    $action   = New-ScheduledTaskAction -Execute $exe -Argument 'start' -WorkingDirectory $dest
    $trigger  = New-ScheduledTaskTrigger -AtLogOn -User "$env:USERDOMAIN\$env:USERNAME"
    $settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
                  -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) `
                  -MultipleInstances IgnoreNew
    $principal = New-ScheduledTaskPrincipal -UserId "$env:USERDOMAIN\$env:USERNAME" -LogonType Interactive -RunLevel Limited
    Register-ScheduledTask -TaskName $task -Action $action -Trigger $trigger -Settings $settings -Principal $principal -Force | Out-Null
    Start-ScheduledTask -TaskName $task
    $ok = $true
} catch {
    Write-Host "Geplande taak lukte niet ($($_.Exception.Message)); ik gebruik de map Opstarten."
}
if (-not $ok) {
    $lnk = Join-Path ([Environment]::GetFolderPath('Startup')) 'ScanDrop.lnk'
    $ws = New-Object -ComObject WScript.Shell
    $s = $ws.CreateShortcut($lnk)
    $s.TargetPath = $exe
    $s.Arguments = 'start'
    $s.WorkingDirectory = $dest
    $s.WindowStyle = 7
    $s.Save()
    Start-Process -FilePath $exe -ArgumentList 'start'
}

Start-Sleep -Seconds 4
Write-Host ''
Start-Process -FilePath $exe -ArgumentList 'test' -Wait -NoNewWindow
Write-Host ''
Write-Host 'Klaar. Kies op de printer: Scannen > Scannen naar computer > deze pc.'
Write-Host "Instellingen: $env:APPDATA\ScanDrop\config.json"

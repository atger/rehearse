# Installs Node.js and FFmpeg, copies in the rehearse sandbox agent, and
# starts it at every logon in the signed-in user's session (it must run on
# the user's desktop to see and drive apps).
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue' # much faster downloads
$Root = 'C:\rehearse'
$Here = Split-Path -Parent $MyInvocation.MyCommand.Path
Write-Output "rehearse setup started $(Get-Date -Format o)"

# The agent (built on the host by "make windows-agent").
if (-not (Test-Path "$Here\agent\dist\server.js")) {
  throw "agent not found in $Here\agent: run 'make windows-agent' on the host before the first start"
}
Copy-Item -Recurse -Force "$Here\agent" "$Root\agent"

# Node.js: the newest release of the pinned major version.
$NodeMajor = 22
$index = Invoke-RestMethod 'https://nodejs.org/dist/index.json'
$node = ($index | Where-Object { $_.version -like "v$NodeMajor.*" } | Select-Object -First 1).version
Write-Output "Node.js $node"
Invoke-WebRequest "https://nodejs.org/dist/$node/node-$node-win-x64.zip" -OutFile "$env:TEMP\node.zip"
Expand-Archive "$env:TEMP\node.zip" "$Root" -Force
Move-Item -Force "$Root\node-$node-win-x64" "$Root\node"

# FFmpeg, for screenshots and recordings.
Invoke-WebRequest 'https://www.gyan.dev/ffmpeg/builds/ffmpeg-release-essentials.zip' -OutFile "$env:TEMP\ffmpeg.zip"
Expand-Archive "$env:TEMP\ffmpeg.zip" "$env:TEMP\ffmpeg" -Force
$bin = Get-ChildItem "$env:TEMP\ffmpeg" -Recurse -Filter ffmpeg.exe | Select-Object -First 1
New-Item -ItemType Directory -Force "$Root\ffmpeg" | Out-Null
Copy-Item "$($bin.DirectoryName)\*" "$Root\ffmpeg" -Force

# Let the rehearse app reach the agent.
New-NetFirewallRule -DisplayName 'rehearse sandbox agent' -Direction Inbound -Protocol TCP -LocalPort 7070 -Action Allow | Out-Null

# Keep the screen on and unlocked so recordings never show a lock screen.
powercfg /change monitor-timeout-ac 0
powercfg /change standby-timeout-ac 0
reg add 'HKCU\Control Panel\Desktop' /v ScreenSaveActive /t REG_SZ /d 0 /f | Out-Null
reg add 'HKLM\SOFTWARE\Policies\Microsoft\Windows\Personalization' /v NoLockScreen /t REG_DWORD /d 1 /f | Out-Null
# No notification toasts in recordings.
reg add 'HKCU\Software\Policies\Microsoft\Windows\Explorer' /v DisableNotificationCenter /t REG_DWORD /d 1 /f | Out-Null

# Start the agent at logon, in the user's session.
@"
@echo off
set PATH=$Root\node;$Root\ffmpeg;%PATH%
cd /d $Root\agent
:loop
node dist\server.js >> $Root\agent.log 2>&1
timeout /t 3 /nobreak >nul
goto loop
"@ | Set-Content -Encoding ASCII "$Root\start.bat"
$action = New-ScheduledTaskAction -Execute "$Root\start.bat"
$trigger = New-ScheduledTaskTrigger -AtLogOn
$principal = New-ScheduledTaskPrincipal -UserId $env:USERNAME -LogonType Interactive -RunLevel Highest
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit 0 -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
Register-ScheduledTask -TaskName 'rehearse agent' -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Force | Out-Null
Start-ScheduledTask -TaskName 'rehearse agent'
Write-Output "rehearse setup finished $(Get-Date -Format o)"

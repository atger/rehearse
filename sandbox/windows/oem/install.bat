@echo off
rem Sets up the rehearse sandbox agent in the Windows VM. dockur/windows runs
rem this once, as an administrator, after Windows is installed. The log is in
rem C:\rehearse\setup.log.
if not exist C:\rehearse mkdir C:\rehearse
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0setup.ps1" >> C:\rehearse\setup.log 2>&1

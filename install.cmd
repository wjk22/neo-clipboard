@echo off
rem Builds nclip and installs it for the logged-in user. "install -Uninstall" removes it.
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%~dp0install.ps1" %*

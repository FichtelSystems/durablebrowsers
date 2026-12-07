@echo off
rem Installs durablebrowsers for this user: no administrator rights.
rem Keep it in the folder of durablebrowsers.exe and double-click it.
"%~dp0durablebrowsers.exe" install %*
echo.
pause

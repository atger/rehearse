# Windows helper for the rehearse sandbox agent. Reads one JSON request per
# line on stdin and writes one JSON answer per line:
#   {"op":"move","x":10,"y":20}      -> {"ok":true}
#   {"op":"elements"}                -> {"ok":true,"result":[{role,name,x,y,w,h,...}]}
# It must run in the signed-in user's desktop session to see and drive apps.

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes, System.Windows.Forms
Add-Type @"
using System;
using System.Runtime.InteropServices;
public static class RhWin {
  [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
  [DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
  [DllImport("user32.dll")] public static extern void mouse_event(uint flags, int dx, int dy, int data, UIntPtr extra);
  [DllImport("user32.dll")] public static extern bool SetWindowPos(IntPtr hWnd, IntPtr after, int x, int y, int w, int h, uint flags);
  [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr hWnd, int cmd);
  [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr hWnd);
  [DllImport("user32.dll")] public static extern IntPtr FindWindow(string cls, string name);
}
"@
# Physical pixels, so coordinates match screenshots on scaled displays.
[RhWin]::SetProcessDPIAware() | Out-Null

$UIA = [System.Windows.Automation.AutomationElement]
$Scope = [System.Windows.Automation.TreeScope]
$True_ = [System.Windows.Automation.Condition]::TrueCondition

# Control types worth listing, as role names.
$Interactive = @{
  'Button' = 'button'; 'CheckBox' = 'check box'; 'ComboBox' = 'combo box'; 'Edit' = 'text';
  'Hyperlink' = 'link'; 'ListItem' = 'list item'; 'MenuItem' = 'menu item'; 'RadioButton' = 'radio button';
  'TabItem' = 'page tab'; 'TreeItem' = 'tree item'; 'Slider' = 'slider'; 'Spinner' = 'spin button';
  'SplitButton' = 'button'; 'DataItem' = 'table cell'; 'Document' = 'document'; 'Header' = 'heading';
  'MenuBar' = 'menu bar'; 'Menu' = 'menu'
}

function Get-Elements {
  $out = New-Object System.Collections.ArrayList
  $windows = $UIA::RootElement.FindAll($Scope::Children, $True_)
  foreach ($w in $windows) {
    if ($w.Current.ClassName -in @('Shell_TrayWnd', 'Progman', 'WorkerW')) { continue }
    foreach ($e in $w.FindAll($Scope::Descendants, $True_)) {
      if ($out.Count -ge 400) { break }
      try {
        $c = $e.Current
        if ($c.IsOffscreen) { continue }
        $type = $c.ControlType.ProgrammaticName -replace '^ControlType\.', ''
        $role = $Interactive[$type]
        if (-not $role) { continue }
        $r = $c.BoundingRectangle
        if ($r.IsEmpty -or $r.Width -le 1 -or $r.Height -le 1) { continue }
        $item = [ordered]@{ role = $role; name = ([string]$c.Name).Trim(); x = [int]$r.X; y = [int]$r.Y; w = [int]$r.Width; h = [int]$r.Height }
        if ($item.name.Length -gt 80) { $item.name = $item.name.Substring(0, 80) }
        if (-not $c.IsEnabled) { $item.disabled = $true }
        $vp = $null
        if ($role -in @('text', 'combo box', 'spin button') -and $e.TryGetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern, [ref]$vp)) {
          $v = if ($c.IsPassword) { '' } else { [string]$vp.Current.Value }
          if ($v.Length -gt 40) { $v = $v.Substring(0, 40) }
          $item.value = $v
        }
        $tp = $null
        if ($e.TryGetCurrentPattern([System.Windows.Automation.TogglePattern]::Pattern, [ref]$tp)) {
          $item.checked = ($tp.Current.ToggleState -eq 'On')
        }
        [void]$out.Add($item)
      } catch { }
    }
  }
  return ,$out.ToArray()
}

function Set-Fill($w, $h) {
  # Hide the taskbar so it never appears in a video.
  $tray = [RhWin]::FindWindow('Shell_TrayWnd', $null)
  if ($tray -ne [IntPtr]::Zero) { [RhWin]::ShowWindow($tray, 0) | Out-Null }
  $n = 0
  $last = [IntPtr]::Zero
  foreach ($win in $UIA::RootElement.FindAll($Scope::Children, $True_)) {
    if ($win.Current.ClassName -in @('Shell_TrayWnd', 'Progman', 'WorkerW')) { continue }
    $hwnd = [IntPtr]$win.Current.NativeWindowHandle
    if ($hwnd -eq [IntPtr]::Zero) { continue }
    [RhWin]::ShowWindow($hwnd, 1) | Out-Null # restore from maximized
    [RhWin]::SetWindowPos($hwnd, [IntPtr]::Zero, 0, 0, $w, $h, 0x0040) | Out-Null # SWP_SHOWWINDOW
    $last = $hwnd
    $n++
  }
  if ($last -ne [IntPtr]::Zero) { [RhWin]::SetForegroundWindow($last) | Out-Null }
  return $n
}

$Flags = @{ leftdown = 0x2; leftup = 0x4; rightdown = 0x8; rightup = 0x10; wheel = 0x800 }

while ($true) {
  $line = [Console]::In.ReadLine()
  if ($null -eq $line) { break }
  try {
    $req = $line | ConvertFrom-Json
    $result = $null
    switch ($req.op) {
      'screen' {
        $b = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
        $result = @{ w = $b.Width; h = $b.Height }
      }
      'elements' { $result = Get-Elements }
      'fill' { $result = Set-Fill ([int]$req.w) ([int]$req.h) }
      'move' { [RhWin]::SetCursorPos([int]$req.x, [int]$req.y) | Out-Null }
      'click' {
        $b = if ($req.button -eq 'right') { 'right' } else { 'left' }
        [RhWin]::mouse_event($Flags["${b}down"], 0, 0, 0, [UIntPtr]::Zero)
        [RhWin]::mouse_event($Flags["${b}up"], 0, 0, 0, [UIntPtr]::Zero)
      }
      'down' { [RhWin]::mouse_event($Flags.leftdown, 0, 0, 0, [UIntPtr]::Zero) }
      'up' { [RhWin]::mouse_event($Flags.leftup, 0, 0, 0, [UIntPtr]::Zero) }
      'wheel' { [RhWin]::mouse_event($Flags.wheel, 0, 0, [int]$req.delta, [UIntPtr]::Zero) }
      'keys' { [System.Windows.Forms.SendKeys]::SendWait([string]$req.keys) }
      default { throw "unknown op $($req.op)" }
    }
    $json = ConvertTo-Json -InputObject @{ ok = $true; result = $result } -Compress -Depth 6
  } catch {
    $json = ConvertTo-Json -InputObject @{ ok = $false; error = $_.Exception.Message } -Compress
  }
  [Console]::Out.WriteLine($json)
  [Console]::Out.Flush()
}

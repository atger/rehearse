# Windows apps

> **Untested.** Windows support is written but hasn't been run end to end yet. Reports and fixes are very welcome.

Windows apps run in a Windows VM, using [dockur/windows](https://github.com/dockur/windows), with the same sandbox agent as the Linux sandbox. The agent reads the UI through UI Automation, drives the mouse and keyboard through Win32, and records the screen with FFmpeg.

## Requirements

- A **Linux** host with KVM (`/dev/kvm`). Docker Desktop on macOS or Windows can't run it, and neither can most cloud VMs without nested virtualization.
- About 6 GB of RAM and 64 GB of disk for the VM.
- A Windows licence, as for any Windows install. dockur/windows downloads Windows from Microsoft.

## Setup

1. Stage the sandbox agent for the VM (needs Node.js 22 on the host):

   ```bash
   make windows-agent
   ```

   This builds the agent into `sandbox/windows/oem/agent`. dockur/windows copies `sandbox/windows/oem` into the VM and runs its `install.bat` once Windows is installed.

2. Start the VM:

   ```bash
   docker compose --profile windows up -d windows
   ```

   The first start downloads and installs Windows, which takes 15 to 30 minutes. Watch it at <http://localhost:8006>. After installing, `install.bat` downloads Node.js and FFmpeg, opens port 7070, turns off sleep, the lock screen and notifications, and starts the agent at every logon. Its log is `C:\rehearse\setup.log` in the VM.

3. Point rehearse at it. In `.env`:

   ```bash
   WINDOWS_SANDBOX_URL=http://windows:7070
   ```

   Then `docker compose up -d app`. The setup panel shows **Windows sandbox: Running** once the agent answers.

4. Set the VM's display to 1920 × 1080 (Settings → System → Display) for full-HD demos. The agent uses whatever size the screen is.

## Adding a Windows app

Add an app and choose **Windows app**:

- **Download URL**: an `.msi`, a `.zip`, or an `.exe`.
  - `.msi` installs silently. Also set **Program to run**, e.g. `C:\Program Files\MyApp\myapp.exe`.
  - `.zip` is unpacked; rehearse looks for the program inside, or uses **Program to run** (a path inside the archive).
  - `.exe` is run as is: a portable app, or an installer the agent clicks through as part of the demo.
- **Program to run** alone (no URL) runs a program that's already in the VM.

In a storyboard file, use `kind: windows`.

## Troubleshooting

- **The setup panel says the Windows sandbox isn't reachable.** Check that the agent runs: in the VM, open `C:\rehearse\agent.log`. Check that `install.bat` finished: `C:\rehearse\setup.log`. If `sandbox/windows/oem/agent` was empty when the VM was created, run `make windows-agent`, copy that folder to `C:\OEM\agent` in the VM, and run `C:\OEM\install.bat` as an administrator.
- **The VM boots but port 7070 doesn't answer.** The Compose file forwards it with `USER_PORTS`. If you changed dockur/windows's network settings, forward 7070 yourself.
- **Clicks land in the wrong place.** Display scaling other than 100% can offset coordinates. Set scaling to 100%.

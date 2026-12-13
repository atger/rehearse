# Installation videos (Linux)

A normal desktop-app demo starts with the app already installed and open. An installation video has to show the install itself: finding the download, installing it and opening the app for the first time. For that, add the app as a **Linux computer**.

## How it works

The video starts on a fresh Linux desktop (Ubuntu with Xfce): a panel with the Applications menu, Firefox, a file manager and a terminal. Nothing else is installed. The agent does everything on camera, as a new user would.

Every rehearsal and every recording starts from the same clean machine. Software installed by the previous session is removed, the home folder (with Downloads and settings) is restored, and its programs are stopped.

## Adding one

In the dashboard, add an app and choose **Linux computer (installation video)**:

- **Start page** (optional): a page Firefox opens at the start, such as your download page. Leave it empty to start at the bare desktop.
- **Notes for the agent** (optional): anything the agent should know, such as which download to pick.

Then write the goal as the whole journey, for example: *"Download Axon for Linux from the download page, install the .deb and open Axon."*

In a storyboard file:

```yaml
app:
  name: Axon
  kind: computer
  url: https://example.com/download # optional start page
```

## Slow steps

Downloads and installs take as long as they take. The agent ends each slow step with a `wait` step that names text which appears when it's done:

```yaml
- kind: type
  label: Terminal
  text: sudo apt install -y ~/Downloads/axon_1.4.2_amd64.deb
- kind: key
  text: Enter
- kind: wait
  text: Setting up axon # waits until this appears on screen (5 minutes at most)
  wait_ms: 600000 # optional: a longer limit
```

Text is matched against everything rehearse can read on screen: buttons and labels, terminal output and window titles. Replays wait the same way, so a slower network doesn't break a recording.

## Installing packages

`sudo` works without a password inside the sandbox, so `sudo apt install ./app.deb` installs a package and its dependencies from the network. apt's package lists are part of the image, so no `apt update` is needed first. Over time the lists go stale; if apt can't find a dependency, the agent can run `sudo apt update`, or rebuild the sandbox image.

## Limits

- **AppImages on Apple Silicon.** On an ARM machine, x64 apps run through emulation, and an AppImage can't start itself under emulation. Use the app's `.deb` or `.tar.gz` for installation videos on those machines; AppImages work on x64 machines.
- **Apps without accessibility data**, such as Tauri apps, are operated by screen position. Wait steps can still use their window title.
- **Long waits** stay in the video as they happened. Trim them in an editor if needed.
- **Windows and macOS** installation videos need a virtual machine of that system. Windows support is planned on top of the Windows sandbox ([windows.md](windows.md)).

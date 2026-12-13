# Desktop apps (Linux)

rehearse can demo Linux desktop apps as well as web apps. The sandbox downloads the app, installs it, runs it full screen on its virtual display, and the agent operates it the same way it operates a web page.

## Adding a desktop app

In the dashboard, add an app and choose **Linux desktop app**:

- **Download URL**: a direct link to the app's Linux build: an AppImage, `.deb`, `.tar.gz` / `.tgz` / `.tar.xz` / `.tar.bz2`, `.zip`, or a bare program. rehearse identifies the file by its contents, so links without an extension, such as `https://example.com/download?get=linux`, work too. A link to a download *page* doesn't: rehearse then stops with an error that lists the download links it found on the page.
- **Program to run** (optional): the path of the program inside the download, e.g. `bin/myapp`. rehearse usually finds it: an AppImage's `AppRun`, the program named in a `.desktop` file, or the only executable near the top of the archive. You can also give a program that's already in the sandbox and leave the download URL empty.

In a storyboard file:

```yaml
app:
  name: My App
  kind: desktop
  url: https://example.com/downloads/myapp-1.4.2-x86_64.AppImage
  launch: "" # optional
```

Downloads are cached in the sandbox by URL, so recording again doesn't download again. A new version needs a new URL (most release URLs contain the version).

## Apps built for another CPU (x64 apps on Apple Silicon)

The sandbox runs on your machine's CPU. Most Linux apps are built only for x64 (`x86_64`, `amd64`), so on an Apple Silicon Mac or another ARM machine rehearse stops with "the app is built for x86_64, but the sandbox runs on arm64". To run it anyway, run the sandbox as x64 through emulation:

1. On a Mac with Colima, turn on Rosetta, which is far faster than the default emulator (this restarts your containers):

   ```sh
   colima stop
   colima start --vm-type vz --vz-rosetta
   ```

   Docker Desktop: enable "Use Rosetta for x86_64/amd64 emulation on Apple Silicon" in Settings, General.

2. Add `SANDBOX_PLATFORM=linux/amd64` to `.env` and rebuild the sandbox:

   ```sh
   docker compose up -d --build sandbox
   ```

Web demos keep working in an x64 sandbox, a little slower. To go back, remove the line and run the same command.

## How the agent sees the app

The sandbox reads the app's UI through AT-SPI, the Linux accessibility API, and gives the model a numbered list of buttons, fields, menu items and so on, plus a screenshot. GTK and Qt apps expose this by default; Electron apps usually do too (rehearse starts them with accessibility turned on).

Apps that expose no accessibility data still work: the model then clicks by position in the screenshot. These demos are less robust when the app's layout changes, because replay can't find the element by name.

Storyboard steps for desktop apps use selectors like `role=push button[name="Save"]`, with the position as a fallback.

Apps on your own machine (a download served locally) are reachable from the sandbox at `http://host.docker.internal:PORT`.

## Limits

- The sandbox image includes common libraries for GTK and Electron apps. An app that needs other system libraries fails to start, and the error shows its last output lines. Add the packages to `sandbox/Dockerfile` and rebuild.
- The app runs as an unprivileged user. Installers that need root, and `.deb` packages that rely on install scripts, may not work; rehearse unpacks `.deb` files instead of installing them.
- There is no window manager. Dialogs open where the app puts them, and each window is moved to cover the screen.
- Electron apps are started with `--no-sandbox`, because Chromium's sandbox doesn't work inside a container.

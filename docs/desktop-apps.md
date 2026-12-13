# Desktop apps (Linux)

rehearse can demo Linux desktop apps as well as web apps. The sandbox downloads the app, installs it, runs it full screen on its virtual display, and the agent operates it the same way it operates a web page.

## Adding a desktop app

In the dashboard, add an app and choose **Linux desktop app**:

- **Download URL**: where to get the app. Supported: `.AppImage`, `.deb`, `.tar.gz` / `.tgz` / `.tar.xz` / `.tar.bz2`, `.zip`, or a bare executable.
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

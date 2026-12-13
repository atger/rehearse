# rehearse sandbox: a virtual display with Chromium (web apps) or a Linux
# desktop app, the rehearse sandbox agent (drives the app, records the
# screen) and a noVNC live view.
#
# PLAYWRIGHT_VERSION must match playwright-core in sandbox/agent/package.json,
# so the browsers in the base image fit the library.
ARG PLAYWRIGHT_VERSION=1.64.1

FROM mcr.microsoft.com/playwright:v${PLAYWRIGHT_VERSION}-noble AS build
WORKDIR /src
COPY sandbox/agent/package.json sandbox/agent/package-lock.json ./
RUN npm ci
COPY sandbox/agent/tsconfig.json ./
COPY sandbox/agent/src ./src
RUN npm run build && npm prune --omit=dev

FROM mcr.microsoft.com/playwright:v${PLAYWRIGHT_VERSION}-noble
# Firefox comes from Mozilla's apt repository: Ubuntu's package installs a
# snap, and snaps don't run in containers.
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl gnupg \
 && install -d -m 0755 /etc/apt/keyrings \
 && curl -fsSL https://packages.mozilla.org/apt/repo-signing-key.gpg -o /etc/apt/keyrings/packages.mozilla.org.asc \
 && echo "deb [signed-by=/etc/apt/keyrings/packages.mozilla.org.asc] https://packages.mozilla.org/apt mozilla main" \
      > /etc/apt/sources.list.d/mozilla.list \
 && printf 'Package: *\nPin: origin packages.mozilla.org\nPin-Priority: 1000\n' > /etc/apt/preferences.d/mozilla \
 && apt-get update \
 && apt-get install -y --no-install-recommends \
      xvfb x11vnc novnc websockify ffmpeg \
      dmz-cursor-theme \
      xdotool x11-xserver-utils dbus-x11 at-spi2-core python3-gi gir1.2-atspi-2.0 \
      libgtk-3-0t64 libnss3 libasound2t64 libgbm1 xz-utils bzip2 squashfs-tools \
      xfwm4 xfce4-panel xfdesktop4 xfce4-settings xfconf thunar xfce4-terminal \
      elementary-xfce-icon-theme greybird-gtk-theme fonts-dejavu-core \
      firefox wmctrl sudo xdg-utils desktop-file-utils \
 && mkdir -p /recordings && chown pwuser /recordings
# Computer mode (installation videos):
# - the Xfce panel starts with its default layout instead of asking;
# - Firefox skips its first-run pages and prompts;
# - pwuser can install software with sudo (inside this container only);
# - the list of installed packages, so each session can remove what the
#   last one installed. apt's package lists stay, so "apt install ./app.deb"
#   works without "apt update" first.
COPY sandbox/firefox-policies.json /etc/firefox/policies/policies.json
RUN cp /etc/xdg/xfce4/panel/default.xml /etc/xdg/xfce4/xfconf/xfce-perchannel-xml/xfce4-panel.xml \
 && echo 'pwuser ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/rehearse && chmod 0440 /etc/sudoers.d/rehearse \
 && mkdir -p /etc/rehearse \
 && dpkg-query -W -f '${Package}\n' | sort > /etc/rehearse/packages.baseline
WORKDIR /opt/rehearse-sandbox
COPY --from=build /src/package.json ./
COPY --from=build /src/node_modules ./node_modules
COPY --from=build /src/dist ./dist
COPY sandbox/agent/atspi.py ./atspi.py
COPY sandbox/entrypoint.sh /usr/local/bin/entrypoint.sh
USER pwuser
# XDG_RUNTIME_DIR keeps sockets (the accessibility bus) out of the home
# folder, which computer mode resets between sessions.
# XCURSOR_*: a large, clear pointer, so viewers can follow it in a 1080p
# video (X's default is a small 16 px arrow).
ENV DISPLAY=:99 \
    XDG_RUNTIME_DIR=/tmp/runtime-pwuser \
    XCURSOR_THEME=DMZ-White \
    XCURSOR_SIZE=48 \
    SCREEN_SIZE=1920x1080 \
    RECORDINGS_DIR=/recordings
# 6080 noVNC live view, 7070 sandbox agent
EXPOSE 6080 7070
HEALTHCHECK --interval=15s --timeout=3s CMD curl -fsS http://127.0.0.1:7070/health || exit 1
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]

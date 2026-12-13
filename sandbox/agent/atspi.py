#!/usr/bin/env python3
"""Lists the visible UI elements of desktop apps through AT-SPI (the Linux
accessibility API) as JSON, for the rehearse sandbox agent."""
import json
import sys

import gi

gi.require_version("Atspi", "2.0")
from gi.repository import Atspi  # noqa: E402

INTERACTIVE = {
    "push button", "toggle button", "check box", "radio button", "menu item", "menu",
    "check menu item", "radio menu item", "combo box", "text", "entry", "password text",
    "link", "list item", "page tab", "spin button", "slider", "tree item", "table cell",
    "icon", "tool bar", "button", "editbar", "terminal", "document web", "heading",
}
MAX = 400


def text_of(node, tail=False):
    """The element's text; with tail, the last lines (terminal output)."""
    try:
        t = node.get_text_iface()
        if t is None:
            return ""
        if not tail:
            return Atspi.Text.get_text(t, 0, 200) or ""
        n = Atspi.Text.get_character_count(t)
        text = Atspi.Text.get_text(t, max(0, n - 4000), n) or ""
        lines = [line.rstrip() for line in text.splitlines() if line.strip()]
        return "\n".join(lines[-12:])
    except Exception:
        return ""


def main():
    out = []
    desktop = Atspi.get_desktop(0)

    def walk(node, depth):
        if depth > 60 or len(out) >= MAX or node is None:
            return
        try:
            role = node.get_role_name()
            name = node.get_name() or ""
            states = node.get_state_set()
            showing = states.contains(Atspi.StateType.SHOWING) and states.contains(Atspi.StateType.VISIBLE)
        except Exception:
            return
        if depth > 1 and not showing:
            return
        if role in INTERACTIVE:
            try:
                comp = node.get_component_iface()
                ext = Atspi.Component.get_extents(comp, Atspi.CoordType.SCREEN) if comp else None
            except Exception:
                ext = None
            if ext and ext.width > 1 and ext.height > 1 and ext.x > -10000:
                item = {"role": role, "name": name.strip()[:80], "x": ext.x, "y": ext.y, "w": ext.width, "h": ext.height}
                if role in ("text", "entry", "password text", "combo box", "spin button"):
                    item["value"] = "" if role == "password text" else text_of(node)[:40]
                elif role == "terminal":
                    # The last lines, so the agent can read command output.
                    item["value"] = text_of(node, tail=True)[-1500:]
                if states.contains(Atspi.StateType.CHECKABLE):
                    item["checked"] = states.contains(Atspi.StateType.CHECKED)
                if not states.contains(Atspi.StateType.ENABLED):
                    item["disabled"] = True
                out.append(item)
        try:
            n = node.get_child_count()
        except Exception:
            return
        for i in range(min(n, 500)):
            try:
                walk(node.get_child_at_index(i), depth + 1)
            except Exception:
                pass

    for i in range(desktop.get_child_count()):
        walk(desktop.get_child_at_index(i), 0)
    json.dump(out, sys.stdout)


if __name__ == "__main__":
    main()

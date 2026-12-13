// Functions that run inside the page through page.evaluate. Each must be
// self-contained: Playwright serialises the function source, so it cannot
// use anything defined outside its own body.

// collectElements numbers the visible interactive elements (data-rh-id) and
// returns one line per element, plus headings for context:
//
//   [3] button "New invoice" @(812,140)
//   [4] textbox "Customer" value="" @(400,310)
//   # Invoices
export function collectElements(): string {
  const interactive = [
    "a[href]", "button", "input:not([type=hidden])", "select", "textarea", "summary", "label",
    "[role=button]", "[role=link]", "[role=tab]", "[role=menuitem]", "[role=checkbox]",
    "[role=radio]", "[role=switch]", "[role=option]", "[role=combobox]", "[role=textbox]",
    "[contenteditable=''], [contenteditable=true]", "[onclick]", "[tabindex]:not([tabindex='-1'])",
  ].join(",");

  const clean = (s: string | null | undefined, n = 80) => (s ?? "").replace(/\s+/g, " ").trim().slice(0, n);

  const roleOf = (el: Element): string => {
    const explicit = el.getAttribute("role");
    if (explicit) return explicit;
    const tag = el.tagName.toLowerCase();
    if (tag === "a") return "link";
    if (tag === "select") return "combobox";
    if (tag === "textarea") return "textbox";
    if (tag === "summary") return "button";
    if (tag === "input") {
      const type = (el as HTMLInputElement).type;
      if (["button", "submit", "reset", "image"].includes(type)) return "button";
      if (type === "checkbox" || type === "radio") return type;
      if (type === "range") return "slider";
      return "textbox";
    }
    if ((el as HTMLElement).isContentEditable) return "textbox";
    return tag;
  };

  const nameOf = (el: Element): string => {
    const aria = el.getAttribute("aria-label");
    if (aria) return clean(aria);
    const labelledBy = el.getAttribute("aria-labelledby");
    if (labelledBy) {
      const text = labelledBy.split(/\s+/).map((id) => document.getElementById(id)?.textContent ?? "").join(" ");
      if (clean(text)) return clean(text);
    }
    const input = el as HTMLInputElement;
    if (input.labels && input.labels.length > 0) return clean(input.labels[0].textContent);
    const text = clean((el as HTMLElement).innerText);
    if (text) return text;
    return clean(
      el.getAttribute("placeholder") || el.getAttribute("title") || el.getAttribute("alt") ||
        (input.type === "submit" ? input.value : "") || el.getAttribute("name"),
    );
  };

  const visible = (el: Element): DOMRect | undefined => {
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) return undefined;
    if (r.bottom < 0 || r.right < 0 || r.top > innerHeight || r.left > innerWidth) return undefined;
    const style = getComputedStyle(el);
    // opacity is not checked: custom checkboxes are often invisible inputs under a styled label.
    if (style.visibility === "hidden" || style.display === "none") return undefined;
    return r;
  };

  document.querySelectorAll("[data-rh-id]").forEach((el) => el.removeAttribute("data-rh-id"));
  const lines: string[] = [];
  let next = 1;
  const walker = document.createTreeWalker(document.body ?? document.documentElement, NodeFilter.SHOW_ELEMENT);
  for (let node = walker.currentNode as Element | null; node; node = walker.nextNode() as Element | null) {
    const tag = node.tagName;
    if (/^H[1-3]$/.test(tag) && visible(node)) {
      const text = clean((node as HTMLElement).innerText);
      if (text) lines.push(`${"#".repeat(Number(tag[1]))} ${text}`);
      continue;
    }
    if (!node.matches(interactive)) continue;
    // Skip elements nested in an interactive element already listed.
    if (node.parentElement?.closest("[data-rh-id]")) continue;
    const r = visible(node);
    if (!r) continue;
    const id = String(next++);
    node.setAttribute("data-rh-id", id);
    let line = `[${id}] ${roleOf(node)} "${nameOf(node)}"`;
    const input = node as HTMLInputElement;
    if (["INPUT", "TEXTAREA", "SELECT"].includes(tag)) {
      if (input.type === "checkbox" || input.type === "radio") line += input.checked ? " checked" : " unchecked";
      else if (input.type !== "password") line += ` value="${clean(input.value, 40)}"`;
    }
    if ((node as HTMLButtonElement).disabled) line += " disabled";
    line += ` @(${Math.round(r.x + r.width / 2)},${Math.round(r.y + r.height / 2)})`;
    lines.push(line);
    if (next > 400) {
      lines.push("…more elements not listed");
      break;
    }
  }
  return lines.join("\n");
}

// selectorCandidates returns Playwright selectors for an element, most
// stable first. The caller keeps the first that matches only this element.
export function selectorCandidates(el: Element): string[] {
  const out: string[] = [];
  const q = (s: string) => JSON.stringify(s);
  const clean = (s: string | null | undefined) => (s ?? "").replace(/\s+/g, " ").trim();

  for (const attr of ["data-testid", "data-test", "data-cy", "data-qa"]) {
    const v = el.getAttribute(attr);
    if (v) out.push(`[${attr}=${q(v)}]`);
  }
  // IDs that look generated (long digit runs, framework prefixes) change between loads.
  const id = el.id;
  if (id && !/\d{3,}|^(ember|react|radix|headlessui|mui|:r)/i.test(id)) out.push(`#${CSS.escape(id)}`);

  const role = el.getAttribute("role") ?? {
    A: "link", BUTTON: "button", SELECT: "combobox", TEXTAREA: "textbox", SUMMARY: "button",
  }[el.tagName] ?? (el.tagName === "INPUT"
    ? (["button", "submit", "reset"].includes((el as HTMLInputElement).type) ? "button"
      : ["checkbox", "radio"].includes((el as HTMLInputElement).type) ? (el as HTMLInputElement).type : "textbox")
    : "");
  const aria = clean(el.getAttribute("aria-label"));
  const input = el as HTMLInputElement;
  const label = input.labels && input.labels.length > 0 ? clean(input.labels[0].textContent) : "";
  const text = clean((el as HTMLElement).innerText).slice(0, 80);
  const name = aria || label || text;
  if (role && name) out.push(`role=${role}[name=${q(name)}]`);
  if (aria) out.push(`[aria-label=${q(aria)}]`);
  const fieldName = el.getAttribute("name");
  if (fieldName) out.push(`${el.tagName.toLowerCase()}[name=${q(fieldName)}]`);
  const placeholder = el.getAttribute("placeholder");
  if (placeholder) out.push(`[placeholder=${q(placeholder)}]`);
  if (text && text.length <= 50) out.push(`text=${q(text)}`);

  // Last resort: a CSS path from the nearest ancestor with an ID.
  const parts: string[] = [];
  for (let node: Element | null = el; node && node !== document.documentElement; node = node.parentElement) {
    if (node.id && node !== el && !/\d{3,}/.test(node.id)) {
      parts.unshift(`#${CSS.escape(node.id)}`);
      break;
    }
    const parent: Element | null = node.parentElement;
    const tag = node.tagName.toLowerCase();
    const same = parent ? Array.from(parent.children).filter((c) => c.tagName === node!.tagName) : [];
    parts.unshift(same.length > 1 ? `${tag}:nth-of-type(${same.indexOf(node) + 1})` : tag);
  }
  out.push(`css=${parts.join(" > ")}`);
  return out;
}

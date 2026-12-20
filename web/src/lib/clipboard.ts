// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

/**
 * Copies text, also on plain-HTTP intranet consoles. navigator.clipboard only
 * exists in secure contexts (HTTPS or localhost), so an install opened as
 * http://10.x.x.x:8080 has none; fall back to a hidden textarea and
 * execCommand("copy"), which still works from a click handler.
 */
export async function copyText(text: string): Promise<void> {
  if (typeof navigator !== "undefined" && navigator.clipboard?.writeText && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text)
      return
    } catch {
      // Denied permission or lost focus: try the legacy path below.
    }
  }
  legacyCopy(text)
}

function legacyCopy(text: string) {
  const active = document.activeElement as HTMLElement | null
  // Inside a modal dialog the focus trap pulls focus back from anything outside
  // it, so the textarea has to live inside the dialog to be selectable.
  const host = active?.closest<HTMLElement>("[role=dialog], [role=alertdialog]") ?? document.body
  const ta = document.createElement("textarea")
  ta.value = text
  ta.setAttribute("readonly", "")
  ta.setAttribute("aria-hidden", "true")
  ta.style.cssText = "position:fixed;top:0;left:0;width:1px;height:1px;padding:0;border:0;opacity:0;pointer-events:none"
  host.appendChild(ta)
  try {
    ta.focus({ preventScroll: true })
    ta.select()
    ta.setSelectionRange(0, text.length)
    if (!document.execCommand("copy")) throw new Error("copy command was rejected")
  } finally {
    ta.remove()
    active?.focus({ preventScroll: true })
  }
}

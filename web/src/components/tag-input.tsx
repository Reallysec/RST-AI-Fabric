// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { XIcon } from "lucide-react"
import { useState, type KeyboardEvent } from "react"

import { Badge } from "@/components/reui/badge"
import { Input } from "@/components/ui/input"

/**
 * Free-text tags: Enter or comma (also the full-width "，") adds, Backspace on an
 * empty draft removes the last. A draft that fails `pattern` stays in the field,
 * marked invalid, instead of silently disappearing.
 */
export function TagInput({
  id,
  value,
  onChange,
  placeholder,
  removeLabel,
  pattern,
  mono = true,
}: {
  id: string
  value: string[]
  onChange: (value: string[]) => void
  placeholder?: string
  removeLabel: (tag: string) => string
  /** Tags not matching are kept as an invalid draft. */
  pattern?: RegExp
  mono?: boolean
}) {
  const [draft, setDraft] = useState("")
  const invalid = Boolean(pattern && draft.trim() && !pattern.test(draft.trim()))

  function commit() {
    const next = draft.trim()
    if (invalid) return
    if (next && !value.includes(next)) onChange([...value, next])
    setDraft("")
  }

  function onKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === "Enter" || e.key === "," || e.key === "，") {
      e.preventDefault()
      commit()
    } else if (e.key === "Backspace" && draft === "" && value.length > 0) {
      onChange(value.slice(0, -1))
    }
  }

  return (
    <div className="flex flex-col gap-2">
      {value.length > 0 ? (
        <div className="flex flex-wrap gap-1.5">
          {value.map((tag) => (
            <Badge key={tag} variant="secondary" className={mono ? "font-mono" : undefined}>
              {tag}
              <button
                type="button"
                className="hover:text-foreground -mr-0.5 transition-colors"
                aria-label={removeLabel(tag)}
                onClick={() => onChange(value.filter((x) => x !== tag))}
              >
                <XIcon className="size-3" aria-hidden="true" />
              </button>
            </Badge>
          ))}
        </div>
      ) : null}
      <Input
        id={id}
        value={draft}
        placeholder={placeholder}
        onChange={(e) => setDraft(e.target.value)}
        onKeyDown={onKeyDown}
        onBlur={commit}
        aria-invalid={invalid || undefined}
        className={mono ? "font-mono" : undefined}
      />
    </div>
  )
}

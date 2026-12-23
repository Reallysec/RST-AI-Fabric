// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// The cards of the content-safety tab edit sections of one setting and share one save bar.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react"
import { toast } from "sonner"

import { SaveBar } from "@/components/save-bar"
import { api, queryKeys, type ContentSafety } from "@/lib/api"
import { t } from "@/lib/strings"

type Section = { save: () => Promise<unknown>; discard: () => void }
type Report = (id: string, state: "clean" | "dirty" | "invalid", section: Section | null) => void

const TITLES: Record<string, string> = {
  content: t.settings.contentTitle,
  pii: t.settings.piiTitle,
  injection: t.settings.injectionTitle,
  moderation: t.settings.moderationTitle,
}

const SectionsContext = createContext<Report>(() => {})

export function SafetySections({ children }: { children: ReactNode }) {
  const sections = useRef(new Map<string, Section>())
  const [states, setStates] = useState<Record<string, "clean" | "dirty" | "invalid">>({})
  const report = useCallback<Report>((id, state, section) => {
    if (section) sections.current.set(id, section)
    else sections.current.delete(id)
    setStates((s) => ((s[id] ?? "clean") === state ? s : { ...s, [id]: state }))
  }, [])
  const changed = Object.keys(states).filter((id) => states[id] !== "clean")

  const save = useMutation({
    // One after the other: each write also sends the keyword switch and list as stored.
    mutationFn: async () => {
      for (const id of changed) await sections.current.get(id)?.save()
    },
    onSuccess: () => toast.success(t.settings.contentSaved),
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })
  const invalid = changed.filter((id) => states[id] === "invalid")

  return (
    <SectionsContext value={report}>
      <form
        noValidate
        className="flex flex-col gap-6"
        data-testid="content-safety-tab"
        onSubmit={(e) => {
          e.preventDefault()
          if (changed.length > 0 && invalid.length === 0 && !save.isPending) save.mutate()
        }}
      >
        {children}
        {changed.length > 0 ? (
          <SaveBar
            testId="content-save-bar"
            pending={save.isPending}
            problem={invalid.length > 0 ? t.settings.fixFirst(invalid.map((id) => TITLES[id]).join(" · ")) : undefined}
            onDiscard={() => changed.forEach((id) => sections.current.get(id)?.discard())}
          />
        ) : null}
      </form>
    </SectionsContext>
  )
}

/**
 * One section of the content-safety setting: a draft that follows the server
 * while it has no unsaved edits, saved without touching the other sections.
 */
export function useSafetySection<T extends object>(
  id: string,
  pick: (data: ContentSafety) => T,
  toInput: (draft: T, stored: ContentSafety) => Partial<ContentSafety>,
  check: { invalid?: (draft: T, stored: ContentSafety) => boolean; dirty?: (draft: T, base: T) => boolean } = {}
) {
  const queryClient = useQueryClient()
  const report = useContext(SectionsContext)
  const current = useQuery({ queryKey: queryKeys.contentSafety, queryFn: api.contentSafety.get })
  const [state, setState] = useState<{ draft: T; base: T } | null>(null)
  const draft = state?.draft ?? null
  const isDirty = ({ draft, base }: { draft: T; base: T }) =>
    JSON.stringify(draft) !== JSON.stringify(base) && (check.dirty?.(draft, base) ?? true)

  useEffect(() => {
    const data = current.data
    if (!data) return
    const next = pick(data)
    // Saving another section must not wipe unsaved edits here.
    setState((s) => (s && isDirty(s) ? s : { draft: next, base: next }))
    // Only server data changes should trigger a reset, not editing.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [current.data])

  const status = !state || !current.data || !isDirty(state) ? "clean" : check.invalid?.(state.draft, current.data) ? "invalid" : "dirty"
  useEffect(() => {
    report(id, status, {
      save: async () => {
        if (!state) return
        // Read now: a section saved just before may have changed it.
        const stored = queryClient.getQueryData<ContentSafety>(queryKeys.contentSafety)!
        const { enabled, action, words } = stored
        const saved = await api.contentSafety.update({ enabled, action, words, ...toInput(state.draft, stored) })
        const next = pick(saved)
        setState({ draft: next, base: next })
        queryClient.setQueryData(queryKeys.contentSafety, saved)
      },
      // To what is stored now, which someone else may have changed since this draft began.
      discard: () => {
        if (!current.data) return
        const next = pick(current.data)
        setState({ draft: next, base: next })
      },
    })
  })
  useEffect(() => () => report(id, "clean", null), [id, report])

  const set = (patch: Partial<T>) => setState((s) => s && { ...s, draft: { ...s.draft, ...patch } })
  return { current, draft, set }
}

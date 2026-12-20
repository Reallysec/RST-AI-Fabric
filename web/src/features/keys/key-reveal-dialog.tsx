// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation } from "@tanstack/react-query"
import { useState, type FormEvent } from "react"

import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Field, FieldError, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { api, type Key, type User } from "@/lib/api"
import { t } from "@/lib/strings"

/** How the signed-in user confirms their identity (mirrors the server). */
function proofKind(user: User | undefined): "password" | "code" | "none" {
  if (!user || user.auth_source === "local" || user.auth_source === "ldap") return "password"
  return user.mfa_enabled ? "code" : "none"
}

type Props = {
  keyItem: Key | null
  user: User | undefined
  onClose: () => void
  onRevealed: (secret: string, key: Key) => void
}

/**
 * Asks the user to confirm their identity, then fetches the key's secret
 * again. The secret is handed to onRevealed and never kept here.
 */
export function KeyRevealDialog({ keyItem, ...rest }: Props) {
  return (
    <Dialog
      open={keyItem !== null}
      onOpenChange={(open) => {
        if (!open) rest.onClose()
      }}
    >
      <DialogContent className="sm:max-w-md">
        {/* Keyed so every key starts with an empty field and no old error. */}
        {keyItem ? <RevealForm key={keyItem.id} keyItem={keyItem} {...rest} /> : null}
      </DialogContent>
    </Dialog>
  )
}

function RevealForm({ keyItem, user, onClose, onRevealed }: Props & { keyItem: Key }) {
  const kind = proofKind(user)
  const [value, setValue] = useState("")

  const reveal = useMutation({
    mutationFn: () =>
      api.keys.reveal(
        keyItem.id,
        kind === "password" ? { password: value } : kind === "code" ? { code: value } : {}
      ),
    onSuccess: ({ secret }) => {
      setValue("")
      onRevealed(secret, keyItem)
    },
    // Shown under the field; skip the global failure toast.
    onError: () => {},
  })

  const ready = kind === "code" ? value.length === 6 : kind === "none" || value !== ""
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (ready) reveal.mutate()
  }

  const label =
    kind === "code"
      ? t.keys.reveal.code
      : user?.auth_source === "ldap"
        ? t.keys.reveal.ldapPassword
        : t.keys.reveal.password
  const invalid = reveal.error ? true : undefined

  return (
    <form onSubmit={submit} className="flex flex-col gap-4">
      <DialogHeader>
        <DialogTitle>{t.keys.reveal.title(keyItem.name)}</DialogTitle>
        <DialogDescription>
          {kind === "none" ? t.keys.reveal.descriptionSso : t.keys.reveal.description}
        </DialogDescription>
      </DialogHeader>

      {kind !== "none" ? (
        <Field className="gap-2" data-invalid={invalid}>
          <FieldLabel htmlFor="key-reveal-proof">{label}</FieldLabel>
          {kind === "code" ? (
            <Input
              id="key-reveal-proof"
              inputMode="numeric"
              autoComplete="one-time-code"
              maxLength={6}
              placeholder="000000"
              value={value}
              onChange={(e) => setValue(e.target.value.replace(/\D/g, "").slice(0, 6))}
              aria-invalid={invalid}
              className="w-40 font-mono tracking-[0.3em]"
              autoFocus
            />
          ) : (
            <Input
              id="key-reveal-proof"
              type="password"
              autoComplete="current-password"
              value={value}
              onChange={(e) => setValue(e.target.value)}
              aria-invalid={invalid}
              autoFocus
            />
          )}
          {reveal.error ? <FieldError>{reveal.error.message}</FieldError> : null}
        </Field>
      ) : reveal.error ? (
        <FieldError>{reveal.error.message}</FieldError>
      ) : null}

      <DialogFooter>
        <Button type="button" variant="outline" onClick={onClose}>
          {t.common.cancel}
        </Button>
        <Button type="submit" disabled={reveal.isPending || !ready}>
          {reveal.isPending ? <Spinner data-icon="inline-start" /> : null}
          {t.keys.reveal.submit}
        </Button>
      </DialogFooter>
    </form>
  )
}

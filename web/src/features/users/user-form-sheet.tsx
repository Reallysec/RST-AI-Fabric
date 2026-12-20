// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQueryClient } from "@tanstack/react-query"
import { useEffect, useState, type FormEvent } from "react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
} from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import { Spinner } from "@/components/ui/spinner"
import { useAssignableRoles } from "@/hooks/use-assignable-roles"
import { ApiError, api, queryKeys, type Role, type User } from "@/lib/api"
import { t } from "@/lib/strings"

export type UserSheetMode = { kind: "create" } | { kind: "edit"; user: User } | { kind: "reset"; user: User }

const USERNAME_RE = /^[A-Za-z0-9._-]{3,64}$/
const ROLE_OPTIONS: { value: Role; label: string }[] = [
  { value: "admin", label: t.user.role.admin },
  { value: "viewer", label: t.user.role.viewer },
  { value: "auditor", label: t.user.role.auditor },
  { value: "member", label: t.user.role.member },
]

export function errorMessage(error: Error) {
  return error instanceof ApiError && error.code === "last_admin" ? t.users.lastAdmin : error.message
}

export function UserFormSheet({
  mode,
  onClose,
}: {
  mode: UserSheetMode | null
  onClose: () => void
}) {
  const queryClient = useQueryClient()
  const [username, setUsername] = useState("")
  const [password, setPassword] = useState("")
  const [role, setRole] = useState<Role>("viewer")
  const [touched, setTouched] = useState(false)
  const roles = useAssignableRoles(ROLE_OPTIONS, mode?.kind === "edit" ? mode.user.role : undefined)

  useEffect(() => {
    if (!mode) return
    setUsername(mode.kind === "create" ? "" : mode.user.username)
    setRole(mode.kind === "create" ? "viewer" : mode.user.role)
    setPassword("")
    setTouched(false)
  }, [mode])

  const save = useMutation({
    mutationFn: async () => {
      if (!mode) return
      if (mode.kind === "create") return api.users.create({ username, password, role })
      if (mode.kind === "edit") return api.users.update(mode.user.id, { role })
      return api.users.update(mode.user.id, { password })
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.users })
      toast.success(
        mode?.kind === "create"
          ? t.users.form.created
          : mode?.kind === "reset"
            ? t.users.form.passwordReset
            : t.users.form.updated
      )
      onClose()
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: errorMessage(error) }),
  })

  const needsUsername = mode?.kind === "create"
  const needsPassword = mode?.kind === "create" || mode?.kind === "reset"
  const needsRole = mode?.kind === "create" || mode?.kind === "edit"

  const usernameError =
    touched && needsUsername && !USERNAME_RE.test(username) ? t.users.form.usernameInvalid : null
  const passwordError =
    touched && needsPassword && password.length < 8 ? t.users.form.passwordTooShort : null

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setTouched(true)
    if (needsUsername && !USERNAME_RE.test(username)) return
    if (needsPassword && password.length < 8) return
    save.mutate()
  }

  const title =
    mode?.kind === "create"
      ? t.users.form.createTitle
      : mode?.kind === "reset"
        ? t.users.form.resetTitle(mode.user.username)
        : t.users.form.editTitle
  const description =
    mode?.kind === "reset" ? t.users.form.resetDescription : mode?.kind === "create" ? t.users.form.description : null

  return (
    <Sheet open={mode !== null} onOpenChange={(open) => !open && onClose()}>
      <SheetContent className="w-full gap-0 sm:max-w-md">
        <form onSubmit={handleSubmit} className="flex min-h-0 flex-1 flex-col" data-testid="user-form">
          <SheetHeader>
            <SheetTitle>{title}</SheetTitle>
            {description ? <SheetDescription>{description}</SheetDescription> : null}
          </SheetHeader>

          <div className="min-h-0 flex-1 overflow-y-auto px-4 py-2">
            <FieldGroup className="gap-5">
              {needsUsername ? (
                <Field className="gap-2" data-invalid={usernameError ? true : undefined}>
                  <FieldLabel htmlFor="user-username">{t.users.form.username}</FieldLabel>
                  <Input
                    id="user-username"
                    value={username}
                    placeholder={t.users.form.usernamePlaceholder}
                    onChange={(e) => setUsername(e.target.value.trim())}
                    aria-invalid={usernameError ? true : undefined}
                    autoComplete="off"
                    maxLength={64}
                    autoFocus
                  />
                  {usernameError ? (
                    <FieldError>{usernameError}</FieldError>
                  ) : (
                    <FieldDescription>{t.users.form.usernameInvalid}</FieldDescription>
                  )}
                </Field>
              ) : null}

              {needsPassword ? (
                <Field className="gap-2" data-invalid={passwordError ? true : undefined}>
                  <FieldLabel htmlFor="user-password">
                    {mode?.kind === "reset" ? t.users.form.newPassword : t.users.form.password}
                  </FieldLabel>
                  <Input
                    id="user-password"
                    type="password"
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    aria-invalid={passwordError ? true : undefined}
                    autoComplete="new-password"
                    autoFocus={mode?.kind === "reset"}
                  />
                  {passwordError ? <FieldError>{passwordError}</FieldError> : null}
                </Field>
              ) : null}

              {needsRole ? (
                <Field className="gap-2">
                  <FieldLabel id="user-role-label">{t.users.form.role}</FieldLabel>
                  {/* Each role states what it can do, so the choice needs no separate hint. */}
                  <RadioGroup
                    value={role}
                    onValueChange={(v) => setRole(v as Role)}
                    aria-labelledby="user-role-label"
                    className="gap-3"
                  >
                    {roles.map((o) => (
                      <Field key={o.value} orientation="horizontal" className="items-start gap-3">
                        <RadioGroupItem id={`user-role-${o.value}`} value={o.value} aria-describedby={`user-role-${o.value}-desc`} />
                        <FieldContent>
                          <FieldLabel htmlFor={`user-role-${o.value}`}>{o.label}</FieldLabel>
                          <FieldDescription id={`user-role-${o.value}-desc`} className="text-xs">
                            {t.users.form.roleHint[o.value]}
                          </FieldDescription>
                        </FieldContent>
                      </Field>
                    ))}
                  </RadioGroup>
                </Field>
              ) : null}
            </FieldGroup>
          </div>

          <SheetFooter className="flex-row justify-end gap-2 border-t">
            <Button type="button" variant="outline" onClick={onClose}>
              {t.common.cancel}
            </Button>
            <Button type="submit" disabled={save.isPending}>
              {save.isPending ? <Spinner data-icon="inline-start" /> : null}
              {mode?.kind === "create" ? t.common.create : t.common.save}
            </Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  )
}

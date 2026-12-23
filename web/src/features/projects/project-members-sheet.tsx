// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Trash2Icon, UserPlusIcon, UsersIcon } from "lucide-react"
import { useState, type FormEvent } from "react"
import { toast } from "sonner"

import { RegionError } from "@/components/region-error"
import { Badge } from "@/components/reui/badge"
import { Frame, FramePanel } from "@/components/reui/frame"
import { Button } from "@/components/ui/button"
import {
  Empty,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty"
import { Field, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { useCanWrite } from "@/hooks/use-can-write"
import { api, queryKeys, type Member, type Project, type ProjectRole } from "@/lib/api"
import { formatDate } from "@/lib/format"
import { projectName, t } from "@/lib/strings"

const ROLE_OPTIONS: { value: ProjectRole; label: string }[] = [
  { value: "member", label: t.projects.myRole.member },
  { value: "owner", label: t.projects.myRole.owner },
]

export function ProjectRoleBadge({ role }: { role: ProjectRole }) {
  return (
    <Badge variant={role === "owner" ? "primary-light" : "secondary"}>
      {t.projects.myRole[role]}
    </Badge>
  )
}

export function ProjectMembersSheet({
  project,
  onClose,
}: {
  project: Project | null
  onClose: () => void
}) {
  const queryClient = useQueryClient()
  const { user, isAdmin } = useCanWrite()
  const [username, setUsername] = useState("")
  const [role, setRole] = useState<ProjectRole>("member")

  const members = useQuery({
    queryKey: queryKeys.projectMembers(project?.id ?? ""),
    queryFn: () => api.projects.members(project!.id),
    enabled: project !== null,
  })
  const items = members.data?.items ?? []
  // Owner status comes from the list itself: my row with role "owner".
  const canManage =
    isAdmin || items.some((m) => m.user_id === user?.id && m.role === "owner")

  const onDone = (data?: { items: Member[] }) => {
    if (project && data) queryClient.setQueryData(queryKeys.projectMembers(project.id), data)
    else if (project)
      queryClient.invalidateQueries({ queryKey: queryKeys.projectMembers(project.id) })
  }
  const errorToast = (error: Error) =>
    toast.error(t.common.requestFailed, { description: error.message })

  const put = useMutation({
    mutationFn: (input: { username: string; role: ProjectRole }) =>
      api.projects.putMember(project!.id, input.username, input.role),
    onSuccess: (data) => {
      onDone(data)
      setUsername("")
      toast.success(t.projects.memberAdded)
    },
    onError: errorToast,
  })

  const remove = useMutation({
    mutationFn: (m: Member) => api.projects.removeMember(m.project_id, m.user_id),
    onSuccess: () => {
      onDone()
      toast.success(t.projects.memberRemoved)
    },
    onError: errorToast,
  })

  function handleAdd(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const name = username.trim()
    if (name) put.mutate({ username: name, role })
  }

  return (
    <Sheet open={project !== null} onOpenChange={(open) => !open && onClose()}>
      <SheetContent className="w-full gap-0 sm:max-w-lg">
        <SheetHeader>
          <SheetTitle>{project ? t.projects.membersTitle(projectName(project.id, project.name)) : ""}</SheetTitle>
          <SheetDescription>{t.projects.membersDescription}</SheetDescription>
        </SheetHeader>
        <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-4 py-2">
          {canManage ? (
            <form onSubmit={handleAdd} className="flex flex-col gap-3">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-[1fr_8rem]">
                <Field className="gap-2">
                  <FieldLabel htmlFor="member-username">{t.projects.memberUsername}</FieldLabel>
                  <Input
                    id="member-username"
                    value={username}
                    placeholder={t.projects.memberUsernamePlaceholder}
                    autoComplete="off"
                    onChange={(e) => setUsername(e.target.value)}
                  />
                </Field>
                <Field className="gap-2">
                  <FieldLabel htmlFor="member-role">{t.projects.memberRole}</FieldLabel>
                  <Select
                    value={role}
                    onValueChange={(v) => setRole(v as ProjectRole)}
                    items={ROLE_OPTIONS}
                  >
                    <SelectTrigger id="member-role" size="sm" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {ROLE_OPTIONS.map((o) => (
                        <SelectItem key={o.value} value={o.value}>
                          {o.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </Field>
              </div>
              <div>
                <Button type="submit" size="sm" disabled={!username.trim() || put.isPending}>
                  {put.isPending ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <UserPlusIcon data-icon="inline-start" aria-hidden="true" />
                  )}
                  {t.projects.memberAdd}
                </Button>
              </div>
            </form>
          ) : null}

          {members.isError ? (
            <RegionError error={members.error} onRetry={() => members.refetch()} />
          ) : members.isPending ? (
            <Skeleton className="h-32 w-full" />
          ) : items.length === 0 ? (
            <Empty className="border">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <UsersIcon aria-hidden="true" />
                </EmptyMedia>
                <EmptyTitle>{t.projects.membersEmpty}</EmptyTitle>
              </EmptyHeader>
            </Empty>
          ) : (
            <Frame dense className="w-full">
              {items.map((m) => (
                <FramePanel key={m.user_id} className="flex items-center justify-between gap-3">
                  <div className="flex min-w-0 flex-col gap-0.5">
                    <div className="flex min-w-0 items-center gap-1.5">
                      <span className="truncate text-sm font-medium">{m.username}</span>
                      <ProjectRoleBadge role={m.role} />
                    </div>
                    <span className="text-muted-foreground text-xs tabular-nums">
                      {t.projects.memberColumns.joined} {formatDate(m.created_at)}
                    </span>
                  </div>
                  {canManage ? (
                    <div className="flex shrink-0 items-center gap-1">
                      <Select
                        value={m.role}
                        onValueChange={(v) =>
                          v !== m.role && put.mutate({ username: m.username, role: v as ProjectRole })
                        }
                        items={ROLE_OPTIONS}
                      >
                        <SelectTrigger
                          size="sm"
                          className="w-24"
                          aria-label={t.projects.memberRole}
                        >
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          {ROLE_OPTIONS.map((o) => (
                            <SelectItem key={o.value} value={o.value}>
                              {o.label}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        aria-label={t.projects.memberRemove(m.username)}
                        disabled={remove.isPending}
                        onClick={() => remove.mutate(m)}
                      >
                        <Trash2Icon aria-hidden="true" />
                      </Button>
                    </div>
                  ) : null}
                </FramePanel>
              ))}
            </Frame>
          )}
        </div>
      </SheetContent>
    </Sheet>
  )
}

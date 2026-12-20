// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useQueries, useQuery } from "@tanstack/react-query"
import { useMemo } from "react"

import { api, queryKeys, type Key, type ProjectRole } from "@/lib/api"

/**
 * Role gates shared by every page. Only enterprise features also need a license
 * (src/ee/license/license-gate.tsx).
 *
 * - admin: reads and writes everything.
 * - viewer: reads everything, writes nothing.
 * - auditor: reads the audit log, call logs and usage, writes nothing; no upstreams or settings.
 * - member: sees only their projects; may create keys there and manage keys
 *   they created, or every key in a project they own.
 *
 * The server enforces all of this; the UI only hides what would fail.
 */
export function useCanWrite() {
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const user = me.data?.user
  const isAdmin = user?.role === "admin"
  const isMember = user?.role === "member"
  const isAuditor = user?.role === "auditor"

  // Members only get their own projects from /api/projects; their role in each
  // comes from the members list. Admins and viewers never need this.
  const projects = useQuery({
    queryKey: queryKeys.projects,
    queryFn: api.projects.list,
    enabled: isMember,
  })
  const projectIds = useMemo(
    () => (isMember ? (projects.data?.items ?? []).map((p) => p.id) : []),
    [isMember, projects.data]
  )
  const memberLists = useQueries({
    queries: projectIds.map((projectId) => ({
      queryKey: queryKeys.projectMembers(projectId),
      queryFn: () => api.projects.members(projectId),
      staleTime: 60_000,
    })),
  })
  const myProjectRoles = useMemo(() => {
    const roles: Record<string, ProjectRole> = {}
    projectIds.forEach((projectId, i) => {
      const mine = memberLists[i]?.data?.items.find((m) => m.user_id === user?.id)
      if (mine) roles[projectId] = mine.role
    })
    return roles
    // memberLists is a new array each render; key on its data instead.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [projectIds, user?.id, memberLists.map((q) => q.dataUpdatedAt).join(",")])

  /** Admin or owner of this project: may manage members and all its keys. */
  const isProjectOwner = (projectId: string) =>
    isAdmin || (isMember && myProjectRoles[projectId] === "owner")

  /** Edit/disable/delete one key. */
  const canManageKey = (key: Key) =>
    isAdmin ||
    (isMember && (myProjectRoles[key.project_id] === "owner" || key.created_by === user?.id))

  return {
    user,
    isAdmin,
    isMember,
    /** Model configuration (upstreams) is not shown to project members and auditors. */
    hidesModels: isMember || isAuditor,
    /** Admin-only configuration writes (models, projects, users …). */
    canWrite: isAdmin,
    /** May create keys (members within their projects). */
    canWriteKeys: isAdmin || isMember,
    myProjectRoles,
    isProjectOwner,
    canManageKey,
  }
}

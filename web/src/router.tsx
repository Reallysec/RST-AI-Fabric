// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import type { QueryClient } from "@tanstack/react-query"
import {
  createRootRouteWithContext,
  type ErrorComponentProps,
  createRoute,
  createRouter,
  lazyRouteComponent,
  Link,
  Outlet,
  redirect,
  useRouter,
} from "@tanstack/react-router"

import { AppShell } from "@/components/app-shell/app-shell"
import { Button } from "@/components/ui/button"
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@/components/ui/empty"
import { ee } from "@/ee-registry"
import { api, isUnauthorized, queryKeys } from "@/lib/api"
import { BrandingEffects } from "@/lib/branding"
import { t } from "@/lib/strings"

type RouterContext = { queryClient: QueryClient }

function NotFound() {
  return (
    <main data-testid="page-not-found">
      <Empty className="min-h-[60svh]">
        <EmptyHeader>
          <EmptyTitle role="heading" aria-level={1}>{t.errors.notFoundTitle}</EmptyTitle>
        </EmptyHeader>
        <EmptyContent>
          <Button nativeButton={false} render={<Link to="/" />}>
            {t.errors.backHome}
          </Button>
        </EmptyContent>
      </Empty>
    </main>
  )
}

// After an online upgrade the old page's lazy chunks are gone; only a reload helps.
const isChunkLoadError = (error: unknown) =>
  error instanceof Error &&
  /Failed to fetch dynamically imported module|Importing a module script failed|error loading dynamically imported module/i.test(
    error.message
  )

function RouteError({ error, reset }: ErrorComponentProps) {
  const router = useRouter()
  const retry = () => {
    if (isChunkLoadError(error)) {
      window.location.reload()
      return
    }
    void router.invalidate()
    reset()
  }
  return (
    <Empty className="min-h-[60svh]" data-testid="page-error">
      <EmptyHeader>
        <EmptyTitle role="heading" aria-level={1}>{t.errors.crashTitle}</EmptyTitle>
        <EmptyDescription>{error instanceof Error ? error.message : String(error)}</EmptyDescription>
      </EmptyHeader>
      <EmptyContent>
        <Button variant="outline" onClick={retry}>
          {t.common.retry}
        </Button>
      </EmptyContent>
    </Empty>
  )
}

function Root() {
  return (
    <>
      <BrandingEffects />
      <Outlet />
    </>
  )
}

const rootRoute = createRootRouteWithContext<RouterContext>()({
  component: Root,
  notFoundComponent: NotFound,
})

const loginRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/login",
  validateSearch: (search: Record<string, unknown>): { redirect?: string } =>
    typeof search.redirect === "string" ? { redirect: search.redirect } : {},
  component: lazyRouteComponent(
    () => import("@/features/auth/login-page"),
    "LoginPage"
  ),
})

const appRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: "app",
  beforeLoad: async ({ context, location }) => {
    let mustSetupMfa = false
    let mustChangePassword = false
    try {
      let me = await context.queryClient.ensureQueryData({
        queryKey: queryKeys.me,
        queryFn: api.auth.me,
      })
      // Re-check while the flag is set so leaving Settings works once the password is changed.
      if (me.user.must_change_password) {
        me = await context.queryClient.fetchQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
      }
      mustSetupMfa = Boolean(me.user.mfa_setup_required)
      mustChangePassword = Boolean(me.user.must_change_password)
    } catch (error) {
      if (isUnauthorized(error)) {
        throw redirect({
          to: "/login",
          search:
            location.href === "/" ? {} : { redirect: location.href },
        })
      }
      throw error
    }
    // require_mfa_for_admins: everything else is blocked until 2FA is on.
    // Bootstrap admin with the generated password: change it first (Settings → Personal).
    if ((mustSetupMfa || mustChangePassword) && location.pathname !== "/settings") {
      throw redirect({ to: "/settings" })
    }
  },
  component: AppShell,
  errorComponent: RouteError,
})

const overviewRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/",
  component: lazyRouteComponent(
    () => import("@/features/overview/overview-page"),
    "OverviewPage"
  ),
})

const keysRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/keys",
  component: lazyRouteComponent(
    () => import("@/features/keys/keys-page"),
    "KeysPage"
  ),
})

const modelsRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/models",
  component: lazyRouteComponent(
    () => import("@/features/models/models-page"),
    "ModelsPage"
  ),
})

const keyDetailRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/keys/$keyId",
  component: lazyRouteComponent(
    () => import("@/features/keys/key-detail-page"),
    "KeyDetailPage"
  ),
})

const modelDetailRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/models/$modelId",
  component: lazyRouteComponent(
    () => import("@/features/models/model-detail-page"),
    "ModelDetailPage"
  ),
})

type LogsSearch = { key_id?: string; model?: string; range?: "1h" | "24h" | "7d" | "30d" | "all" }

const LOG_RANGES = ["1h", "24h", "7d", "30d", "all"] as const

const logsRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/logs",
  // Detail pages link here pre-filtered by key or model.
  validateSearch: (search: Record<string, unknown>): LogsSearch => {
    const out: LogsSearch = {}
    if (typeof search.key_id === "string" && search.key_id) out.key_id = search.key_id
    if (typeof search.model === "string" && search.model) out.model = search.model
    const range = LOG_RANGES.find((r) => r === search.range)
    if (range) out.range = range
    return out
  },
  component: lazyRouteComponent(
    () => import("@/features/logs/logs-page"),
    "LogsPage"
  ),
})

const projectsRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/projects",
  component: lazyRouteComponent(
    () => import("@/features/projects/projects-page"),
    "ProjectsPage"
  ),
})

const usageRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/usage",
  component: lazyRouteComponent(
    () => import("@/features/usage/usage-page"),
    "UsagePage"
  ),
})

const usersRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/users",
  component: lazyRouteComponent(
    () => import("@/features/users/users-page"),
    "UsersPage"
  ),
})

const auditRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/audit",
  component: lazyRouteComponent(
    () => import("@/features/audit/audit-page"),
    "AuditPage"
  ),
})

const alertsRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/alerts",
  component: lazyRouteComponent(
    () => import("@/features/alerts/alerts-page"),
    "AlertsPage"
  ),
})

const playgroundRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/playground",
  component: lazyRouteComponent(
    () => import("@/features/playground/playground-page"),
    "PlaygroundPage"
  ),
})

const integrationRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/integration",
  component: lazyRouteComponent(
    () => import("@/features/integration/integration-page"),
    "IntegrationPage"
  ),
})

const valueReportRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/usage/report",
  validateSearch: (
    search: Record<string, unknown>
  ): { from?: string; to?: string; project_id?: string } => {
    const out: { from?: string; to?: string; project_id?: string } = {}
    if (typeof search.from === "string") out.from = search.from
    if (typeof search.to === "string") out.to = search.to
    if (typeof search.project_id === "string" && search.project_id !== "")
      out.project_id = search.project_id
    return out
  },
  component: lazyRouteComponent(
    () => import("@/features/usage/value-report-page"),
    "ValueReportPage"
  ),
})

const statementRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/projects/$projectId/statement",
  validateSearch: (search: Record<string, unknown>): { month?: string } =>
    typeof search.month === "string" ? { month: search.month } : {},
  component: ee.wallet?.StatementPage ?? NotFound,
})

const nodesRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/nodes",
  component: lazyRouteComponent(
    () => import("@/features/nodes/nodes-page"),
    "NodesPage"
  ),
})

const nodeDetailRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/nodes/$nodeId",
  component: lazyRouteComponent(
    () => import("@/features/nodes/node-detail-page"),
    "NodeDetailPage"
  ),
})

const batchesRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/batches",
  component: lazyRouteComponent(
    () => import("@/features/batches/batches-page"),
    "BatchesPage"
  ),
})

const tokensRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/tokens",
  component: lazyRouteComponent(
    () => import("@/features/tokens/tokens-page"),
    "TokensPage"
  ),
})

const mcpRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/mcp-servers",
  component: lazyRouteComponent(
    () => import("@/features/mcp/mcp-page"),
    "McpPage"
  ),
})

const licenseRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/license",
  component: ee.LicensePage ?? NotFound,
})

const settingsRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/settings",
  component: lazyRouteComponent(
    () => import("@/features/settings/settings-page"),
    "SettingsPage"
  ),
})

const routeTree = rootRoute.addChildren([
  loginRoute,
  appRoute.addChildren([
    overviewRoute,
    projectsRoute,
    statementRoute,
    valueReportRoute,
    keysRoute,
    keyDetailRoute,
    modelsRoute,
    modelDetailRoute,
    logsRoute,
    batchesRoute,
    usageRoute,
    usersRoute,
    auditRoute,
    alertsRoute,
    tokensRoute,
    nodesRoute,
    nodeDetailRoute,
    playgroundRoute,
    integrationRoute,
    mcpRoute,
    licenseRoute,
    settingsRoute,
  ]),
])

export function createAppRouter(queryClient: QueryClient) {
  return createRouter({
    routeTree,
    context: { queryClient },
    defaultPreload: "intent",
    defaultPreloadStaleTime: 0,
    // Page errors render inside the shell's outlet, keeping the sidebar usable.
    defaultErrorComponent: RouteError,
  })
}

declare module "@tanstack/react-router" {
  interface Register {
    router: ReturnType<typeof createAppRouter>
  }
}

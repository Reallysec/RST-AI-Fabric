// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { Link, Outlet, useMatches, useRouterState } from "@tanstack/react-router"

import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
} from "@/components/ui/breadcrumb"
import {
  SidebarInset,
  SidebarProvider,
  SidebarTrigger,
} from "@/components/ui/sidebar"
import { UpdatedDialog } from "@/components/updated-dialog"
import { ee } from "@/ee-registry"
import { t } from "@/lib/strings"
import { cn } from "@/lib/utils"

import { AppSidebar, NAV_TITLES } from "./app-sidebar"

// Adapted from ReUI app-shell-1.
export function AppShell() {
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  const section = `/${pathname.split("/")[1] ?? ""}`
  const title = NAV_TITLES[section] ?? ""
  // Top-level pages already show their name as the h1; only nested pages
  // (detail, statement, report) get a link back to their section.
  const nested = pathname.split("/").filter(Boolean).length > 1
  const routeId = useMatches({ select: (m) => m.at(-1)?.routeId ?? "" })

  return (
    <SidebarProvider
      className={cn(
        "[--sidebar:color-mix(in_oklab,var(--color-sidebar)_60%,transparent)]",
        "[--sidebar-border:transparent]",
        "[--sidebar-accent:color-mix(in_oklab,var(--color-primary)_5%,transparent)]",
        "[--sidebar-accent-foreground:var(--color-primary)]"
      )}
      // Inline, since the provider sets its default width inline: room for a
      // 13-character customer name beside its logo on one line.
      style={{ "--sidebar-width": "17rem" } as React.CSSProperties}
    >
      <AppSidebar />
      <SidebarInset className="min-w-0">
        <header data-print="hide" className="flex h-12 shrink-0 items-center gap-2">
          <div className="flex items-center gap-2 px-4">
            <SidebarTrigger className="-ml-1 md:hidden" aria-label={t.sidebar.expand} />
            {nested && title ? (
              <Breadcrumb aria-label={t.nav.breadcrumb}>
                <BreadcrumbList>
                  <BreadcrumbItem>
                    <BreadcrumbLink render={<Link to={section} />}>{title}</BreadcrumbLink>
                  </BreadcrumbItem>
                </BreadcrumbList>
              </Breadcrumb>
            ) : null}
          </div>
        </header>
        <div className="flex min-w-0 flex-1 flex-col gap-6 px-4 pb-8 md:px-6">
          <div data-print="hide" className="contents">
            {ee.LicenseBanner ? <ee.LicenseBanner /> : null}
          </div>
          <div
            className="@container mx-auto flex w-full max-w-7xl min-w-0 flex-col"
            data-testid="page"
            data-route={routeId}
          >
            <Outlet />
          </div>
        </div>
      </SidebarInset>
      <UpdatedDialog />
    </SidebarProvider>
  )
}

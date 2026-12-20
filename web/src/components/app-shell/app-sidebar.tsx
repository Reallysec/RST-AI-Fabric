// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useQuery } from "@tanstack/react-query"
import { Link, useRouterState } from "@tanstack/react-router"
import {
  BellIcon,
  BookOpenIcon,
  MessagesSquareIcon,
  ChartColumnIcon,
  CpuIcon,
  FolderKanbanIcon,
  HistoryIcon,
  HouseIcon,
  KeyRoundIcon,
  KeySquareIcon,
  LayersIcon,
  ListChecksIcon,
  ScrollTextIcon,
  SettingsIcon,
  ShieldCheckIcon,
  UsersIcon,
  WrenchIcon,
} from "lucide-react"
import type { ReactNode } from "react"

import { BrandLogo } from "@/components/brand-logo"
import {
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  Sidebar as SidebarRoot,
  useSidebar,
} from "@/components/ui/sidebar"
import { ee } from "@/ee-registry"
import { api, queryKeys, type Role } from "@/lib/api"
import { useBranding } from "@/lib/branding"
import { t } from "@/lib/strings"
import { cn } from "@/lib/utils"

import { NavUser } from "./nav-user"

type NavItem = {
  to:
    | "/"
    | "/projects"
    | "/keys"
    | "/models"
    | "/logs"
    | "/mcp-servers"
    | "/batches"
    | "/usage"
    | "/users"
    | "/audit"
    | "/alerts"
    | "/tokens"
    | "/nodes"
    | "/playground"
    | "/integration"
    | "/license"
    | "/settings"
  label: string
  icon: ReactNode
}

const NAV_MAIN: NavItem[] = [
  { to: "/", label: t.nav.overview, icon: <HouseIcon aria-hidden="true" /> },
  { to: "/projects", label: t.nav.projects, icon: <FolderKanbanIcon aria-hidden="true" /> },
  { to: "/keys", label: t.nav.keys, icon: <KeyRoundIcon aria-hidden="true" /> },
  { to: "/models", label: t.nav.models, icon: <LayersIcon aria-hidden="true" /> },
  { to: "/logs", label: t.nav.logs, icon: <ScrollTextIcon aria-hidden="true" /> },
  { to: "/mcp-servers", label: t.mcp.title, icon: <WrenchIcon aria-hidden="true" /> },
  { to: "/batches", label: t.nav.batches, icon: <ListChecksIcon aria-hidden="true" /> },
  { to: "/usage", label: t.nav.usage, icon: <ChartColumnIcon aria-hidden="true" /> },
]

// Admin-only pages, except the audit log, which auditors read too (the server enforces it).
const NAV_ADMIN: NavItem[] = [
  { to: "/nodes", label: t.nav.nodes, icon: <CpuIcon aria-hidden="true" /> },
  { to: "/users", label: t.nav.users, icon: <UsersIcon aria-hidden="true" /> },
  { to: "/audit", label: t.nav.audit, icon: <HistoryIcon aria-hidden="true" /> },
  { to: "/alerts", label: t.nav.alerts, icon: <BellIcon aria-hidden="true" /> },
  { to: "/tokens", label: t.nav.tokens, icon: <KeySquareIcon aria-hidden="true" /> },
  {
    to: "/playground",
    label: t.nav.playground,
    icon: <MessagesSquareIcon aria-hidden="true" />,
  },
]

const NAV_SECONDARY: NavItem[] = [
  {
    to: "/integration",
    label: t.nav.integration,
    icon: <BookOpenIcon aria-hidden="true" />,
  },
  ...(ee.LicensePage
    ? [
        {
          to: "/license" as const,
          label: t.nav.license,
          icon: <ShieldCheckIcon aria-hidden="true" />,
        },
      ]
    : []),
  {
    to: "/settings",
    label: t.nav.settings,
    icon: <SettingsIcon aria-hidden="true" />,
  },
]

export const NAV_TITLES: Record<string, string> = Object.fromEntries(
  [...NAV_MAIN, ...NAV_ADMIN, ...NAV_SECONDARY].map((item) => [item.to, item.label])
)

function useIsActive() {
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  return (to: string) =>
    to === "/" ? pathname === "/" : pathname === to || pathname.startsWith(`${to}/`)
}

function SidebarBrand() {
  const { product_name: productName, sidebar_style: sidebarStyle, logo_data_url: logo } = useBranding()
  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <SidebarMenuButton
          className="h-11"
          tooltip={productName}
          render={<Link to="/" />}
        >
          {logo ? (
            // An uploaded logo keeps its height and aspect (wide logos are common),
            // as in RSTNAV; collapsed to icons it shrinks to the 32px slot.
            <BrandLogo
              inverse={sidebarStyle === "brand"}
              className="max-w-24 transition-[max-width,margin] duration-300 ease-in-out in-data-[state=collapsed]:-ml-2 in-data-[state=collapsed]:max-w-8"
            />
          ) : (
            <span className="relative flex size-8 shrink-0 items-center justify-center transition-[margin] duration-300 ease-in-out in-data-[state=collapsed]:-ml-2">
              {/* Sidebar tokens, so the mark stays visible on the brand-colored sidebar. */}
              <BrandLogo
                inverse={sidebarStyle === "brand"}
                className="text-sidebar-primary border-sidebar-border absolute top-1/2 left-1/2 -translate-x-1/2 -translate-y-1/2"
              />
            </span>
          )}
          {/* Logo and product name on one line, centered with the logo (as in RSTNAV); very long names truncate. */}
          <div className="min-w-0 truncate font-semibold" title={productName}>{productName}</div>
        </SidebarMenuButton>
      </SidebarMenuItem>
    </SidebarMenu>
  )
}

const navTestId = (to: string) => `nav-${to === "/" ? "overview" : to.slice(1)}`

function NavGroup({ label, items }: { label?: string; items: NavItem[] }) {
  const isActive = useIsActive()
  return (
    <SidebarGroup>
      {label ? <SidebarGroupLabel>{label}</SidebarGroupLabel> : null}
      <SidebarGroupContent>
        <SidebarMenu className="gap-1!">
          {items.map((item) => (
            <SidebarMenuItem key={item.to}>
              <SidebarMenuButton
                tooltip={item.label}
                isActive={isActive(item.to)}
                render={<Link to={item.to} data-testid={navTestId(item.to)} />}
              >
                {item.icon}
                <span>{item.label}</span>
              </SidebarMenuButton>
            </SidebarMenuItem>
          ))}
        </SidebarMenu>
      </SidebarGroupContent>
    </SidebarGroup>
  )
}

/**
 * Members only see their own data: no model config, no License page.
 * Auditors review activity, not the infrastructure: no model config.
 */
const HIDDEN: Partial<Record<Role, NavItem["to"][]>> = {
  member: ["/models", "/license"],
  auditor: ["/models", "/mcp-servers"],
}

function useVisible(items: NavItem[]) {
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const role = me.data?.user.role
  const hidden = role ? HIDDEN[role] : undefined
  return hidden ? items.filter((i) => !hidden.includes(i.to)) : items
}

function NavSecondary() {
  const isActive = useIsActive()
  const items = useVisible(NAV_SECONDARY)
  return (
    <SidebarGroup>
      <SidebarMenu className="gap-1!">
        {items.map((item) => (
          <SidebarMenuItem key={item.to}>
            <SidebarMenuButton
              tooltip={item.label}
              isActive={isActive(item.to)}
              render={<Link to={item.to} data-testid={navTestId(item.to)} />}
            >
              {item.icon}
              <span>{item.label}</span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        ))}
      </SidebarMenu>
    </SidebarGroup>
  )
}

function MainNav() {
  const items = useVisible(NAV_MAIN)
  return <NavGroup items={items} />
}

function AdminNav() {
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const role = me.data?.user.role
  if (role !== "admin" && role !== "auditor") return null
  const items = role === "admin" ? NAV_ADMIN : NAV_ADMIN.filter((i) => i.to === "/audit")
  return <NavGroup label={t.nav.adminGroup} items={items} />
}

// From ReUI app-shell-1: the hover rail that collapses the sidebar.
function SidebarRailToggle() {
  const { state, toggleSidebar } = useSidebar()
  const isExpanded = state === "expanded"
  const label = isExpanded ? t.sidebar.collapse : t.sidebar.expand

  return (
    <button
      type="button"
      aria-label={label}
      aria-expanded={isExpanded}
      data-testid="sidebar-toggle"
      onClick={toggleSidebar}
      style={{
        left: isExpanded ? "var(--sidebar-width)" : "var(--sidebar-width-icon)",
      }}
      className={cn(
        "group/rail fixed top-1/2 z-30 hidden h-12 w-7 -translate-y-1/2 cursor-pointer items-center rounded-sm pl-2 outline-none focus-visible:ring-2 focus-visible:ring-ring md:flex",
        "transition-[left] duration-200 ease-linear"
      )}
    >
      <span className="flex flex-col items-center">
        <span
          aria-hidden="true"
          className={cn(
            "bg-foreground/40 block h-2 w-0.5 rounded-t-full",
            "origin-bottom transition-all duration-100 ease-linear",
            isExpanded
              ? "group-hover/rail:bg-foreground/60 group-hover/rail:rotate-40"
              : "group-hover/rail:bg-foreground/60 group-hover/rail:-rotate-40"
          )}
        />
        <span
          aria-hidden="true"
          className={cn(
            "bg-foreground/40 block h-2 w-0.5 rounded-b-full",
            "origin-top transition-all duration-100 ease-linear",
            isExpanded
              ? "group-hover/rail:bg-foreground/60 group-hover/rail:-rotate-40"
              : "group-hover/rail:bg-foreground/60 group-hover/rail:rotate-40"
          )}
        />
      </span>
      <span
        className={cn(
          "border-border bg-foreground text-background absolute left-full -ml-2 rounded-md border px-2 py-0.5 text-xs font-medium whitespace-nowrap shadow-xs shadow-black/5",
          "pointer-events-none transition-all duration-200 ease-out",
          "-translate-x-0.5 opacity-0",
          "group-hover/rail:translate-x-0 group-hover/rail:opacity-100",
          "group-focus-visible/rail:translate-x-0 group-focus-visible/rail:opacity-100"
        )}
      >
        {label}
      </span>
    </button>
  )
}

export function AppSidebar() {
  return (
    <SidebarRoot collapsible="icon">
      <SidebarHeader>
        <SidebarBrand />
      </SidebarHeader>

      <SidebarContent>
        <nav aria-label={t.nav.label} className="flex min-h-0 flex-1 flex-col">
          <MainNav />
          <AdminNav />
          <div className="mt-auto">
            <NavSecondary />
          </div>
        </nav>
      </SidebarContent>

      <SidebarFooter className="pb-3">
        <NavUser />
      </SidebarFooter>

      <SidebarRailToggle />
    </SidebarRoot>
  )
}

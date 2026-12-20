// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import type { RouteComponent } from "@tanstack/react-router"
import type { LucideIcon } from "lucide-react"
import type { ComponentType, ReactNode } from "react"

import type { Project } from "@/lib/api"

/** An identity source in the settings' sign-in list. */
export type LoginIntegration = {
  key: string
  icon: LucideIcon
  title: string
  /** undefined while loading */
  useEnabled: () => boolean | undefined
  form: ComponentType
}

/** Open while project is set. */
type ProjectDialogProps = { project: Project | null; onClose: () => void }

/**
 * The enterprise parts of the console. Code outside src/ee never imports it:
 * the community edition is this source without that directory
 * (scripts/verify.sh checks it), and import.meta.glob is empty there.
 */
export type EeRegistry = {
  /** /license: install and view the license. */
  LicensePage?: RouteComponent
  /** Shown above every page when an installed license has a problem. */
  LicenseBanner?: ComponentType
  /** Settings tabs, shown at their place in settings-page.tsx. */
  settingsTabs?: { branding?: () => ReactNode; siem?: () => ReactNode }
  /** Content safety beyond blocked words and masking. */
  AdvancedSafety?: ComponentType
  /** Identity sources besides OIDC. */
  loginIntegrations?: LoginIntegration[]
  /** Prepaid projects; use it through useWallet, which checks the license. */
  wallet?: {
    StatementPage: RouteComponent
    RechargeDialog: ComponentType<ProjectDialogProps>
    TransactionsSheet: ComponentType<ProjectDialogProps>
  }
  /** Active/standby: the pair, and upgrading it by hand. */
  ha?: { HaCard: ComponentType; HaUpgradeCard: ComponentType<{ latest?: string; direct?: boolean }> }
  /** The auditor role can be assigned (with a license). */
  auditorRole?: boolean
}

const modules = import.meta.glob<{ registry: EeRegistry }>("./ee/register.tsx", { eager: true })

export const ee: EeRegistry = Object.values(modules)[0]?.registry ?? {}

// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { ee } from "@/ee-registry"
import { isLicensedState, useLicense } from "@/hooks/use-license"
import type { Role } from "@/lib/api"

/** Drops the auditor role where it cannot be assigned, except for who already has it. */
export function useAssignableRoles<T extends { value: Role }>(options: T[], current?: Role): T[] {
  const license = useLicense()
  const auditor = ee.auditorRole && license.isSuccess && isLicensedState(license.data.state)
  return options.filter((o) => o.value !== "auditor" || auditor || current === "auditor")
}

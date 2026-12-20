// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useQuery } from "@tanstack/react-query"

import { api, queryKeys, type LicenseState } from "@/lib/api"

/** License of this install; its state is "community" in the community edition. */
export function useLicense() {
  return useQuery({
    queryKey: queryKeys.license,
    queryFn: api.license.get,
    staleTime: 60_000,
  })
}

/** Enterprise features may be used. Same rule as the server (internal/edition Status.Allowed). */
export const isLicensedState = (state: LicenseState) =>
  state === "community" || state === "active" || state === "grace"

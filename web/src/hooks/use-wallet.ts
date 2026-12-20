// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { ee } from "@/ee-registry"
import { isLicensedState, useLicense } from "@/hooks/use-license"

/** Prepaid billing, where it is included and licensed. */
export function useWallet() {
  const license = useLicense()
  return license.isSuccess && isLicensedState(license.data.state) ? ee.wallet : undefined
}

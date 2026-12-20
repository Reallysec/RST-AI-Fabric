// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { WaypointsIcon } from "lucide-react"
import { useTheme } from "next-themes"

import { Item, ItemMedia } from "@/components/ui/item"
import { useBranding } from "@/lib/branding"
import { cn } from "@/lib/utils"

// Adapted from the ReUI auth-4 AuthLogo frame, with the RST AI Fabric mark.
// inverse: the logo sits on a dark or brand-colored background; the dark
// theme counts as one too. The inverse logo is used there when one is set.
export function BrandLogo({ className, inverse = false }: { className?: string; inverse?: boolean }) {
  const { logo_data_url: logo, logo_inverse_data_url: logoInverse } = useBranding()
  const { resolvedTheme } = useTheme()
  const src = (inverse || resolvedTheme === "dark") && logoInverse ? logoInverse : logo
  if (src) {
    return (
      <img
        src={src}
        alt=""
        aria-hidden="true"
        className={cn("h-8 w-auto max-w-48 shrink-0 object-contain", className)}
      />
    )
  }
  return (
    <Item
      variant="outline"
      className={cn(
        "text-primary flex size-8 shrink-0 items-center justify-center p-0",
        className
      )}
      aria-hidden="true"
    >
      <ItemMedia variant="icon" className="size-auto">
        <WaypointsIcon className="size-4" aria-hidden="true" />
      </ItemMedia>
    </Item>
  )
}

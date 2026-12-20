// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { ChevronRightIcon } from "lucide-react"
import type { ReactNode } from "react"

import { Button } from "@/components/ui/button"
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible"
import { t } from "@/lib/strings"
import { cn } from "@/lib/utils"

/**
 * Collapsible "Advanced options" block for form sheets. Controlled, so the
 * form can open it on edit (non-default values) or when a field inside fails
 * validation. `setCount` is how many advanced values differ from the default;
 * it is summarised next to the trigger while collapsed.
 */
export function AdvancedSection({
  open,
  onOpenChange,
  setCount,
  children,
  className,
  headerClassName,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  setCount: number
  children: ReactNode
  /** Settings cards use rows instead of a gapped form column. */
  className?: string
  headerClassName?: string
}) {
  return (
    <Collapsible
      open={open}
      onOpenChange={onOpenChange}
      className={cn("flex flex-col gap-5 border-t pt-3", className)}
    >
      <div className={cn("flex items-center justify-between gap-2", headerClassName)}>
        <CollapsibleTrigger
          render={<Button type="button" variant="ghost" size="sm" className="-ml-2" data-testid="advanced-toggle" />}
        >
          <ChevronRightIcon
            data-icon="inline-start"
            aria-hidden="true"
            className={cn(
              "transition-transform duration-200 ease-[cubic-bezier(0.22,1,0.36,1)] motion-reduce:transition-none",
              open && "rotate-90"
            )}
          />
          {t.common.advancedOptions}
        </CollapsibleTrigger>
        {!open && setCount > 0 ? (
          <span className="text-muted-foreground text-xs">{t.common.advancedSet(setCount)}</span>
        ) : null}
      </div>
      <CollapsibleContent className={cn("flex flex-col gap-5", className && "gap-0")}>{children}</CollapsibleContent>
    </Collapsible>
  )
}

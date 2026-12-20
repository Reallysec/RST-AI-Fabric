// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Login integrations as a connected-apps list (ReUI settings-4): one row per
// identity source with its status; "Configure" opens the full form in a sheet.
import { useQuery } from "@tanstack/react-query"
import { KeyRoundIcon } from "lucide-react"
import { useState } from "react"

import { Badge } from "@/components/reui/badge"
import { Button } from "@/components/ui/button"
import { Item, ItemActions, ItemContent, ItemMedia, ItemTitle } from "@/components/ui/item"
import { Sheet, SheetContent, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Skeleton } from "@/components/ui/skeleton"
import { ee, type LoginIntegration } from "@/ee-registry"
import { api, queryKeys } from "@/lib/api"
import { t } from "@/lib/strings"
import { cn } from "@/lib/utils"

import { SettingsCard } from "./settings-parts"
import { SsoForm } from "./sso-form"

const ITEMS: LoginIntegration[] = [
  {
    key: "sso",
    icon: KeyRoundIcon,
    title: t.settings.ssoTitle,
    useEnabled: () => useQuery({ queryKey: queryKeys.sso, queryFn: api.sso.get }).data?.config.enabled,
    form: SsoForm,
  },
  ...(ee.loginIntegrations ?? []),
]

function Status({ item }: { item: LoginIntegration }) {
  const enabled = item.useEnabled()
  if (enabled === undefined) return <Skeleton className="h-5 w-14" />
  return (
    <Badge variant="outline" data-state={enabled ? "on" : "off"}>
      <span className={cn("size-1.5 rounded-full", enabled ? "bg-success" : "bg-muted-foreground/50")} aria-hidden="true" />
      {enabled ? t.settings.integrationOn : t.settings.integrationOff}
    </Badge>
  )
}

export function IntegrationsPanel() {
  const [open, setOpen] = useState<string | null>(null)
  const current = ITEMS.find((i) => i.key === open)
  const Form = current?.form

  return (
    <>
      <SettingsCard title={t.settings.integrationsTitle} plain>
        <div>
          {ITEMS.map((item) => (
            <Item
              key={item.key}
              size="sm"
              className="border-input border-0 border-b border-dashed px-0 py-3 last:border-b-0"
            >
              <ItemMedia className="translate-y-0! self-center!">
                <div className="bg-muted/60 border-background flex size-10 items-center justify-center border-2 shadow-[0_1px_3px_0_rgba(0,0,0,0.14)] dark:border">
                  <item.icon className="text-muted-foreground size-5" aria-hidden="true" />
                </div>
              </ItemMedia>
              <ItemContent className="self-center">
                <ItemTitle>{item.title}</ItemTitle>
              </ItemContent>
              <ItemActions className="gap-2">
                <Status item={item} />
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  aria-label={`${t.settings.configure} ${item.title}`}
                  data-testid={`integration-configure-${item.key}`}
                  onClick={() => setOpen(item.key)}
                >
                  {t.settings.configure}
                </Button>
              </ItemActions>
            </Item>
          ))}
        </div>
      </SettingsCard>

      <Sheet open={open !== null} onOpenChange={(o) => (o ? null : setOpen(null))}>
        <SheetContent className="w-full gap-0 sm:max-w-2xl">
          {current && Form ? (
            <>
              <SheetHeader>
                <SheetTitle>{current.title}</SheetTitle>
              </SheetHeader>
              <div className="min-h-0 flex-1 overflow-y-auto px-4 pt-2 pb-6">
                <Form />
              </div>
            </>
          ) : null}
        </SheetContent>
      </Sheet>
    </>
  )
}

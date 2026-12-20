// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useNavigate } from "@tanstack/react-router"
import { useTheme } from "next-themes"
import {
  CodeIcon,
  LanguagesIcon,
  LogOutIcon,
  MoreHorizontalIcon,
  PaletteIcon,
} from "lucide-react"

import { THEMES } from "@/components/theme-switch"
import { Avatar, AvatarFallback } from "@/components/ui/avatar"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import {
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  useSidebar,
} from "@/components/ui/sidebar"
import { useLicense } from "@/hooks/use-license"
import { api, queryKeys } from "@/lib/api"
import { LOCALES, locale, setLocale, type Locale } from "@/lib/i18n/locale"
import { t } from "@/lib/strings"

/**
 * AGPL section 13: everyone who uses the console over a network is offered its source. A modified version must point
 * this to its own.
 */
const SOURCE_URL = "https://github.com/Reallysec/RST-AI-Fabric"

function initialsOf(name: string) {
  return name.slice(0, 2).toUpperCase()
}

export function NavUser() {
  const { isMobile } = useSidebar()
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const { theme, setTheme } = useTheme()
  const { data } = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const user = data?.user
  const license = useLicense().data?.state
  // Under a valid license the commercial terms apply instead.
  const commercial = license === "active" || license === "grace"

  const logout = useMutation({
    mutationFn: api.auth.logout,
    onSettled: () => {
      queryClient.clear()
      navigate({ to: "/login" })
    },
  })

  const name = user?.display_name?.trim() || user?.username || ""
  const initials = initialsOf(name || "?")

  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger
            className="bg-background border-border h-auto shrink-0 border p-1.5 text-sm shadow-sm shadow-black/5 group-data-[collapsible=icon]:justify-center"
            render={<SidebarMenuButton size="lg" data-nav-user="" data-testid="nav-user" />}
          >
            <Avatar aria-hidden="true" className="size-6 transition-all duration-300 ease-in-out in-data-[state=collapsed]:size-7!">
              <AvatarFallback>{initials}</AvatarFallback>
            </Avatar>
            <div className="grid min-w-0 flex-1 text-left text-sm leading-tight group-data-[collapsible=icon]:sr-only">
              <span className="truncate font-semibold">{name}</span>
            </div>
            <MoreHorizontalIcon
              className="mr-1 ml-auto size-4 shrink-0 opacity-50 group-data-[collapsible=icon]:hidden"
              aria-hidden="true"
            />
          </DropdownMenuTrigger>

          <DropdownMenuContent
            side={isMobile ? "top" : "right"}
            align="end"
            sideOffset={8}
            className="w-60"
          >
            <DropdownMenuGroup>
              <DropdownMenuLabel className="flex items-center gap-2.5 py-2">
                <Avatar className="size-8 rounded-md">
                  <AvatarFallback>{initials}</AvatarFallback>
                </Avatar>
                <div className="flex min-w-0 flex-col">
                  <span className="text-foreground text-sm font-semibold">
                    {name}
                  </span>
                  <span className="text-muted-foreground truncate text-xs font-normal">
                    {user ? t.user.role[user.role] : ""}
                  </span>
                </div>
              </DropdownMenuLabel>
              <DropdownMenuSeparator />
              <DropdownMenuSub>
                <DropdownMenuSubTrigger data-testid="user-menu-theme">
                  <PaletteIcon aria-hidden="true" />
                  {t.user.theme}
                </DropdownMenuSubTrigger>
                <DropdownMenuSubContent>
                  <DropdownMenuRadioGroup value={theme ?? "system"} onValueChange={(v) => setTheme(String(v))}>
                    {THEMES.map(({ value, label, Icon }) => (
                      <DropdownMenuRadioItem key={value} value={value}>
                        <Icon aria-hidden="true" />
                        {label}
                      </DropdownMenuRadioItem>
                    ))}
                  </DropdownMenuRadioGroup>
                </DropdownMenuSubContent>
              </DropdownMenuSub>
              <DropdownMenuSub>
                <DropdownMenuSubTrigger data-testid="user-menu-locale">
                  <LanguagesIcon aria-hidden="true" />
                  {t.locale.label}
                </DropdownMenuSubTrigger>
                <DropdownMenuSubContent>
                  <DropdownMenuRadioGroup value={locale} onValueChange={(v) => setLocale(v as Locale)}>
                    {LOCALES.map((value) => (
                      <DropdownMenuRadioItem key={value} value={value} lang={value === "zh" ? "zh-CN" : "en"}>
                        {t.locale[value]}
                      </DropdownMenuRadioItem>
                    ))}
                  </DropdownMenuRadioGroup>
                </DropdownMenuSubContent>
              </DropdownMenuSub>
              {!commercial && (
                <DropdownMenuItem
                  data-testid="user-menu-source"
                  render={<a href={SOURCE_URL} target="_blank" rel="noreferrer" />}
                >
                  <CodeIcon aria-hidden="true" />
                  {t.user.source}
                </DropdownMenuItem>
              )}
              <DropdownMenuSeparator />
              <DropdownMenuItem
                data-testid="user-menu-logout"
                onClick={() => logout.mutate()}
                disabled={logout.isPending}
              >
                <LogOutIcon aria-hidden="true" />
                {t.user.logout}
              </DropdownMenuItem>
            </DropdownMenuGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  )
}

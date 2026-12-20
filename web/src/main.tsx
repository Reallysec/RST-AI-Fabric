// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import {
  MutationCache,
  QueryCache,
  QueryClient,
  QueryClientProvider,
} from "@tanstack/react-query"
import { RouterProvider } from "@tanstack/react-router"
import { ThemeProvider } from "next-themes"
import { StrictMode } from "react"
import { createRoot } from "react-dom/client"
import { toast } from "sonner"

import "./index.css"

import { Toaster } from "@/components/ui/sonner"
import { TooltipProvider } from "@/components/ui/tooltip"
import { isLicenseRequired, isUnauthorized, queryKeys } from "@/lib/api"
import { t } from "@/lib/strings"
import { createAppRouter } from "@/router"

function handleGlobalError(error: unknown) {
  if (isUnauthorized(error)) {
    const path = router.state.location.pathname
    if (path !== "/login") {
      queryClient.clear()
      router.navigate({
        to: "/login",
        search: path === "/" ? {} : { redirect: router.state.location.href },
      })
    }
    return true
  }
  if (isLicenseRequired(error)) {
    queryClient.invalidateQueries({ queryKey: queryKeys.license })
    toast.error(t.license.requiredToast, {
      action: {
        label: t.license.bannerAction,
        onClick: () => router.navigate({ to: "/license" }),
      },
    })
    return true
  }
  return false
}

const queryClient: QueryClient = new QueryClient({
  queryCache: new QueryCache({ onError: handleGlobalError }),
  mutationCache: new MutationCache({
    onError: (error, _vars, _ctx, mutation) => {
      if (handleGlobalError(error)) return
      // Mutations without their own onError still surface failures.
      if (!mutation.options.onError) {
        toast.error(t.common.requestFailed, {
          description: error instanceof Error ? error.message : undefined,
        })
      }
    },
  }),
  defaultOptions: {
    queries: {
      retry: (count, error) =>
        !isUnauthorized(error) && !isLicenseRequired(error) && count < 2,
      refetchOnWindowFocus: false,
    },
  },
})

const router = createAppRouter(queryClient)

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <ThemeProvider attribute="class" defaultTheme="system" enableSystem>
      <QueryClientProvider client={queryClient}>
        <TooltipProvider delay={200}>
          <RouterProvider router={router} />
          <Toaster richColors={false} position="top-right" />
        </TooltipProvider>
      </QueryClientProvider>
    </ThemeProvider>
  </StrictMode>
)

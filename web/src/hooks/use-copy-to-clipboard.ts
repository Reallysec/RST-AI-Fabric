// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

"use client"

import { useState } from "react"

import { copyText } from "@/lib/clipboard"

export function useCopyToClipboard({
  timeout = 2000,
  onCopy,
}: {
  timeout?: number
  onCopy?: () => void
} = {}) {
  const [isCopied, setIsCopied] = useState(false)

  /** Resolves true when the text reached the clipboard. */
  const copyToClipboard = async (value: string): Promise<boolean> => {
    if (typeof window === "undefined" || !value) return false
    try {
      await copyText(value)
    } catch (error) {
      console.error(error)
      return false
    }
    setIsCopied(true)
    onCopy?.()
    if (timeout !== 0) setTimeout(() => setIsCopied(false), timeout)
    return true
  }

  return { isCopied, copyToClipboard }
}

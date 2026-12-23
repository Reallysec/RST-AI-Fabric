// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// List rows as cards, for phones: after ReUI data-grid-columns-3 (table / card switch).
import { flexRender, type Cell, type Row } from "@tanstack/react-table"
import { LayoutListIcon, TableIcon } from "lucide-react"
import { useState, type ReactNode } from "react"

import { useDataGrid, type DataGridFeatures } from "@/components/reui/data-grid/data-grid"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useIsMobile } from "@/hooks/use-mobile"
import { t } from "@/lib/strings"
import { cn } from "@/lib/utils"

const VIEW_KEY = "rst.grid-view"

/** Cards on phones unless the table was chosen; `toggle` switches and remembers it for every list. */
export function useCardView() {
  const isMobile = useIsMobile()
  const [table, setTable] = useState(() => {
    try {
      return localStorage.getItem(VIEW_KEY) === "table"
    } catch {
      return false // storage is blocked
    }
  })
  const toggle = () => {
    setTable(!table)
    try {
      localStorage.setItem(VIEW_KEY, table ? "cards" : "table")
    } catch {
      // only not remembered
    }
  }
  return { isMobile, cards: isMobile && !table, toggle }
}

/** Sorting and the column menu live in the table's header, so it stays one tap away. */
export function CardViewToggle({ cards, onToggle }: { cards: boolean; onToggle: () => void }) {
  return (
    <div className="sticky start-0 flex w-fit px-2 py-1 print:hidden">
      <Button type="button" variant="ghost" size="xs" className="text-muted-foreground" onClick={onToggle} data-testid="grid-view-toggle">
        {cards ? <TableIcon data-icon="inline-start" aria-hidden="true" /> : <LayoutListIcon data-icon="inline-start" aria-hidden="true" />}
        {cards ? t.common.viewTable : t.common.viewCards}
      </Button>
    </div>
  )
}

type AnyCell = Cell<DataGridFeatures, object, unknown>

function cellLabel(cell: AnyCell): ReactNode {
  const { column } = cell
  const { header, meta } = column.columnDef
  if (meta?.headerTitle) return meta.headerTitle
  if (typeof header === "string") return header
  const own = cell.getContext().table.getFlatHeaders().find((h) => h.column.id === column.id)
  return own ? flexRender(header, own.getContext()) : ""
}

const isControl = (cell: AnyCell) =>
  cell.column.id === "select" || cell.column.id === "actions" || (cell.column.columnDef.header === "" && !cell.column.columnDef.meta?.headerTitle)

const render = (cell: AnyCell) => flexRender(cell.column.columnDef.cell, cell.getContext())

function RowCard({ row }: { row: Row<DataGridFeatures, object> }) {
  const { props, table } = useDataGrid()
  const cells = row.getVisibleCells() as AnyCell[]
  const select = cells.find((c) => c.column.id === "select")
  const [title, ...fields] = cells.filter((c) => !isControl(c))
  const controls = cells.filter((c) => c !== select && isControl(c))
  const expanded = row.getIsExpanded()
    ? table.getAllColumns().find((c) => c.columnDef.meta?.expandedContent)?.columnDef.meta?.expandedContent
    : undefined
  return (
    <li
      data-row-id={row.id}
      data-state={row.getIsSelected() ? "selected" : undefined}
      className={cn("data-[state=selected]:bg-muted/50 flex flex-col gap-2 px-4 py-3", props.onRowClick && "active:bg-muted/40 cursor-pointer")}
      onClick={(event) => {
        // Clicks in a menu or dialog opened from the card bubble here through React, not the DOM.
        if (event.currentTarget.contains(event.target as Node)) props.onRowClick?.(row.original)
      }}
    >
      <div className="flex min-h-7 items-center gap-2">
        {select ? render(select) : null}
        <div className="min-w-0 flex-1 text-sm font-medium">{title ? render(title) : null}</div>
        {controls.map((cell) => (
          <div key={cell.id} className="shrink-0">
            {render(cell)}
          </div>
        ))}
      </div>
      {fields.length > 0 ? (
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-6 gap-y-1.5 text-sm">
          {fields.map((cell) => (
            <div key={cell.id} className="contents">
              <dt className="text-muted-foreground text-xs">{cellLabel(cell)}</dt>
              <dd className="flex min-w-0 justify-end text-end">
                <div className="max-w-full min-w-0">{render(cell)}</div>
              </dd>
            </div>
          ))}
        </dl>
      ) : null}
      {expanded ? expanded(row.original) : null}
    </li>
  )
}

export function DataGridCards() {
  const { props, table, isLoading, i18n } = useDataGrid()
  // Its own width must not count, or long values would widen the scroll area.
  const list = "divide-y [contain:inline-size]"
  if (isLoading)
    return (
      <div className={list} aria-busy="true">
        {Array.from({ length: Math.min(table.state.pagination?.pageSize ?? 3, 4) }, (_, i) => (
          <div key={i} className="flex flex-col gap-2 px-4 py-3">
            <Skeleton className="h-5 w-40" />
            <Skeleton className="h-4 w-full" />
            <Skeleton className="h-4 w-full" />
          </div>
        ))}
      </div>
    )
  const rows = table.getRowModel().rows as Row<DataGridFeatures, object>[]
  if (rows.length === 0)
    return (
      <div className="text-muted-foreground py-6 text-center text-sm [contain:inline-size]">
        {props.emptyMessage || i18n.labels.empty}
      </div>
    )
  return (
    <ul className={list} data-testid="grid-cards">
      {rows.map((row) => (
        <RowCard key={row.id} row={row} />
      ))}
    </ul>
  )
}

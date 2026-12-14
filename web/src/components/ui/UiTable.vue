<script setup lang="ts" generic="Row">
// Table (D-106): dense rows, head on a sunken background, numbers right-aligned, technical
// values in monospace. A cell is text by default; a slot "cell-<key>" takes anything else.
// A row can be marked as warning or error. Below 640 px every row becomes a card with the
// labels beside the values (prompt 9); the first column is the title of the card. Columns
// size to their content; `wrap` lets long text break between words, never inside one.

export interface Column {
  key: string
  label: string
  align?: 'start' | 'end'
  mono?: boolean
  /** Long text: may break between words. Other columns stay on one line. */
  wrap?: boolean
  /** Hide the label in the head (actions); screen readers still read it. */
  hideLabel?: boolean
}

const props = withDefaults(
  defineProps<{
    columns: Column[]
    rows: Row[]
    rowKey: (row: Row) => string
    rowTone?: (row: Row) => 'warn' | 'error' | undefined
    /** Name of the table for screen readers. */
    caption: string
    /** Text when there are no rows. */
    empty?: string
  }>(),
  { rowTone: undefined, empty: undefined },
)

defineSlots<Record<string, (props: { row: Row; value: unknown }) => unknown>>()

function value(row: Row, key: string): unknown {
  return (row as Record<string, unknown>)[key]
}

function tone(row: Row): string | undefined {
  const t = props.rowTone?.(row)
  return t ? `ui-table-row-${t}` : undefined
}
</script>

<template>
  <div class="ui-table-scroll">
    <table class="ui-table">
      <caption class="visually-hidden">
        {{ caption }}
      </caption>
      <thead>
        <tr>
          <th
            v-for="c in columns"
            :key="c.key"
            scope="col"
            :class="{ 'ui-table-end': c.align === 'end' }"
          >
            <span :class="{ 'visually-hidden': c.hideLabel }">{{ c.label }}</span>
          </th>
        </tr>
      </thead>
      <tbody>
        <tr
          v-for="row in rows"
          :key="rowKey(row)"
          :class="tone(row)"
        >
          <td
            v-for="c in columns"
            :key="c.key"
            :data-label="c.hideLabel ? undefined : c.label"
            :class="{ 'ui-table-end': c.align === 'end', mono: c.mono, 'ui-table-wrap': c.wrap }"
          >
            <slot
              :name="`cell-${c.key}`"
              :row="row"
              :value="value(row, c.key)"
            >
              {{ value(row, c.key) ?? '–' }}
            </slot>
          </td>
        </tr>
        <tr
          v-if="rows.length === 0 && empty"
          class="ui-table-empty"
        >
          <td :colspan="columns.length">
            {{ empty }}
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<style scoped>
.ui-table-scroll {
  overflow-x: auto;
}

.ui-table {
  width: 100%;
  border-collapse: separate;
  border-spacing: 0;
  font-size: var(--text-md);
}

th {
  padding: var(--space-2) var(--space-3);
  border-bottom: 1px solid var(--color-line);
  background: var(--color-surface-sunken);
  color: var(--color-text-muted);
  font-size: var(--text-xs);
  font-weight: var(--weight-strong);
  text-align: left;
  white-space: nowrap;
}

td {
  padding: var(--space-2) var(--space-3);
  border-bottom: 1px solid var(--color-line-soft);
  white-space: nowrap;
  vertical-align: middle;
}

tbody tr:last-child td {
  border-bottom: 0;
}

.ui-table-wrap {
  min-width: 12rem;
  white-space: normal;
  overflow-wrap: normal;
  word-break: normal;
}

.ui-table-end {
  text-align: right;
}

.ui-table-row-warn {
  background: var(--color-amber-row);
}

.ui-table-row-error {
  background: var(--color-red-row);
}

.ui-table-empty td {
  padding: var(--space-4) var(--space-3);
  color: var(--color-text-muted);
  white-space: normal;
}

@media (pointer: coarse) {
  td {
    padding-top: var(--space-3);
    padding-bottom: var(--space-3);
  }
}

/* Phones: one card per row, label beside value. */
@media (max-width: 639.98px) {
  thead {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }

  .ui-table,
  tbody,
  tr,
  td {
    display: block;
  }

  tbody tr {
    padding: var(--space-2) var(--space-3);
    border-bottom: 1px solid var(--color-line);
  }

  tbody tr:last-child {
    border-bottom: 0;
  }

  td {
    display: grid;
    grid-template-columns: minmax(6rem, 35%) minmax(0, 1fr);
    gap: var(--space-3);
    padding: var(--space-1) 0;
    border: 0;
    white-space: normal;
    text-align: left;
  }

  td[data-label]::before {
    content: attr(data-label);
    color: var(--color-text-muted);
    font-family: var(--font-sans);
    font-size: var(--text-sm);
  }

  td:not([data-label]),
  td:first-child {
    grid-template-columns: minmax(0, 1fr);
  }

  /* The first column names the row: the title of the card, without its label. */
  td:first-child {
    padding-bottom: var(--space-2);
    font-weight: var(--weight-strong);
  }

  td:first-child::before {
    content: none;
  }

  .ui-table-end {
    text-align: left;
  }

  .ui-table-wrap {
    min-width: 0;
  }
}
</style>

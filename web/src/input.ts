// Helpers for input fields that more than one page uses.

/**
 * lowercase returns value in lowercase and turns the text of the input that fired the event into
 * lowercase too, with the caret left where it was. Without that, a capital typed in the middle of a
 * name would throw the caret to the end, because Vue writes the changed value back into the field
 * (issue #28). Use it in the input handler after v-model:
 * `@input="form.name = lowercase($event, form.name)"`.
 */
export function lowercase(e: Event, value: string): string {
  const el = e.target
  if (el instanceof HTMLInputElement) {
    const lower = el.value.toLowerCase()
    if (lower !== el.value) {
      const start = el.selectionStart
      const end = el.selectionEnd
      el.value = lower
      el.setSelectionRange(start, end)
    }
  }
  return value.toLowerCase()
}

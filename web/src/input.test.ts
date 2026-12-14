import { describe, expect, it } from 'vitest'
import { lowercase } from './input'

describe('lowercase', () => {
  it('keeps the caret where a capital was typed in the middle', () => {
    const el = document.createElement('input')
    el.type = 'text'
    document.body.append(el)
    el.value = 'pveX-01'
    el.setSelectionRange(4, 4)
    const got = lowercase(new Event('input'), 'pveX-01')
    expect(got).toBe('pvex-01')
    expect(el.value).toBe('pveX-01') // the event did not come from el
    el.addEventListener('input', (e) => {
      expect(lowercase(e, el.value)).toBe('pvex-01')
    })
    el.dispatchEvent(new Event('input'))
    expect(el.value).toBe('pvex-01')
    expect([el.selectionStart, el.selectionEnd]).toEqual([4, 4])
    el.remove()
  })

  it('leaves a field without capitals alone', () => {
    const el = document.createElement('input')
    document.body.append(el)
    el.value = 'zuhause'
    el.setSelectionRange(2, 2)
    el.addEventListener('input', (e) => lowercase(e, el.value))
    el.dispatchEvent(new Event('input'))
    expect(el.value).toBe('zuhause')
    expect(el.selectionStart).toBe(2)
    el.remove()
  })
})

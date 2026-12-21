import { describe, expect, it } from 'vitest'
import { format } from './mdedit'

// D-167: the buttons above the text of a task.
describe('format', () => {
  it('makes the selection bold, or leaves the cursor between the signs', () => {
    expect(format('bold', 'a word b', 2, 6)).toEqual({ text: 'a **word** b', start: 4, end: 8 })
    expect(format('bold', 'ab', 1, 1)).toEqual({ text: 'a****b', start: 3, end: 3 })
  })

  it('makes a link of the selection and selects the address, or leaves the cursor for the words', () => {
    expect(format('link', 'see docs', 4, 8)).toEqual({ text: 'see [docs](https://)', start: 11, end: 19 })
    expect(format('link', '', 0, 0)).toEqual({ text: '[](https://)', start: 1, end: 1 })
  })

  it('puts the sign before each line of the selection, once', () => {
    expect(format('step', 'one\ntwo\nthree', 1, 6)).toEqual({ text: '- [ ] one\n- [ ] two\nthree', start: 7, end: 18 })
    expect(format('list', '- one\ntwo', 0, 9).text).toBe('- one\n- two')
    // The cursor alone stands for its line.
    expect(format('step', 'a\nbc', 3, 3)).toEqual({ text: 'a\n- [ ] bc', start: 9, end: 9 })
  })

  it('turns a list item into a step and leaves a step as it is', () => {
    expect(format('step', '- one\n- [ ] two', 0, 15).text).toBe('- [ ] one\n- [ ] two')
    expect(format('step', '- [x] done\n- one', 0, 16).text).toBe('- [x] done\n- [ ] one')
    // A selection at the very start whose first line is empty marks that line too.
    expect(format('list', '\none', 0, 4).text).toBe('- \n- one')
  })

  it('leaves the empty line after a selection of whole lines', () => {
    expect(format('list', 'a\nb\n', 0, 4).text).toBe('- a\n- b\n')
  })

  it('keeps the selection inside the text', () => {
    expect(format('bold', 'ab', 5, -3).text).toBe('**ab**')
  })
})

import { describe, it, expect, vi } from 'vitest'
import { focusProblem } from '~/composables/useFocusProblem'

describe('focusProblem', () => {
  it('scrolls the field into view, then focuses it without a second scroll', () => {
    const order = []
    const el = {
      scrollIntoView: vi.fn(() => order.push('scroll')),
      focus: vi.fn(() => order.push('focus')),
    }
    focusProblem(el)
    expect(order).toEqual(['scroll', 'focus'])
    expect(el.focus).toHaveBeenCalledWith({ preventScroll: true })
  })

  it('does nothing when there is no field to go to', () => {
    expect(() => focusProblem(null)).not.toThrow()
    expect(() => focusProblem(undefined)).not.toThrow()
  })
})

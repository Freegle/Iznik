import { describe, it, expect, vi, beforeEach } from 'vitest'
import {
  setKeptToken,
  isMyPostsReturn,
  setReturnAnchor,
  noteLeftScroll,
  restoreReturn,
  clearReturn,
} from '~/composables/useMyPostsReturn'

function rowAt(top) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  el.getBoundingClientRect = vi.fn(() => ({ top }))
  return el
}

describe('useMyPostsReturn', () => {
  beforeEach(() => {
    setKeptToken(null)
    clearReturn()
    window.history.replaceState({}, '')
    window.scrollTo = vi.fn()
    window.scrollBy = vi.fn()
    Object.defineProperty(window, 'scrollY', {
      value: 0,
      writable: true,
      configurable: true,
    })
  })

  describe('isMyPostsReturn', () => {
    it('is a return when the entry carries the kept page token', () => {
      setKeptToken('abc')
      window.history.replaceState({ myPostsArrival: 'abc' }, '')
      expect(isMyPostsReturn()).toBe(true)
    })

    it('is not a return to an entry another page instance marked', () => {
      setKeptToken('abc')
      window.history.replaceState({ myPostsArrival: 'old' }, '')
      expect(isMyPostsReturn()).toBe(false)
    })

    it('is not a return when no page is kept', () => {
      window.history.replaceState({ myPostsArrival: 'abc' }, '')
      expect(isMyPostsReturn()).toBe(false)
    })

    it('is not a return to an unmarked entry', () => {
      setKeptToken('abc')
      expect(isMyPostsReturn()).toBe(false)
    })
  })

  describe('restoreReturn', () => {
    it('moves the page by however far the reply moved on screen', () => {
      const el = rowAt(500)
      setReturnAnchor(el)
      // Something 147px tall appeared above it while the member was away.
      el.getBoundingClientRect.mockReturnValue({ top: 647 })

      restoreReturn()

      expect(window.scrollBy).toHaveBeenCalledWith(0, 147)
    })

    it('does nothing when the reply is already where it was', () => {
      setReturnAnchor(rowAt(500))

      restoreReturn()

      expect(window.scrollBy).not.toHaveBeenCalled()
      expect(window.scrollTo).not.toHaveBeenCalled()
    })

    it('can be repeated without moving the page twice', () => {
      const el = rowAt(500)
      setReturnAnchor(el)
      el.getBoundingClientRect.mockReturnValue({ top: 647 })
      restoreReturn()
      el.getBoundingClientRect.mockReturnValue({ top: 500 })

      restoreReturn()

      expect(window.scrollBy).toHaveBeenCalledTimes(1)
    })

    it('goes back to the scroll position left at when there is no reply', () => {
      window.scrollY = 1234
      noteLeftScroll()

      restoreReturn()

      expect(window.scrollTo).toHaveBeenCalledWith(0, 1234)
    })

    it('falls back to the scroll position when the reply is gone', () => {
      window.scrollY = 900
      noteLeftScroll()
      const el = rowAt(500)
      setReturnAnchor(el)
      el.remove()

      restoreReturn()

      expect(window.scrollTo).toHaveBeenCalledWith(0, 900)
      expect(window.scrollBy).not.toHaveBeenCalled()
    })

    it('forgets the reply once cleared', () => {
      window.scrollY = 300
      noteLeftScroll()
      const el = rowAt(500)
      setReturnAnchor(el)
      el.getBoundingClientRect.mockReturnValue({ top: 647 })

      clearReturn()
      restoreReturn()

      expect(window.scrollBy).not.toHaveBeenCalled()
      expect(window.scrollTo).toHaveBeenCalledWith(0, 300)
    })
  })
})

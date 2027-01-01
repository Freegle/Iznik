import { describe, it, expect } from 'vitest'
import { twem, untwem } from '~/composables/useTwem'

describe('useTwem', () => {
  describe('twem', () => {
    it('coerces numeric input to a string', () => {
      expect(twem(42)).toBe('42')
    })

    it('leaves a plain string without escape markers unchanged', () => {
      expect(twem('hello world')).toBe('hello world')
    })

    it('returns non-string, non-number values unchanged', () => {
      const arr = [1, 2, 3]
      expect(twem(arr)).toBe(arr)
      expect(twem(null)).toBe(null)
      expect(twem(undefined)).toBe(undefined)
    })

    it('converts \\u<codepoint>\\u escape sequences to emoji', () => {
      // U+1F600 = 😀
      const result = twem('before \\\\u1f600\\\\u after')
      expect(result).toContain('before ')
      expect(result).toContain(' after')
      expect(result).toContain('😀')
    })

    it('handles multi-codepoint sequences joined with -', () => {
      // Flag example: U+1F1EC U+1F1E7 = 🇬🇧
      const result = twem('flag: \\\\u1f1ec-1f1e7\\\\u end')
      expect(result).toContain('🇬🇧')
      expect(result).toContain('flag: ')
      expect(result).toContain(' end')
    })

    it('decodes keycaps and sequences joined with a zero width joiner', () => {
      expect(twem('\\\\u23-fe0f-20e3\\\\u')).toBe('#\ufe0f\u20e3')
      expect(twem('\\\\u1f468-200d-1f469\\\\u')).toBe(
        '\u{1f468}\u200d\u{1f469}'
      )
    })

    it.each([
      ['plain letters', '\\\\u68-74-74-70\\\\u'],
      ['a digit on its own', '\\\\u31\\\\u'],
      ['a number far too long', '\\\\uffffffffffffffffffff\\\\u'],
      ['a value past the last code point', '\\\\u110000\\\\u'],
      ['half of a surrogate pair', '\\\\ud800\\\\u'],
      ['something that is not hex', '\\\\u1f600-zz\\\\u'],
    ])('leaves %s as written', (_, escape) => {
      const text = `see ${escape} now`
      expect(twem(text)).toBe(text)
    })

    it('round-trips with untwem', () => {
      const original = 'hello 😀 world'
      const escaped = untwem(original)
      const restored = twem(escaped)
      expect(restored).toContain('😀')
      expect(restored).toContain('hello')
      expect(restored).toContain('world')
    })
  })

  describe('untwem', () => {
    it('returns a plain string without emoji unchanged', () => {
      expect(untwem('no emoji here')).toBe('no emoji here')
    })

    it('replaces emoji with \\u<codepoint>\\u escape sequences', () => {
      const result = untwem('hi 😀')
      expect(result).toMatch(/\\\\u[0-9a-f]+\\\\u/i)
      expect(result).toContain('hi ')
    })
  })
})

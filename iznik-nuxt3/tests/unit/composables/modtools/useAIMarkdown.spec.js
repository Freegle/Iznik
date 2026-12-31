// @vitest-environment jsdom
// DOMPurify needs a full DOM to walk; happy-dom keeps every element.
import { describe, it, expect, vi } from 'vitest'
import { renderAIMarkdown } from '~/modtools/composables/useAIMarkdown'

// The real sanitiser, not the identity stub the other specs use. vitest.config.mts points isomorphic-dompurify at
// that stub, so the stub is what is replaced.
vi.mock('../../mocks/isomorphic-dompurify.js', async () => ({
  default: (await import('dompurify')).default,
}))

describe('renderAIMarkdown', () => {
  it('keeps links, lists, tables and code', () => {
    const html = renderAIMarkdown(
      [
        'See [the post](https://www.ilovefreegle.org/message/1).',
        '',
        '- one',
        '- two',
        '',
        '| a | b |',
        '|---|---|',
        '| 1 | 2 |',
        '',
        '`inline` and',
        '',
        '```',
        'block',
        '```',
      ].join('\n')
    )
    expect(html).toContain(
      '<a href="https://www.ilovefreegle.org/message/1">the post</a>'
    )
    expect(html).toContain('<li>one</li>')
    expect(html).toContain('<table>')
    expect(html).toContain('<td>2</td>')
    expect(html).toContain('<code>inline</code>')
    expect(html).toContain('<pre><code>block')
  })

  it('removes images, however they are written', () => {
    const html = renderAIMarkdown(
      [
        'Inline ![x](https://example.com/a.png?d=1)',
        '',
        'Reference ![y][r]',
        '',
        '[r]: https://example.com/b.png?d=2',
        '',
        '<img src="https://example.com/c.png">',
        '<picture><source srcset="https://example.com/d.png"></picture>',
        '<video poster="https://example.com/e.png"></video>',
        '<svg><image href="https://example.com/f.png"/></svg>',
        '<p style="background:url(https://example.com/g.png)">styled</p>',
        '<table background="https://example.com/h.png"><tr><td>t</td></tr></table>',
        '<form action="https://example.com/i"><input name="q"></form>',
        '<style>p{background:url(https://example.com/j.png)}</style>',
      ].join('\n')
    )
    expect(html).not.toContain('example.com')
    expect(html).not.toMatch(
      /<(img|picture|source|video|audio|svg|form|input|style)\b/i
    )
    expect(html).toContain('styled')
  })

  it('is empty for no text', () => {
    expect(renderAIMarkdown('')).toBe('')
    expect(renderAIMarkdown(null)).toBe('')
  })
})

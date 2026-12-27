import { describe, it, expect } from 'vitest'
import {
  suggestedReply,
  forDiscourse,
} from '~/modtools/composables/useSuggestedReply'

describe('suggestedReply', () => {
  it('is the blockquote under the heading, without the marks', () => {
    const answer = [
      '**The merge was refused**',
      '',
      '> a quote from the logs',
      '',
      '**Suggested reply**',
      '',
      '> Hi',
      '>',
      '> One account is a moderator.',
      '',
      '> So they cannot be merged.',
      '',
      '**Fact check**',
      '- The role: checked.',
    ].join('\n')
    expect(suggestedReply(answer)).toBe(
      'Hi\n\nOne account is a moderator.\n\nSo they cannot be merged.'
    )
  })

  it('reads a hash heading, a colon, Windows line ends and a paragraph that runs on', () => {
    expect(
      suggestedReply(
        '## Suggested reply to Pat:\r\n> It is fixed\r\nas of today.\r\n\r\nNotes for you.'
      )
    ).toBe('It is fixed\nas of today.')
  })

  it('takes everything up to the next heading when there is no blockquote', () => {
    expect(
      suggestedReply(
        '**Suggested reply**\nHi\n\nIt is fixed.\n\n**Fact check**\n- Yes.'
      )
    ).toBe('Hi\n\nIt is fixed.')
  })

  it('takes the last one when there are several', () => {
    expect(
      suggestedReply(
        '**Suggested reply**\n> First\n\n**Suggested reply**\n> Second'
      )
    ).toBe('Second')
  })

  it('is empty when the answer has none', () => {
    for (const answer of [
      null,
      '',
      'No reply is needed.',
      '**Suggested reply**',
      '**Suggested reply**\n\n**Fact check**\n- Nothing.',
    ]) {
      expect(suggestedReply(answer)).toBe('')
    }
  })
})

describe('forDiscourse', () => {
  it('tags the person in the greeting and drops the sign-off', () => {
    expect(forDiscourse('Hi\n\nIt is fixed.\n\nBest wishes', 'Pat_B')).toBe(
      'Hi @Pat_B\n\nIt is fixed.'
    )
    expect(forDiscourse('Hi Pat,\n\nIt is fixed.', 'Pat_B')).toBe(
      'Hi @Pat_B\n\nIt is fixed.'
    )
  })

  it('puts the tag first when there is no greeting line', () => {
    expect(forDiscourse('It is fixed.', 'Pat_B')).toBe('@Pat_B It is fixed.')
  })

  it('leaves a reply that already tags them', () => {
    expect(forDiscourse('Thanks @pat_b, it is fixed.', 'Pat_B')).toBe(
      'Thanks @pat_b, it is fixed.'
    )
    // Somebody else whose name starts the same way.
    expect(forDiscourse('Ask @Pat_Brown.', 'Pat_B')).toBe(
      '@Pat_B Ask @Pat_Brown.'
    )
  })
})

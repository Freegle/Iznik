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

  it('never offers the analysis: a reply has a heading, and is the blockquote straight after it', () => {
    for (const answer of [
      'Suggested reply should not name them. The cause is account 1234.\n\n> a line from the logs',
      'I have left out the suggested reply.\n> a line from the logs',
      '**Suggested reply**\nAccount 1234 bounced.\n\n> a line from the logs',
      '**Suggested reply:** Hi Pat, it is fixed.\n\nAccount 1234 bounced.',
    ]) {
      expect(suggestedReply(answer)).toBe('')
    }
  })

  it('reads the headings the helper uses', () => {
    for (const heading of [
      '**Suggested reply**',
      '**Suggested reply:**',
      '### Suggested reply',
      '## **Suggested reply**',
      '**Suggested reply** (to Pat)',
      'Suggested reply:',
    ]) {
      expect(suggestedReply(`${heading}\n\n> It is fixed.\n\nNotes.`)).toBe(
        'It is fixed.'
      )
    }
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

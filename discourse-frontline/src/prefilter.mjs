// Posts that need no model to read them, and posts that are not ours to read at all.
//
// Some posts are never kept: a private message, a restricted category. Some are kept
// as context for later but cost no model call: the helper's own post, a bare thank-you,
// a one-word reply. Everything else is looked at, whoever wrote it.

import { wordCount } from './text.mjs'

const THANKS = /\b(thanks?|thank you|thx|ta|cheers|great|brilliant|perfect|lovely|super|fab|wonderful|excellent|good to know|noted|understood|will do|ok(?:ay)?)\b/i
// A short post with any of these in it is saying something, however politely.
const NOT_JUST_THANKS = /\?|n't\b|\b(but|still|not|cannot|again|however|although|though|except|only|problem|issue|broken|wrong|missing|slow|error|fail|how|why|when|where|could|can you|please|can i|could i|also|ask|wondering|any idea|anyone|need|want)\b/i

// Words a report of something broken tends to use. A post with one of these is never
// settled as a thank-you or as too short to read.
const PROBLEM = /\b(?:error|bug|broken|glitch|crash\w*|fail(?:s|ed|ing)?|stuck|spinn\w+|fr[eo]zen?|freez\w+|(?:blank|white) (?:page|screen)|(?:not|isn't|doesn't|won't|stopped|can't|cannot|couldn't|unable to) (?:\w+ )?(?:work\w*|load\w*|open\w*|send\w*|sent|arriv\w*|receiv\w*|show\w*|log(?:ging)? ?in|sav\w*|post\w*|approv\w*|upload\w*|display\w*)|keeps? (?:crashing|logging|asking|failing))\b/i

export const soundsBroken = (text) => PROBLEM.test(text)

// The forum's own accounts, which nobody reads replies on.
export const FORUM_ACCOUNTS = new Set(['system', 'discobot'])

const RESOLVED = /\b((?:now |all )?(?:working|works|fixed|sorted|resolved)(?: now| again)?|that(?:'s| has| is) (?:fixed|sorted|done|worked)|all good|problem solved)\b/i

/**
 * @param {object} post a normalised post (see discourse.mjs)
 * @param {object} cfg
 * @param {{allowed: Set<number>, helperInTopic?: boolean}} ctx `allowed` is the ids of the
 *   categories anybody may read; `helperInTopic` is whether the helper has posted in this topic.
 * @returns {{store: false, why: string} | {store: true, look: false, why: string} | {store: true, look: true}}
 */
export function prefilter(post, cfg, { allowed, helperInTopic = false } = {}) {
  // A private message has no category. Those are never kept, whoever they are to.
  if (post.archetype === 'private_message' || post.categoryId === null || post.categoryId === undefined) return { store: false, why: 'private-message' }
  if (cfg.skipCategories.includes(post.categoryId)) return { store: false, why: 'category-never-read' }
  if (!allowed?.has(post.categoryId)) return { store: false, why: 'category-not-allowed' }

  // Only regular posts are ever kept. A whisper, a small action ("closed the topic") or a post
  // the forum has hidden or deleted is not the community's to read, whatever category it is in.
  if (post.postType !== 1) return { store: false, why: 'not-a-regular-post' }
  if (post.hidden) return { store: false, why: 'hidden' }

  const author = (post.author ?? '').toLowerCase()
  if (cfg.botUsername && author === cfg.botUsername) return { store: true, look: false, why: 'own' }
  if (FORUM_ACCOUNTS.has(author)) return { store: true, look: false, why: 'system' }

  const text = post.text ?? ''
  const words = wordCount(text)
  // A picture with no words is often the screenshot somebody was asked for.
  if (words === 0 && !post.hasImage) return { store: true, look: false, why: 'empty' }

  // Once the helper has spoken in a topic, even a short reply may answer its question.
  if (!helperInTopic) {
    // The order matters: "thanks, but it's still not working" is not a thank-you.
    if (words <= 14 && !NOT_JUST_THANKS.test(text) && !PROBLEM.test(text)) {
      if (RESOLVED.test(text)) return { store: true, look: false, why: 'resolved' }
      if (THANKS.test(text)) return { store: true, look: false, why: 'thanks' }
    }
    if (words <= 3 && !post.hasImage && !PROBLEM.test(text)) return { store: true, look: false, why: 'too-short' }
  }
  return { store: true, look: true }
}

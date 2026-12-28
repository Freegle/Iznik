import BaseAPI from '@/api/BaseAPI'

// Replies and faults suggested by the Discourse helper, for Support and Admin in ModTools.
export default class ForumReplyAPI extends BaseAPI {
  // params: status ('Pending' or 'All'), before (id), limit.
  fetch(params) {
    return this.$getv2('/forumreply', params)
  }

  // Just the number waiting.
  count() {
    return this.$getv2('/forumreply', { count: 1 })
  }

  // force sends although the topic could not be checked, or has newposts posts since the
  // suggestion was written: the number the volunteer has been told about.
  send(id, text, force, newposts) {
    return this.$patchv2('/forumreply', {
      id,
      action: 'Send',
      text,
      force: !!force,
      newposts: newposts || 0,
    })
  }

  // Answer a fault with the volunteer's own text, which also marks it as dealt with. force and newposts are as
  // for send, and force also covers a topic that has gone quiet.
  reply(id, text, force, newposts) {
    return this.$patchv2('/forumreply', {
      id,
      action: 'Reply',
      text,
      force: !!force,
      newposts: newposts || 0,
    })
  }

  discard(id) {
    return this.$patchv2('/forumreply', { id, action: 'Discard' })
  }

  // Say that a fault has been dealt with.
  done(id) {
    return this.$patchv2('/forumreply', { id, action: 'Done' })
  }
}

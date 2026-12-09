import BaseAPI from '@/api/BaseAPI'

// Suggested replies from the forum helper, for Support and Admin in ModTools.
export default class ForumReplyAPI extends BaseAPI {
  // params: status ('Pending' or 'All'), before (id), limit.
  fetch(params) {
    return this.$getv2('/forumreply', params)
  }

  // Just the number waiting.
  count() {
    return this.$getv2('/forumreply', { count: 1 })
  }

  send(id, text, force) {
    return this.$patchv2('/forumreply', {
      id,
      action: 'Send',
      text,
      force: !!force,
    })
  }

  discard(id) {
    return this.$patchv2('/forumreply', { id, action: 'Discard' })
  }
}

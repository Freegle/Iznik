<template>
  <NoticeMessage
    :variant="result.sent ? 'info' : 'warning'"
    class="mt-2"
    data-testid="forumreply-result"
  >
    <template v-if="result.sent">
      Sent.
      <template v-if="result.queued">
        Discourse is holding it for a moderator to approve.
      </template>
      <ExternalLink v-if="result.replyurl" :href="result.replyurl">
        See the reply
      </ExternalLink>
    </template>
    <template v-else-if="result.reason === 'overtaken'">
      {{ result.newposts }} new
      {{ result.newposts === 1 ? 'post' : 'posts' }} since this was written.
    </template>
    <template v-else-if="result.reason === 'unchecked'">
      Could not check for new posts.
    </template>
    <template v-else-if="result.reason === 'closed'">
      The topic is closed.
    </template>
    <template v-else-if="result.reason === 'quiet'">
      Nobody has posted in this topic for more than two days<template
        v-if="canForce"
        >.</template
      ><template v-else>, so it is too late to reply from here.</template>
    </template>
    <template v-else-if="result.reason === 'unconfirmed'">
      Discourse did not confirm this reply. Look at the topic before trying
      again.
    </template>
    <template v-else-if="result.reason === 'not-set-up'">
      Sending from here is not set up. Copy the reply and post it yourself.
    </template>
    <template v-else>{{ result.message }}</template>
    <div v-if="canForce" class="mt-2 d-flex flex-wrap gap-2">
      <ExternalLink :href="url" class="btn btn-sm btn-secondary">
        View topic
      </ExternalLink>
      <SpinButton
        variant="warning"
        size="sm"
        label="Send anyway"
        icon-name="paper-plane"
        :disabled="disabled"
        class="forum-reply__button"
        data-testid="forumreply-force"
        @handle="(callback) => emit('force', callback)"
      />
    </div>
  </NoticeMessage>
</template>
<script setup>
// What came of sending a reply to Discourse.
defineProps({
  // {sent, queued, replyurl, reason, newposts, message}, as the API answers.
  result: {
    type: Object,
    required: true,
  },
  // The topic.
  url: {
    type: String,
    required: true,
  },
  // Whether to offer Send anyway.
  canForce: {
    type: Boolean,
    default: false,
  },
  disabled: {
    type: Boolean,
    default: false,
  },
})

const emit = defineEmits(['force'])
</script>
<style scoped lang="scss">
.forum-reply__button {
  white-space: normal;
}
</style>

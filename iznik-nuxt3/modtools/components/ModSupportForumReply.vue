<template>
  <b-card no-body class="mb-3 forum-reply" data-testid="forumreply-card">
    <b-card-header class="d-flex flex-wrap align-items-center gap-2">
      <ExternalLink
        :href="suggestion.url"
        class="fw-bold forum-reply__title"
        data-testid="forumreply-title"
      >
        {{ suggestion.topictitle }}
      </ExternalLink>
      <span v-if="suggestion.category" class="small text-muted">
        {{ suggestion.category }}
      </span>
      <b-badge variant="info" data-testid="forumreply-kind">
        {{ kindLabel }}
      </b-badge>
      <span class="small text-muted ms-auto">
        {{ timeago(suggestion.created_at) }}
      </span>
    </b-card-header>
    <b-card-body>
      <p class="mb-1">
        <strong>{{ suggestion.author }}</strong> wrote:
        <b-badge
          v-if="suggestion.authorteam"
          variant="warning"
          data-testid="forumreply-team"
        >
          On the support team or Geeks
        </b-badge>
      </p>
      <div class="forum-reply__excerpt mb-3" data-testid="forumreply-excerpt">
        {{ suggestion.excerpt }}
      </div>

      <label
        class="small text-muted mb-1"
        :for="'forumreply-text-' + suggestion.id"
      >
        Suggested reply
      </label>
      <b-form-textarea
        :id="'forumreply-text-' + suggestion.id"
        v-model="text"
        rows="5"
        max-rows="14"
        :readonly="!pending"
        data-testid="forumreply-text"
      />

      <p
        v-if="suggestion.notes"
        class="small mt-2 mb-1"
        data-testid="forumreply-notes"
      >
        <strong>Why:</strong> {{ suggestion.notes }}
      </p>
      <ul
        v-if="sources.length"
        class="small mb-2 ps-3"
        data-testid="forumreply-sources"
      >
        <li v-for="(s, i) in sources" :key="i">
          <ExternalLink :href="s.url">{{ s.title || s.url }}</ExternalLink>
        </li>
      </ul>
      <NoticeMessage
        v-if="warnings.length"
        variant="warning"
        class="mt-2"
        data-testid="forumreply-warnings"
      >
        <div v-for="(w, i) in warnings" :key="i">{{ w }}</div>
      </NoticeMessage>
      <NoticeMessage
        v-if="suggestion.unconfirmed && pending"
        variant="warning"
        class="mt-2"
        data-testid="forumreply-unconfirmed-row"
      >
        An earlier attempt to send this was not confirmed. Look at the topic
        before sending again.
      </NoticeMessage>

      <NoticeMessage
        v-if="result"
        :variant="result.sent ? 'info' : 'warning'"
        class="mt-2"
        data-testid="forumreply-result"
      >
        <template v-if="result.sent">
          Sent.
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
        <template v-else-if="result.reason === 'unconfirmed'">
          The forum did not confirm this reply. Look at the topic before trying
          again.
        </template>
        <template v-else-if="result.reason === 'not-set-up'">
          Sending from here is not set up. Copy the reply and post it yourself.
        </template>
        <template v-else>{{ result.message }}</template>
        <div v-if="canForce" class="mt-2 d-flex flex-wrap gap-2">
          <ExternalLink :href="suggestion.url" class="btn btn-sm btn-secondary">
            View topic
          </ExternalLink>
          <SpinButton
            variant="warning"
            size="sm"
            label="Send anyway"
            icon-name="paper-plane"
            class="forum-reply__button"
            data-testid="forumreply-force"
            @handle="forceSend"
          />
        </div>
      </NoticeMessage>
    </b-card-body>

    <b-card-footer
      v-if="pending"
      class="d-flex flex-wrap align-items-center gap-2"
    >
      <SpinButton
        v-if="cansend"
        variant="primary"
        label="Send"
        icon-name="paper-plane"
        confirm
        class="forum-reply__button"
        data-testid="forumreply-send"
        @handle="send"
      />
      <SpinButton
        variant="secondary"
        label="Discard"
        icon-name="trash-alt"
        class="forum-reply__button"
        data-testid="forumreply-discard"
        @handle="discard"
      />
      <b-button
        variant="white"
        class="forum-reply__button"
        data-testid="forumreply-copy"
        @click="copy"
      >
        <v-icon icon="copy" /> {{ copied ? 'Copied' : 'Copy' }}
      </b-button>
      <ExternalLink :href="suggestion.url" class="ms-auto small">
        Open topic
      </ExternalLink>
    </b-card-footer>
    <b-card-footer
      v-else
      class="small text-muted"
      data-testid="forumreply-readonly"
    >
      {{ statusText }}
      <ExternalLink v-if="replyUrl" :href="replyUrl"
        >See the reply</ExternalLink
      >
    </b-card-footer>
  </b-card>
</template>
<script setup>
import { ref, computed, onBeforeUnmount } from 'vue'
import api from '~/api'
import { timeago } from '~/composables/useTimeFormat'

const props = defineProps({
  suggestion: {
    type: Object,
    required: true,
  },
  cansend: {
    type: Boolean,
    default: false,
  },
})

const emit = defineEmits(['decided'])

const runtimeConfig = useRuntimeConfig()
const apiInstance = api(runtimeConfig)

const KINDS = {
  Answer: 'Answer',
  Question: 'Question',
  Escalate: 'Suggests support mailbox',
}

const text = ref(props.suggestion.suggestion || '')
const result = ref(null)
const copied = ref(false)
// The row's state once this card has dealt with it.
const localStatus = ref(null)
const localReplyUrl = ref(null)
let copyTimer = null

const status = computed(() => localStatus.value || props.suggestion.status)
const pending = computed(
  () =>
    status.value === 'Pending' ||
    (status.value === 'Sending' && props.suggestion.unconfirmed)
)
const kindLabel = computed(
  () => KINDS[props.suggestion.kind] || props.suggestion.kind
)
const sources = computed(() => props.suggestion.sources || [])
const warnings = computed(() => props.suggestion.warnings || [])
const replyUrl = computed(
  () => localReplyUrl.value || props.suggestion.replyurl
)
const canForce = computed(
  () =>
    result.value &&
    !result.value.sent &&
    (result.value.reason === 'overtaken' || result.value.reason === 'unchecked')
)

const statusText = computed(() => {
  const s = props.suggestion
  const parts = [status.value]
  if (s.decidedname) parts.push('by ' + s.decidedname)
  if (s.decided_at) parts.push(timeago(s.decided_at))
  if (s.statusreason) parts.push(s.statusreason)
  return parts.join(', ') + '.'
})

async function doSend(callback, force) {
  try {
    const ret = await apiInstance.forumreply.send(
      props.suggestion.id,
      text.value,
      force
    )
    result.value = ret || {
      sent: false,
      reason: 'unconfirmed',
    }
    if (result.value.sent) {
      localStatus.value = 'Sent'
      localReplyUrl.value = result.value.replyurl || null
      emit('decided', props.suggestion.id)
    }
    callback(!!result.value.sent)
  } catch (e) {
    // A 4xx rejects: another volunteer has usually dealt with it already.
    result.value = {
      sent: false,
      reason: 'error',
      message:
        'Could not send this reply. It may already have been dealt with. Reload the list to check.',
    }
    callback(false)
  }
}

function send(callback) {
  return doSend(callback, false)
}

function forceSend(callback) {
  return doSend(callback, true)
}

async function discard(callback) {
  try {
    await apiInstance.forumreply.discard(props.suggestion.id)
    localStatus.value = 'Discarded'
    emit('decided', props.suggestion.id)
    callback()
  } catch (e) {
    result.value = {
      sent: false,
      reason: 'error',
      message:
        'Could not discard this reply. It may already have been dealt with. Reload the list to check.',
    }
    callback(false)
  }
}

async function copy() {
  try {
    await navigator.clipboard.writeText(text.value)
    copied.value = true
    clearTimeout(copyTimer)
    copyTimer = setTimeout(() => {
      copied.value = false
    }, 2000)
  } catch (e) {
    // Clipboard blocked: the text is still in the box to copy by hand.
  }
}

onBeforeUnmount(() => clearTimeout(copyTimer))
</script>
<style scoped lang="scss">
.forum-reply__excerpt {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  background: #f8f9fa;
  border-left: 3px solid #dee2e6;
  padding: 0.5rem 0.75rem;
}

.forum-reply__title {
  overflow-wrap: anywhere;
}

.forum-reply__button {
  white-space: normal;
}
</style>

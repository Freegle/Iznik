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
      <p
        v-if="suggestion.quote"
        class="small text-muted mb-1 forum-reply__quote"
        data-testid="forumreply-quote"
      >
        Will be quoted: {{ suggestion.quote }}
      </p>
      <p
        v-if="laterPosts > 0"
        class="small text-muted mb-3"
        data-testid="forumreply-later"
      >
        {{ laterPosts }} later {{ laterPosts === 1 ? 'post' : 'posts' }} when
        this was written.
      </p>

      <NoticeMessage
        v-if="ownPost"
        variant="info"
        class="mb-2"
        data-testid="forumreply-mine"
      >
        This is a reply to your own post. If it tells you what you need, discard
        it. If others should see it, leave it for somebody else to send.
      </NoticeMessage>
      <label
        class="small text-muted mb-1"
        :for="'forumreply-text-' + suggestion.id"
      >
        <template v-if="isFault">
          Question for the AI Support Helper. This is never posted.
        </template>
        <template v-else>Suggested reply</template>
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
          Nobody has posted in this topic for more than two days, so it is too
          late to reply from here.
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
          <ExternalLink :href="suggestion.url" class="btn btn-sm btn-secondary">
            View topic
          </ExternalLink>
          <SpinButton
            variant="warning"
            size="sm"
            label="Send anyway"
            icon-name="paper-plane"
            :disabled="!canSendText"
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
      <template v-if="isFault">
        <b-button
          variant="primary"
          class="forum-reply__button"
          data-testid="forumreply-ask"
          :disabled="!canSendText"
          @click="ask"
        >
          {{
            asked
              ? 'Back to the AI Support Helper'
              : 'Ask the AI Support Helper'
          }}
        </b-button>
        <SpinButton
          variant="white"
          label="Done"
          icon-name="check"
          class="forum-reply__button"
          data-testid="forumreply-done"
          @handle="done"
        />
      </template>
      <SpinButton
        v-if="cansend && !isFault && !ownPost"
        variant="primary"
        label="Send"
        icon-name="paper-plane"
        :disabled="!canSendText || unconfirmedWait"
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
      <ExternalLink v-if="replyUrl && !justSent" :href="replyUrl"
        >See the reply</ExternalLink
      >
    </b-card-footer>
    <ModSupportAskHelperModal
      v-if="question"
      ref="helper"
      :title="suggestion.topictitle"
      :question="question"
    />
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

// decided says that this card is finished with. It carries the id and what became of it, for the list to show:
// {sent, queued, replyurl} for a reply that was sent, {message} when another volunteer got there first, and
// {} for one that was discarded or done.
const emit = defineEmits(['decided'])

const runtimeConfig = useRuntimeConfig()
const apiInstance = api(runtimeConfig)

const KINDS = {
  Answer: 'Answer',
  Question: 'Question',
  Escalate: 'Suggests support mailbox',
  Fault: 'Fault to look into',
}

const text = ref(props.suggestion.suggestion || '')
const result = ref(null)
// Set for a minute after Discourse did not confirm a post, so Send is not pressed again straight away.
const unconfirmedWait = ref(false)
const copied = ref(false)
// What the AI Support Helper was last asked about this fault, and the pop-up it answers in.
const question = ref(null)
const helper = ref(null)
// The row's state once this card has dealt with it.
const localStatus = ref(null)
const localReplyUrl = ref(null)
let copyTimer = null
let waitTimer = null
const UNCONFIRMED_WAIT_MS = 60 * 1000

const status = computed(() => localStatus.value || props.suggestion.status)
const pending = computed(
  () =>
    status.value === 'Pending' ||
    (status.value === 'Sending' && props.suggestion.unconfirmed)
)
const kindLabel = computed(
  () => KINDS[props.suggestion.kind] || props.suggestion.kind
)
// A fault is something for the volunteer to look into. There is nothing to post.
const isFault = computed(() => props.suggestion.kind === 'Fault')
const asked = computed(() => question.value?.asked === text.value.trim())
const ownPost = computed(
  () => Boolean(props.suggestion.mine) && pending.value && !isFault.value
)
const sources = computed(() => props.suggestion.sources || [])
const warnings = computed(() => props.suggestion.warnings || [])
const replyUrl = computed(
  () => localReplyUrl.value || props.suggestion.replyurl
)
const canSendText = computed(() => text.value.trim().length > 0)
// A reply sent from this card just now has its link in the notice above, so the footer does not repeat it.
const justSent = computed(() => Boolean(result.value?.sent))
const laterPosts = computed(() => {
  const s = props.suggestion
  return (s.lastpostnumber || 0) - (s.postnumber || 0)
})
const canForce = computed(
  () =>
    pending.value &&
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

// The API's own message for a refusal, when it sent one.
function apiMessage(e) {
  const m = e?.response?.data?.message
  return typeof m === 'string' && m.trim() ? m : null
}

// The API's refusals that mean the suggestion is finished: sent, discarded, dealt with, replaced or gone.
const FINISHED =
  /^(Already sent|Already discarded|Already dealt with|This suggestion was replaced|Suggestion not found)/

// When another volunteer has already dealt with this suggestion, the card keeps the API's message,
// stops offering Send and Discard, and the waiting count drops by one. Any other refusal leaves the
// card as it is: someone may be sending it right now and the forum may yet refuse, and a 404 can
// also mean the API has no such route.
function dealtWithElsewhere(e) {
  const code = e?.response?.status
  if (code !== 409 && code !== 404) return
  if (!FINISHED.test(apiMessage(e) || '')) return
  localStatus.value = 'Dealt with'
  emit('decided', props.suggestion.id, { message: apiMessage(e) })
}

// Puts the question, as edited, to the AI Support Helper in a pop-up on this page. Asking the same thing again
// goes back to the answer.
function ask() {
  if (!asked.value) {
    const q = text.value.trim()
    question.value = {
      asked: q,
      text: `${q}\n\nReported on Discourse: ${props.suggestion.url}`,
    }
  }
  // The pop-up opens itself the first time.
  helper.value?.show()
}

async function doSend(callback, force, newposts) {
  if (!canSendText.value) {
    result.value = {
      sent: false,
      reason: 'error',
      message: 'Write a reply before sending.',
    }
    callback(false)
    return
  }

  try {
    const ret = await apiInstance.forumreply.send(
      props.suggestion.id,
      text.value,
      force,
      newposts
    )
    result.value = ret || {
      sent: false,
      reason: 'unconfirmed',
    }
    if (result.value.reason === 'unconfirmed') {
      unconfirmedWait.value = true
      clearTimeout(waitTimer)
      waitTimer = setTimeout(() => {
        unconfirmedWait.value = false
      }, UNCONFIRMED_WAIT_MS)
    }
    if (result.value.sent) {
      localStatus.value = 'Sent'
      localReplyUrl.value = result.value.replyurl || null
    }
    // The list takes this card away on the event, so the button is finished with first.
    callback(!!result.value.sent)
    if (result.value.sent) {
      emit('decided', props.suggestion.id, {
        sent: true,
        queued: !!result.value.queued,
        replyurl: result.value.replyurl || null,
      })
    }
  } catch (e) {
    // A 4xx rejects: another volunteer has usually dealt with it already.
    result.value = {
      sent: false,
      reason: 'error',
      message:
        apiMessage(e) ||
        'Could not send this reply. It may already have been dealt with. Reload the list to check.',
    }
    callback(false)
    dealtWithElsewhere(e)
  }
}

function send(callback) {
  return doSend(callback, false, 0)
}

// Send anyway covers only the new posts the notice counted. If more have arrived since, or the topic could
// not be checked before and now can, the API says so and the notice is shown again.
function forceSend(callback) {
  return doSend(callback, true, result.value?.newposts || 0)
}

function discard(callback) {
  return finish(callback, 'discard', 'Discarded', 'discard this reply')
}

function done(callback) {
  return finish(callback, 'done', 'Done', 'mark this as done')
}

async function finish(callback, action, finished, doing) {
  try {
    await apiInstance.forumreply[action](props.suggestion.id)
    localStatus.value = finished
    result.value = null
    callback()
    emit('decided', props.suggestion.id, {})
  } catch (e) {
    result.value = {
      sent: false,
      reason: 'error',
      message:
        apiMessage(e) ||
        `Could not ${doing}. It may already have been dealt with. Reload the list to check.`,
    }
    callback(false)
    dealtWithElsewhere(e)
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

onBeforeUnmount(() => {
  clearTimeout(copyTimer)
  clearTimeout(waitTimer)
})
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

/* A label may wrap, so that a long one does not make the card wider than a phone screen. */
.forum-reply :deep(.badge) {
  white-space: normal;
  text-align: left;
}
</style>

<template>
  <div class="mt-2" data-testid="faultreply">
    <b-button
      v-if="!editing"
      variant="primary"
      size="sm"
      data-testid="faultreply-edit"
      @click="edit"
    >
      <v-icon icon="pen" /> Edit and post
    </b-button>
    <template v-else>
      <label class="small text-muted mb-1" :for="id">
        Reply to {{ suggestion.author }} on Discourse
      </label>
      <b-form-textarea
        :id="id"
        v-model="text"
        rows="8"
        max-rows="16"
        data-testid="faultreply-text"
      />
      <p class="small text-muted mt-1 mb-2">
        Volunteers on Discourse will see this. Take out anything about a member
        that they do not need to know.
      </p>
      <ModSupportForumReplyResult
        v-if="result"
        :result="result"
        :url="suggestion.url"
        :can-force="canForce"
        :disabled="!text.trim()"
        class="mb-2"
        @force="forceSend"
      />
      <div v-if="!finished" class="d-flex flex-wrap gap-2">
        <SpinButton
          variant="primary"
          label="Post to Discourse"
          icon-name="paper-plane"
          :disabled="!text.trim() || unconfirmedWait"
          data-testid="faultreply-post"
          @handle="post"
        />
        <b-button
          variant="white"
          data-testid="faultreply-cancel"
          @click="editing = false"
        >
          Cancel
        </b-button>
      </div>
    </template>
  </div>
</template>
<script setup>
import { ref, computed, useId } from 'vue'
import api from '~/api'
import ModSupportForumReplyResult from '~/modtools/components/ModSupportForumReplyResult.vue'
import { useForumReplySend } from '~/modtools/composables/useForumReplySend'
import { forDiscourse } from '~/modtools/composables/useSuggestedReply'

// The reply that the AI Support Helper suggested for a fault reported on Discourse, for the volunteer to edit
// and post there.
const props = defineProps({
  // The fault, as listed by the API.
  suggestion: {
    type: Object,
    required: true,
  },
  // The words the AI Support Helper suggested.
  reply: {
    type: String,
    required: true,
  },
})

// {sent, queued, replyurl} once it is posted, or {message} when another volunteer got there first.
const emit = defineEmits(['decided'])

const id = useId()
const apiInstance = api(useRuntimeConfig())

const editing = ref(false)
const text = ref(null)
const finished = ref(false)

const { result, unconfirmedWait, send } = useForumReplySend(
  (words, force, newposts) =>
    apiInstance.forumreply.reply(props.suggestion.id, words, force, newposts),
  {
    onSent: (what) => decide({ sent: true, ...what }),
    onElsewhere: (message) => decide({ message }),
  }
)

const canForce = computed(
  () =>
    !finished.value &&
    ['overtaken', 'unchecked', 'quiet'].includes(result.value?.reason)
)

// Cancel keeps what has been written, for when it is opened again.
function edit() {
  if (text.value === null) {
    text.value = forDiscourse(props.reply, props.suggestion.author)
  }
  editing.value = true
}

function decide(what) {
  finished.value = true
  emit('decided', what)
}

function post(callback) {
  return send(callback, text.value, false, 0)
}

// Send anyway covers only the new posts the notice counted. If there are others, the API says so.
function forceSend(callback) {
  return send(callback, text.value, true, result.value?.newposts || 0)
}
</script>

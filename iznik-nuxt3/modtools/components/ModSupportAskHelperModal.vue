<template>
  <b-modal
    ref="modal"
    :title="suggestion.topictitle"
    size="xl"
    scrollable
    @hidden="closed"
  >
    <template #default>
      <ModSupportAIAssistant :question="question">
        <template #answer="{ text }">
          <ModSupportFaultReply
            v-if="cansend && suggestedReply(text)"
            :suggestion="suggestion"
            :reply="suggestedReply(text)"
            @decided="decided"
          />
        </template>
      </ModSupportAIAssistant>
    </template>
    <template #footer>
      <b-button variant="white" @click="hide">Close</b-button>
    </template>
  </b-modal>
</template>
<script setup>
import ModSupportAIAssistant from '~/modtools/components/ModSupportAIAssistant.vue'
import ModSupportFaultReply from '~/modtools/components/ModSupportFaultReply.vue'
import { suggestedReply } from '~/modtools/composables/useSuggestedReply'
import { useOurModal } from '~/composables/useOurModal'

// Puts a question about a fault to the AI Support Helper without leaving the page, and lets the volunteer post
// the reply it suggests. It opens as soon as it is made. Closing it leaves the conversation as it is, so show()
// goes back to it. It stays on the page once closed, so however it was closed useOurModal has to be told, or it
// would stop the next change of page.
defineProps({
  // The fault, as listed by the API.
  suggestion: {
    type: Object,
    required: true,
  },
  // {text}, asked at once. A new object is a new question in the same conversation.
  question: {
    type: Object,
    required: true,
  },
  // Whether the API can post to Discourse.
  cansend: {
    type: Boolean,
    default: false,
  },
})

// The fault is finished with. The card takes this pop-up off the page when it hears, so it is only told once
// the pop-up has closed.
const emit = defineEmits(['decided'])

const { modal, show, hide } = useOurModal()

let outcome = null

// Posting closes the pop-up. When somebody else got there first it stays open, so that what was written can
// still be copied.
function decided(what) {
  outcome = what
  if (what.sent) hide()
}

function closed() {
  hide()
  if (outcome) {
    const what = outcome
    outcome = null
    emit('decided', what)
  }
}

defineExpose({ show })
</script>

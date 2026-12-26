<template>
  <b-modal ref="modal" :title="title" size="xl" scrollable>
    <template #default>
      <ModSupportAIAssistant :question="question" />
    </template>
    <template #footer>
      <b-button variant="white" @click="hide">Close</b-button>
    </template>
  </b-modal>
</template>
<script setup>
import ModSupportAIAssistant from '~/modtools/components/ModSupportAIAssistant.vue'
import { useOurModal } from '~/composables/useOurModal'

// Puts a question to the AI Support Helper without leaving the page. It opens as soon as it is made. Closing
// it leaves the conversation as it is, so show() goes back to it.
defineProps({
  title: {
    type: String,
    required: true,
  },
  // {text}, asked at once. A new object is a new question in the same conversation.
  question: {
    type: Object,
    required: true,
  },
})

const { modal, show, hide } = useOurModal()

defineExpose({ show })
</script>

<template>
  <b-modal
    :model-value="showing"
    title="Switch account?"
    no-stacking
    @update:model-value="closed"
  >
    <p v-if="question.name">
      You're signed in as <strong>{{ question.name }}</strong
      >. This link is for a different account.
    </p>
    <p v-else>
      You're signed in to another account. This link is for a different one.
    </p>
    <template #footer>
      <b-button variant="white" @click="choose('switch')">
        Switch account
      </b-button>
      <b-button variant="primary" @click="choose('stay')">
        {{
          question.name
            ? 'Stay signed in as ' + question.name
            : 'Stay signed in'
        }}
      </b-button>
    </template>
  </b-modal>
</template>
<script setup>
import { computed } from 'vue'
import { switchAccountQuestion as question } from '~/composables/emailedLinkSignIn'

const showing = computed(() => !!question.answer)

function choose(choice) {
  question.answer?.(choice)
}

function closed(open) {
  // Closing it any other way keeps the account they are in.
  if (!open) {
    choose('stay')
  }
}
</script>

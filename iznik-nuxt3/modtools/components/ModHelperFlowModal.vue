<template>
  <b-modal
    ref="modal"
    title="How the Helper handles a conversation"
    size="xl"
    scrollable
    no-stacking
    @hidden="emit('hidden')"
  >
    <template #default>
      <p class="text-muted">
        How the Helper manages replies to a clearance. Each box is a stage in
        the conversation, and the arrows say what moves it on.
      </p>
      <ClientOnly>
        <HelperFlowChart />
      </ClientOnly>
    </template>
    <template #footer>
      <b-button variant="white" @click="hide">Close</b-button>
    </template>
  </b-modal>
</template>
<script setup>
import HelperFlowChart from '~/modtools/components/HelperFlowChart.client.vue'
import { useOurModal } from '~/composables/useOurModal'

const emit = defineEmits(['hidden'])

const { modal, hide } = useOurModal()
</script>

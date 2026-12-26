<template>
  <div
    v-if="marks.length"
    class="myposts-interested"
    data-testid="myposts-interested"
  >
    <h5 class="myposts-interested__head">
      <v-icon icon="check" class="text-success me-1" />Posts you're interested
      in
    </h5>
    <MyPostsInterestedRow
      v-for="m in marks"
      :id="m.msgid"
      :key="m.msgid"
      @remove="remove"
    />
  </div>
</template>

<script setup>
import { ref, onMounted, watch } from 'vue'
import { useMessageStore } from '~/stores/message'
import {
  interestedChanges,
  listInterested,
  removeInterested,
} from '~/composables/useInterested'
import MyPostsInterestedRow from '~/components/MyPostsInterestedRow'

// The posts the member marked "I'm interested" that are still open, newest first. Shown in the app
// too: listing needs no arm, and a member who marked keeps their list whatever happens to the
// experiment. Hidden when there are none, and when the API has no such list.
const props = defineProps({
  // Goes up on each new visit to My Posts, which is kept in memory and not mounted again.
  visit: {
    type: Number,
    required: false,
    default: 0,
  },
})

const messageStore = useMessageStore()
const marks = ref([])

async function load() {
  const list = (await listInterested()).filter((m) => m && m.open && m.msgid)
  await Promise.all(list.map((m) => messageStore.fetch(m.msgid)))
  marks.value = list
}

onMounted(load)
watch([() => props.visit, interestedChanges], load)

async function remove(id) {
  if (await removeInterested(id)) {
    marks.value = marks.value.filter((m) => m.msgid !== id)
  }
}
</script>

<style scoped lang="scss">
.myposts-interested {
  margin-bottom: 1rem;
  padding: 0.75rem 0.5rem 0;
}
</style>

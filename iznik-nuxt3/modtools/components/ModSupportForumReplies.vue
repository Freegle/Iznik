<template>
  <div class="p-2">
    <p class="text-muted small">
      The Discourse helper reads new posts on Discourse. It suggests replies,
      and points out faults that somebody should look into. Nothing is posted
      until you send it. Suggestions are kept for a month.
    </p>
    <NoticeMessage
      v-if="loaded && !error && helperStale"
      variant="warning"
      class="mb-2"
      data-testid="forumreplies-stale"
    >
      <template v-if="lastLap">
        The Discourse helper has not run since {{ timeago(lastLap) }}.
      </template>
      <template v-else>The Discourse helper has not run yet.</template>
    </NoticeMessage>
    <p
      v-else-if="loaded && !error && lastLap"
      class="small text-muted"
      data-testid="forumreplies-lastlap"
    >
      It last looked at the forum {{ timeago(lastLap) }}.
    </p>

    <div class="mb-3">
      <b-form-radio-group
        v-model="filter"
        :options="filterOptions"
        buttons
        button-variant="outline-secondary"
        size="sm"
        data-testid="forumreplies-filter"
        @update:model-value="reload"
      />
    </div>

    <NoticeMessage
      v-if="outcome"
      :variant="outcome.sent ? 'primary' : 'warning'"
      class="forum-replies__outcome mb-3"
      data-testid="forumreplies-outcome"
    >
      <strong>{{ outcome.title }}</strong
      >:
      <template v-if="outcome.sent">
        reply sent.
        <template v-if="outcome.queued">
          Discourse is holding it for a moderator to approve.
        </template>
        <ExternalLink v-if="outcome.replyurl" :href="outcome.replyurl">
          See the reply
        </ExternalLink>
      </template>
      <template v-else>{{ outcome.message }}</template>
    </NoticeMessage>

    <NoticeMessage v-if="error" variant="info" data-testid="forumreplies-error">
      Discourse suggestions are not available at the moment.
    </NoticeMessage>
    <div v-else-if="loading && !suggestions.length" class="text-center p-4">
      <b-spinner />
    </div>
    <p
      v-else-if="loaded && !suggestions.length"
      class="text-muted"
      data-testid="forumreplies-empty"
    >
      {{
        filter === 'Pending'
          ? 'Nothing is waiting.'
          : 'Nothing was suggested in the last month.'
      }}
    </p>

    <ModSupportForumReply
      v-for="s in suggestions"
      :key="s.id"
      :suggestion="s"
      :cansend="cansend"
      @decided="decided"
    />

    <div v-if="more" class="text-center mt-3">
      <b-button
        variant="outline-secondary"
        :disabled="loading"
        data-testid="forumreplies-more"
        @click="load"
      >
        <b-spinner v-if="loading" small /> Load more
      </b-button>
    </div>
  </div>
</template>
<script setup>
import { ref, computed, onMounted } from 'vue'
import api from '~/api'
import { timeago } from '~/composables/useTimeFormat'

const PAGE = 50
const STALE_MS = 30 * 60 * 1000

const emit = defineEmits(['count'])

const runtimeConfig = useRuntimeConfig()
const apiInstance = api(runtimeConfig)

const filterOptions = [
  { text: 'Waiting', value: 'Pending' },
  { text: 'Last month', value: 'All' },
]

const filter = ref('Pending')
const suggestions = ref([])
const loading = ref(false)
const loaded = ref(false)
const error = ref(false)
const more = ref(false)
const cansend = ref(false)
const helper = ref(null)
const pending = ref(null)
// What became of the last card that left the waiting list, when there is something to say about it.
const outcome = ref(null)

// When the API last heard from the helper, by the API's own clock. The helper's own
// time is the fallback for a record made before the API stamped it.
const lastLap = computed(
  () => helper.value?.received || helper.value?.lastlap || null
)

const helperStale = computed(() => {
  if (!lastLap.value) return true
  const t = new Date(lastLap.value).getTime()
  return isNaN(t) || Date.now() - t > STALE_MS
})

function setPending(n) {
  if (typeof n === 'number' && n !== pending.value) {
    pending.value = n
    emit('count', n)
  }
}

// Each call takes a number. A response that is not from the latest call is for a list that has been
// replaced, so it is dropped.
let requestSeq = 0

async function load() {
  const mine = ++requestSeq
  loading.value = true
  try {
    const params = { status: filter.value, limit: PAGE }
    if (suggestions.value.length) {
      params.before = suggestions.value[suggestions.value.length - 1].id
    }
    const ret = await apiInstance.forumreply.fetch(params)
    if (mine !== requestSeq) return
    const page = ret?.suggestions || []
    suggestions.value.push(...page)
    more.value = page.length === PAGE
    cansend.value = !!ret?.cansend
    helper.value = ret?.helper || null
    setPending(ret?.pending)
    error.value = false
  } catch (e) {
    if (mine !== requestSeq) return
    error.value = true
  } finally {
    if (mine === requestSeq) {
      loading.value = false
      loaded.value = true
    }
  }
}

function reload() {
  suggestions.value = []
  more.value = false
  error.value = false
  outcome.value = null
  load()
}

// A card was dealt with: the waiting count drops by one and the card leaves the waiting list. What became of
// it is said above the list, with the link to a reply that was sent.
function decided(id, what) {
  if (typeof pending.value === 'number' && pending.value > 0) {
    pending.value--
    emit('count', pending.value)
  }
  if (filter.value === 'Pending') {
    const title = suggestions.value.find((s) => s.id === id)?.topictitle
    outcome.value = what.sent || what.message ? { ...what, title } : null
    suggestions.value = suggestions.value.filter((s) => s.id !== id)
    if (!suggestions.value.length && more.value) load()
  }
}

onMounted(load)
</script>
<style scoped lang="scss">
/* The card may have been well down the list, so the line follows the page. */
.forum-replies__outcome {
  position: sticky;
  top: 75px;
  z-index: 2;
}
</style>

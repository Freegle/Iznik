<template>
  <div class="profile-post-list">
    <nuxt-link
      v-for="post in rows"
      :key="post.id"
      :to="post.link"
      class="post-row"
    >
      <span class="post-subject">{{ post.subject }}</span>
      <span class="post-detail">{{ post.state }} · {{ post.date }}</span>
    </nuxt-link>
    <button
      v-if="shown < posts.length"
      type="button"
      class="show-more"
      @click="showMore"
    >
      Show more
    </button>
  </div>
</template>

<script setup>
// The posts behind a number on a profile, one line each. Not MessageList: that is the Browse feed, which
// leaves out taken posts and records what it shows as browsing.
import { computed, ref } from 'vue'
import { useMessageStore } from '~/stores/message'
import { dateshortNoYear } from '~/composables/useTimeFormat'

const PAGE = 20

const props = defineProps({
  // Summaries from the API: they have no subject, which comes with the full post.
  posts: {
    type: Array,
    required: true,
  },
})

const messageStore = useMessageStore()
const shown = ref(PAGE)

const visible = computed(() => props.posts.slice(0, shown.value))

function state(post) {
  if (post.successful) {
    return post.type === 'Offer' ? 'Taken' : 'Received'
  }

  if (post.hasoutcome) {
    return 'Closed'
  }

  return post.promised ? 'Promised' : 'Open'
}

// noguard: the profile also opens in a modal, which takes a link without it as Back (useOurModal).
// showtaken: the post's page otherwise says a finished post isn't available.
function link(post) {
  const finished = post.successful || post.hasoutcome

  return `/message/${post.id}?noguard=true${finished ? '&showtaken=1' : ''}`
}

const rows = computed(() =>
  visible.value.map((post) => ({
    id: post.id,
    link: link(post),
    subject:
      messageStore.byId(post.id)?.subject ||
      (post.type === 'Offer' ? 'An OFFER' : 'A WANTED'),
    state: state(post),
    date: dateshortNoYear(post.date),
  }))
)

function fetchSubjects() {
  // If this fails each row still links to its post, as "An OFFER".
  messageStore
    .fetchMultiple(visible.value.map((post) => post.id))
    .catch(() => {})
}

function showMore() {
  shown.value += PAGE
  fetchSubjects()
}

fetchSubjects()
</script>

<style scoped lang="scss">
@import 'assets/css/_color-vars.scss';

.profile-post-list {
  padding: 0 0.5rem;
}

.post-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 1rem;
  min-height: 44px;
  padding: 0.5rem;
  border-bottom: 1px solid $color-gray--lighter;
  color: $color-gray--darker;
  text-decoration: none;

  &:hover .post-subject,
  &:focus-visible .post-subject {
    text-decoration: underline;
  }
}

.post-subject {
  min-width: 0;
  overflow-wrap: anywhere;
}

.post-detail {
  flex-shrink: 0;
  font-size: 0.8rem;
  color: var(--color-gray-600);
}

.show-more {
  display: block;
  width: 100%;
  min-height: 44px;
  border: 0;
  background: none;
  color: $color-success;
  font-weight: 600;
}
</style>

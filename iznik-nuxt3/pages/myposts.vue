<template>
  <client-only v-if="me">
    <DonationAskModal
      v-if="showDonationAskModal"
      @hidden="showDonationAskModal = false"
    />

    <b-container fluid class="p-0 p-xl-2">
      <h1 class="visually-hidden">My posts</h1>
      <b-row class="m-0">
        <b-col cols="0" lg="3" class="p-0 pe-1">
          <VisibleWhen :at="['lg', 'xl', 'xxl']">
            <SidebarLeft
              ad-unit-path="/22794232631/freegle_myposts_desktop"
              ad-div-id="div-gpt-ad-1692868003771-0"
            />
          </VisibleWhen>
        </b-col>
        <b-col cols="12" lg="6" class="p-0">
          <AppUpdateAvailable v-if="mobileStore.isApp" />
          <ExpectedRepliesWarning
            v-if="me && me.expectedreplies"
            :count="me.expectedreplies"
            :chats="me.expectedchats"
          />
          <div v-if="!me" class="d-flex justify-content-center mt-4 flex-wrap">
            <b-button variant="primary" size="lg" @click="forceLogin">
              Log in to continue <v-icon icon="angle-double-right" />
            </b-button>
          </div>
          <div v-else class="my-posts-body">
            <NewUserInfo v-if="newUserPassword" :password="newUserPassword" />
            <MyPostsDonationAsk
              v-else-if="type === 'Offer' && !donated && askForDonations"
              @donation-made="donationMade"
            />

            <!-- Just posted a WANTED? Show any matching offers already available
                 nearby, now that the post is safely in. -->
            <WantedMatches
              v-if="justPostedWanted"
              :query="wantedMatchQuery"
              :lat="justPostedWanted.lat || 0"
              :lng="justPostedWanted.lng || 0"
            />

            <MyPostsClearances :posts="posts" />

            <MyPostsInterested :visit="visit" />

            <MyPostsPostsList
              :posts="posts"
              :loading="loading"
              :default-expanded="posts.length <= 5"
              :show="shownCount"
              @load-more="loadMore"
              @toggle-old="resetInfiniteScroll"
            />

            <MyPostsSearchesList v-if="loadedMore" />
          </div>
        </b-col>
        <b-col cols="0" lg="3" class="p-0 ps-1">
          <VisibleWhen :at="['lg', 'xl', 'xxl']">
            <SidebarRight
              :show-job-opportunities="false"
              ad-unit-path="/22794232631/freegle_myposts_desktop_right"
              ad-div-id="div-gpt-ad-1709056727559-0"
              :jobs="false"
            />
          </VisibleWhen>
        </b-col>
      </b-row>
    </b-container>
  </client-only>
</template>
<script setup>
import { useAuthStore } from '~/stores/auth'
import { useMobileStore } from '~/stores/mobile'
import { useMessageStore } from '~/stores/message'
import { useSearchStore } from '~/stores/search'
import { useMe } from '~/composables/useMe'
import { buildHead } from '~/composables/useBuildHead'
import { useFavoritePage } from '~/composables/useFavoritePage'
import {
  ref,
  computed,
  watch,
  onMounted,
  onActivated,
  onBeforeUnmount,
  defineAsyncComponent,
  useHead,
  useRouter,
} from '#imports'

import VisibleWhen from '~/components/VisibleWhen'
import SidebarLeft from '~/components/SidebarLeft'
import SidebarRight from '~/components/SidebarRight'
import ExpectedRepliesWarning from '~/components/ExpectedRepliesWarning'
import WantedMatches from '~/components/WantedMatches.vue'
import MyPostsPostsList from '~/components/MyPostsPostsList.vue'
import MyPostsClearances from '~/components/MyPostsClearances.vue'
import MyPostsInterested from '~/components/MyPostsInterested.vue'
import MyPostsSearchesList from '~/components/MyPostsSearchesList.vue'
import MyPostsDonationAsk from '~/components/MyPostsDonationAsk.vue'
import NewUserInfo from '~/components/NewUserInfo.vue'
import { useDonationAskModal } from '~/composables/useDonationAskModal'
import { useTrystStore } from '~/stores/tryst'
import { useMiscStore } from '~/stores/misc'
import { useRuntimeConfig } from '#app'
import { action } from '~/composables/useClientLog'
import { onBeforeRouteLeave } from 'vue-router'
import {
  setKeptToken,
  isMyPostsReturn,
  noteLeftScroll,
  restoreReturn,
  clearReturn,
} from '~/composables/useMyPostsReturn'

console.log('My Posts page setup')
const DonationAskModal = defineAsyncComponent(
  () => import('~/components/DonationAskModal')
)

const authStore = useAuthStore()
const mobileStore = useMobileStore()
const messageStore = useMessageStore()
const searchStore = useSearchStore()
const trystStore = useTrystStore()
const router = useRouter()
// Use me and myid computed properties from useMe composable for consistency
const { me, myid, askForDonations } = useMe()

const runtimeConfig = useRuntimeConfig()
const ids = ref([])
const type = ref(null)
const newUserPassword = ref(null)
const donated = ref(false)

definePageMeta({
  layout: 'login',
  // Kept in memory while the member is elsewhere, so that Back from a chat
  // opened here lands on the same post with the same replies open. A page that
  // is rebuilt has a different height until everything has loaded, so the
  // browser's saved scroll position points at the wrong place. Not kept when
  // this was the first page shown after the site or app opened: Nuxt rebuilds
  // the layout the first time anyone returns to that page (nuxt/nuxt#15214).
  keepalive: true,
  // On a return to the entry this page is still showing, the page puts itself
  // back (composables/useMyPostsReturn.js) and the router leaves the scroll.
  scrollToTop: () => !isMyPostsReturn(),
})

const PAGE_TITLE = 'My Posts'

useHead(
  buildHead(
    router.currentRoute.value,
    runtimeConfig,
    PAGE_TITLE,
    "See OFFERs/WANTEDs that you've posted, and replies to them.",
    null,
    {
      class: 'overflow-y-scroll',
    }
  )
)

useFavoritePage('myposts')

// Goes up on each new visit, for the parts of the page that load themselves.
const visit = ref(0)

const { showDonationAskModal } = await useDonationAskModal()

// `posts` holds both OFFERs and WANTEDs (both old and active)
const posts = computed(() => messageStore.byUserList[myid.value] || [])

// After posting a WANTED, surface any offers already available nearby that
// match it. We deliberately don't do this during compose (it distracts from
// getting the post in) — only once the post is live, here on the landing page.
// The just-posted message id arrives via history.state (see onMounted -> ids).
const justPostedWanted = computed(() => {
  if (type.value !== 'Wanted' || !ids.value?.length) return null
  return messageStore.list[ids.value[0]] || null
})
const wantedMatchQuery = computed(() => {
  const m = justPostedWanted.value
  if (!m) return ''
  if (m.item && typeof m.item === 'object') return m.item.name || ''
  if (typeof m.item === 'string' && m.item) return m.item
  return m.subject || ''
})

const loading = ref(true)

// again: refresh a page that has been shown before. What is already showing stays
// up, with no spinner, and the posts are read in one go. Reading the active ones
// first would drop the old ones for a moment, and for a member who has them open
// the infinite scroll would take that short list as the whole of it and stop.
async function loadPosts(userid, again = false) {
  if (!again || !messageStore.byUserList[userid]) {
    loading.value = true
  }

  // Fetch active posts first — server filters expired messages
  await messageStore.fetchByUser(userid, !again, true)

  // Fetch full message details for active posts and wait for them —
  // this means MyMessage components will have data in the store at mount
  // time, so they render immediately without waiting for IntersectionObserver.
  const activePosts = (messageStore.byUserList[userid] || [])
    .filter((p) => !p.hasoutcome)
    .slice(0, 10)
  if (activePosts.length > 0) {
    await Promise.all(activePosts.map((p) => messageStore.fetch(p.id)))
  }

  loading.value = false

  if (!again) {
    // Fetch all posts (including old) in background — don't await
    messageStore.fetchByUser(userid, false, false)
  }

  // No need to wait for searches and trysts - often below the fold.
  searchStore.fetch(userid)
  trystStore.fetch()
}

watch(
  myid,
  (newMyid, oldMyid) => {
    if (oldMyid) {
      // A different member on the same kept-alive page (logout does not reload):
      // nothing the last one was shown on arrival belongs to this one.
      clearArrival()
      resetInfiniteScroll()
      loadedMore.value = false
    }

    if (newMyid) {
      // Returned, so that Vue sees a failure and the member is told about it.
      return loadPosts(newMyid)
    }
  },
  {
    immediate: true,
  }
)

// When the background active=false fetch updates byUserList, prefetch details
// for any active posts that weren't returned by the active=true fetch.
watch(posts, (newPosts) => {
  const toFetch = newPosts.filter(
    (p) => !p.hasoutcome && !messageStore.byId(p.id)
  )
  if (toFetch.length > 0) {
    toFetch.forEach((p) => messageStore.fetch(p.id))
  }
})

const shownCount = ref(1)
const loadedMore = ref(false)
function resetInfiniteScroll() {
  shownCount.value = 1
}

function loadMore(infiniteLoaderInstance) {
  if (!me.value) {
    // Auth hasn't hydrated yet — don't call complete() as that permanently
    // stops the observer. Call loaded() and let it retry on next scroll.
    infiniteLoaderInstance.loaded()
    return
  }

  shownCount.value++

  if (shownCount.value > posts.value.length) {
    shownCount.value = posts.value.length

    if (posts.value.length === 0) {
      // Posts haven't loaded yet — don't call complete() prematurely.
      infiniteLoaderInstance.loaded()
    } else {
      infiniteLoaderInstance.complete()
    }
  } else {
    infiniteLoaderInstance.loaded()
  }

  loadedMore.value = true
}

function forceLogin() {
  authStore.forceLogin = true
}

// The page is kept alive, so it is shown again rather than rebuilt. Each arrival
// marks its history entry with a fresh token; finding our own token again on
// activation means the member has come Back to the entry they left (from a chat,
// say), and the page must stay exactly as it was. Anything else is a new visit.
let arrivalToken = null

function markArrival() {
  arrivalToken = String(Date.now()) + Math.random()
  setKeptToken(arrivalToken)
  window.history.replaceState(
    { ...window.history.state, myPostsArrival: arrivalToken },
    ''
  )
}

function isReturnToSameEntry() {
  return (
    arrivalToken !== null &&
    window.history.state?.myPostsArrival === arrivalToken
  )
}

let arrivalClearTimer = null

function clearArrival() {
  stopSplitPoll()
  window.clearTimeout(arrivalClearTimer)
  type.value = null
  ids.value = []
  newUserPassword.value = null
  donated.value = false
}

// What the give and ask flows hand over when they bring the member here.
function readArrival() {
  const state = window.history.state || {}
  type.value = state.type || null

  if (type.value) {
    arrivalClearTimer = window.setTimeout(() => {
      // Keep the router's own fields (position, back, scroll): without them it
      // cannot find the saved scroll position for this entry.
      window.history.replaceState(
        { ...window.history.state, ids: null, type: null },
        ''
      )
    }, 5000)

    if (type.value === 'Offer' && myid) {
      action('Myposts viewed after Offer', { messageIds: ids.value })
    }
  }

  if (state.ids?.length) {
    ids.value = state.ids
    newUserPassword.value = state.newpassword
  }

  if (type.value === 'Offer' && ids.value?.length) {
    watchForSplit(ids.value)
  }
}

onMounted(() => {
  if (window.history.state?.myPostsArrival) {
    // This entry was shown before, so this is a return to a page that was
    // rebuilt rather than kept (the first page shown after opening). The
    // router may have left the scroll to the page, and nothing is left to put
    // back, so start at the top as a rebuilt page always has.
    window.scrollTo(0, 0)
  }

  readArrival()
  markArrival()
})

onBeforeRouteLeave(() => {
  noteLeftScroll()
})

onBeforeUnmount(() => {
  setKeptToken(null)
})

// Whether this also runs on the first visit depends on when the page finishes
// its async setup, so do not count calls: before onMounted there is no token
// yet, and straight after it the token is still on this entry.
onActivated(() => {
  if (arrivalToken === null) {
    return
  }

  // The phone header shows the title buildHead stored when setup ran, which
  // a kept page does not run again; the page shown in between replaced it.
  useMiscStore().pageTitle = PAGE_TITLE

  // The page to open next time is the last one shown, and that was set in setup too.
  useFavoritePage('myposts')

  const back = isReturnToSameEntry()

  // A search on Browse empties the message store, these posts included. Then
  // there is nothing here to go back to, and the posts have to be read again.
  const emptied = myid.value && !messageStore.byUserList[myid.value]

  if (back && !emptied) {
    // Back from a chat: leave everything where it was. Refetching here could
    // add a reply above the post they were on and move it. Put the page back
    // now, and once more after the next frame in case the header changing
    // back from the chat's moved anything.
    restoreReturn()
    window.requestAnimationFrame(() => {
      restoreReturn()
      clearReturn()
    })
    return
  }

  if (back) {
    // The router left the scroll to this page: start at the top, as a page that
    // was rebuilt does.
    window.scrollTo(0, 0)
  }

  clearReturn()

  clearArrival()
  readArrival()
  markArrival()
  visit.value++

  if (myid.value) {
    return loadPosts(myid.value, true)
  }
})

// A new OFFER of several things is split into items a minute or two after it is
// posted (docs/developers/reference/auto-split.md). Refresh it for a few minutes so
// the split appears here, with its Undo, without a reload.
const SPLIT_POLL_MS = 20000
const SPLIT_POLL_TIMES = 9
let splitPoll = null
function stopSplitPoll() {
  if (splitPoll) {
    window.clearInterval(splitPoll)
    splitPoll = null
  }
}
function watchForSplit(msgids) {
  let times = 0
  splitPoll = window.setInterval(async () => {
    times++
    const waiting = msgids.filter((id) => !messageStore.byId(id)?.autosplit)
    if (!waiting.length || times > SPLIT_POLL_TIMES) {
      stopSplitPoll()
      return
    }
    await Promise.all(
      waiting.map((id) => messageStore.fetch(id, true).catch(() => null))
    )
  }, SPLIT_POLL_MS)
}
onBeforeUnmount(stopSplitPoll)

function donationMade() {
  action('Donation made from myposts', { messageIds: ids.value })
  donated.value = true
}
</script>
<style scoped lang="scss">
@import 'assets/css/sticky-banner.scss';
@import 'assets/css/sidebar-ads.scss';
@import 'assets/css/navbar.scss';

.my-posts-body {
  /* Room for the fixed bottom navigation bar, which slides back over the end
     of the page when scrolling stops (Discourse 9808/805). It sits here rather
     than on the posts list so that the searches panel, which renders after the
     list, is not left under the bar. */
  padding-bottom: $page-bottom-padding;
}
</style>

import pluralize from 'pluralize'
import { useMiscStore } from '~/stores/misc'
import { useNewsfeedStore } from '~/stores/newsfeed'
import { useMessageStore } from '~/stores/message'
import { useNotificationStore } from '~/stores/notification'
import { useChatStore } from '~/stores/chat'
import { useAuthStore } from '~/stores/auth'
import { fetchMe } from '~/composables/useMe'
import { useRuntimeConfig } from '#app'
import { TYPING_TIME_INVERVAL } from '~/constants'
import { classifyStaleBuild } from '~/composables/useStaleBuild'
import { useCommunityEventStore } from '~/stores/communityevent'
import { useVolunteeringStore } from '~/stores/volunteering'
import { useMobileStore } from '~/stores/mobile'
import { combinedBadgeCount } from '~/composables/useBadgeCount'
import { useLockdownStore } from '~/stores/lockdown'

export const navBarHidden = ref(false)

let navBarTimeout = null
let lastScrollTime = 0
let countsInitialized = false

// The running instance's "fetch the counts now": one loop owns the 60s timer
// (countsInitialized), and this is how anything outside it - the app's resume
// handler in stores/mobile.js, the visibility listener below - asks that loop
// to go early instead of starting a second one.
let refreshCountsNow = null
let visibilityHandler = null

// refreshNavbarCounts fetches every navbar count immediately and restarts the
// 60s cycle from now. Call it whenever the page comes back to life after a
// gap the timer slept through: the app resuming from the background, a tab
// becoming visible again. Without it the unread badge showed whatever the
// last poll before the phone slept had found - a member's badge read 0 for
// half an hour of ChitChat while two new posts sat in reach, until Browse
// fetched its own count (2026-09-06).
export function refreshNavbarCounts() {
  if (refreshCountsNow) {
    refreshCountsNow()
  }
}

// resetNavbarCountsForTest forgets the running loop and its visibility hook,
// so a test can mount a fresh navbar without the previous one's listener
// still attached to the shared document. Tests only.
export function resetNavbarCountsForTest() {
  if (visibilityHandler && typeof document !== 'undefined') {
    document.removeEventListener('visibilitychange', visibilityHandler)
  }
  visibilityHandler = null
  refreshCountsNow = null
  countsInitialized = false
}

export function clearNavBarTimeout() {
  if (navBarTimeout) {
    clearTimeout(navBarTimeout)
    navBarTimeout = null
  }
}

export function setNavBarHidden(hideRequest) {
  // Hide the navbar when scrolling down or typing.
  //
  // Start a timer to show the navbars again after a delay of inactivity.
  // The timer should only reset when transitioning from shown->hidden,
  // not when continuously scrolling while already hidden.

  if (navBarHidden.value !== hideRequest) {
    function maybeHide(hidden) {
      clearNavBarTimeout()

      if (!hidden) {
        // If we've been typing recently then we don't want to show the navbar.  This stops it sliding up
        // and obscuring the chat box.
        const lastTyping = useMiscStore().lastTyping
        const now = Date.now()

        if (lastTyping && now - lastTyping < TYPING_TIME_INVERVAL) {
          // We're still typing.  Keep the navbar hidden and check whether to show it again later.
          console.log('Still typing - hide navbar')
          navBarHidden.value = true
          navBarTimeout = setTimeout(maybeHide, 5000, false)
        } else if (now - lastScrollTime < 300) {
          // We scrolled recently.  Keep the navbar hidden and check whether to show it again later.
          console.log('Still scrolling - hide navbar')
          navBarHidden.value = true
          navBarTimeout = setTimeout(maybeHide, 5000, false)
        } else {
          // We're not still typing or scrolling.  We can show the navbar.
          console.log(
            'Not still typing or scrolling - show',
            now,
            useMiscStore().lastTyping
          )

          navBarHidden.value = false
        }
      } else {
        // We want to hide the navbar, and start a timer to show it again later if we're not still typing.
        console.log('Hide now, check later')
        navBarHidden.value = true

        navBarTimeout = setTimeout(maybeHide, 5000, false)
      }
    }

    maybeHide(hideRequest)
  }
}

export function updateScrollTime() {
  lastScrollTime = Date.now()
}

// Vue Router keeps the previous entry's full path in history.state.back.
export function cameFromMyPosts() {
  const back = window.history.state?.back
  return typeof back === 'string' && /^\/myposts([?#]|$)/.test(back)
}

export function useNavbar() {
  const authStore = useAuthStore()
  const miscStore = useMiscStore()
  const newsfeedStore = useNewsfeedStore()
  const messageStore = useMessageStore()
  const notificationStore = useNotificationStore()
  const chatStore = useChatStore()
  const communityEventStore = useCommunityEventStore()
  const volunteeringStore = useVolunteeringStore()
  const lockdownStore = useLockdownStore()
  const route = useRoute()
  const router = useRouter()

  const online = computed(() => miscStore.online)
  const myid = computed(() => authStore.user?.id)
  const distance = ref(1000)
  const unreadNotificationCount = ref(0)
  const mobileStore = useMobileStore()
  const chatCount = computed(() => {
    const count = Math.min(99, chatStore.unreadCount)
    if (mobileStore.isApp) {
      mobileStore.setBadgeCount(
        combinedBadgeCount(chatStore.unreadCount, notificationStore.count)
      )
    }
    return count
  })
  const activePostsCount = computed(() => messageStore.activePostsCounter)
  const showAboutMeModal = ref(false)
  const countTimer = ref(null)

  const homePage = computed(() => {
    const lastRoute = miscStore.get('lasthomepage')

    let nextroute = '/'

    if (authStore.user) {
      nextroute = '/browse'

      if (lastRoute === 'news') {
        nextroute = '/chitchat'
      } else if (lastRoute === 'myposts') {
        nextroute = '/myposts'
      }
    }

    return nextroute
  })

  const showBackButton = computed(() => {
    // On mobile we want to show a back button instead of the logo when we're not on one of the "home" routes,
    // which are /browse, /chitchat, /myposts
    return (
      route &&
      route.path !== '/browse' &&
      route.path !== '/chitchat' &&
      route.path !== '/myposts' &&
      !route.path.startsWith('/explore/') &&
      route.path !== '/'
    )
  })

  const backButtonCount = computed(() => {
    // On mobile, if we're viewing a chat, then we don't have the navbar and we won't see anything which
    // reminds us that we have other unread chat messages.  In that case we show a count of unread chat
    // messages.
    if (route.path.startsWith('/chats/')) {
      const chatid = parseInt(route.path.split('/')[2])
      const chat = chatStore.byChatId(chatid)

      return chatCount.value - chat?.unseen
    }

    // Everywhere else the back button REPLACES the notification bell - NavbarMobile
    // only renders NotificationOptions when there's no back button. So on any
    // sub-page (an individual post, an event, Volunteering) a notification arriving
    // has nowhere to show itself, and you'd only find it by happening to navigate
    // back. Put the count on the back button instead: it's the way back to the bell,
    // so the badge is both the news and the route to it.
    return Math.min(99, notificationStore.count || 0)
  })

  const newsCount = computed(() => {
    return newsfeedStore.count
  })

  const newsCountPlural = () => {
    return pluralize('unread ChitChat post', newsCount.value, true)
  }

  const browseCount = computed(() => {
    return Math.min(99, messageStore.count)
  })

  const browseCountPlural = computed(() => {
    return pluralize('new post', messageStore.count, true)
  })

  const activePostsCountPlural = computed(() => {
    return pluralize('open post', activePostsCount.value, {
      includeNumber: true,
    })
  })

  const communityEventCount = computed(() => {
    return communityEventStore.count
  })

  const communityEventCountPlural = computed(() => {
    return pluralize('community event', communityEventCount.value, {
      includeNumber: true,
    })
  })

  const volunteerOpportunityCount = computed(() => {
    return volunteeringStore.count
  })

  const volunteerOpportunityCountPlural = ref(() => {
    return pluralize('volunteer opportunity', volunteerOpportunityCount.value, {
      includeNumber: true,
    })
  })

  onMounted(() => {
    // Only fetch counts once, even if multiple components use useNavbar().
    if (!countsInitialized) {
      countsInitialized = true
      refreshCountsNow = refreshCounts
      getCounts()
    }

    // A tab (or the app's WebView) that was hidden has had its timer throttled
    // or suspended; the moment it is visible again the counts are stale by
    // however long that was. Hooked once for the process, like the loop.
    if (!visibilityHandler && typeof document !== 'undefined') {
      visibilityHandler = () => {
        if (!document.hidden) {
          refreshNavbarCounts()
        }
      }
      document.addEventListener('visibilitychange', visibilityHandler)
    }
  })

  const requestLogin = () => {
    authStore.forceLogin = true
  }

  const logout = async () => {
    await authStore.logout()
    authStore.forceLogin = false

    // Go to the landing page.
    router.push('/', true)
  }

  const showAboutMe = async () => {
    await fetchMe(true)
    showAboutMeModal.value = true
  }

  const maybeReload = (route) => {
    if (router?.currentRoute?.value?.path === route) {
      // We have clicked to route to the page we're already on.  Force a full refresh.
      console.log('maybeReload - reload')
      window.location.reload(true)
    }
  }

  const backButton = () => {
    const currentPath = router?.currentRoute?.value?.path
    if (currentPath?.includes('/chats/') && cameFromMyPosts()) {
      // A chat opened from My Posts goes back there. That page is kept alive,
      // so Back lands on the same post with the same replies open.
      router.back()
    } else if (currentPath?.includes('/chats/')) {
      // Otherwise a single chat goes to the chat list, for example after
      // arriving from an email notification, where there is nothing to go back to.
      router.push('/chats')
    } else if (currentPath === '/chats') {
      // From the chat list we should go home since there's no home button on mobile.
      router.push('/')
    } else if (
      currentPath === '/give/mobile/photos' ||
      currentPath === '/ask/mobile/photos'
    ) {
      // From mobile photos page, go to home to avoid redirect loop.
      // The /give and /ask pages redirect to mobile/photos on mobile, so router.back() would loop.
      router.push('/')
    } else {
      try {
        router.back()
      } catch (e) {
        router.push('/')
      }
    }
  }

  const fetchNotificationCount = async () => {
    if (myid.value) {
      unreadNotificationCount.value = await notificationStore.fetchCount()

      if (myid.value && unreadNotificationCount.value) {
        // Fetch the notifications too, so that we can be quick if they view them.
        notificationStore.fetchList()
      }
    }
  }

  // fetchAllCounts is one pass over every navbar count; getCounts below owns
  // the cadence (one in flight at a time, then the 60s timer).
  const fetchAllCounts = async () => {
    if (myid.value) {
      try {
        // We sometimes might not yet have figured out if we're logged in, so catch exceptions otherwise they
        // cause Nuxt to bail out with JS errors.
        const me = authStore.user
        const settings = me?.settings
        const distance = settings?.newsfeedarea || 0
        await newsfeedStore.fetchCount(distance, false)

        // We might get logged out during awaits.
        if (!myid.value) {
          throw new Error('Not logged in')
        }

        await messageStore.fetchCount(
          me?.settings?.browseView,
          me?.settings?.browseMaxDistance,
          false,
          me?.settings?.browseType,
          me?.settings?.browseGroup
        )

        if (!myid.value) {
          throw new Error('Not logged in')
        }

        await communityEventStore.fetchList()

        if (!myid.value) {
          throw new Error('Not logged in')
        }

        await volunteeringStore.fetchList()
        if (!myid.value) {
          throw new Error('Not logged in')
        }

        if (
          route.path !== '/profile/' + myid.value &&
          !route.path.includes('/unsubscribe')
        ) {
          // Get the messages for the currently logged in user.  This will also speed up the My Posts page.
          //
          // We don't do this if we're looking at our own profile otherwise this fetch and the one in ProfileInfo
          // can interfere with each other.
          //
          // We also don't do this on unsubscribe pages as there are timing windows which can lead to the call
          // failing and consequent Sentry errors.
          await messageStore.fetchActivePostCount()
        }

        await fetchNotificationCount()

        const runtimeConfig = useRuntimeConfig()

        if (
          runtimeConfig.public.NETLIFY_DEPLOY_ID &&
          runtimeConfig.public.NETLIFY_BRANCH === 'production'
        ) {
          try {
            const response = await fetch(
              `https://api.netlify.com/api/v1/sites/${runtimeConfig.public.NETLIFY_SITE_NAME}.netlify.com`
            )

            const data = await response.json()

            if (data?.deploy_id) {
              if (data.deploy_id !== runtimeConfig.public.NETLIFY_DEPLOY_ID) {
                // We're not on the latest deploy. Soft-nag once the new deploy has
                // been live a while, but escalate to a forced reload once the build
                // we're running is over a week stale (people who never refresh).
                const verdict = classifyStaleBuild(
                  runtimeConfig.public.BUILD_DATE,
                  data.published_deploy.published_at,
                  Date.now()
                )

                if (verdict === 'hard') {
                  useMiscStore().needToReloadHard = true
                } else if (verdict === 'soft') {
                  useMiscStore().needToReload = true
                }
              }
            }
          } catch (e) {
            console.log('Failed to fetch deploy info', e)
          }
        }
      } catch (e) {
        console.log('Ignore error fetching counts', e)
      }
    }
  }

  // The lockdown notice (plans/active/2026-09-27-lockdown-switch.md section
  // 11.5) rides this same cadence rather than a timer of its own. Unlike
  // fetchAllCounts it is never gated by myid.value: a security notice ("if
  // you received a message about vouchers or payments, don't click the
  // link") has to reach an anonymous visitor as well as a signed-in member.
  const fetchLockdownNotice = async () => {
    try {
      await lockdownStore.fetch()
    } catch (e) {
      console.log('Ignore error fetching lockdown notice', e)
    }
  }

  const fetchTitleCount = async () => {
    try {
      await fetchNotificationCount()
    } catch (e) {
      console.log('Ignore error fetching notification count', e)
    }
  }

  // One pass in flight at a time. A refresh that lands mid-pass (resume,
  // visibility, login) is queued and runs as soon as the pass ends, so it is
  // never lost and never starts a second 60s loop alongside the first.
  let countsInFlight = false
  let countsRefreshQueued = false
  let countsFetched = false
  const getCounts = async () => {
    if (countsInFlight) {
      countsRefreshQueued = true
      return
    }
    countsInFlight = true
    try {
      if (countsFetched && document.hidden) {
        // All that shows of a hidden tab is its title, which has the number of notifications and unread
        // chats in it (useReactiveTabBadge in app.vue; the chats have a poll of their own). Pages left
        // open and unused made two fifths of the API's work in December 2026, nearly all of it for the
        // other counts. The visibility listener fetches those the moment the tab is looked at again.
        await fetchTitleCount()
      } else {
        await fetchAllCounts()
        await fetchLockdownNotice()
        countsFetched = true
      }
    } finally {
      countsInFlight = false
    }

    if (countTimer.value) {
      clearTimeout(countTimer.value)
    }
    if (countsRefreshQueued) {
      countsRefreshQueued = false
      countTimer.value = setTimeout(getCounts, 0)
    } else {
      countTimer.value = setTimeout(getCounts, 60000)
    }
  }

  // refreshCounts drops the pending timer and fetches now; the pass reschedules.
  const refreshCounts = () => {
    if (countTimer.value) {
      clearTimeout(countTimer.value)
      countTimer.value = null
    }
    return getCounts()
  }

  watch(myid, (newVal, oldVal) => {
    if (newVal && !oldVal) {
      // Just logged in, update the counts sooner.
      if (countTimer.value) {
        clearTimeout(countTimer.value)
      }

      getCounts()
    } else if (!newVal && oldVal) {
      // Logged out - reset the flag so counts fetch again on next login.
      countsInitialized = false
    }
  })

  return {
    online,
    distance,
    unreadNotificationCount,
    chatCount,
    activePostsCount,
    activePostsCountPlural,
    newsCount,
    newsCountPlural,
    browseCount,
    browseCountPlural,
    communityEventCount,
    communityEventCountPlural,
    volunteerOpportunityCount,
    volunteerOpportunityCountPlural,
    showAboutMeModal,
    homePage,
    showBackButton,
    backButtonCount,
    requestLogin,
    logout,
    showAboutMe,
    maybeReload,
    backButton,
  }
}

import { useAuthStore } from '~/stores/auth'
import { useMiscStore } from '~/stores/misc'
import { useRuntimeConfig } from '#app'
import Api from '~/api'
import { useMobileStore } from '~/stores/mobile'
import { donationAsksPaused } from '~/composables/useDonationAsks'
import {
  getCurrentInstance,
  onActivated,
  onDeactivated,
  onBeforeUnmount,
} from 'vue'

export function useDonationAskModal(requestedVariant = null) {
  const authStore = useAuthStore()
  const miscStore = useMiscStore()
  const runtimeConfig = useRuntimeConfig()
  const api = Api(runtimeConfig)

  const variant = ref(requestedVariant)
  const groupId = ref(null)

  const { $bus } = useNuxtApp()

  // A page that is kept alive (My Posts) is still mounted while the member is
  // on another page that asks too, so only the page on screen answers, and a
  // page that goes away stops listening.
  let onScreen = true

  function onOutcome(params) {
    if (!onScreen) {
      return
    }

    groupId.value = params.groupid
    const { outcome } = params

    if (outcome === 'Taken' || outcome === 'Received') {
      // If someone has set up a regular donation, or has asked us not to ask them to donate, then we don't.
      // Wouldn't be fair to pester them.
      const me = authStore.user

      const lastAsk = miscStore.get('lastdonationask')
      const canAsk =
        !lastAsk || new Date().getTime() - lastAsk > 60 * 60 * 1000 * 24 * 7

      if (!me?.donorrecurring && !donationAsksPaused(me?.settings) && canAsk) {
        show()
      }
    }
  }

  $bus.$on('outcome', onOutcome)

  if (getCurrentInstance()) {
    onDeactivated(() => {
      onScreen = false
    })
    onActivated(() => {
      onScreen = true
    })
    onBeforeUnmount(() => {
      $bus.$off?.('outcome', onOutcome)
    })
  }

  const showDonationAskModal = ref(false)
  async function show(requestedVariant) {
    const mobileStore = useMobileStore()
    miscStore.set({
      key: 'lastdonationask',
      value: new Date().getTime(),
    })

    console.log('stripe uDAM start', variant.value, requestedVariant)
    console.log('Show', variant.value, requestedVariant)
    if (requestedVariant) {
      // We need to decide which variant of donation ask to show.
      variant.value = requestedVariant
    }

    if (typeof variant.value === 'undefined' || !variant.value) {
      try {
        if (!requestedVariant) {
          requestedVariant = {
            variant: 'stripe',
          }

          let gotnow = false
          if (mobileStore.isApp) {
            const rateappnotagain =
              window.localStorage.getItem('rateappnotagain')
            if (!rateappnotagain) {
              const acertainratio = Math.random()
              console.log('stripe acertainratio', acertainratio)
              if (acertainratio > 0.7) {
                requestedVariant = { variant: 'rateapp' }
                gotnow = true
                console.log(
                  'stripe uDAM rateapp',
                  variant.value,
                  requestedVariant
                )
              }
            }
          }

          if (!gotnow) {
            requestedVariant = await api.bandit.choose({
              uid: 'donation',
            })
            console.log('stripe uDAM chosen', variant.value, requestedVariant)
          }

          if (requestedVariant) {
            variant.value = requestedVariant.variant
          }
        }
      } catch (e) {
        console.error('Get variant failed')
      }
    }
    showDonationAskModal.value = true

    // Record the show
    await api.bandit.shown({
      uid: 'donation',
      variant: variant.value,
    })
    console.log('stripe uDAM end', variant.value)
  }

  return { showDonationAskModal, variant, groupId, show }
}

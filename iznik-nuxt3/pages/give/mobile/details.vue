<template>
  <div class="app-give-details" :class="{ 'has-sticky-ad': stickyAdRendered }">
    <!-- Main content -->
    <div class="app-content">
      <!-- Photo thumbnails (summary of what they added) -->
      <div v-if="attachments.length > 0" class="photo-summary">
        <div
          v-for="(photo, index) in attachments.slice(0, 4)"
          :key="photo.id || index"
          class="photo-thumb"
          :class="{
            'photo-thumb-primary': index === 0,
            'photo-thumb-ai': photo.externalmods && photo.externalmods.ai,
          }"
        >
          <OurUploadedImage
            v-if="photo.ouruid"
            :src="photo.ouruid"
            :modifiers="photo.externalmods"
            alt=""
            :width="50"
            :height="50"
          />
          <img
            v-else
            :src="photo.path || photo.preview || photo.paththumb"
            alt=""
          />
        </div>
        <div v-if="attachments.length > 4" class="photo-more">
          +{{ attachments.length - 4 }}
        </div>
        <!-- Show delete for AI illustration, edit for real photos -->
        <button
          v-if="hasOnlyAiIllustration"
          class="delete-ai-btn"
          @click="removeAiIllustration"
        >
          <v-icon icon="times" />
        </button>
        <button v-else class="edit-photos-btn" @click="editPhotos">
          <v-icon icon="pencil" />
        </button>
      </div>

      <!-- Item name -->
      <div class="form-section">
        <label for="item-name" class="form-label">
          What are you giving away?
        </label>
        <b-form-input
          id="item-name"
          ref="itemInput"
          v-model="item"
          placeholder="e.g. Red sofa"
          maxlength="60"
          size="lg"
          :state="itemState"
          :aria-describedby="itemError ? 'item-name-error' : null"
          @blur="onItemBlur"
        />
        <div
          v-if="itemError"
          id="item-name-error"
          class="invalid-feedback d-block"
        >
          {{ itemError }}
        </div>
        <PostItemWarning :item="item" type="Offer" />
      </div>

      <!-- Description -->
      <div class="form-section">
        <label for="description" class="form-label">
          Tell us more about it:
        </label>
        <b-form-textarea
          id="description"
          v-model="description"
          placeholder="Condition, size, why you're giving it away..."
          rows="4"
          :state="descriptionState"
          :aria-describedby="
            descriptionState === false ? 'description-error' : null
          "
        />
        <div
          v-if="descriptionState === false"
          id="description-error"
          class="invalid-feedback d-block"
        >
          {{ descriptionError }}
        </div>
      </div>

      <!-- Quantity -->
      <div class="form-section">
        <div class="form-label">How many are you giving away?</div>
        <NumberIncrementDecrement
          v-model="availablenow"
          :min="1"
          :max="99"
          label-s-r-only
        />
      </div>
    </div>

    <!-- Footer with Next button -->
    <div class="app-footer" :class="{ 'has-sticky-ad': stickyAdRendered }">
      <b-button
        variant="primary"
        size="lg"
        class="w-100"
        @click="validateAndNext"
      >
        Next <v-icon icon="arrow-right" />
      </b-button>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, nextTick, watch } from 'vue'
import { useRouter } from '#imports'
import { useRuntimeConfig } from '#app'
import { useComposeStore } from '~/stores/compose'
import { useAuthStore } from '~/stores/auth'
import { useMiscStore } from '~/stores/misc'
import NumberIncrementDecrement from '~/components/NumberIncrementDecrement'
import OurUploadedImage from '~/components/OurUploadedImage'
import PostItemWarning from '~/components/PostItemWarning'
import api from '~/api'
import { fetchAiIllustration as fetchAiIllustrationImpl } from '~/composables/useAiIllustration'
import { reportValidationFailure } from '~/composables/useComposeTelemetry'
import { focusProblem } from '~/composables/useFocusProblem'
import {
  isUnpostableItem,
  isNumericOnlyBody,
  unpostableItemMessage,
  INVALID_BODY_MESSAGE_OFFER,
} from '~/composables/useItemValidation'

const router = useRouter()
const runtimeConfig = useRuntimeConfig()
const $api = api(runtimeConfig)
const composeStore = useComposeStore()
const authStore = useAuthStore()
const miscStore = useMiscStore()

// Check if sticky ad is rendered
const stickyAdRendered = computed(() => miscStore.stickyAdRendered)

// Initialize message ID synchronously so it's available for computed properties
function getMessageId() {
  const myid = authStore.user?.id
  // Find a real (non-synthetic) Offer message in the store.
  // composeStore.all returns synthetic defaults for missing types; synthetic
  // messages have ids that don't exist in composeStore.messages, so using them
  // creates a sparse array ([empty, {id:1}]) that crashes on submit after
  // Pinia's JSON round-trip compacts it.
  const existingMessages = composeStore.all.filter(
    (m) =>
      m.type === 'Offer' &&
      (!m.savedBy || m.savedBy === myid) &&
      composeStore.messages[m.id]
  )

  if (existingMessages.length > 0) {
    const id = existingMessages[0].id
    // Ensure message exists in state.messages (like PostMessage.vue does)
    composeStore.setType({ id, type: 'Offer' })
    return id
  }
  return null
}

const messageId = ref(getMessageId())
const itemInput = ref(null)
const showItemError = ref(false)
const showDescriptionError = ref(false)

// Redirect if no message found
onMounted(() => {
  if (messageId.value === null) {
    router.replace('/give/mobile/photos')
  }
})

// Item validation state - null initially, false if error, true if valid
const itemState = computed(() => {
  if (isUnpostableItem(item.value)) {
    return false
  }
  if (showItemError.value && (!item.value || !item.value.trim())) {
    return false
  }
  return item.value ? true : null
})

// Error message shown under the item field. A bare number or a content-free
// catch-all ("anything") is never a valid item, so we flag it as it's typed.
const itemError = computed(() => {
  if (showItemError.value && !item.value?.trim()) {
    return "Please say what you're giving away."
  }
  return unpostableItemMessage(item.value)
})

// With no real photo the description has to say something: composeStore.messageValid needs at
// least this many characters, so the same rule is applied here before the member moves on.
const MIN_DESCRIPTION_LENGTH = 3

const descriptionTooShort = computed(
  () => (description.value || '').trim().length < MIN_DESCRIPTION_LENGTH
)

// Description validation state
const descriptionState = computed(() => {
  if (isNumericOnlyBody(description.value)) {
    return false
  }
  if (showDescriptionError.value && descriptionTooShort.value) {
    return false
  }
  return null
})

// Message shown under the description field when it's invalid.
const descriptionError = computed(() => {
  if (isNumericOnlyBody(description.value)) {
    return INVALID_BODY_MESSAGE_OFFER
  }

  if ((description.value || '').trim()) {
    return "Please add a little more, at least 3 characters, to help people understand what you're offering."
  }

  return "Please add a description to help people understand what you're offering."
})

// Get attachments
const attachments = computed(() => {
  if (messageId.value === null) return []
  return composeStore.attachments(messageId.value) || []
})

// Check if we only have AI illustrations (no real photos)
const hasOnlyAiIllustration = computed(() => {
  const atts = attachments.value
  if (atts.length === 0) return false

  const realPhotos = atts.filter(
    (a) => !a.externalmods || a.externalmods.ai !== true
  )
  return realPhotos.length === 0 && atts.length > 0
})

// Remove AI illustration
function removeAiIllustration() {
  const filteredAtts = attachments.value.filter(
    (a) => !a.externalmods || a.externalmods.ai !== true
  )
  composeStore.setAttachmentsForMessage(messageId.value, filteredAtts)
  // Mark as declined - this will be picked up by the watch
}

// Item name
const item = computed({
  get() {
    const msg = composeStore.message(messageId.value)
    return msg?.item || ''
  },
  set(newValue) {
    composeStore.setItem({
      id: messageId.value,
      item: newValue,
    })
  },
})

// Description
const description = computed({
  get() {
    const msg = composeStore.message(messageId.value)
    return msg?.description || ''
  },
  set(newValue) {
    composeStore.setDescription({
      id: messageId.value,
      description: newValue,
    })
  },
})

// Quantity
const availablenow = computed({
  get() {
    const msg = composeStore.message(messageId.value)
    return msg?.availablenow || 1
  },
  set(newValue) {
    composeStore.setAvailableNow(messageId.value, newValue)
  },
})

function editPhotos() {
  router.push('/give/mobile/photos')
}

// AI Illustration support
const fetchingIllustration = ref(false)
const lastFetchedItem = ref(null)

// Fetch AI illustration when the item name is available and no real photo exists.
// Delegates to the testable useAiIllustration composable which immediately calls
// POST /image to obtain a real numeric server-side id — never a synthetic string.
async function fetchAiIllustration(itemName) {
  await fetchAiIllustrationImpl({
    api: $api,
    composeStore,
    messageId: messageId.value,
    itemName,
    attachments: attachments.value,
    fetchingIllustration,
    lastFetchedItem,
  })
}

// Watch for attachment removal to track AI declined
watch(
  () => composeStore.attachments(messageId.value),
  (newVal, oldVal) => {
    if (!oldVal || !Array.isArray(oldVal)) return

    const hadAi = oldVal.some(
      (a) => a.externalmods && a.externalmods.ai === true
    )
    const hasAi = newVal.some(
      (a) => a.externalmods && a.externalmods.ai === true
    )

    if (hadAi && !hasAi) {
      // User removed the AI illustration - mark as declined
      composeStore.setAiDeclined(messageId.value, true)
    }
  },
  { deep: true }
)

// Fetch AI illustration when item field loses focus
function onItemBlur() {
  if (item.value && item.value.trim()) {
    fetchAiIllustration(item.value)
  }
}

function validateAndNext() {
  if (!item.value || !item.value.trim() || isUnpostableItem(item.value)) {
    showItemError.value = true
    reportValidationFailure(
      'Offer',
      'item',
      item.value?.trim() ? 'unpostable' : 'missing'
    )
    nextTick(() => focusProblem(document.getElementById('item-name')))
    return
  }

  // Check that we have either a real description or real (non-AI) photos.
  // A purely-numeric description doesn't count, and nor does one shorter than
  // composeStore.messageValid accepts. AI-only photos require a description.
  const hasDescription =
    !descriptionTooShort.value && !isNumericOnlyBody(description.value)
  const realPhotos = attachments.value
    ? attachments.value.filter(
        (a) => !a.externalmods || a.externalmods.ai !== true
      )
    : []
  const hasRealPhotos = realPhotos.length > 0

  if (!hasDescription && !hasRealPhotos) {
    showDescriptionError.value = true
    reportValidationFailure('Offer', 'description', 'missing')
    nextTick(() => focusProblem(document.getElementById('description')))
    return
  }

  router.push('/give/mobile/options')
}
</script>

<style scoped lang="scss">
@import 'assets/css/_color-vars.scss';
@import 'assets/css/sticky-banner.scss';

.app-give-details {
  display: flex;
  flex-direction: column;
  min-height: 100vh;
  background: $color-white;
  padding-bottom: 80px;

  &.has-sticky-ad {
    padding-bottom: calc(80px + $sticky-banner-height-mobile);

    @media (min-height: $mobile-tall) {
      padding-bottom: calc(80px + $sticky-banner-height-mobile-tall);
    }

    @media (min-height: $desktop-tall) {
      padding-bottom: calc(80px + $sticky-banner-height-desktop-tall);
    }
  }
}

.app-content {
  flex: 1;
  overflow-y: auto;
  padding: 1rem;
}

.photo-summary {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  margin-bottom: 1.5rem;
  padding: 0.75rem;
  background: $color-gray--lighter;
  border-radius: var(--radius-lg, 0.75rem);
}

.photo-thumb {
  position: relative;
  width: 50px;
  height: 50px;
  overflow: hidden;
  border: 2px solid $color-gray-3;

  img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
}

.photo-thumb-primary {
  border-color: $color-success;
  border-width: 3px;
}

.photo-more {
  width: 50px;
  height: 50px;
  border-radius: var(--radius-md, 0.5rem);
  background: $color-gray-3;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 0.875rem;
  font-weight: 600;
  color: $color-gray--normal;
}

.edit-photos-btn {
  margin-left: auto;
  width: 36px;
  height: 36px;
  border: none;
  background: $color-white;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
  color: $color-blue--bright;
  cursor: pointer;
  transition: background var(--transition-normal);
}

.edit-photos-btn:active {
  background: $color-gray-3;
}

.photo-thumb-ai {
  border-color: $color-gray--normal;
  border-style: dashed;
}

.delete-ai-btn {
  margin-left: auto;
  width: 36px;
  height: 36px;
  border: none;
  background: $color-white;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
  color: $color-red;
  cursor: pointer;
  transition: background var(--transition-normal);
}

.delete-ai-btn:active {
  background: $color-red--lighter;
}

.form-section {
  margin-bottom: 1.5rem;
}

.form-label {
  display: block;
  margin-bottom: 0.5rem;
  font-weight: 500;
  color: $color-gray--darker;
}

// Style the number input buttons to have visible borders
:deep(.vue-number-input__button) {
  border: 1px solid $color-gray-4 !important;
  background-color: $color-white !important;
}

:deep(.vue-number-input__button:hover) {
  background-color: $color-gray-3 !important;
}

.app-footer {
  position: fixed;
  bottom: 0;
  left: 0;
  right: 0;
  padding: 1rem;
  border-top: 1px solid $color-gray-3;
  background: $color-white;
  z-index: 100;

  &.has-sticky-ad {
    bottom: $sticky-banner-height-mobile;

    @media (min-height: $mobile-tall) {
      bottom: $sticky-banner-height-mobile-tall;
    }

    @media (min-height: $desktop-tall) {
      bottom: $sticky-banner-height-desktop-tall;
    }
  }
}
</style>

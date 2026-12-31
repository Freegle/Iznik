<template>
  <NuxtPicture
    v-if="show && srcIsId"
    :key="src + '-' + modifiers"
    :format="format"
    :fit="fit"
    :preload="preload"
    provider="weserv"
    :src="chooseSrc"
    :modifiers="modString"
    :class="imageClasses"
    :alt="alt"
    :width="width"
    :height="height"
    :loading="preload ? 'eager' : loading"
    :sizes="sizes"
    :placeholder="placeholder"
    @load="noteImageLoaded"
    @error="brokenImage"
  />
</template>
<script setup>
import { ref, computed, onBeforeUnmount, onMounted } from 'vue'
import { captureMessage as sentryCaptureMessage } from '@sentry/browser'
import {
  reportImageFailure,
  noteImageLoaded,
} from '~/composables/useImageFailureDiagnostics'

const props = defineProps({
  src: {
    type: String,
    required: true,
  },
  modifiers: {
    type: [String, Object],
    required: false,
    default: null,
  },
  preload: {
    type: Boolean,
    required: false,
    default: false,
  },
  loading: {
    type: String,
    required: false,
    default: 'lazy',
  },
  className: {
    type: String,
    required: false,
    default: null,
  },
  fluid: {
    type: Boolean,
    required: false,
    default: false,
  },
  fit: {
    type: String,
    required: false,
    default: 'cover',
  },
  format: {
    type: String,
    required: false,
    default: 'webp',
  },
  alt: {
    type: String,
    required: false,
    default: null,
  },
  width: {
    type: Number,
    required: false,
    default: null,
  },
  height: {
    type: Number,
    required: false,
    default: null,
  },
  sizes: {
    type: String,
    required: false,
    default: null,
  },
  placeholder: {
    type: String,
    required: false,
    default: null,
  },
})

const isFluid = computed(() => (props.fluid ? 'img-fluid' : ''))

const isAI = computed(() => {
  if (!props.modifiers) return false
  const mods =
    typeof props.modifiers === 'string'
      ? JSON.parse(props.modifiers)
      : props.modifiers
  return mods?.ai === true
})

const imageClasses = computed(() => {
  const classes = []
  if (props.className) classes.push(props.className)
  if (isFluid.value) classes.push(isFluid.value)
  if (isAI.value) classes.push('ai-image-duotone')
  return classes.join(' ')
})

if (import.meta.client && props.src?.includes('gimg_0.jpg')) {
  sentryCaptureMessage('Broken image: ' + props.src)
}

const emit = defineEmits(['error'])

// Image ids are prefixed with the uploader that produced them. Everything is tusd now, so the
// only prefix in circulation is freegletusd-, which Nuxt Image's weserv provider renders by
// pointing at our own upload server. Strip the prefix to get the id weserv wants; an unprefixed
// id is passed through untouched rather than guessed at.
const chooseSrc = computed(() => {
  const p = props.src.indexOf('freegletusd-')

  if (p !== -1) {
    return props.src.substring(p + 12)
  }

  return props.src
})

// An image id never holds ':' or '/'. Anything that does is an address, which the image service
// would fetch from wherever it points, so it is not shown.
const srcIsId = computed(() => !/[:/]/.test(chooseSrc.value))

const show = ref(true)

// A source that is not shown is reported like a broken image, so the caller's fallback appears.
onMounted(() => {
  if (!srcIsId.value) {
    emit('error', null)
  }
})

// Track component teardown so `brokenImage` can tell a real load failure apart
// from an <img> error fired while Vue is unmounting the node (infinite-scroll
// virtualisation, keepAlive eviction). The element-level `isConnected` check
// in `brokenImage` covers detachment after the hook fires; this ref covers the
// narrow window where the hook has run but the DOM is still attached.
const isUnmounting = ref(false)
onBeforeUnmount(() => {
  isUnmounting.value = true
})

// What is passed on to the image service: the turn and the crop, and only as numbers or true/false.
// The stored settings can hold other names, which the service would read as instructions of its own.
const MODIFIERS = ['rotate', 'cx', 'cy', 'cw', 'ch', 'precrop']

const modString = computed(() => {
  if (!props.modifiers) {
    return null
  }

  const mods =
    typeof props.modifiers === 'string'
      ? JSON.parse(props.modifiers)
      : props.modifiers

  const out = {}
  for (const name of MODIFIERS) {
    const value = mods?.[name]
    if (typeof value === 'boolean') {
      out[name] = value
    } else if (typeof value === 'number' && Number.isFinite(value)) {
      out[name] = value
    } else if (typeof value === 'string' && /^-?\d+(\.\d+)?$/.test(value)) {
      out[name] = Number(value)
    }
  }
  return out
})
function brokenImage(e) {
  // Skip processing when the error was caused by a cancelled request rather than
  // a real load failure: the component is tearing down, or the <img> node has
  // already been detached from the DOM (common with infinite-scroll feeds on
  // mobile / Capacitor, where scrolling removes the node mid-fetch and Chromium
  // aborts the request, firing `error` on the detached element).
  if (isUnmounting.value || e?.target?.isConnected === false) {
    return
  }

  // The URL the browser actually tried (the <picture> source it chose), not
  // just our image id, so a failure can be reproduced and probed as-is.
  const url = e?.target?.currentSrc || e?.target?.src || null

  console.log('Our uploaded image broken', props.src, url)
  emit('error', e)
  show.value = false

  // Probes the URL, reports to Sentry with the result (capped per session) and
  // flags the session if the image host turns out to be unreachable.
  reportImageFailure({ src: props.src, url })
}
</script>

<template>
  <div
    class="pinchwrapper justify-content-around"
    :style="
      'width: ' +
      Math.round(width * 0.95) +
      'px; height: ' +
      Math.round(height * 0.95) +
      'px'
    "
    @mousedown="handleMouseDown"
    @click="handleClick"
    @touchstart.passive="handleTouchStart"
    @touchend="handleTouchEnd"
    @touchcancel="handleTouchCancel"
  >
    <zoom-pinch
      ref="zoompinchRef"
      v-model:transform="transform"
      class="zoompinch"
      :class="{ 'not-zoomed': !isZoomed }"
      :rotation="false"
      :bounds="true"
      mouse
      touch
      wheel
      gesture
      :min-scale="1"
      :max-scale="10"
      :width="imageWidth"
      :height="imageHeight"
    >
      <template #canvas>
        <OurUploadedImage
          v-if="attachment.ouruid"
          :src="attachment.ouruid"
          :modifiers="attachment.externalmods"
          alt="Item picture"
          lazy
        />
        <b-img
          v-else-if="attachment.path"
          generator-unable-to-provide-required-alt=""
          title="Item picture"
          :src="attachment.path"
          itemprop="image"
          lazy
        />
      </template>
    </zoom-pinch>
  </div>
</template>
<script setup>
import { Zoompinch as ZoomPinch } from 'zoompinch'
import { onBeforeUnmount, computed, watch } from 'vue'
import { ref } from '#imports'

const emit = defineEmits(['zoom-change', 'scale-change'])

const props = defineProps({
  attachment: {
    type: Object,
    required: true,
  },
  width: {
    type: Number,
    required: true,
  },
  height: {
    type: Number,
    required: true,
  },
  zoom: {
    type: Number,
    required: false,
    default: 1,
  },
})

const zoompinchRef = ref(null)
const transform = ref({ x: 0, y: 0, scale: 1, rotate: 0 })

// A click with a mouse, or a double tap with a finger, zooms in on that spot. Doing it again
// zooms back out. A press that moves is a drag or a swipe, and does neither.
const TAP_SCALE = 2.5
const MOVED_PX = 10
const DOUBLE_TAP_DELAY = 300
// Browsers send a click after a tap, so a click this soon after a touch is not a mouse.
const TOUCH_CLICK_MS = 500

let pressedAt = null
let lastTapTime = 0
let lastTouchTime = 0

function moved(point) {
  return (
    !pressedAt ||
    Math.hypot(point.clientX - pressedAt.x, point.clientY - pressedAt.y) >
      MOVED_PX
  )
}

function handleMouseDown(e) {
  pressedAt = { x: e.clientX, y: e.clientY }
}

function handleClick(e) {
  if (Date.now() - lastTouchTime < TOUCH_CLICK_MS) return
  // The second click of a double click would undo the first.
  if (e.detail > 1 || moved(e)) return

  toggleZoom(e)
}

function handleTouchStart(e) {
  lastTouchTime = Date.now()
  pressedAt =
    e.touches.length === 1
      ? { x: e.touches[0].clientX, y: e.touches[0].clientY }
      : null
}

function handleTouchEnd(e) {
  lastTouchTime = Date.now()

  if (e.touches.length > 0 || moved(e.changedTouches[0])) {
    lastTapTime = 0
    return
  }

  if (lastTouchTime - lastTapTime < DOUBLE_TAP_DELAY) {
    toggleZoom(e.changedTouches[0])
    lastTapTime = 0
  } else {
    lastTapTime = lastTouchTime
  }
}

function handleTouchCancel() {
  pressedAt = null
  lastTapTime = 0
}

function toggleZoom({ clientX, clientY }) {
  if (isZoomed.value) {
    resetTransform()
    return
  }

  const pinch = zoompinchRef.value
  const { x, y, width, height } = pinch?.wrapperBounds || {}
  if (!width || !height) return

  pinch.applyTransform(
    TAP_SCALE,
    [(clientX - x) / width, (clientY - y) / height],
    pinch.normalizeMatrixCoordinates(clientX, clientY)
  )
}

// Expose whether image is zoomed for parent component
const isZoomed = computed(() => transform.value.scale > 1.05)

// Reset transform to default (used when swiping between images)
function resetTransform() {
  transform.value = { x: 0, y: 0, scale: 1, rotate: 0 }
}

// Emit when zoom state changes so parent can track it reliably
watch(isZoomed, (newValue) => {
  emit('zoom-change', newValue)
})

// Emit actual scale value for zoom slider
watch(
  () => transform.value.scale,
  (newScale) => {
    emit('scale-change', newScale)
  }
)

function setScale(scale) {
  transform.value.scale = scale
}

defineExpose({
  isZoomed,
  transform,
  resetTransform,
  setScale,
})

function fit() {
  requestAnimationFrame(() => {
    transform.value = { x: 0, y: 0, scale: 1, rotate: 0 }
  })
}

onMounted(() => {
  setTimeout(() => fit(true))
})

watch(
  () => zoompinchRef.value?.wrapperBounds,
  (newVal) => {
    fit()
  }
)

watch(
  () => props.zoom,
  (newVal) => {
    transform.value.scale = newVal
  }
)

// Continuously clamp position when not zoomed - watch entire transform
watch(
  transform,
  (t) => {
    if (t.scale <= 1.05) {
      // Not zoomed - force position to center
      if (t.x !== 0 || t.y !== 0) {
        transform.value.x = 0
        transform.value.y = 0
      }
    }
  },
  { deep: true }
)

let monitorTimeout = null
const imageWidth = ref(props.width)
const imageHeight = ref(props.height)

function getNaturalSizes() {
  const parent = zoompinchRef.value?.$el

  if (parent) {
    const img = parent.querySelector('img')
    if (
      img &&
      img.naturalWidth &&
      img.naturalHeight &&
      img.naturalHeight !== imageHeight.value &&
      img.naturalWidth !== imageWidth.value
    ) {
      imageWidth.value = img.naturalWidth
      imageHeight.value = img.naturalHeight
      fit()
    }
  }

  monitorTimeout = setTimeout(getNaturalSizes, 100)
}

onMounted(() => {
  getNaturalSizes()
  fit()
})

onBeforeUnmount(() => {
  clearTimeout(monitorTimeout)
})
</script>
<style scoped lang="scss">
.zoompinch {
  width: 100%;
  height: 100%;
  cursor: move;

  &.not-zoomed {
    cursor: zoom-in;
    touch-action: pan-x pan-y;
  }
}

:deep(.wrapper) {
  border: none;
}
</style>

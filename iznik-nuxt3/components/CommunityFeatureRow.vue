<template>
  <button type="button" class="feature-row" @click="emit('open')">
    <span class="feature-row__thumb">
      <OurUploadedImage
        v-if="image?.ouruid && !imageFailed"
        :src="image.ouruid"
        :modifiers="image.externalmods"
        :width="128"
        :height="128"
        sizes="64px"
        alt=""
        @error="imageFailed = true"
      />
      <img
        v-else-if="(image?.paththumb || image?.path) && !imageFailed"
        :src="image.paththumb || image.path"
        alt=""
        loading="lazy"
        @error="imageFailed = true"
      />
      <v-icon v-else :icon="icon" class="feature-row__icon" />
    </span>
    <span class="feature-row__text">
      <span class="feature-row__title">{{ title }}</span>
      <span v-if="when" class="feature-row__meta feature-row__meta--when">
        <v-icon icon="clock" />
        <span>{{ when }}</span>
      </span>
      <span v-if="where" class="feature-row__meta">
        <v-icon icon="map-marker-alt" />
        <span>{{ where }}</span>
      </span>
    </span>
    <v-icon icon="chevron-right" class="feature-row__chevron" />
  </button>
</template>
<script setup>
import { ref, watch } from 'vue'

// One item in a sidebar list of community events or volunteering: a picture, the title, when
// and where. The whole row opens the details, so there is no separate button. The row's own
// text is its accessible name, so a screen reader hears when and where too.
const props = defineProps({
  title: {
    type: String,
    required: true,
  },
  image: {
    type: Object,
    required: false,
    default: null,
  },
  icon: {
    type: String,
    required: true,
  },
  when: {
    type: String,
    required: false,
    default: null,
  },
  where: {
    type: String,
    required: false,
    default: null,
  },
})

const emit = defineEmits(['open'])

// A picture that fails to load falls back to the icon rather than an empty tile.
const imageFailed = ref(false)

// The owner can replace the picture from the details, so a new one gets its own chance.
watch(
  () => props.image?.ouruid || props.image?.path,
  () => {
    imageFailed.value = false
  }
)
</script>
<style scoped lang="scss">
@import 'assets/css/_color-vars.scss';

.feature-row {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  width: 100%;
  padding: 0.5rem 0.25rem;
  background: none;
  border: none;
  border-radius: var(--radius-sm, 0.375rem);
  text-align: left;
  // buttons.scss keeps every button on one line with !important; this one holds a title
  // that may wrap (see frontend-traps.md).
  white-space: normal !important;
  cursor: pointer;

  &:hover,
  &:focus-visible {
    background: var(--color-gray-100, #f8f9fa);
  }
}

.feature-row__thumb {
  flex-shrink: 0;
  width: 64px;
  height: 64px;
  border-radius: var(--radius-sm, 0.375rem);
  overflow: hidden;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgba($color-success, 0.1);

  :deep(img) {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
}

.feature-row__icon {
  font-size: 1.5rem;
  color: $color-success;
}

.feature-row__text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.feature-row__title {
  font-weight: 600;
  color: var(--color-link);
  line-height: 1.3;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.feature-row__meta {
  display: flex;
  align-items: center;
  gap: 0.375rem;
  font-size: 0.8rem;
  color: var(--color-gray-600);
  min-width: 0;

  svg {
    flex-shrink: 0;
    width: 0.75rem;
  }

  span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
}

// The place may be cut short in a narrow sidebar; the day and time may not.
.feature-row__meta--when span {
  white-space: normal;
}

.feature-row__chevron {
  flex-shrink: 0;
  color: var(--color-gray-400, #adb5bd);
}
</style>

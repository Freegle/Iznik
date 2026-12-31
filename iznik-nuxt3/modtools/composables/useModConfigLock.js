import { computed } from 'vue'
import { useMe } from '~/composables/useMe'

// Whether the moderator can use and copy a set of standard messages but not change it. The API
// decides it in modconfig.canModify; this keeps the buttons in step with that.
export function useModConfigLock(config) {
  const { myid, supportOrAdmin } = useMe()

  const mine = computed(
    () =>
      Boolean(config.value?.createdby) &&
      parseInt(config.value.createdby) === myid.value
  )

  // A default set is used by communities that have not chosen their own.
  const defaultLocked = computed(
    () =>
      Boolean(config.value?.default) && !mine.value && !supportOrAdmin?.value
  )

  // A protected set with no creator has nobody who could unlock it, so it is not locked.
  const locked = computed(
    () =>
      defaultLocked.value ||
      Boolean(config.value?.protected && config.value.createdby && !mine.value)
  )

  return { locked, defaultLocked }
}

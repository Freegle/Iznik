import { reactive } from 'vue'
import { initialSearchParams } from './initialSearch'

// An emailed link (?u=&k=) signs that member in. When a different member is signed in on this
// device, they are asked first, and keep their own account unless they choose to switch.
// SwitchAccountModal shows the question.
export const switchAccountQuestion = reactive({ name: null, answer: null })

// True while an emailed link is still being used, including while the question is open, so a page
// can wait to see which account it ends up in. app.vue uses the link once it is mounted, after the
// page has set up, so a link in the address counts from the start.
const opened = initialSearchParams()
export const emailedLink = reactive({
  pending: Boolean(opened.get('u') && opened.get('k')),
})

// Resolves to 'switch' or 'stay'. Closing the question any other way stays.
export function askToSwitchAccount(name) {
  return new Promise((resolve) => {
    switchAccountQuestion.answer = (choice) => {
      switchAccountQuestion.name = null
      switchAccountQuestion.answer = null
      resolve(choice === 'switch' ? 'switch' : 'stay')
    }
    switchAccountQuestion.name = name
  })
}

// The member signed in here who is not the one the link is for, or null. A saved session only
// counts if it still works, so it is checked, but only when it is for somebody else: nobody signed
// in and the same member go straight on.
async function otherMemberSignedIn(authStore, u) {
  const same = (id) => String(id) === String(u)

  if (authStore.user?.id) {
    return same(authStore.user.id) ? null : authStore.user
  }

  const auth = authStore.auth || {}

  if (!auth.jwt && !auth.persistent) {
    return null
  }

  if (auth.persistent?.userid && same(auth.persistent.userid)) {
    return null
  }

  const user = await authStore.fetchUser().catch(() => null)

  return user?.id && !same(user.id) ? user : null
}

// Returns 'signedin' (nobody else was signed in), 'switched' or 'stayed'. beforeLogin runs just
// before signing in, for callers that sign out first.
export async function signInFromEmailedLink(
  authStore,
  { u, k },
  { ask = askToSwitchAccount, beforeLogin = null } = {}
) {
  emailedLink.pending = true

  try {
    return await useEmailedLink(authStore, { u, k }, { ask, beforeLogin })
  } finally {
    emailedLink.pending = false
  }
}

async function useEmailedLink(authStore, { u, k }, { ask, beforeLogin }) {
  const other = await otherMemberSignedIn(authStore, u)

  if (
    other &&
    (await ask(other.displayname || other.fullname || '')) !== 'switch'
  ) {
    return 'stayed'
  }

  await authStore.clearRelated()

  if (beforeLogin) {
    await beforeLogin()
  }

  await authStore.login({ u, k })

  return other ? 'switched' : 'signedin'
}

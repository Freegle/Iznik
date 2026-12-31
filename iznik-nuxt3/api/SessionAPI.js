import BaseAPI from './BaseAPI'

export default class SessionAPI extends BaseAPI {
  fetch(params) {
    return this.$getv2('/session', params)
  }

  fetchv2(params, log = true) {
    return this.$getv2('/session', params, log)
  }

  save(data, log) {
    return this.$patchv2('/session', data, log)
  }

  login(
    {
      email,
      password,
      fblogin,
      fbaccesstoken,
      fblimited,
      googlelogin,
      googleauthcode,
      googlejwt,
      u,
      k,
      mobile,
      appversion,
      applecredentials,
      applelogin,
    },
    log
  ) {
    return this.$postv2(
      '/session',
      {
        email,
        password,
        fblogin,
        fbaccesstoken,
        fblimited,
        googlelogin,
        googleauthcode,
        googlejwt,
        u,
        k,
        mobile,
        appversion,
        applecredentials,
        applelogin,
      },
      log
    )
  }

  logout(pushid = null) {
    // Use a dedicated AbortController so this call is not killed by
    // enterLogoutMode() which aborts the global controller. The app sends its push
    // token so the server stops sending this member's notifications to this phone.
    return this.$delv2('/session', pushid ? { pushid } : null, true, {
      ownAbortController: new AbortController(),
    })
  }

  lostPassword(email) {
    // Suppress Sentry for expected 404s (unknown email, ret:2) but still log unexpected errors (e.g. 500).
    return this.$postv2(
      '/session',
      { action: 'LostPassword', email },
      (data) => data?.ret !== 2
    )
  }

  unsubscribe(email, log) {
    return this.$postv2('/session', { action: 'Unsubscribe', email }, log)
  }

  forget() {
    return this.$postv2('/session', { action: 'Forget' })
  }

  restore() {
    return this.$patchv2('/session', { deleted: null })
  }

  // The accounts this browser has been signed in to, as { id, proof }.
  related(accounts) {
    return this.$postv2('/session', {
      action: 'Related',
      related: accounts,
    })
  }
}

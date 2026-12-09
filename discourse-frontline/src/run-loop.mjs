// The long-running loop behind `frontline run`: sync now and every six hours, lap every
// lapSeconds, and stop when told to.
//
// A lap in progress is always allowed to finish. Once SIGTERM or SIGINT has come, no sleep is
// started and no further sync or lap begins, so the process ends as soon as the lap does. With
// the mode off the loop neither syncs nor laps: it says so once and waits to be stopped.

const SIX_HOURS = 6 * 3600 * 1000

/**
 * @param cfg       needs mode, model and lapSeconds
 * @param pipeline  `{lap()}`
 * @param sync      async function that brings the sources up to date and returns what it did
 * @param proc      where the signals come from (the process, or a stand-in with on/off)
 * @param now       the clock, in milliseconds (a test moves it)
 * @param lapMs     the wait between laps
 */
export async function runLoop({ cfg, pipeline, sync, log, proc = process, now = () => Date.now(), lapMs = cfg.lapSeconds * 1000 }) {
  let stopping = false
  let wake = () => {}
  const stop = () => {
    stopping = true
    wake()
  }
  proc.on('SIGTERM', stop)
  proc.on('SIGINT', stop)
  try {
    log({ event: 'started', mode: cfg.mode, model: cfg.model })
    if (cfg.mode === 'off') {
      log({ event: 'off', note: 'FRONTLINE_MODE is off: nothing is synced or read until it is changed' })
      // A signal handler does not keep Node running, so a timer holds the process up while it waits.
      if (!stopping) {
        await new Promise((resolve) => {
          const keepAlive = setInterval(() => {}, 60000)
          wake = () => {
            clearInterval(keepAlive)
            resolve()
          }
        })
      }
      log({ event: 'stopped' })
      return
    }
    let lastSync = -Infinity
    while (!stopping) {
      if (now() - lastSync >= SIX_HOURS) {
        lastSync = now()
        log({ event: 'synced', ...(await sync()) })
        if (stopping) break
      }
      try {
        const { drafts, ...result } = await pipeline.lap()
        log({ event: 'lap', ...result })
      } catch (e) {
        log({ event: 'lap-failed', error: e.message })
      }
      if (stopping) break
      await new Promise((resolve) => {
        const timer = setTimeout(resolve, lapMs)
        wake = () => {
          clearTimeout(timer)
          resolve()
        }
      })
    }
    log({ event: 'stopped' })
  } finally {
    proc.off('SIGTERM', stop)
    proc.off('SIGINT', stop)
  }
}

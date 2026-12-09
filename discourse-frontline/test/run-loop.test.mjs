// The long-running loop: mode off does nothing, and a stop signal ends it promptly.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { EventEmitter } from 'node:events'
import { runLoop } from '../src/run-loop.mjs'

const stand = () => {
  const proc = new EventEmitter()
  const events = []
  const counts = { laps: 0, syncs: 0 }
  return {
    proc, events, counts,
    log: (e) => events.push(e.event),
    pipeline: { lap: async () => { counts.laps++; return { drafts: [], read: 0 } } },
    sync: async () => { counts.syncs++; return {} },
  }
}
const cfg = (over = {}) => ({ mode: 'suggest', model: 'm', lapSeconds: 300, ...over })

test('with the mode off nothing is synced and nothing is read, it says so once, and a signal ends the wait', async () => {
  const s = stand()
  const done = runLoop({ cfg: cfg({ mode: 'off' }), pipeline: s.pipeline, sync: s.sync, log: s.log, proc: s.proc })
  await new Promise((r) => setImmediate(r))
  assert.deepEqual(s.counts, { laps: 0, syncs: 0 })
  assert.equal(s.events.filter((e) => e === 'off').length, 1)
  s.proc.emit('SIGTERM')
  await done
  assert.deepEqual(s.counts, { laps: 0, syncs: 0 })
  assert.equal(s.events.at(-1), 'stopped')
})

test('a signal during the wait between laps ends the loop at once', async () => {
  const s = stand()
  const done = runLoop({ cfg: cfg(), pipeline: s.pipeline, sync: s.sync, log: s.log, proc: s.proc, lapMs: 60000 })
  await new Promise((r) => setTimeout(r, 20))
  assert.deepEqual(s.counts, { laps: 1, syncs: 1 })
  s.proc.emit('SIGINT')
  await done
  assert.equal(s.events.at(-1), 'stopped')
})

for (const signal of ['SIGTERM', 'SIGINT']) {
  test(`${signal} during a lap lets the lap finish and then starts no sleep and no further lap`, async () => {
    const s = stand()
    let release
    s.pipeline.lap = () => new Promise((resolve) => {
      s.counts.laps++
      release = () => resolve({ drafts: [] })
    })
    const started = Date.now()
    const done = runLoop({ cfg: cfg(), pipeline: s.pipeline, sync: s.sync, log: s.log, proc: s.proc, lapMs: 60000 })
    await new Promise((r) => setTimeout(r, 20))
    s.proc.emit(signal)
    assert.equal(s.events.includes('stopped'), false, 'the lap in progress is allowed to finish')
    release()
    await done
    assert.equal(s.counts.laps, 1)
    assert.ok(Date.now() - started < 5000, 'it waited out a lap interval')
    assert.equal(s.events.at(-1), 'stopped')
  })
}

test('a signal during the sync stops before the first lap', async () => {
  const s = stand()
  let release
  s.sync = () => new Promise((resolve) => { release = () => resolve({}) })
  const done = runLoop({ cfg: cfg(), pipeline: s.pipeline, sync: s.sync, log: s.log, proc: s.proc })
  await new Promise((r) => setTimeout(r, 20))
  s.proc.emit('SIGTERM')
  release()
  await done
  assert.equal(s.counts.laps, 0)
})

test('a lap that throws is logged and the loop carries on', async () => {
  const s = stand()
  let n = 0
  s.pipeline.lap = async () => {
    n++
    if (n === 1) throw new Error('forum down')
    return { drafts: [] }
  }
  const done = runLoop({ cfg: cfg(), pipeline: s.pipeline, sync: s.sync, log: s.log, proc: s.proc, lapMs: 5 })
  await new Promise((r) => setTimeout(r, 60))
  s.proc.emit('SIGTERM')
  await done
  assert.ok(s.events.includes('lap-failed'))
  assert.ok(n >= 2)
})

test('the signal handlers are removed when the loop ends', async () => {
  const s = stand()
  const done = runLoop({ cfg: cfg(), pipeline: s.pipeline, sync: s.sync, log: s.log, proc: s.proc, lapMs: 60000 })
  await new Promise((r) => setTimeout(r, 20))
  assert.equal(s.proc.listenerCount('SIGTERM'), 1)
  s.proc.emit('SIGTERM')
  await done
  assert.equal(s.proc.listenerCount('SIGTERM'), 0)
  assert.equal(s.proc.listenerCount('SIGINT'), 0)
})

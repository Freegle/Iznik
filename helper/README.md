# Freegle Helper driver

The AI concierge that manages replies to a bulk offer ("clearance") on the
offerer's behalf. Design: `plans/active/freegle-helper-concierge.md`. The backend,
schema and page were built in #838 (`iznik-server-go/message/helper.go`,
`iznik-nuxt3/components/ClearanceManager.vue`).

It runs on a Claude Code **subscription** (not a metered API key): the loop unsets
`ANTHROPIC_API_KEY` before invoking `claude`, mirroring monitor-fsm.

## How it works

```
run-loop.sh ──poll.sh (curl, no LLM)──► change?
     │  yes (or hourly tick) and batch status == active
     ▼
driver.sh ── gathers helper state + offer + chats + PRE-COMPUTED distances
     │        (haversine.mjs — never LLM geography)
     ▼
claude -p (prompt.md = FSM rules) ── no tools, no token; answers with a
     │        JSON list of actions
     ▼
apply-actions.mjs ── checks each action, then calls the Helper API:
     • UpsertReplier / SetItemState   (knowledge record + scores)
     • Send                           (auto-send simple messages)
     • Proposal                       (queue allocations/rejections/escalations
                                        for the human to confirm/edit/send)
```

Members' words reach the brain only inside a block marked as data, and the brain
cannot act on its own. `apply-actions.mjs` holds the token and sends an action only
when it is a known kind, about this offer, about a person and an item in this batch,
and within sensible lengths. It never confirms a proposal and never sets anything to
ALLOCATED: those stay with the offerer. It sends each person at most one message a
cycle and logs any more as refused. Distances come from `haversine.mjs`, not from
the brain.

`poll.sh` is the cost gate: the LLM only runs when the offerer's chats actually
change, or on the periodic timeout tick (nudges/timeouts). Idle batches cost ~no
tokens.

## Run

```bash
cp config.example.env config.env     # set APIV2, JWT (or PERSISTENT_TOKEN), MSGID
./run-loop.sh
```

Works for **any** offerer account — supply that account's JWT and the clearance
`MSGID`. Messages are sent as the offerer; repliers see no bot.

The offerer controls it live from the clearance management page: **Pause** sets the
batch status to `paused` and the loop skips the brain entirely until resumed.

## Files
- `run-loop.sh`   poll cadence + single-instance lock + pause gate
- `poll.sh`       LLM-free chat-change detector
- `driver.sh`     one think cycle: assemble context, invoke the brain
- `apply-actions.mjs` check the brain's actions and carry out the allowed ones
- `run-loop-gmail.sh`, `driver-gmail.sh`, `prompt-gmail.md` the same over the outreach mailbox. The brain has no tools and drafts one reply per thread; `apply-gmail-replies.mjs` checks each draft and queues it with `bulkoffer:propose-reply --body-file=-`, the body on standard input. Set `ARTISAN` to `docker exec -i freegle-batch php artisan` when the loop runs on the host.
- `tests/`        shell tests with stand-in `claude` and `curl`; run them directly
- `prompt.md`     the FSM operating prompt (stages, scoring, tone, auto-vs-propose)
- `haversine.mjs` distance from API lat/lng only (no LLM geography)
- `config.example.env`  template

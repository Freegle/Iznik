# Promise-detection dataset contract

Shared interface between **extraction** (`promise:extract`) and **training** (`promise:train`, and
anything else that reads the CSV). Both live under `App\Services\Promise` and
`App\Console\Commands\Promise`.

## The CSV

One row per **windowed training example**. Header row required. Written with `fputcsv`
(RFC-4180 quoting — `span` contains commas/quotes/emoji). UTF-8.

| column | type | feature? | meaning |
|---|---|---|---|
| `room_id` | int | **no** (group key) | chat_rooms.id — used only to split train/test by conversation |
| `post_type` | `Offer`\|`Wanted` | no (metadata) | the originating post type |
| `end_turn` | int | no (metadata) | 0-based index of the last real-text turn in this window |
| `promise_turn` | int | no (metadata) | room's promise transition turn (real-text-turn space); `-1` if the room has no `Promised` event |
| `label` | `0`\|`1` | **target** | promised state at the end of this window |
| `span` | string | **YES — the only feature source** | windowed, speaker-tagged, PII-normalised dialogue |

**Critical:** the model is trained on `span` **only**. `room_id`/`post_type`/`end_turn`/`promise_turn`
are metadata for grouping and the timing metric — never features (feeding them would leak).

## `span` format

Real-text turns joined by a single space, each turn prefixed with a speaker tag:

```
[TAKER] is this still available? [GIVER] yes you can have it, what's your address? [TAKER] thanks! i can collect thursday
```

- Speaker tags: `[GIVER]` (item owner) and `[TAKER]` (receiver). For an Offer the replier is the
  TAKER; for a Wanted the replier is the GIVER.
- **Only real-text turns** appear (`Default`, `Interested`, text-bearing `Image` captions).
- PII is normalised to placeholder tokens, preserving the *signal* without the data:
  `<ADDRESS>`, `<POSTCODE>`, `<PHONE>`, `<EMAIL>`, `<URL>`, and `<NAME>` for a name straight after a
  greeting or title. Emoji are kept (they carry signal). Other names and free text are NOT removed,
  so the CSV is still member chat: see "Handling the dataset".
- Newlines/CRs collapsed to spaces.

## Charset / encoding

Freegle chat is `utf8mb4` — full of emoji (4-byte) and accented characters, plus occasional
invalid byte sequences and trash-nothing escape artefacts. Get this wrong and the model trains on
mojibake.

- **DB read:** the connection must be `utf8mb4` so 4-byte emoji survive intact (not `?`/`????`).
- **CSV file:** UTF-8, **no BOM** (a BOM corrupts the first header cell on read-back).
- **Extractor output:** every `span` must be **guaranteed-valid UTF-8** — pass each string
  through `mb_convert_encoding($s, 'UTF-8', 'UTF-8')` (or `iconv('UTF-8','UTF-8//IGNORE',$s)`) to
  drop malformed sequences before writing. Collapse `\r`/`\n`/`\t` to single spaces. Keep emoji.
- **Reader / tokenizer:** **all string operations must be multibyte-safe** — use
  `mb_strtolower`, `preg_split('//u', …)` / `mb_str_split` for the char-n-gram tokenizer, and never
  raw byte indexing (`$s[$i]`) which would split a multibyte char and produce garbage n-grams.
  Rubix's vectorizer lowercases internally; ensure it does so in UTF-8 (config/locale), or
  pre-lowercase with `mb_strtolower`.

## Label & leakage rules

- Event-type messages (`Promised`, `Address`, `Reneged`, `Completed`, `System`, `Nudge`,
  `Reminder`, `Schedule`, `ModMail`) are **excluded from `span`** — they are empty/leaky. In
  particular the `Address` *event* (the click) is excluded, but a free-text address typed in a
  `Default` message is **kept** (normalised to `<ADDRESS>`) — it is genuine progression signal.
- `promise_turn` = the `Promised` event's position mapped into real-text-turn index.
- A window ending at real-text-turn `j` in a room whose promise turn is `p`:
  `label = 1` if `j >= p`, else `0`; **drop** the window if `|j - p| <= tolerance` (default 1) —
  the ±band guards against approximate event timestamps. Two windows inside the band are kept: the
  first turn, and the last turn unless it is `p` itself.
- A room whose `Promised` event comes before anyone has written gives no rows: every turn follows the
  promise, and there is no turn to put in `promise_turn`.
- A room with **no** `Promised` event: every window is `label = 0`, `promise_turn = -1`.
- Window length default = 8 real-text turns (the last ≤8 turns up to and including `j`).

## Which rooms and messages are used

- Only messages both members saw. Dropped: deleted, rejected in review, held for review, not
  processed or refused by processing, and replies held until the post reaches the replier.
- A room is skipped when it refers to more than one post (roles and the promise belong to one
  post), when it refers to none, or when the post's owner is not one of the room's two members.
- Rows within a room are written newest end turn first. Consumers must not assume ascending
  order: `Evaluator::timingOffsets()` sorts by `end_turn` itself.
- `--negatives-per-room` keeps the negatives nearest the promise, or an even sample when the room
  has no promise. `--window` must be at least 1, `--tolerance` at least 0, `--max-rooms` at least 1.
- Rooms are read newest first, 500 at a time, with three queries for each 500. The command only reads.

## Handling the dataset

The CSV is personal data. The normaliser does not remove names other than after a greeting or
title, so a span is still member chat text.

- Keep it on the batch host, owner-readable only (the extract command writes mode 0600). The default
  folder, `storage/promise`, is kept out of git and out of the Docker image. Another folder is not.
- Copy it only to hosts you control, and delete it from them after training.
- Never commit it or attach it to a pull request. The trained model and `report.json` hold
  fragments of the same text and follow the same rules.

A synthetic example is in `tests/Fixtures/Promise/dataset_fixture.csv`.

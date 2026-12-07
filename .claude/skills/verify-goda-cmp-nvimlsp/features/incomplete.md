# Incomplete lists

A server that has more to offer is asked again on every key, and an answer to older text never reaches the user.

## Sub-features

- `again`: an isIncomplete list is asked for again as a follow-up (trigger kind 3).
- `cancel`: typing on cancels the request under way.
- `stale`: a late answer is never shown.
- `complete`: a complete list is narrowed.

## How to get to it (user POV)

- Type several letters with a server that limits its lists.

## Driving it with scripts/verify

Preconditions: the baseline. The server holds its answer to `alp` behind a gate.

- **Run.** `scripts/verify --only incomplete` exits 0.
- **Again.** `a` then `l` replace `apple`, `azure` by `alpine`, `alto`.
- **Cancel.** `p`, and `h` while the server is busy: it gets a cancel for `alp`, and the popup shows `alpha`, `alphabet`.
- **Stale.** The gate lets `alphSTALE` through. No frame of the screen ever shows `STALE`.
- **Complete.** `ab` leaves `alphabet`; `<C-n><C-y>` accepts it; `b` on the next line shows `beta`.

## Gotchas

- goda.vim logs `response for unknown request` and goda-cmp `context canceled` when a request is superseded. Whether they do depends on the moment, so the harness drops exactly these lines.
- No fault of `--faults` makes a stale answer visible, so the `stale` check has not been seen to fail.

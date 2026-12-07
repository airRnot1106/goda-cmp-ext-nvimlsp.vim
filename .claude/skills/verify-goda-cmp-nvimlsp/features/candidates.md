# Candidates while typing

Typing in insert mode opens a popup with what every attached language server offers, and typing on narrows it.

## Sub-features

- `popup`: opens on a trigger character, under the text it completes.
- `clients`: two servers share one popup, and a slow one does not hold back a fast one.
- `encoding`: UTF-8 and UTF-16 servers agree on a line with an emoji.
- `narrow`: typing leaves the matching items, ordered by sortText.
- `insert`: selecting and confirming puts the word in the buffer.

## How to get to it (user POV)

- Type in insert mode in a buffer with LSP clients, then `<C-n>` and `<C-y>`.
- Highlight with `<Down>` without inserting, then `<C-y>`.

## Driving it with scripts/verify

Preconditions: the baseline. `wide` speaks UTF-16 and `narrow` UTF-8, which waits for a gate.

- **Run.** `scripts/verify --only candidates` exits 0.
- **Popup.** `o`, `😀`, `.` show `join`, `json`, `keys` at screen column 3, and the gate adds `jog` in front.
- **Encoding.** The servers are asked at character 3 (UTF-16) and 5 (UTF-8) with trigger character `.`.
- **Narrow.** `j` then `o` leave `jog` and `join`.
- **Insert.** `<C-n><C-n><C-y>` leaves `😀.join`; on the next line `<Down><C-y>` leaves `😀.jog`.

## Gotchas

- goda-cmp shows a list again when the last server has answered, and pum.vim then drops the selection. The harness notes which list is the last in `harness/assets/rtp/` and waits for it.
- A server that gets a wrong position finds no text it knows and offers nothing, so an encoding bug looks like a missing row.

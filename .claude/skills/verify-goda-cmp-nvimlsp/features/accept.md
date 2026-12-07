# Accepting an item

Confirming an item makes every change its server meant, not only the word.

## Sub-features

- `import`: additionalTextEdits that come with resolve change another line and keep the cursor in place.
- `before`: an edit that starts before the word replaces it (`obj.` becomes `obj->prop`).
- `after`: an edit replaces text after the cursor.
- `command`: the item's command runs on the server, which edits the buffer.
- `snippet`: the snippet expands and Tab walks its tab stops.

## How to get to it (user POV)

- Select with `<C-n>` and confirm with `<C-y>`.

## Driving it with scripts/verify

Preconditions: the baseline.

- **Run.** `scripts/verify --only accept` exits 0.
- **Import.** `i`, `<C-n>`, `<C-y>` adds `import imported` as the first line; the cursor stays after `imported`.
- **Before.** `obj.`, `<C-n>`, `<C-y>` leaves `obj->prop`.
- **After.** `n` before `();`, `<C-n>`, `<C-y>` leaves `name(v);` with the cursor after `)`.
- **Command.** `r`, `<C-n>`, `<C-y>` makes the server get `verify.run [7]`, and its edit adds a line.
- **Snippet.** `c`, `<C-n>`, `<C-y>` selects `arg` of `call(arg, n)`; `x<Tab>9<Tab>` leaves `call(x, 9)`.

## Gotchas

- When the line already reads as the edit wants (`name` accepted before `()` for `name()`), the source leaves the cursor before the parentheses. That is how the product is, and no step asserts it.
- An error after the edits shows only in `goda#log()`. Every journey ends with an empty log and empty `:messages`.

# nvimlsp verification map

Each feature is the journey of that name in `../harness/journeys.go`. Drive it with `scripts/verify --only <name>`.

- `candidates`: the popup while typing, two servers, column encodings.
- `preview`: resolving and documenting the selected item.
- `accept`: auto import, edits before and after the word, commands, snippets.
- `incomplete`: asking again, cancelling, dropping stale answers.
- `params`: turning resolve and edits off and on from Vim script.

## Not verified

- Real language servers, `goda_cmp#build()`, goda-cmp's native UI, command-line and terminal completion, Vim.
- The selection that pum.vim drops when a slow server answers: the harness waits for the last list (`../harness/assets/rtp/`).
- The cursor after accepting `name()` before `()`: the source leaves it before the parentheses.
- That the stale check of `incomplete` can fail: no fault of `--faults` makes a stale answer visible.

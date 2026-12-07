# nvimlsp verification map

The maintained list of what users do with this source. Each feature is one journey of the same name in `../harness/journeys.go`.

## Baseline preconditions

- `scripts/verify --doctor` exits 0.
- Each journey starts a Neovim with an empty home, the configuration of the README (`enableResolveItem` and `enableAdditionalTextEdit` on), and pum.vim with `<C-n>` insert next, `<Down>` highlight next, `<C-y>` confirm and `<C-e>` cancel.
- The buffer is `sample.vfy`. Its language servers attach through `vim.lsp.config` and `vim.lsp.enable`.

## Driving conventions

- A step is keys plus the whole state they lead to. There is no sleep: a step ends when the state is there, or fails after the step timeout.
- Give intermediate keys a list that differs from the one before, or the step ends on the old list.
- Hold a server's answer back with a gate, never with a delay.
- After accepting, a step that proves nothing more happens comes after `j.settle`.

## Proof and skip reporting

- Report the exit status and the evidence directory. Exit 2 is not a pass.
- Name journeys left out with `--only`.

## Feature entry contract

An H1 and one paragraph, then `Sub-features`, `How to get to it (user POV)`, `Driving it with scripts/verify` and `Gotchas`.

## Features

- [Candidates while typing](candidates.md): the popup, two servers, column encodings.
- [Preview](preview.md): resolving and documenting the selected item.
- [Accepting an item](accept.md): auto import, edits, commands, snippets.
- [Incomplete lists](incomplete.md): asking again, dropping stale answers.
- [Source parameters](params.md): turning resolve and edits off and on.

Not mapped: real language servers, `goda_cmp#build()`, goda-cmp's native UI, its command-line and terminal completion (the source answers only in insert mode), Vim.

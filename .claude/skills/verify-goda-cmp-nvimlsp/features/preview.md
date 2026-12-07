# Preview

Moving to an item asks its server for details and shows them in a window next to the popup.

## Sub-features

- `resolve`: the selected item is resolved with its own data.
- `documentation`: detail and documentation are shown as Markdown.
- `snippet`: a snippet shows the text it inserts.
- `cancel`: cancelling restores what was typed and closes both windows.

## How to get to it (user POV)

- With pum.vim's `previewer` set to `goda_cmp#get_previewer`, move through the popup with `<C-n>`.

## Driving it with scripts/verify

Preconditions: the baseline, with pum.vim's preview on for this journey only.

- **Run.** `scripts/verify --only preview` exits 0.
- **Documentation.** `i`, `p`, `<C-n>` shows `func print(s)` in a code fence and `Writes s.`, and the text is on the screen.
- **Next.** `<C-n>` shows `Writes s and a newline.`, and `<C-n>` again the body of the `pfor` snippet.
- **Cancel.** `<C-e>` leaves `p` alone.

## Gotchas

- The selection and the preview both resolve the item, in no fixed order. The evidence keeps one entry.
- Preview resolves even with `enableResolveItem` off, so the params journey keeps the preview closed.

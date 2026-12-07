# Source parameters

`enableResolveItem` and `enableAdditionalTextEdit` can be changed from Vim script while Neovim runs.

## Sub-features

- `off`: with both off, accepting inserts the word only.
- `edits`: edits that came with the item are applied, without asking the server.
- `resolve`: edits that come with resolve replace them.

## How to get to it (user POV)

- `:call goda_cmp#patch_global(#{sourceParams: #{nvimlsp: #{enableResolveItem: v:false}}})`

## Driving it with scripts/verify

Preconditions: the baseline.

- **Run.** `scripts/verify --only params` exits 0.
- **Off.** After the command with both `v:false`, accepting `imported` adds no line.
- **Edits.** After `enableAdditionalTextEdit: v:true`, it adds `import inline`, and the server was never asked to resolve.
- **Resolve.** After `enableResolveItem: v:true`, it adds `import resolved`.

## Gotchas

- Patches merge: each command changes only the key it names.

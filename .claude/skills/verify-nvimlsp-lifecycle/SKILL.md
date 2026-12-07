---
name: verify-nvimlsp-lifecycle
description: Checks that a dependency update or a code change keeps the request lifecycle of the nvimlsp source intact (stale answers, cancelled and lost requests, a blocked Neovim, slow clients), with a TLA+ model and conformance tests on the real goda.vim, goda-cmp.vim and Neovim. Use after changing go.mod, go.sum or flake.lock, when reviewing a Dependabot PR, and after changing GatherStream, await, start, poll, resolve or placeholder in ext/source/nvimlsp/*.go or anything above insert_at_cursor in nvimlsp.lua.
---

# Verify the request lifecycle

A completion request crosses goda-cmp's engine, `nvimlsp.go`, goda.vim's channel, `nvimlsp.lua` and Neovim's LSP client, and each of them can stop halfway. A wrong order of their steps shows the user candidates for text that is gone, closes the popup (which pum.vim takes as accepting an item), freezes Neovim, or leaves servers working for nobody.

## Run

| When | Command | Takes |
| --- | --- | --- |
| A dependency or any code changed | `.claude/skills/verify-nvimlsp-lifecycle/scripts/check` | Seconds. A broken check can wait up to a minute |
| The model, or code that it describes, changed | `.claude/skills/verify-nvimlsp-lifecycle/scripts/check --model` | About a minute, on one core |

Both need nix, and take every tool from `flake.lock`. The plain command runs no TLC, because a dependency cannot change what TLC finds. It checks instead that the model and the code are the ones that TLC last passed on.

| Exit | Last line | Do |
| --- | --- | --- |
| 0 | `PASS` | Report the pass, with the findings below |
| 1 | `BROKEN`: a promise no longer holds | Read [A check broke](#a-check-broke) |
| 2 | `REVIEW NEEDED`: no check broke, but the model or code that it describes changed, or a finding is gone | Not a pass. Read [The covered code changed](#the-covered-code-changed) |
| 2 | `CANNOT CHECK`: a tool, a build or a script failed | Not a pass. A build failure after an update often is an API change of the dependency |

## What is verified

The check has two halves. `model/Lifecycle.tla` proves, over every order of steps within its bounds, that the promises follow from named assumptions about the dependencies. `conform/` tests each assumption on the dependencies this checkout resolves. Only the second half can notice an update, and only the first half says what to test: the model also shows that a promise breaks without each assumption.

| Promise | Plainly |
| --- | --- |
| `NoOldTextShown` | Candidates for text that is gone are not shown |
| `NoPlaceholderShown` | The stand-in word of a stale answer is not shown |
| `NoSupersededShown` | A request that a newer one replaced does not touch the popup |
| `OldAnswerKeepsPopup` | An answer that `M.poll` called stale does not close the popup |
| `NoAnswerTwice`, `NoAnswerLost` | Each client's answer is listed once, however slow |
| `EveryRequestEnds` | No request waits for a server for ever |
| `BlockedEditorGetsAnswer` | While `goda#request()` blocks Neovim, an answer that arrived is delivered, not timed out |
| `KnownRequestIsForgotten` | A request whose id Go has leaves nothing in `pending` |
| `UnknownRequestIsSwept` | A request that Go gave up during `M.start` goes at the next start after an edit |

| Assumption | Of | Checked by |
| --- | --- | --- |
| `TickMovesWithText` | Neovim | `editor.lua`, same name |
| `CallbackAtMostOnce` | Neovim | `editor.lua`, same name |
| `WaitRunsCallbacks` | Neovim | `editor.lua`, same name, and `BlockedEditorServesCalls` |
| `BlockedEditorServesCalls` | Neovim, goda.vim | `blocked.lua`, same name, and `BlockedByNotification` |
| `NotifyIsRun` | goda.vim | `blocked.lua`, same name |
| `UiDropsOldText` | goda-cmp | `blocked.lua`, same name (`goda_cmp#_fresh`), and `EngineShowsNonEmptyList` (the UI gets the tick) |
| `EngineDropsOldRequest` | goda-cmp | `lifecycle_test.go`, one order of events. The other orders rest on the functions of goda-cmp in `coverage.txt` |
| `EngineReasksIncomplete`, `EngineShowsNonEmptyList`, `EngineReplacesEmit`, `EngineBoundsGather` | goda-cmp | `lifecycle_test.go`, same names |

The `Step...` checks of `editor.lua` hold the real `nvimlsp.lua` to the model's steps. `GatherOutsideNotification` may be either way: the promises hold in both.

### Bounds

Two requests, two LSP clients, two edits, one buffer. A pass says nothing about more of them. Left out: the content of items, `confirm`, buffers that are wiped, language servers that exit, a plugin binary that exits, the popup plugins themselves (a UI that does not ask `goda_cmp#_fresh` is not caught), command-line and terminal mode, and Vim.

## Findings

The current code breaks the two strictest promises. They are kept in the model, replayed on the real code at every run, and printed as `finding`. They do not change the exit code, so that an update can still be judged.

**F1, `NothingStaysPending`: an abandoned request can stay in `pending`, its servers never cancelled.**
1. `cmp.complete` starts a gather, and Go calls `M.start`.
2. The gather's context ends before the reply (a newer request, `hide`, or `sourceTimeout`). Go never learns the id, so `await` has nothing to cancel.
3. `M.start` runs and registers the request.
4. The sweep in `M.start` drops only stale entries. While that buffer is not edited, this entry is not stale, whatever happens in other buffers.

**F2, `OldTextKeepsPopup`: an answer to older text can close the popup.**
1. `M.poll` hands over a last answer without candidates (or the gather times out without any). The text is current.
2. The user moves to an item, which changes the text. goda-cmp skips that change (`Skipper`) and does not cancel the gather.
3. goda-cmp closes the popup: `UI.Hide` carries no tick for the UI to check, as `Show` does.

## A check broke

- **A conformance check.** A `Step...` check blames `nvimlsp.lua`. The others test a dependency together with the source: run the check on the base commit's lock files to tell which. The assumption's row above leads to its promise, and the model's counterexample without that assumption is what the user would see. If the dependency changed on purpose, decide whether the source must change or whether the model can do without the assumption. Do not loosen the check to make it pass.
- **`the promises hold` (only in `--model`).** Somebody edited the model, because TLC reads nothing else. Read the counterexample with the pstack `/statechart` skill, and replay its steps on the real code, one per action. A path that the real code cannot take is an error of the model. A path that it can take is a bug: report it.
- **`the model lost the case` (exit 2 of `--model`).** An edit to the model made an assumption, a finding or a scene unreachable. The model no longer says why that code is there.

Report a bug of the product as a short sequence of steps in the words of the code. Do not weaken a promise.

## The covered code changed

`coverage.txt` holds the sync commit, a hash of the model, and a hash of each function that the model describes, comments left out. A changed hash is no bug: the model may describe the old code.

1. Compare the function with its actions in `model/Lifecycle.tla`. The comments there name the functions. One action must still be one step that nothing can interleave with: a Lua function that now yields, or a Go function that now waits in one more place, splits its action in two.
2. Change the model and the conformance checks where they differ. A new guard in the code becomes a constant and a line in `experiments` of `checker/main.go`, which must show a promise breaking without it.
3. Break the real code on purpose, such as by taking out the guard, and see `scripts/check` exit 1. Undo that. Then run `scripts/check --model`: it must show no `BROKEN` and no `CANNOT CHECK`.
4. Commit the code change. Once the model describes that commit, run `scripts/check --record`, which runs TLC and moves the sync commit to `HEAD`, and commit `coverage.txt`. Never record only to silence `REVIEW`.

When a finding is gone, move its promise into `promises` of `checker/main.go`, and take out its experiment, its replay in `conform/` and its text here.

When every check passes, the pstack `/statechart` skill draws the model. TLC's configuration is made by `checker/main.go`: give `/statechart` one with every constant `TRUE`, and one request, client and edit for a chart small enough to read.

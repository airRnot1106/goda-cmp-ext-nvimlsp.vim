---
name: verify-nvimlsp-lifecycle
description: Checks that a dependency update or a code change keeps the request lifecycle of the nvimlsp source intact (stale answers, cancelled and lost requests, a blocked Neovim, slow clients), with a TLA+ model and conformance tests on the real goda.vim, goda-cmp.vim and Neovim. Use after changing go.mod, go.sum or flake.lock, when reviewing a Dependabot PR, and after changing how ext/source/nvimlsp starts, polls, resolves or cancels requests.
---

# Verify the request lifecycle

| When | Command, from the repository | Takes |
| --- | --- | --- |
| A dependency or any code changed | `.claude/skills/verify-nvimlsp-lifecycle/scripts/check` (CI runs this) | Seconds |
| The model, or code that it describes, changed | the same with `--model` | About a minute, on one core |

| Exit | Last line | Do |
| --- | --- | --- |
| 0 | `PASS` | Report the pass, with the findings below |
| 1 | `BROKEN` | Read [A check broke](#a-check-broke) |
| 2 | `REVIEW NEEDED` | Not a pass. Read [The covered code changed](#the-covered-code-changed) |
| 2 | `CANNOT CHECK` | Not a pass. A build failure after an update often is an API change of the dependency |

`model/Lifecycle.tla` states the promises to the user, and TLC proves that they follow from named assumptions about the dependencies. `conform/` tests each assumption, under the same name, on the dependencies of this checkout. A dependency cannot change what TLC finds, so only `--model` and `--record` run it.

A pass covers two requests, two LSP clients and two edits in one buffer. Left out: the content of items, `confirm`, buffers that are wiped, language servers or a plugin binary that exit, popup plugins that do not ask `goda_cmp#_fresh`, command-line and terminal mode, and Vim.

## Findings

The current code breaks two promises. Every run replays them and prints `finding`, without changing the exit code, so that an update can still be judged.

**F1, `NothingStaysPending`: an abandoned request can stay in `pending`, its servers never cancelled.**
1. `cmp.complete` starts a gather, and Go calls `M.start`.
2. The gather's context ends before the reply (a newer request, `hide`, or `sourceTimeout`). Go never learns the id, so `await` has nothing to cancel.
3. `M.start` runs and registers the request.
4. The sweep in `M.start` drops only stale entries. While that buffer is not edited, this entry is not stale, whatever happens in other buffers.

**F2, `OldTextKeepsPopup`: an answer to older text can close the popup, which pum.vim takes as accepting an item.**
1. `M.poll` hands over a last answer without candidates (or the gather times out without any). The text is current.
2. The user moves to an item, which changes the text. goda-cmp skips that change (`Skipper`) and does not cancel the gather.
3. goda-cmp closes the popup: `UI.Hide` carries no tick for the UI to check, as `Show` does.

## A check broke

- **A conformance check.** A `Step...` check blames `nvimlsp.lua`. The others test a dependency together with the source: run the check on the base commit's lock files to tell which. If the dependency changed on purpose, decide whether the source must change or whether the model can do without the assumption. Do not loosen the check to make it pass.
- **`the promises hold`.** Somebody edited the model, because TLC reads nothing else. Read the counterexample with the pstack `/statechart` skill, and replay its steps on the real code, one per action. A path that the real code cannot take is an error of the model. A path that it can take is a bug: report it, and do not weaken the promise.
- **`the model lost the case`.** An edit to the model made an assumption, a finding or a scene unreachable.

## The covered code changed

A changed hash is no bug: the model may describe the old code.

1. Compare the function with its actions in `model/Lifecycle.tla`. One action must still be one step that nothing can interleave with: a Lua function that now yields, or a Go function that now waits in one more place, splits its action in two.
2. Change the model and the conformance checks where they differ. A new guard in the code becomes a constant with an experiment in `checker/main.go`.
3. Break the real code on purpose, such as by taking out the guard, and see `scripts/check` exit 1. Undo that.
4. Once the model describes the code, commit that, run `scripts/check --record` and commit `coverage.txt`. Never record only to silence `REVIEW`.

When a finding is gone, move its promise into `promises` of `checker/main.go`, and take out its experiment, its replay in `conform/` and its text here.

When every check passes, the pstack `/statechart` skill draws the model. Give it a configuration with every constant `TRUE`, and one request, client and edit.

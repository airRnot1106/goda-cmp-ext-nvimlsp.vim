---
name: verify-goda-cmp-nvimlsp
description: Drives goda-cmp-ext-nvimlsp.vim in a real Neovim, typing in insert mode through goda-cmp, pum.vim and a language server process, and answers with an exit status. Use after a change to go.mod, go.sum or flake.lock (a Dependabot PR) to see whether completion still works, to compare with the dependencies of an earlier commit, or to prove a change of ext/source/nvimlsp.
---

# Verify goda-cmp-ext-nvimlsp.vim

```sh
scripts/verify                          # takes seconds; CI runs this
scripts/verify --only accept            # one journey of harness/journeys.go
scripts/verify --against main --deps go # compare with main's go.mod and go.sum
scripts/verify --faults                 # after a change of the harness: 1.5 minutes
scripts/verify --doctor                 # can this checkout be verified at all?
```

Paths are relative to this directory, and `--help` has the rest. Each run starts and quits a Neovim of its own, so runs can go side by side and there is nothing to launch or clean up. Never kill nvim by name: the user's own may be running.

| Exit | Meaning | Do |
| --- | --- | --- |
| 0 | Every journey passed | Report it, and any journeys that `--only` left out |
| 1 | A feature broke, or the product no longer compiles | Read `FAIL`: what the user should see (`want`) and sees (`got`) |
| 2 | Nothing was proved | Fix the cause. It is not a pass |

- `--against` prints how `versions.json` and `evidence.json` differ, and does not fail for it. Read the difference: it is a change of behavior that no step asserts.
- When a goda-cmp.vim update breaks every popup step, suspect the pinned UI in `harness/assets/pins.json` before the product.
- `ESCAPED` in `--faults` means that a journey is blind.

## Evidence

A run prints its directory. `evidence.json` holds every step with its keys and what the user saw, and is the same byte for byte for the same inputs. `versions.json` says what was verified. `trace.log` has the last screens.

## Changing a journey

What is covered and what is not is in [features/README.md](features/README.md).

- Write the expected state from the documentation, never from the output of a run.
- Type keys as a user does. Do not start, select or accept a completion by calling goda-cmp.
- Hold a server's answer back with a gate, never with a delay.
- Between two keys, expect a list that differs from the one before, or the step ends on the old list.
- A step that proves that nothing more happens comes after `j.settle`.
- A server that gets a wrong position offers nothing, so an encoding bug looks like a missing row.

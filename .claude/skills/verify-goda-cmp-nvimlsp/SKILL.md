---
name: verify-goda-cmp-nvimlsp
description: Drives goda-cmp-ext-nvimlsp.vim in a real Neovim, typing in insert mode through goda-cmp, pum.vim and a language server process, and answers with an exit status. Use after a change to go.mod, go.sum or flake.lock (a Dependabot PR) to see whether completion still works, to compare with the dependencies of an earlier commit, or to prove a change of ext/source/nvimlsp.
---

# Verify goda-cmp-ext-nvimlsp.vim

Run from anywhere in the checkout (paths below are relative to this directory):

```sh
scripts/verify
```

| Exit | Meaning | Do |
| --- | --- | --- |
| 0 | Every journey passed | Nothing |
| 1 | A feature broke, or the product no longer compiles | Read `FAIL`: the step, what the user should see (`want`) and what they see (`got`) |
| 2 | Nothing was proved (no nix, no network, a pin that does not fit) | Fix the cause. Never count it as a pass or a skip |

It takes about 4 seconds with everything in the Nix store and the Go module cache. Without `--against`, a flake.lock whose Neovim is in no binary cache makes Nix build Neovim from source first.

## Launch

There is no server to keep up. `scripts/verify` copies `ext/`, `go.mod`, `go.sum` and the flake to a temporary directory, enters the development shell of that `flake.lock`, builds a user's configuration (`harness/assets/config.go.txt`), and starts a Neovim of its own for each journey with an empty home (`harness/assets/init.lua`). Ready means that goda-cmp runs and every language server is attached. The checkout and the user's Neovim are not touched, and any number of runs can go side by side.

## Doctor

```sh
scripts/verify --doctor
```

Checks, and changes nothing in the checkout: go and nvim come from the Nix store, the module cache is intact, the pinned UI leaves the versions of go.mod alone, the plugin binary builds, and pum.vim has its pinned hash.

## Drive

```sh
scripts/verify --only accept            # candidates, preview, accept, incomplete or params
scripts/verify --against HEAD~1         # also with HEAD~1's go.mod, go.sum and flake.lock
scripts/verify --against main --deps go # only go.mod and go.sum, to tell which group broke it
scripts/verify --faults                 # break copies of the dependencies; every fault must be caught
```

- `--against` runs today's code and harness both times and prints the diff of `versions.json` and `evidence.json`. A difference does not fail by itself: read it, since it is a change of behavior that no step asserts. The status is the checkout's; it is 2 when the other side could not run.
- `--against` never starts a source build: when a Neovim is in neither the Nix store nor a binary cache it exits 2 and lists what is missing. Use `--deps go`, or `--build` with the user's consent, since it loads every core for minutes.
- `--faults` takes about 1.5 minutes. Run it after a change of the harness. `ESCAPED` means a journey is blind.
- A failing step waits 20 seconds. `VERIFY_STEP_TIMEOUT=5s` shortens that while you debug.

Journeys are in `harness/journeys.go` and the servers' answers in `harness/scenarios.go`. Each step sends keys with `nvim_input` and waits for the whole expected state: mode, buffer, cursor, popup rows as drawn on the attached UI's screen, selection and preview. What each journey proves is in [features/](features/README.md).

## Evidence

Each run prints its directory, `evidence/run-XXXXXX` unless `--out DIR` names an empty one:

- `evidence.json`: every step with its keys and state, and what each server was asked. Byte for byte the same for the same inputs. No times, pids, paths or client ids.
- `versions.json`: the Go modules, the revisions of flake.lock, `nvim --version` and the pins that were verified.
- `trace.log`: the last screen of each journey and its duration. Differs between runs.

Standards: keys go in as a user types them and no `cmp.*` message is sent by hand; a step asserts the buffer and the screen, not only a callback; expectations are written by hand from the documentation, never copied from a run; the only fake is the language server, which is a process behind Neovim's own LSP transport.

## Cleanup

Each run quits its Neovim, which stops the plugin binary and the servers, and removes its temporary directories. `evidence/` is ignored by git and stays until you delete it. Never kill nvim by name: the user's own may be running.

## Pins

`harness/assets/pins.json` fixes the UI: goda-cmp-ui-pum.vim by version and go.sum hash, pum.vim by revision and Nix hash. They are scaffolding, not what is verified.

When a goda-cmp.vim update breaks every popup step, or the run exits 2 naming the UI, suspect an outdated pin: take the new goda-cmp-ui-pum.vim and pum.vim (`nix flake prefetch github:Shougo/pum.vim/<rev>`), run `scripts/verify` and `scripts/verify --faults` again, and report the pin change along with the result.

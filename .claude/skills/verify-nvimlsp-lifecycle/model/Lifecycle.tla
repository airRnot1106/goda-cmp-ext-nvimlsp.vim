----------------------------- MODULE Lifecycle -----------------------------
(* The life of the requests that cross from goda-cmp through nvimlsp.go and
   nvimlsp.lua to the LSP clients of Neovim, and back to the popup.

   One action is one step that nothing can interleave with: one Lua function
   called by luaeval (Neovim runs it to the end), one callback, or one turn of
   a goroutine between two channel operations. *)
EXTENDS Naturals, FiniteSets, TLC

CONSTANTS
    Last,       \* requests 1..Last are made, in this order
    Client,     \* the LSP clients attached to the buffer
    MaxText     \* how often the text may change

\* What the dependencies must do. SKILL.md lists the check of each.
CONSTANTS
    TickMovesWithText,          \* Neovim: every edit changes b:changedtick
    UiDropsOldText,             \* goda-cmp: the list of an older tick is dropped
    EngineDropsOldRequest,      \* goda-cmp: a superseded request does not reach the UI
    EngineReasksIncomplete,     \* goda-cmp: an incomplete list is not reused
    EngineShowsNonEmptyList,    \* goda-cmp: only an empty list closes the popup
    EngineReplacesEmit,         \* goda-cmp: an emit replaces the one before
    EngineBoundsGather,         \* goda-cmp: the context of a gather ends
    NotifyIsRun,                \* goda.vim: Host.Notify runs in Neovim
    BlockedEditorServesCalls,   \* Neovim: rpcrequest() serves calls meanwhile
    WaitRunsCallbacks,          \* Neovim: vim.wait(0) runs scheduled callbacks
    CallbackAtMostOnce          \* Neovim: one callback per LSP request

\* What the dependencies may do either way. Both values must pass.
CONSTANT GatherOutsideNotification  \* goda-cmp: complete returns before its gather

\* The guards of the product. FALSE is the code with the guard taken out.
CONSTANTS
    PollChecksText,     \* M.poll: if is_stale(p)
    PollWaits,          \* M.poll: vim.wait(0)
    PollNeedsEveryAnswer, \* M.poll: done = next(p.requests) == nil
    StartSweeps,        \* M.start: the loop over pending
    AwaitCancels,       \* await: the deferred cancel
    AskSeesSyncAnswer   \* ask: if ok and not answered

VARIABLES
    text, tick, \* the buffer: what it says, and its b:changedtick
    blocked,    \* the request Neovim waits for in rpcrequest(), 0 none
    kind,       \* "gather" (cmp.complete) or "ask" (preview, resolve)
    go,         \* the goroutine: "new", "queued", "starting", "polling", "ended"
    live,       \* its context is not done
    super,      \* a newer gather took its place
    knew,       \* Go learned the id that M.start returned
    rtick, rtext, \* the tick and the text it was made for
    lua,        \* its entry of the table pending: "none", "pending", "gone"
    ask,        \* per client: "no", "asked", "scheduled", "called", "lost"
    results,    \* per client: answers in p.results
    mail,       \* the RPC reply on its way to Go
    fresh,      \* ghost: its text was current at the last poll Go heard of
    found,      \* per client: answers Go has
    end,        \* how it ended: "", "done", "stale", "gave up"
    list,       \* what the engine has to show: "none", "items", "empty", "placeholder"
    slot,       \* per client: answers in the engine's list
    cancels,    \* M.cancel notifications that did not run yet
    cached,     \* the engine keeps the placeholder as the source's result
    overdue,    \* ghost: pending entries a sweep passed over
    last        \* ghost: the last thing the popup did

vars == <<text, tick, blocked, kind, go, live, super, knew, rtick, rtext, lua, ask,
          results, mail, fresh, found, end, list, slot, cancels, cached, overdue, last>>

Req == 1..Last
NoMail == [what |-> "none", done |-> FALSE, stale |-> FALSE, fresh |-> TRUE, got |-> [c \in Client |-> 0]]
Nothing == [what |-> "none", old |-> FALSE, pollOld |-> FALSE, super |-> FALSE]
Zero == [c \in Client |-> 0]

Init ==
    /\ text = 0 /\ tick = 0 /\ blocked = 0
    /\ kind = [r \in Req |-> "gather"]
    /\ go = [r \in Req |-> "new"]
    /\ live = [r \in Req |-> TRUE]
    /\ super = [r \in Req |-> FALSE]
    /\ knew = [r \in Req |-> FALSE]
    /\ rtick = [r \in Req |-> 0] /\ rtext = [r \in Req |-> 0]
    /\ lua = [r \in Req |-> "none"]
    /\ ask = [r \in Req |-> [c \in Client |-> "no"]]
    /\ results = [r \in Req |-> Zero]
    /\ mail = [r \in Req |-> NoMail]
    /\ fresh = [r \in Req |-> TRUE]
    /\ found = [r \in Req |-> Zero]
    /\ end = [r \in Req |-> ""]
    /\ list = [r \in Req |-> "none"]
    /\ slot = [r \in Req |-> Zero]
    /\ cancels = {} /\ cached = FALSE /\ overdue = {} /\ last = Nothing

Begun(r) == go[r] # "new"
Over(r) == go[r] = "ended"
\* Neovim takes calls of the plugin: at its loop, or inside rpcrequest().
Serves == blocked = 0 \/ BlockedEditorServesCalls
\* goda#_ncall runs the notifications sent before. M.cancel forgets the entry.
Flushed(l) == IF NotifyIsRun
              THEN [r \in Req |-> IF r \in cancels THEN "gone" ELSE l[r]] ELSE l
LeftCancels == IF NotifyIsRun THEN {} ELSE cancels

----------------------------------------------------------------------------
\* The user.

Edit ==
    /\ blocked = 0 /\ text < MaxText
    /\ text' = text + 1
    /\ IF TickMovesWithText THEN tick' = tick + 1 ELSE tick' \in {tick, tick + 1}
    /\ UNCHANGED <<blocked, kind, go, live, super, knew, rtick, rtext, lua, ask, results,
                   mail, fresh, found, end, list, slot, cancels, cached, overdue, last>>

Next1(r) == ~Begun(r) /\ \A q \in Req: q < r => Begun(q)

\* goda#notify('cmp', 'complete', ...): engine.complete cancels the one before.
Complete(r) ==
    /\ blocked = 0 /\ Next1(r)
    /\ GatherOutsideNotification \/ \A q \in Req: q < r => Over(q)
    /\ rtick' = [rtick EXCEPT ![r] = tick] /\ rtext' = [rtext EXCEPT ![r] = text]
    /\ live' = [q \in Req |-> IF q < r /\ kind[q] = "gather" THEN FALSE ELSE live[q]]
    /\ super' = [q \in Req |-> IF q < r /\ kind[q] = "gather" THEN TRUE ELSE super[q]]
    /\ IF cached /\ ~EngineReasksIncomplete
       THEN /\ go' = [go EXCEPT ![r] = "ended"] /\ end' = [end EXCEPT ![r] = "done"]
            /\ list' = [list EXCEPT ![r] = "placeholder"]
       ELSE /\ go' = [go EXCEPT ![r] = "starting"] /\ UNCHANGED <<end, list>>
    /\ UNCHANGED <<text, tick, blocked, kind, knew, lua, ask, results, mail, fresh, found,
                   slot, cancels, cached, overdue, last>>

\* goda#request('cmp', 'preview' or 'resolve', ...): Neovim waits in rpcrequest().
\* internal/order lets it run after the notifications before it.
Request(r) ==
    /\ blocked = 0 /\ Next1(r)
    /\ kind' = [kind EXCEPT ![r] = "ask"]
    /\ blocked' = r
    /\ rtick' = [rtick EXCEPT ![r] = tick] /\ rtext' = [rtext EXCEPT ![r] = text]
    /\ go' = [go EXCEPT ![r] = "queued"]
    /\ UNCHANGED <<text, tick, live, super, knew, lua, ask, results, mail, fresh, found,
                   end, list, slot, cancels, cached, overdue, last>>

Dequeue(r) ==
    /\ go[r] = "queued"
    /\ GatherOutsideNotification \/ \A q \in Req: q < r => Over(q)
    /\ go' = [go EXCEPT ![r] = "starting"]
    /\ UNCHANGED <<text, tick, blocked, kind, live, super, knew, rtick, rtext, lua, ask,
                   results, mail, fresh, found, end, list, slot, cancels, cached, overdue, last>>

----------------------------------------------------------------------------
\* Neovim.

\* M.start, M.resolve. It runs even when Go gave up: rpc.call has sent it.
RunStart(r) ==
    /\ go[r] \in {"starting", "ended"} /\ lua[r] = "none" /\ Serves
    /\ ~(Over(r) /\ end[r] # "gave up")
    /\ LET flushed == Flushed(lua)
           old(q) == flushed[q] = "pending" /\ rtick[q] # tick
           sweeps == kind[r] = "gather" /\ StartSweeps
           swept == [q \in Req |-> IF sweeps /\ old(q) THEN "gone" ELSE flushed[q]]
           asks == kind[r] = "ask" \/ rtick[r] = tick
       IN /\ lua' = [swept EXCEPT ![r] = "pending"]
          /\ overdue' = overdue \cup {q \in Req: kind[r] = "gather" /\ old(q) /\ swept[q] = "pending"}
          /\ \E now \in SUBSET Client:     \* the clients that answer inside client:request()
               /\ ~asks => now = {}
               /\ ask' = [ask EXCEPT ![r] = [c \in Client |->
                    IF ~asks THEN "no"
                    ELSE IF c \notin now THEN "asked"
                    ELSE IF AskSeesSyncAnswer THEN "called" ELSE "lost"]]
               /\ results' = [results EXCEPT ![r] = [c \in Client |-> IF c \in now THEN 1 ELSE 0]]
    /\ rtick' = IF kind[r] = "ask" THEN [rtick EXCEPT ![r] = tick] ELSE rtick
    /\ cancels' = LeftCancels
    /\ mail' = IF Over(r) THEN mail ELSE [mail EXCEPT ![r] = [NoMail EXCEPT !.what = "id"]]
    /\ UNCHANGED <<text, tick, blocked, kind, go, live, super, knew, rtext, fresh, found, end,
                   list, slot, cached, last>>

\* The answer of a server arrives. rpc.lua schedules the callback.
ServerAnswers(r, c) ==
    /\ ask[r][c] = "asked"
    /\ ask' = [ask EXCEPT ![r][c] = "scheduled"]
    /\ UNCHANGED <<text, tick, blocked, kind, go, live, super, knew, rtick, rtext, lua, results,
                   mail, fresh, found, end, list, slot, cancels, cached, overdue, last>>

\* The callback of ask(), from Neovim's loop.
RunCallback(r, c) ==
    /\ blocked = 0
    /\ \/ ask[r][c] = "scheduled"
       \/ ~CallbackAtMostOnce /\ ask[r][c] = "called" /\ results[r][c] + found[r][c] < 2
    /\ ask' = [ask EXCEPT ![r][c] = "called"]
    /\ results' = [results EXCEPT ![r][c] = IF lua[r] = "pending" THEN @ + 1 ELSE @]
    /\ UNCHANGED <<text, tick, blocked, kind, go, live, super, knew, rtick, rtext, lua, mail,
                   fresh, found, end, list, slot, cancels, cached, overdue, last>>

\* M.cancel, from the timer of goda#_notify.
RunCancels ==
    /\ blocked = 0 /\ NotifyIsRun /\ cancels # {}
    /\ lua' = Flushed(lua) /\ cancels' = {}
    /\ UNCHANGED <<text, tick, blocked, kind, go, live, super, knew, rtick, rtext, ask, results,
                   mail, fresh, found, end, list, slot, cached, overdue, last>>

\* M.poll. A poll that finds nothing and changes nothing is no step.
RunPoll(r) ==
    /\ go[r] = "polling" /\ mail[r].what = "none" /\ Serves
    /\ LET flushed == Flushed(lua)
           waits == PollWaits /\ WaitRunsCallbacks
           ran(q, c) == waits /\ ask[q][c] = "scheduled"
           ask2 == [q \in Req |-> [c \in Client |-> IF ran(q, c) THEN "called" ELSE ask[q][c]]]
           res2 == [q \in Req |-> [c \in Client |->
                      IF ran(q, c) /\ flushed[q] = "pending" THEN results[q][c] + 1 ELSE results[q][c]]]
           stale == flushed[r] # "pending" \/ (PollChecksText /\ rtick[r] # tick)
           done == IF PollNeedsEveryAnswer THEN \A c \in Client: ask2[r][c] \in {"no", "called"}
                                           ELSE \E c \in Client: ask2[r][c] = "called"
           nothing == ~stale /\ ~done /\ res2[r] = Zero
       IN /\ ask' = ask2 /\ cancels' = LeftCancels
          /\ nothing => ask2 # ask \/ LeftCancels # cancels
          /\ lua' = IF stale \/ done THEN [flushed EXCEPT ![r] = "gone"] ELSE flushed
          /\ results' = IF nothing THEN res2 ELSE [res2 EXCEPT ![r] = Zero]
          /\ mail' = IF nothing THEN mail ELSE [mail EXCEPT ![r] =
                [what |-> "poll", done |-> done \/ stale, stale |-> stale, fresh |-> rtext[r] = text,
                 got |-> IF stale THEN Zero ELSE res2[r]]]
    /\ UNCHANGED <<text, tick, blocked, kind, go, live, super, knew, rtick, rtext, fresh, found, end,
                   list, slot, cached, overdue, last>>

----------------------------------------------------------------------------
\* Go.

Free(r) == IF blocked = r THEN 0 ELSE blocked

GetsId(r) ==
    /\ go[r] = "starting" /\ mail[r].what = "id"
    /\ go' = [go EXCEPT ![r] = "polling"] /\ knew' = [knew EXCEPT ![r] = TRUE]
    /\ mail' = [mail EXCEPT ![r] = NoMail]
    /\ UNCHANGED <<text, tick, blocked, kind, live, super, rtick, rtext, lua, ask, results, fresh,
                   found, end, list, slot, cancels, cached, overdue, last>>

\* await hands the answer to the function of GatherStream (or of resolve).
GetsAnswer(r) ==
    /\ go[r] = "polling" /\ mail[r].what = "poll" /\ live[r]
    /\ LET m == mail[r]
           have == [c \in Client |-> found[r][c] + m.got[c]]
       IN /\ found' = [found EXCEPT ![r] = have]
          /\ fresh' = [fresh EXCEPT ![r] = m.fresh]
          /\ mail' = [mail EXCEPT ![r] = NoMail]
          /\ go' = IF m.done THEN [go EXCEPT ![r] = "ended"] ELSE go
          /\ end' = IF ~m.done THEN end ELSE [end EXCEPT ![r] = IF m.stale THEN "stale" ELSE "done"]
          /\ blocked' = IF m.done THEN Free(r) ELSE blocked
          /\ IF kind[r] = "ask" THEN UNCHANGED <<list, slot, cached>>
             ELSE /\ list' \in IF m.stale THEN {[list EXCEPT ![r] = "placeholder"]}
                               ELSE IF m.done THEN {[list EXCEPT ![r] = "items"], [list EXCEPT ![r] = "empty"]}
                               ELSE {[list EXCEPT ![r] = "items"]}
                  /\ slot' = [slot EXCEPT ![r] = IF EngineReplacesEmit THEN have
                                                 ELSE [c \in Client |-> slot[r][c] + have[c]]]
                  /\ cached' = IF m.done THEN m.stale ELSE cached
    /\ UNCHANGED <<text, tick, kind, live, super, knew, rtick, rtext, lua, ask, results,
                   cancels, overdue, last>>

\* resolveTimeout for an ask, sourceTimeout for a gather.
TimesOut(r) ==
    /\ go[r] \in {"starting", "polling"} /\ live[r]
    /\ kind[r] = "ask" \/ EngineBoundsGather
    /\ live' = [live EXCEPT ![r] = FALSE]
    /\ UNCHANGED <<text, tick, blocked, kind, go, super, knew, rtick, rtext, lua, ask, results,
                   mail, fresh, found, end, list, slot, cancels, cached, overdue, last>>

\* The context is done: rpc.call drops the reply, await returns and cancels. The
\* engine keeps what was emitted, and closes the popup when nothing was.
GivesUp(r) ==
    /\ go[r] \in {"starting", "polling"} /\ ~live[r]
    /\ go' = [go EXCEPT ![r] = "ended"] /\ end' = [end EXCEPT ![r] = "gave up"]
    /\ cancels' = IF go[r] = "polling" /\ AwaitCancels THEN cancels \cup {r} ELSE cancels
    /\ mail' = [mail EXCEPT ![r] = NoMail]
    /\ blocked' = Free(r)
    /\ list' = IF kind[r] = "gather" /\ ~super[r] /\ slot[r] = Zero
               THEN [list EXCEPT ![r] = "empty"] ELSE list
    /\ UNCHANGED <<text, tick, kind, live, super, knew, rtick, rtext, lua, ask, results, fresh,
                   found, slot, cached, overdue, last>>

\* The engine shows the list, or closes the popup for an empty one.
Show(r) ==
    /\ list[r] # "none" /\ Serves
    /\ list' = [list EXCEPT ![r] = "none"]
    /\ LET closes == list[r] = "empty" \/ (list[r] = "placeholder" /\ ~EngineShowsNonEmptyList)
           drops == \/ ~closes /\ UiDropsOldText /\ rtick[r] # tick
                    \/ EngineDropsOldRequest /\ super[r]
       IN last' = IF drops THEN last
                  ELSE [what |-> IF closes THEN "close" ELSE list[r], old |-> rtext[r] # text,
                        pollOld |-> ~fresh[r], super |-> super[r]]
    /\ UNCHANGED <<text, tick, blocked, kind, go, live, super, knew, rtick, rtext, lua, ask,
                   results, mail, fresh, found, end, slot, cancels, cached, overdue>>

----------------------------------------------------------------------------

\* Steps the code takes by itself. The timeout is apart: it ends a request
\* without its answer.
Steps(r) ==
    \/ Dequeue(r) \/ RunStart(r) \/ RunPoll(r) \/ GetsId(r) \/ GetsAnswer(r) \/ GivesUp(r)

Progress == \/ RunCancels
            \/ \E r \in Req: Steps(r) \/ TimesOut(r) \/ Show(r) \/ \E c \in Client: RunCallback(r, c)

Next ==
    \/ Edit
    \/ RunCancels
    \/ \E r \in Req: Complete(r)
    \/ \E r \in Req: Request(r)
    \/ \E r \in Req: Dequeue(r)
    \/ \E r \in Req: RunStart(r)
    \/ \E r \in Req: RunPoll(r)
    \/ \E r \in Req: GetsId(r)
    \/ \E r \in Req: GetsAnswer(r)
    \/ \E r \in Req: TimesOut(r)
    \/ \E r \in Req: GivesUp(r)
    \/ \E r \in Req: Show(r)
    \/ \E r \in Req, c \in Client: ServerAnswers(r, c)
    \/ \E r \in Req, c \in Client: RunCallback(r, c)

\* The clients are alike.
Alike == Permutations(Client)

Spec == Init /\ [][Next]_vars

----------------------------------------------------------------------------
\* The promises.

\* The popup never shows the answer to text that is no longer there.
NoOldTextShown == ~(last.what \in {"items", "placeholder"} /\ last.old)

\* The stand-in word of a stale answer is never shown.
NoPlaceholderShown == last.what # "placeholder"

\* A request that a newer one replaced does not touch the popup.
NoSupersededShown == ~(last.what # "none" /\ last.super)

\* An answer that was already old when M.poll handed it over leaves the popup open.
OldAnswerKeepsPopup == ~(last.what = "close" /\ last.pollOld)

\* No client's answer is listed twice.
NoAnswerTwice == \A r \in Req, c \in Client: slot[r][c] <= 1

\* When a gather is done, every client's answer is in the list.
NoAnswerLost == \A r \in Req: kind[r] = "gather" /\ end[r] = "done" /\ knew[r]
                    => \A c \in Client: ask[r][c] # "no" => slot[r][c] >= 1

Quiet == ~ENABLED Progress

\* The code never waits for a server for ever.
EveryRequestEnds == Quiet => \A r \in Req: Begun(r) => Over(r)

\* While Neovim waits in rpcrequest(), an answer that arrived is delivered
\* without waiting for a timeout.
BlockedEditorGetsAnswer ==
    LET waited == {q \in Req: q <= blocked /\ Begun(q) /\ ~Over(q)}
    IN blocked # 0 /\ (\A q \in waited, c \in Client: ask[q][c] # "asked")
        => \E q \in waited: ENABLED Steps(q)

\* A request whose id Go knew leaves nothing in pending.
KnownRequestIsForgotten == Quiet => \A r \in Req: ~(knew[r] /\ lua[r] = "pending")

\* A request whose id Go never knew goes at the next start after an edit.
UnknownRequestIsSwept == \A r \in overdue: lua[r] # "pending"

\* FINDING F1. Nothing stays in pending once everything came to rest.
NothingStaysPending == Quiet => \A r \in Req: lua[r] # "pending"

\* FINDING F2. The answer to older text never closes the popup.
OldTextKeepsPopup == ~(last.what = "close" /\ last.old)

----------------------------------------------------------------------------
\* Scenes the model must reach. The runner checks that TLC refutes each.

SceneBothClientsShown == ~(\E r \in Req: end[r] = "done" /\ slot[r] = [c \in Client |-> 1]
                             /\ last.what = "items" /\ ~last.old)
SceneStale == ~(\E r \in Req: end[r] = "stale")
SceneBlockedAnswered == ~(\E r \in Req: kind[r] = "ask" /\ end[r] = "done" /\ \E c \in Client: found[r][c] = 1)
SceneUnknownSwept == ~(\E r \in Req: end[r] = "gave up" /\ ~knew[r] /\ lua[r] = "gone")
SceneCancelled == ~(\E r \in Req: end[r] = "gave up" /\ knew[r] /\ lua[r] = "gone")
=============================================================================

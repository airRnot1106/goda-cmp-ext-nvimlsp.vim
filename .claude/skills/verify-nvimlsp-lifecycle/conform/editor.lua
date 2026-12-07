-- The assumptions about Neovim and the steps of nvimlsp.lua in the model, on
-- the real nvimlsp.lua and Neovim's LSP client. Run by scripts/check.
package.path = os.getenv "CONFORM" .. "/?.lua;" .. os.getenv "SOURCE" .. "/?.lua;" .. package.path
local L = require "lib"
local lsp = require "nvimlsp"
local eq, wait, check, server = L.eq, L.wait, L.check, L.server

local completion = "textDocument/completion"

local function start()
    return lsp.start {
        bufnr = vim.api.nvim_get_current_buf(),
        tick = vim.api.nvim_buf_get_changedtick(0),
        lnum = 1,
        input = "fo",
        incomplete = false,
    }
end

local function edit()
    vim.api.nvim_buf_set_text(0, 0, 0, 0, 0, { "x" })
end

local function poll(id)
    local text = lsp.poll(id)
    return text ~= "" and vim.json.decode(text) or nil
end

---Polls until poll says something.
local function answer(id)
    local a
    wait("an answer of poll", function()
        a = poll(id)
        return a ~= nil
    end)
    return a
end

local function labels(a)
    return vim.iter(a.results or {})
        :map(function(r)
            return r.result[1].label
        end)
        :totable()
end

---Waits until the client has handled everything the server sent so far: a
---stream keeps its order.
local function fence(s)
    local seen = false
    s.on["test/fence"] = function(srv, m)
        srv.answer(m, {})
    end
    s.client:request("test/fence", {}, function()
        seen = true
    end)
    wait("the fence", function()
        return seen
    end)
end

check("TickMovesWithText", function()
    local buf = L.buffer()
    server()
    local seen = { [vim.api.nvim_buf_get_changedtick(buf)] = true }
    for name, change in pairs {
        ["typing"] = function()
            vim.cmd "normal! Aa"
        end,
        ["set_text"] = edit,
        ["the same text again"] = function()
            vim.api.nvim_buf_set_lines(buf, 0, -1, false, vim.api.nvim_buf_get_lines(buf, 0, -1, false))
        end,
        ["undo and redo"] = function()
            vim.cmd "let &undolevels = &undolevels | normal! Ab"
            vim.cmd "silent undo"
            local tick = vim.api.nvim_buf_get_changedtick(buf)
            eq(seen[tick], nil, "the tick after undo was there before")
            vim.cmd "silent redo"
        end,
    } do
        local id = start()
        change()
        local tick = vim.api.nvim_buf_get_changedtick(buf)
        eq(seen[tick], nil, name .. ": the tick was there before")
        seen[tick] = true
        eq(poll(id), { done = true, stale = true }, name .. ": the poll after it")
    end
end)

check("WaitRunsCallbacks", function()
    local ran = false
    vim.schedule(function()
        ran = true
    end)
    vim.wait(0)
    eq(ran, true, "vim.wait(0) ran the scheduled callback")
end)

check("CallbackAtMostOnce", function()
    L.buffer()
    local s = server {
        [completion] = function(srv, m)
            srv.answer(m, { { label = "foo" } })
            srv.answer(m, { { label = "foo" } })
        end,
    }
    local slow = server()
    local id = start()
    fence(s)
    local a = answer(id)
    eq(labels(a), { "foo" }, "a server that answers twice")
    eq(a.done, false, "done while the other server works")
    wait("the slow server is asked", function()
        return #slow.requests == 1
    end)
    slow.answer(slow.requests[1], { { label = "foz" } })
    eq(labels(answer(id)), { "foz" }, "the second answer")
end)

check("StepEachClientOnce", function()
    L.buffer()
    local one, two = server(), server()
    local id = start()
    wait("both servers are asked", function()
        return #one.requests == 1 and #two.requests == 1
    end)
    two.answer(two.requests[1], { { label = "two" } })
    local a = answer(id)
    eq({ labels(a), a.done }, { { "two" }, false }, "after the second client")
    eq(poll(id), nil, "nothing new")
    one.answer(one.requests[1], { { label = "one" } })
    a = answer(id)
    eq({ labels(a), a.done }, { { "one" }, true }, "after the first client")
    eq(L.pending(lsp)[id], nil, "a done request in pending")
end)

-- AskSeesSyncAnswer: an in-process server answers inside client:request().
check("StepSyncAnswer", function()
    L.buffer()
    local id = vim.lsp.start({
        name = "sync",
        cmd = function()
            local n = 0
            return {
                request = function(method, _, callback, on_reply)
                    n = n + 1
                    callback(nil, method == "initialize" and { capabilities = { completionProvider = {} } }
                        or { { label = "foo" } }, n)
                    if on_reply then
                        on_reply(n)
                    end
                    return true, n
                end,
                notify = function()
                    return true
                end,
                is_closing = function()
                    return false
                end,
                terminate = function() end,
            }
        end,
    }, { attach = true, reuse_client = function() return false end })
    if not id or not vim.wait(10000, function()
        return vim.lsp.get_client_by_id(id).initialized
    end, 1) then
        L.cannot "the in-process client did not start"
    end
    local a = answer(start())
    eq({ labels(a), a.done }, { { "foo" }, true }, "a synchronous answer")
end)

-- PollChecksText: the answer is there, and the text it is for is not.
check("StepPollChecksText", function()
    L.buffer()
    local s = server {
        [completion] = function(srv, m)
            srv.answer(m, { { label = "old" } })
        end,
    }
    local id = start()
    fence(s)
    edit()
    eq(poll(id), { done = true, stale = true }, "the poll of older text")
    eq(L.pending(lsp)[id], nil, "a stale request in pending")
end)

check("StepCancel", function()
    L.buffer()
    local s = server()
    local id = start()
    wait("the server is asked", function()
        return #s.requests == 1
    end)
    lsp.cancel(id)
    eq(L.pending(lsp)[id], nil, "a cancelled request in pending")
    wait("the server hears $/cancelRequest", function()
        return s.cancels[1] == s.requests[1].id
    end)
    s.answer(s.requests[1], { { label = "late" } })
    fence(s)
    eq(poll(id), { done = true, stale = true }, "the poll after a cancel and a late answer")
end)

-- StartSweeps: Go never polls the first request.
check("StepStartSweeps", function()
    L.buffer()
    server()
    local lost = start()
    edit()
    start()
    eq(L.pending(lsp)[lost], nil, "a request Go does not know, after an edit and a start")
end)

-- The Lua half of F1: Go never polls the first request, and its text stays.
do
    L.buffer()
    local s = server()
    local lost = start()
    start()
    L.buffer()
    server()
    start()
    edit()
    start()
    fence(s)
    local present = L.pending(lsp)[lost] ~= nil and #s.cancels == 0
    print("\nFINDING F1 lua: " .. (present and "present" or "absent"))
    for _, client in ipairs(vim.lsp.get_clients()) do
        client:stop(true)
    end
end

print "\nEND"

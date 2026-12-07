-- The assumptions that need the whole chain: Neovim, goda.vim's channel, the
-- plugin binary with the engine and the source, and LSP servers.
-- Run by scripts/check.
package.path = os.getenv "CONFORM" .. "/?.lua;" .. package.path
local L = require "lib"
local eq, wait, check, server = L.eq, L.wait, L.check, L.server

local runtime = vim.fn.tempname()
vim.fn.mkdir(runtime .. "/autoload/goda_cmp_testui", "p")
vim.fn.writefile({
    "function! goda_cmp_testui#test#show(r) abort",
    "  call add(g:shown, a:r)",
    "endfunction",
    "function! goda_cmp_testui#test#hide() abort",
    "endfunction",
}, runtime .. "/autoload/goda_cmp_testui/test.vim")
for _, dir in ipairs { runtime, os.getenv "GODA_RTP", os.getenv "GODA_CMP_RTP" } do
    vim.opt.runtimepath:prepend(dir)
end
vim.g.shown = {}
vim.g["goda_cmp#binary"] = os.getenv "NVIMLSP_BIN"
vim.o.virtualedit = "onemore"

local silent = false
local function on()
    return {
        ["textDocument/completion"] = function(srv, m)
            if not silent then
                srv.answer(m, { { label = "foobar" } })
            end
        end,
        ["completionItem/resolve"] = function(srv, m)
            local item = vim.deepcopy(m.params)
            item.documentation = "from resolve"
            local zero = { line = 0, character = 0 }
            item.additionalTextEdits = { { newText = "import\n", range = { start = zero, ["end"] = zero } } }
            srv.answer(m, item)
        end,
    }
end

local function buffer()
    L.buffer()
    return server(on())
end

local seq = 0
local function complete()
    seq = seq + 1
    vim.g.shown = {}
    vim.fn["goda#notify"]("cmp", "complete", {
        seq = seq,
        tick = vim.api.nvim_buf_get_changedtick(0),
        bufnr = vim.api.nvim_get_current_buf(),
        lnum = 1,
        col = 3,
        input = "fo",
        nextinput = "",
        filetype = "lua",
        mode = "i",
        cmdtype = "",
        manual = true,
        event = "Manual",
        patches = vim.empty_dict(),
    })
end

local function shown()
    wait("a list in the popup", function()
        return #vim.g.shown > 0
    end)
    return vim.g.shown[#vim.g.shown].items[1].user_data
end

local started, err = pcall(vim.fn["goda#start"], os.getenv "NVIMLSP_BIN")
if not started then
    print("\nCANNOT start: " .. tostring(err))
end

-- goda#request() keeps Neovim in rpcrequest(). The documentation is there only
-- if Neovim served the polls (BlockedEditorServesCalls) and the poll ran the
-- callback of rpc.lua (WaitRunsCallbacks, PollWaits).
check("BlockedEditorServesCalls", function()
    buffer()
    complete()
    local preview = vim.fn["goda#request"]("cmp", "preview", shown())
    eq(preview.contents, { "from resolve" }, "the preview of a resolved item")
end)

-- The same while the request waits for a notification that resolves.
check("BlockedByNotification", function()
    buffer()
    complete()
    local ref = shown()
    vim.api.nvim_buf_set_lines(0, 0, -1, false, { "foobar" })
    vim.api.nvim_win_set_cursor(0, { 1, 6 })
    vim.fn["goda#notify"]("cmp", "done", ref)
    vim.fn["goda#request"]("cmp", "sources")
    wait("the edit that only the resolved item has", function()
        return vim.api.nvim_buf_get_lines(0, 0, 1, false)[1] == "import"
    end)
end)

-- The context ends while the server works: the cancel of await must run in
-- Neovim (NotifyIsRun, AwaitCancels).
check("NotifyIsRun", function()
    local s = buffer()
    silent = true
    complete()
    wait("the server is asked", function()
        return #s.requests == 1
    end)
    vim.fn["goda#notify"]("cmp", "hide", "lua", vim.empty_dict())
    wait("the server hears $/cancelRequest", function()
        return s.cancels[1] == s.requests[1].id
    end)
    eq(L.pending(require "goda_cmp.source.nvimlsp"), {}, "pending")
    silent = false
end)

-- The context ends while the call of M.start waits for a busy Neovim
-- (BeginCancels). Neovim cannot see when the gather calls, so a gather that
-- ended before its call is tried again with a busier Neovim.
check("ChainBeginCancels", function()
    local s = buffer()
    silent = true
    for _, busy in ipairs { 200, 800, 3200 } do
        complete()
        vim.uv.sleep(busy)
        vim.fn["goda#notify"]("cmp", "hide", "lua", vim.empty_dict())
        vim.uv.sleep(busy)
        local asked = vim.wait(2000, function()
            return #s.requests > 0
        end, 5)
        if asked then
            break
        end
    end
    wait("the server is asked, and hears $/cancelRequest", function()
        return #s.requests == 1 and s.cancels[1] == s.requests[1].id
    end)
    eq(L.pending(require "goda_cmp.source.nvimlsp"), {}, "pending")
    silent = false
end)

-- goda_cmp#_fresh(), which a UI asks before it shows a list: for the list the
-- engine sent, then after a newer request, then after an edit.
check("UiDropsOldText", function()
    silent = false
    buffer()
    vim.fn["goda#stop"]()
    vim.fn["goda_cmp#enable"]()
    vim.g.shown = {}
    local got, failed
    _G.in_insert = function()
        local ok, e = pcall(function()
            vim.fn["goda_cmp#complete"]()
            shown()
            local r = vim.g.shown[#vim.g.shown]
            got = { vim.fn["goda_cmp#_fresh"](r) }
            vim.api.nvim_buf_set_text(0, 0, 0, 0, 0, { "x" })
            got[2] = vim.fn["goda_cmp#_fresh"](r)
            r.tick = vim.api.nvim_buf_get_changedtick(0)
            got[3] = vim.fn["goda_cmp#_fresh"](r)
            vim.fn["goda_cmp#complete"]()
            got[4] = vim.fn["goda_cmp#_fresh"](r)
        end)
        failed = not ok and e or nil
    end
    local keys = vim.api.nvim_replace_termcodes("A<Cmd>lua in_insert()<CR><Esc>", true, false, true)
    vim.api.nvim_feedkeys(keys, "nx", false)
    if failed then
        error(failed)
    elseif not got then
        L.cannot "insert mode did not run the check"
    end
    eq(got, { 1, 0, 1, 0 }, "fresh: the current list, older text, the current text, an older request")
end)

print "\nEND"

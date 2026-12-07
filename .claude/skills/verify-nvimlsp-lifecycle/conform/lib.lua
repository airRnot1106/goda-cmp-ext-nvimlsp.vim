-- Shared by editor.lua and blocked.lua: checks that report themselves, and
-- language servers that speak LSP over TCP, so that Neovim's own rpc.lua is in
-- the path. A server runs in libuv callbacks: it answers while Neovim waits in
-- rpcrequest(), as another process would.
local L = {}

-- A listener that is collected closes its socket.
local listeners = {}

local patience = 10000

function L.check(name, fn)
    local ok, err = xpcall(fn, function(e)
        return type(e) == "table" and e or debug.traceback(e)
    end)
    if ok then
        print("\nPASS " .. name)
    elseif type(err) == "table" then
        print("\nCANNOT " .. name .. ": " .. err.cannot)
    else
        print("\nFAIL " .. name .. ": " .. err:gsub("\n", "\n    "))
    end
    for _, client in ipairs(vim.lsp.get_clients()) do
        client:stop(true)
    end
end

---The check cannot be made. It is not the same as a failed check.
function L.cannot(what)
    error({ cannot = what }, 0)
end

function L.eq(got, want, what)
    if not vim.deep_equal(got, want) then
        error(("%s: got %s, want %s"):format(what, vim.inspect(got), vim.inspect(want)), 2)
    end
end

function L.wait(what, predicate)
    if not vim.wait(patience, predicate, 1) then
        error("never happened: " .. what, 2)
    end
end

---@class Server
---@field requests table[] received, oldest first
---@field cancels integer[] ids of $/cancelRequest
---@field on table<string, fun(server: Server, request: table)> called in a libuv callback

---Starts a server and attaches it to the current buffer.
---@return Server
function L.server(on)
    local s = { requests = {}, cancels = {}, on = on or {} }
    local listener = assert(vim.uv.new_tcp())
    listeners[#listeners + 1] = listener
    assert(listener:bind("127.0.0.1", 0))
    local peer

    local function send(message)
        message.jsonrpc = "2.0"
        local body = vim.json.encode(message)
        peer:write(("Content-Length: %d\r\n\r\n%s"):format(#body, body))
    end
    function s.answer(request, result)
        send { id = request.id, result = result }
    end
    local function receive(m)
        if m.method == "initialize" then
            s.answer(m, {
                capabilities = {
                    positionEncoding = "utf-16",
                    completionProvider = { resolveProvider = true },
                    textDocumentSync = 1,
                },
            })
        elseif m.method == "$/cancelRequest" then
            s.cancels[#s.cancels + 1] = m.params.id
        elseif m.id and m.method == "shutdown" then
            send { id = m.id, result = vim.NIL }
        elseif m.id and m.method then
            s.requests[#s.requests + 1] = m
            if s.on[m.method] then
                s.on[m.method](s, m)
            end
        end
    end

    assert(listener:listen(1, function()
        peer = assert(vim.uv.new_tcp())
        listener:accept(peer)
        local buffer = ""
        peer:read_start(function(_, chunk)
            if not chunk then
                return
            end
            buffer = buffer .. chunk
            while true do
                local head, length = buffer:match "^(.-Content%-Length: (%d+).-\r\n\r\n)"
                if not head or #buffer < #head + length then
                    return
                end
                local body = buffer:sub(#head + 1, #head + length)
                buffer = buffer:sub(#head + length + 1)
                receive(vim.json.decode(body))
            end
        end)
    end))
    local id = vim.lsp.start(
        { name = "tcp " .. listener:getsockname().port, cmd = vim.lsp.rpc.connect("127.0.0.1", listener:getsockname().port) },
        {
            attach = true,
            reuse_client = function()
                return false
            end,
        }
    )
    if not id then
        L.cannot "vim.lsp.start gave no client"
    end
    local client = vim.lsp.get_client_by_id(id)
    if not vim.wait(patience, function()
        return client.initialized and vim.lsp.buf_is_attached(0, id)
    end, 1) then
        L.cannot "the LSP client did not start"
    end
    s.client = client
    return s
end

---A new buffer, with the one before kept as it is.
function L.buffer()
    vim.api.nvim_set_current_buf(vim.api.nvim_create_buf(true, false))
    vim.api.nvim_buf_set_lines(0, 0, -1, false, { "fo" })
    vim.api.nvim_win_set_cursor(0, { 1, 2 })
    return vim.api.nvim_get_current_buf()
end

---The table pending of nvimlsp.lua.
function L.pending(module)
    for index = 1, 20 do
        local name, value = debug.getupvalue(module.start, index)
        if name == "pending" then
            return value
        end
    end
    L.cannot "M.start of nvimlsp.lua no longer uses a table named pending"
end

return L

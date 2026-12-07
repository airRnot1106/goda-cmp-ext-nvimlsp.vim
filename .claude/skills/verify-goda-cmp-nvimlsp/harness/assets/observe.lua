-- What the user sees, without changing it. The screen text comes from the UI the harness attached.
local function float(id)
    id = tonumber(id) or -1
    if id <= 0 or not vim.api.nvim_win_is_valid(id) then
        return nil
    end
    local pos = vim.api.nvim_win_get_position(id)
    return {
        row = pos[1],
        col = pos[2],
        width = vim.api.nvim_win_get_width(id),
        height = vim.api.nvim_win_get_height(id),
        lines = vim.api.nvim_buf_get_lines(vim.api.nvim_win_get_buf(id), 0, -1, false),
    }
end
local pum = vim.fn.eval "[pum#_get().id, pum#_get().preview_id, pum#complete_info(['selected']).selected]"
local cursor = vim.api.nvim_win_get_cursor(0)
local clients = {}
for _, c in ipairs(vim.lsp.get_clients { bufnr = 0 }) do
    if c.initialized then
        clients[#clients + 1] = c.name
    end
end
table.sort(clients)
local text = ""
if vim.api.nvim_get_mode().mode:sub(1, 1) == "s" then
    text = table.concat(vim.fn.getregion(vim.fn.getpos "v", vim.fn.getpos ".", { type = "v" }), "\n")
end
return {
    mode = vim.api.nvim_get_mode().mode:sub(1, 1),
    lines = vim.api.nvim_buf_get_lines(0, 0, -1, false),
    cursor = { cursor[1], cursor[2] },
    popup = float(pum[1]),
    preview = float(pum[2]),
    selected = pum[3],
    text = text,
    final = vim.g.verify_final,
    accepted = vim.g.verify_accepted,
    running = vim.fn["goda#is_running"] "cmp",
    clients = clients,
}

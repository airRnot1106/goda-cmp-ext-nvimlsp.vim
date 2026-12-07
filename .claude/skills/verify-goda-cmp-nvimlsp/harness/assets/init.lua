-- The user's init.lua of a verification run. Everything it needs comes in $VERIFY_*.
local env = vim.env
for dir in vim.gsplit(env.VERIFY_RTP, ",", { plain = true }) do
    vim.opt.runtimepath:prepend(dir)
end
vim.g["goda_cmp#binary"] = env.VERIFY_BIN
-- Nothing may build behind the harness's back.
vim.g["goda#auto_build"] = 0

vim.filetype.add { extension = { vfy = "vfylang" } }
for name in vim.gsplit(env.VERIFY_SERVERS, ",", { plain = true }) do
    vim.lsp.config(name, {
        cmd = { env.VERIFY_HARNESS, "lsp", env.VERIFY_JOURNEY, name, env.VERIFY_DIR },
        filetypes = { "vfylang" },
    })
    vim.lsp.enable(name)
end

vim.cmd [[
inoremap <C-n> <Cmd>call pum#map#insert_relative(+1)<CR>
inoremap <C-p> <Cmd>call pum#map#insert_relative(-1)<CR>
inoremap <Down> <Cmd>call pum#map#select_relative(+1)<CR>
inoremap <C-y> <Cmd>call pum#map#confirm()<CR>
inoremap <C-e> <Cmd>call pum#map#cancel()<CR>
autocmd VimEnter * call goda_cmp#enable()
let g:verify_accepted = 0
autocmd User PumCompleteDone let g:verify_accepted += 1
]]
if env.VERIFY_PREVIEW == "1" then
    vim.fn["pum#set_option"] {
        preview = true,
        preview_delay = 1,
        preview_width = 40,
        preview_height = 10,
        previewer = "goda_cmp#get_previewer",
    }
end

-- Neovim 0.11+ (current stable 0.12). Put in init.lua or lua/codemap.lua.
vim.lsp.config('codemap', {
  cmd = { '/abs/path/to/codemap-lsp' },
  filetypes = { 'go' },
  root_markers = { 'go.mod', '.git' },
})
vim.lsp.enable('codemap')

-- Neovim 0.10 and earlier (no vim.lsp.config):
-- vim.api.nvim_create_autocmd('FileType', {
--   pattern = 'go',
--   callback = function(args)
--     vim.lsp.start({
--       name = 'codemap',
--       cmd = { '/abs/path/to/codemap-lsp' },
--       root_dir = vim.fs.root(args.buf, { '.git', 'go.mod' }),
--     })
--   end,
-- })

" Vim (original) has no built-in LSP client. Requires a third-party plugin.
" Example: prabirshrestha/vim-lsp (Vim 8.0+).
au User lsp_setup call lsp#register_server({
      \ 'name': 'codemap',
      \ 'cmd': {server_info->['/abs/path/to/codemap-lsp']},
      \ 'allowlist': ['go'],
      \ })

" Alternative: yegappan/lsp (Vim 9.0.1629+) supports utf-8 negotiation:
" call LspAddServer([#{name: 'codemap', filetype: ['go'],
"       \ path: '/abs/path/to/codemap-lsp', args: []}])

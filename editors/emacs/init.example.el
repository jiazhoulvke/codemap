;; Emacs 29+ with built-in eglot.
(add-to-list 'eglot-server-programs
             '(go-mode . ("/abs/path/to/codemap-lsp")))

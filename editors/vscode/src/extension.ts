import * as vscode from 'vscode';
import {
  LanguageClient,
  LanguageClientOptions,
  ServerOptions,
} from 'vscode-languageclient/node';

let client: LanguageClient | undefined;

export function activate(context: vscode.ExtensionContext): void {
  const configuration = vscode.workspace.getConfiguration('codemap.languageServer');
  const command = configuration.get<string>('path') ?? 'codemap-lsp';
  const args = configuration.get<string[]>('arguments') ?? [];

  // An external binary must use the { command, args } form. The { module }
  // form is only for Node.js language servers that VS Code forks itself.
  const serverOptions: ServerOptions = {
    command,
    args,
    options: {
      cwd: vscode.workspace.workspaceFolders?.[0]?.uri.fsPath,
    },
  };

  const clientOptions: LanguageClientOptions = {
    // codemap-lsp is language-id agnostic; documentSelector '*' lets it
    // serve any language the index supports.
    documentSelector: [{ scheme: 'file', language: '*' }],
    outputChannel: vscode.window.createOutputChannel('codemap-lsp'),
  };

  client = new LanguageClient('codemap-lsp', 'codemap-lsp', serverOptions, clientOptions);
  context.subscriptions.push(client);
  // Do not await: activate() must not block the extension host.
  void client.start();
}

export function deactivate(): Thenable<void> | undefined {
  return client?.stop();
}

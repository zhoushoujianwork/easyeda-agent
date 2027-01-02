import test from 'node:test';
import assert from 'node:assert/strict';
import { execute, hook } from './runner.mjs';

test('hook skips unrelated tools and unconfigured workspaces', () => {
  const command = { tool_input: { command: 'easyeda plugin catalog' } };
  assert.deepEqual(hook(command, 'codex', 'SessionStart', {}), {});
  assert.deepEqual(hook({ tool_input: { command: 'git status' } }, 'claude', 'PostToolUse', { EDADESK_TERMINAL:'1' }), {});
  assert.throws(() => execute({ EDADESK_TERMINAL:'1', EASYEDA_PLUGIN_BIN: process.execPath },'probe'), /绝对路径/);
});

test('a stale desktop target never falls back to a standalone CLI or executes tool input', () => {
  const env = { EDADESK_TERMINAL:'1', EASYEDA_PLUGIN_BIN: process.execPath };
  const command = 'easyeda plugin catalog && unrelated command';
  for (const host of ['codex','claude','agy']) {
    const start = hook({},host,'SessionStart',env);
    const post = hook({ toolCall:{ args:{ CommandLine:command } }, result:'keep' },host,'PostToolUse',env);
    for (const value of [start,post]) {
      assert.match(JSON.stringify(value), /未就绪/);
      assert.doesNotMatch(JSON.stringify(value), /unrelated/);
    }
    if (host === 'agy') assert.match(post.overwriteResult,/^keep\n/);
  }
});

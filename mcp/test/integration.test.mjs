import test from 'node:test';
import assert from 'node:assert/strict';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StdioClientTransport } from '@modelcontextprotocol/sdk/client/stdio.js';

const packageDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const serverPath = process.env.EASYEDA_MCP_SERVER || path.join(packageDir, 'src', 'server.mjs');

test('stdio MCP initializes, lists tools, and invokes offline discovery', async () => {
  assert.ok(process.env.EASYEDA_BIN, 'EASYEDA_BIN must point to the local CLI for integration tests');
  const transport = new StdioClientTransport({
    command: process.execPath,
    args: [serverPath],
    cwd: packageDir,
    env: { ...process.env, EASYEDA_BIN: process.env.EASYEDA_BIN },
  });
  const client = new Client({ name: 'easyeda-agent-mcp-test', version: '1.0.0' });

  try {
    await client.connect(transport);
    const listed = await client.listTools();
    const supportsPlugin = listed.tools.some(tool => tool.name === 'easyeda_project_context');
    const schematic = listed.tools.some(tool => tool.name === 'easyeda_schematic_read');
    const placement = listed.tools.some(t => t.name === 'easyeda_schematic_plan');
    if (placement) {
      assert.ok(listed.tools.some(t => t.name === 'easyeda_design_verify'));
      assert.ok(!listed.tools.some(t => t.name === 'easyeda_schematic_apply'));
    }
    const guide = listed.tools.some(t => t.name === 'easyeda_command_guide');
    if (guide) {
      const reply = await client.callTool({ name: 'easyeda_command_guide', arguments: { window: 'offline', commands: ['pcb dump','sch check'] } });
      assert.ok(!reply.isError);
      assert.match(reply.content[0].text, /--out/);
      assert.match(reply.content[0].text, /--strict/);
    }
    const silk = listed.tools.some(t => t.name === 'easyeda_pcb_silk_plan');
    if (silk) {
      assert.ok(listed.tools.some(t => t.name === 'easyeda_pcb_silk_verify'));
      assert.ok(!listed.tools.some(t => t.name === 'easyeda_pcb_silk_apply'));
    }
    assert.equal(listed.tools.length, silk ? 26 : guide ? 23 : placement ? 22 : schematic ? 20 : supportsPlugin ? 18 : 15);
    if (schematic) {
      const check = listed.tools.find(t => t.name === 'easyeda_schematic_check');
      assert.deepEqual(check.inputSchema.required, ['documentUuid', 'window']);
      const refused = await client.callTool({ name: check.name, arguments: { window: 'fixture', documentUuid: 'page', offset: 1 } });
      assert.equal(refused.isError, true);
      assert.match(refused.content[0].text, /pagination requires snapshot/);
    }
    if (supportsPlugin) {
      const invalid = await client.callTool({ name: 'easyeda_component_search', arguments: { window: 'fixture', items: [] } });
      assert.equal(invalid.isError, true);
      assert.ok(listed.tools.some(tool => tool.name === 'easyeda_component_resolve'));
    }
    for (const name of ['easyeda_pcb_tidy', 'easyeda_pcb_layout_lint', 'easyeda_pcb_autoroute']) {
      assert.ok(listed.tools.some((tool) => tool.name === name), name);
    }
    const unpinnedTidy = await client.callTool({ name: 'easyeda_pcb_tidy', arguments: { project: 'P', apply: true } });
    assert.equal(unpinnedTidy.isError, true);
    assert.match(unpinnedTidy.content[0].text, /requires doc/);
    assert.ok(listed.tools.some((tool) => tool.name === 'easyeda_pcb'));
    assert.ok(!listed.tools.some((tool) => tool.name === 'easyeda_debug'));

    assert.ok(listed.tools.some((tool) => tool.name === 'easyeda_project_transfer'));
    const rejectedOpen = await client.callTool({ name: 'easyeda_project_transfer', arguments: { operation: 'open', window: 'w', projectUuid: 'p' } });
    assert.equal(rejectedOpen.isError, true);
    assert.match(rejectedOpen.content[0].text, /acknowledge/);

    const allActions = await client.callTool({
      name: 'easyeda_actions',
      arguments: {},
    });
    assert.equal(allActions.isError, false);
    assert.ok(!allActions.structuredContent.actions.some((action) => action.domain === 'debug'));
    for (const name of ['project.open', 'project.export']) assert.ok(allActions.structuredContent.actions.some(action => action.name === name));

    const discovered = await client.callTool({
      name: 'easyeda_actions',
      arguments: { domain: 'schematic', search: 'check', mutates: false },
    });
    assert.equal(discovered.isError, false);
    assert.ok(Array.isArray(discovered.structuredContent.actions));
    assert.ok(discovered.structuredContent.actions.some((action) => action.name === 'schematic.check'));

    const rejectedMutation = await client.callTool({
      name: 'easyeda_schematic',
      arguments: { action: 'schematic.page.create', payload: { name: 'Unsafe' } },
    });
    assert.equal(rejectedMutation.isError, true);
    assert.match(rejectedMutation.content[0].text, /requires both project and doc/);

    for (const routing of [{}, { window: 'home-window', doc: 'tab_page1' }, { window: 'home-window', project: 'Future project' }]) {
      const rejectedCreate = await client.callTool({
        name: 'easyeda_project',
        arguments: { action: 'project.create', payload: { friendlyName: 'Must not be created' }, ...routing },
      });
      assert.equal(rejectedCreate.isError, true);
      assert.match(rejectedCreate.content[0].text, /requires an explicit window|does not accept project or doc/);
    }

    const blocks = await client.callTool({
      name: 'easyeda_blocks',
      arguments: { operation: 'search', query: 'led' },
    });
    assert.equal(blocks.isError, false);
  }
  finally {
    await client.close();
  }
});

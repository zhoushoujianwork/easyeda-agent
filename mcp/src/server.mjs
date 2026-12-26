#!/usr/bin/env node

import { Server } from '@modelcontextprotocol/sdk/server/index.js';
import { StdioServerTransport } from '@modelcontextprotocol/sdk/server/stdio.js';
import {
  CallToolRequestSchema,
  ListToolsRequestSchema,
} from '@modelcontextprotocol/sdk/types.js';
import {
  buildBlocksArgs,
  buildPcbAutorouteArgs,
  buildPcbLayoutLintArgs,
  buildPcbTidyArgs,
  buildProjectTransferArgs,
  buildActionCallArgs,
  buildWorkflowArgs,
  DOMAIN_NAMES,
  filterActions,
  runEasyeda,
  toMcpResult,
} from './core.mjs';

const catalogExecution = await runEasyeda(['actions'], 30_000);
if (!catalogExecution.ok || !Array.isArray(catalogExecution.result)) {
  process.stderr.write(`easyeda-agent-mcp: cannot load action catalog: ${JSON.stringify(catalogExecution)}\n`);
  process.exit(1);
}
const actions = catalogExecution.result.filter((action) => DOMAIN_NAMES.includes(action.domain));
const byName = new Map(actions.map((action) => [action.name, action]));

const server = new Server(
  { name: 'easyeda-agent-mcp', version: '0.18.3' },
  {
    capabilities: { tools: {} },
    instructions: [
      'Control EasyEDA Pro through easyeda-agent.',
      'For project.create, provide an explicit window and payload.friendlyName, without project/doc routing. For other mutations, provide project and doc.',
      'Inspect before editing and run schematic/PCB checks plus native DRC after editing.',
      'Do not bypass workflow gates or use force-unsafe in real projects.',
      'Before routing run easyeda_pcb_layout_lint; clear envelope overlaps with easyeda_pcb_tidy (plan, then apply). After any layout or routing write: save, reload, read back, then DRC.',
    ].join(' '),
  },
);

const commonRouteProperties = {
  project: {
    type: 'string',
    description: 'Existing EasyEDA project name or UUID. Required for mutations except project.create; omit for project.create.',
  },
  doc: {
    type: 'string',
    description: 'Existing schematic page or PCB name/UUID. Required for mutations except project.create; omit for project.create.',
  },
  window: {
    type: 'string',
    description: 'Connector windowId from easyeda_health. Required for project.create; otherwise use to resolve multi-window ambiguity.',
  },
  payload: {
    type: 'object',
    description: 'Typed action payload. Use easyeda_actions to inspect the action inputs.',
    additionalProperties: true,
  },
};

function domainTool(domain) {
  const domainActions = actions.filter((action) => action.domain === domain);
  return {
    name: `easyeda_${domain}`,
    title: `EasyEDA ${domain}`,
    description: `Run one typed ${domain} action through easyeda-agent. Use easyeda_actions for input guidance.`,
    inputSchema: {
      type: 'object',
      properties: {
        action: {
          type: 'string',
          enum: domainActions.map((action) => action.name),
          description: 'Exact typed action name.',
        },
        ...commonRouteProperties,
      },
      required: ['action'],
      additionalProperties: false,
    },
    annotations: {
      readOnlyHint: domainActions.every((action) => !action.mutates),
      destructiveHint: domainActions.some((action) => action.mutates),
      idempotentHint: false,
      openWorldHint: false,
    },
  };
}

// Older CLIs have no plugin catalog. Never expose arbitrary catalog entries.
const discovery = await runEasyeda(['plugin', 'catalog'], 10_000);
const catalog = discovery.ok ? discovery.result : null;
const readTools = new Map();
if (catalog?.schemaVersion === 1 && /^[a-f0-9]{64}$/.test(catalog.digest) && Array.isArray(catalog.tools)) {
  for (const tool of catalog.tools) {
    if (!['project_context', 'component_search', 'component_resolve', 'schematic_read', 'schematic_check', 'schematic_plan', 'design_verify', 'command_guide', 'pcb_silk_read', 'pcb_silk_plan', 'pcb_silk_verify'].includes(tool.id)) continue;
    if (!Array.isArray(tool.actions) || (tool.id === 'command_guide'
        ? tool.actions.length !== 0 : !tool.actions.length || !tool.actions.every(name => catalog.access?.[name]?.effect === 'read'))) continue;
    readTools.set('easyeda_' + tool.id, tool);
  }
}

const tools = [
  ...Array.from(readTools, ([name, tool]) => ({
    name, description: tool.description,
    inputSchema: { ...tool.inputSchema,
      properties: { ...tool.inputSchema.properties, window: commonRouteProperties.window },
      required: [...(tool.inputSchema.required ?? []), 'window'] },
  })),
  {
    name: 'easyeda_project_transfer',
    title: 'Open or export a native EasyEDA project',
    description: 'Project-level operations through fixed official-API adapters. Open can discard unsaved data: save all documents and acknowledge explicitly. Export requires the expected project already active; writes a new epro2 archive with ZIP integrity and hash, never overwrites. No document routing required.',
    inputSchema: {
      type: 'object',
      properties: {
        operation: { type: 'string', enum: ['open', 'export'] },
        window: { type: 'string', minLength: 1 },
        projectUuid: { type: 'string', minLength: 1 },
        pageUuid: { type: 'string', minLength: 1, description: 'For open only: wait for and open this schematic page, then verify both identities.' },
        allowDiscardUnsaved: { type: 'boolean', description: 'For open only: explicit acknowledgement after saving all documents.' },
        out: { type: 'string', description: 'For export only: new local .epro2 path, never overwritten.' },
      },
      required: ['operation', 'window', 'projectUuid'],
      additionalProperties: false,
    },
    annotations: { readOnlyHint: false, destructiveHint: true, idempotentHint: false, openWorldHint: false },
  },
  {
    name: 'easyeda_health',
    title: 'EasyEDA connection health',
    description: 'Check the local daemon and connected EasyEDA Pro windows.',
    inputSchema: { type: 'object', properties: {}, additionalProperties: false },
    annotations: { readOnlyHint: true, destructiveHint: false, idempotentHint: true, openWorldHint: false },
  },
  {
    name: 'easyeda_actions',
    title: 'Discover EasyEDA actions',
    description: `Search the ${actions.length} typed EasyEDA actions and inspect inputs, mutation flags, and confirmation requirements.`,
    inputSchema: {
      type: 'object',
      properties: {
        domain: { type: 'string', enum: DOMAIN_NAMES },
        search: { type: 'string' },
        mutates: { type: 'boolean' },
      },
      additionalProperties: false,
    },
    annotations: { readOnlyHint: true, destructiveHint: false, idempotentHint: true, openWorldHint: false },
  },
  ...DOMAIN_NAMES.map(domainTool),
  {
    name: 'easyeda_pcb_layout_lint',
    title: 'PCB placement facts before routing',
    description: 'Read-only layout-lint of the pinned PCB: pad-level overlaps, shorts, off-board parts, tight spacing and ratsnest crossings. Run before routing; envelope (body/silk) overlaps are fixed with easyeda_pcb_tidy.',
    inputSchema: {
      type: 'object',
      properties: {
        project: commonRouteProperties.project,
        doc: { type: 'string', description: 'PCB document name or UUID.' },
        window: commonRouteProperties.window,
        minGapMil: { type: 'number', exclusiveMinimum: 0, description: 'Pad gap in mil below which spacing is reported (default: board clearance).' },
      },
      required: ['project', 'doc'],
      additionalProperties: false,
    },
    annotations: { readOnlyHint: true, destructiveHint: false, idempotentHint: true, openWorldHint: false },
  },
  {
    name: 'easyeda_pcb_tidy',
    title: 'One-click PCB layout tidy',
    description: 'Push overlapping parts apart until full envelopes (body + silk) keep gapMil (default 20 mil = 0.5 mm soldering room), then pull loose small parts toward their net neighbours. Connectors, mounting holes, antennas and locked parts stay put. apply=false (default) returns the move plan only; apply=true writes, re-reads and rolls back if conflicts, blocking findings or pcb check findings get worse. Refuses to apply on a board that already has tracks unless allowRouted. Afterwards save, reload and read back.',
    inputSchema: {
      type: 'object',
      properties: {
        project: commonRouteProperties.project,
        doc: { type: 'string', description: 'PCB document name or UUID.' },
        window: commonRouteProperties.window,
        apply: { type: 'boolean', description: 'Write the plan to the board (default false: plan only).' },
        gapMil: { type: 'number', exclusiveMinimum: 0, description: 'Min gap between full part envelopes in mil (default 20, or the assembly profile when larger).' },
        maxShiftMil: { type: 'number', exclusiveMinimum: 0, description: 'Per-part displacement budget in mil (default 400).' },
        compact: { type: 'boolean', description: 'Pull loose parts toward neighbours (default true).' },
        fixed: { type: 'array', items: { type: 'string' }, description: 'Designators that must not move.' },
        moveConnectors: { type: 'boolean', description: 'Allow moving connectors and mounting holes.' },
        allowRouted: { type: 'boolean', description: 'Allow apply on a routed board (moving parts breaks tracks).' },
      },
      required: ['project', 'doc'],
      additionalProperties: false,
    },
    annotations: { readOnlyHint: false, destructiveHint: true, idempotentHint: false, openWorldHint: false },
  },
  {
    name: 'easyeda_pcb_autoroute',
    title: 'Route named PCB nets with the official router',
    description: 'Off by default: routing is done by the agent (route-critical, route solve, tracks and vias; GND by pour and stitching vias). Call this only when the user explicitly asked for autorouting in this conversation, passing their words as userRequest. Runs the official EasyEDA router on the named nets of the pinned PCB (one or two nets per call works best). Existing tracks and vias are kept; copper on any other net fails the call. Route only after the layout is reviewed and the write is authorised; then save, reload, read back and run DRC.',
    inputSchema: {
      type: 'object',
      properties: {
        project: commonRouteProperties.project,
        doc: { type: 'string', description: 'PCB document name or UUID.' },
        window: commonRouteProperties.window,
        nets: { type: 'array', items: { type: 'string' }, minItems: 1, description: 'Nets to route in this call.' },
        ignoreNets: { type: 'array', items: { type: 'string' }, description: 'Nets the router must leave alone (e.g. GND to be poured).' },
        layers: { type: 'array', items: { type: 'integer', minimum: 1 }, description: 'Copper layer ids the router may use, e.g. [1, 2].' },
        corner: { type: 'string', enum: ['45', '90'] },
        optimize: { type: 'string', enum: ['completion', 'faster'] },
        timeoutSeconds: { type: 'integer', minimum: 1, maximum: 1800, description: 'Run budget; the host job is cancelled on expiry (default 600).' },
        userRequest: { type: 'string', minLength: 1, description: "The user's own words in this conversation explicitly asking for autorouting. Required; without it the call is refused." },
      },
      required: ['project', 'doc', 'nets', 'userRequest'],
      additionalProperties: false,
    },
    annotations: { readOnlyHint: false, destructiveHint: true, idempotentHint: false, openWorldHint: false },
  },
  {
    name: 'easyeda_blocks',
    title: 'EasyEDA circuit blocks',
    description: 'List, search, or show an embedded proven circuit block. Does not require a running daemon.',
    inputSchema: {
      type: 'object',
      properties: {
        operation: { type: 'string', enum: ['list', 'search', 'show'] },
        query: { type: 'string', description: 'Required for search.' },
        id: { type: 'string', description: 'Required for show.' },
      },
      required: ['operation'],
      additionalProperties: false,
    },
    annotations: { readOnlyHint: true, destructiveHint: false, idempotentHint: true, openWorldHint: false },
  },
  {
    name: 'easyeda_workflow',
    title: 'EasyEDA guarded workflow',
    description: 'Inspect or advance the persisted project design-flow state machine.',
    inputSchema: {
      type: 'object',
      properties: {
        operation: { type: 'string', enum: ['init', 'status', 'advance', 'confirm', 'reset'] },
        project: { type: 'string' },
        doc: { type: 'string' },
        reconcile: { type: 'boolean', description: 'For status: reconcile persisted state with the live document.' },
        minScore: { type: 'integer', minimum: 0, maximum: 100, description: 'For advance: minimum routability score.' },
        maxCrossings: { type: 'integer', minimum: -1, description: 'For advance: maximum ratline crossings; -1 is unlimited.' },
        confirmation: { type: 'string', enum: ['layout', 'outline'], description: 'Required for confirm.' },
        note: { type: 'string', description: 'Human review note recorded by confirm.' },
        resetAll: { type: 'boolean', description: 'For reset: clear every confirmation.' },
        resetFrom: { type: 'string', description: 'For reset: first stage to clear, inclusive.' },
      },
      required: ['operation', 'project'],
      additionalProperties: false,
    },
    annotations: { readOnlyHint: false, destructiveHint: true, idempotentHint: false, openWorldHint: false },
  },
];

server.setRequestHandler(ListToolsRequestSchema, async () => ({ tools }));

server.setRequestHandler(CallToolRequestSchema, async (request) => {
  const { name, arguments: input = {} } = request.params;
  try {
    if (readTools.has(name)) {
      const { window, ...args } = input;
      if (typeof window !== 'string' || !window.trim()) throw new Error('window is required');
      return toMcpResult(await runEasyeda(['plugin', 'run', readTools.get(name).id,
        '--catalog=' + catalog.digest, '--window=' + window, '--input=' + JSON.stringify(args)]));
    }
    if (name === 'easyeda_project_transfer') {
      return toMcpResult(await runEasyeda(buildProjectTransferArgs(input), 90_000));
    }
    if (name === 'easyeda_health') {
      return toMcpResult(await runEasyeda(['daemon', 'health'], 30_000));
    }
    if (name === 'easyeda_actions') {
      const filtered = filterActions(actions, input);
      return toMcpResult({ ok: true, result: { count: filtered.length, actions: filtered } });
    }
    if (name === 'easyeda_blocks') {
      return toMcpResult(await runEasyeda(buildBlocksArgs(input), 30_000));
    }
    if (name === 'easyeda_pcb_layout_lint') {
      return toMcpResult(await runEasyeda(buildPcbLayoutLintArgs(input), 120_000));
    }
    if (name === 'easyeda_pcb_tidy') {
      return toMcpResult(await runEasyeda(buildPcbTidyArgs(input), 300_000));
    }
    if (name === 'easyeda_pcb_autoroute') {
      const budget = Number.isInteger(input.timeoutSeconds) ? input.timeoutSeconds : 600;
      return toMcpResult(await runEasyeda(buildPcbAutorouteArgs(input), (budget + 60) * 1000));
    }
    if (name === 'easyeda_workflow') {
      return toMcpResult(await runEasyeda(buildWorkflowArgs(input)));
    }
    if (name.startsWith('easyeda_')) {
      const domain = name.slice('easyeda_'.length);
      if (!DOMAIN_NAMES.includes(domain)) throw new Error(`unknown EasyEDA domain tool: ${name}`);
      const action = byName.get(input.action);
      if (!action || action.domain !== domain) {
        throw new Error(`action ${input.action || '(missing)'} does not belong to domain ${domain}`);
      }
      return toMcpResult(await runEasyeda(buildActionCallArgs(action, input)));
    }
    throw new Error(`unknown tool: ${name}`);
  }
  catch (error) {
    return toMcpResult({ ok: false, error: { message: error.message } });
  }
});

await server.connect(new StdioServerTransport());

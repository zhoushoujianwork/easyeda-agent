import { execFile } from 'node:child_process';
import { promisify } from 'node:util';

const execFileAsync = promisify(execFile);

export const DOMAIN_NAMES = [
  'artifact',
  'board',
  'document',
  'pcb',
  'project',
  'schematic',
  'system',
];

export function easyedaBinary() {
  return process.env.EASYEDA_BIN || 'easyeda';
}

export async function runEasyeda(args, timeoutMs = 300_000) {
  try {
    const { stdout, stderr } = await execFileAsync(easyedaBinary(), args, {
      encoding: 'utf8',
      maxBuffer: 32 * 1024 * 1024,
      timeout: timeoutMs,
    });
    return {
      ok: true,
      result: parseOutput(stdout),
      stderr: stderr.trim() || undefined,
    };
  }
  catch (error) {
    return {
      ok: false,
      error: {
        message: error.message,
        code: error.code ?? null,
        stdout: parseOutput(error.stdout || ''),
        stderr: String(error.stderr || '').trim() || undefined,
      },
    };
  }
}

export function parseOutput(stdout) {
  const text = String(stdout).trim();
  if (!text) return null;
  try {
    return JSON.parse(text);
  }
  catch {
    return text;
  }
}

export function filterActions(actions, { domain, search, mutates } = {}) {
  const needle = String(search || '').trim().toLowerCase();
  return actions.filter((action) => {
    if (domain && action.domain !== domain) return false;
    if (typeof mutates === 'boolean' && action.mutates !== mutates) return false;
    if (!needle) return true;
    return [action.name, action.description, ...(action.inputs || [])]
      .join(' ')
      .toLowerCase()
      .includes(needle);
  });
}

// Project creation targets a connector window, not a document that does not exist yet.
// Project transfer uses explicit window/UUID guards; other mutations retain document pinning.
export function buildActionCallArgs(action, input = {}) {
  if (action.name === 'project.create') {
    if (typeof input.window !== 'string' || !input.window.trim()) {
      throw new Error('project.create requires an explicit window from easyeda_health');
    }
    if (input.project || input.doc) {
      throw new Error('project.create does not accept project or doc routing; use payload.friendlyName for the new project');
    }
  }
  else if (action.name === 'project.open' || action.name === 'project.export') {
    if (typeof input.window !== 'string' || !input.window.trim() || input.project || input.doc) {
      throw new Error('Project transfer requires an explicit window and payload.projectUuid; omit project/doc routing');
    }
    if (typeof input.payload?.projectUuid !== 'string' || !input.payload.projectUuid.trim()) {
      throw new Error('payload.projectUuid is required');
    }
    if (action.name === 'project.open' && input.payload.allowDiscardUnsaved !== true) {
      throw new Error('Save documents first; payload.allowDiscardUnsaved must be true');
    }
  }
  else if (action.mutates && (!input.project || !input.doc)) {
    throw new Error(`mutating action ${action.name} requires both project and doc`);
  }
  return buildCallArgs(action.name, input);
}

export function buildCallArgs(action, input = {}) {
  const args = [];
  if (input.project) args.push('--project', input.project);
  if (input.doc) args.push('--doc', input.doc);
  args.push('call', action);
  if (input.payload && Object.keys(input.payload).length > 0) {
    args.push('--payload', JSON.stringify(input.payload));
  }
  if (input.window) args.push('--window', input.window);
  return args;
}

export function buildWorkflowArgs(input) {
  if (!input.project) throw new Error('project is required for workflow operations');
  const args = ['--project', input.project];
  if (input.doc) args.push('--doc', input.doc);
  args.push('workflow', input.operation);
  switch (input.operation) {
    case 'init':
      break;
    case 'status':
      args.push('--json');
      if (input.reconcile) args.push('--reconcile');
      break;
    case 'advance':
      if (Number.isInteger(input.minScore)) args.push('--min-score', String(input.minScore));
      if (Number.isInteger(input.maxCrossings)) args.push('--max-crossings', String(input.maxCrossings));
      break;
    case 'confirm':
      if (!['layout', 'outline'].includes(input.confirmation)) {
        throw new Error('confirmation must be layout or outline');
      }
      args.push(input.confirmation);
      if (input.note) args.push('--note', input.note);
      break;
    case 'reset':
      if (input.resetAll === true) args.push('--all');
      else if (input.resetFrom) args.push('--from', input.resetFrom);
      else throw new Error('reset requires resetAll=true or resetFrom');
      break;
    default:
      throw new Error(`unsupported workflow operation: ${input.operation}`);
  }
  return args;
}

export function buildBlocksArgs(input) {
  switch (input.operation) {
    case 'list':
      return ['blocks', 'ls'];
    case 'search':
      if (!input.query) throw new Error('query is required for blocks search');
      return ['blocks', 'search', input.query];
    case 'show':
      if (!input.id) throw new Error('id is required for blocks show');
      return ['blocks', 'show', input.id];
    default:
      throw new Error(`unsupported blocks operation: ${input.operation}`);
  }
}

export function toMcpResult(execution) {
  const rawValue = execution.ok ? execution.result : execution.error;
  const value = execution.ok && execution.stderr
    ? { result: rawValue, warnings: execution.stderr }
    : rawValue;
  const result = {
    content: [{ type: 'text', text: JSON.stringify(value, null, 2) }],
    isError: !execution.ok,
  };
  if (execution.ok && value && typeof value === 'object' && !Array.isArray(value)) {
    result.structuredContent = value;
  }
  return result;
}

// Project-level transfer has no existing-document routing prerequisite.
export function buildProjectTransferArgs(input = {}) {
  for (const key of ['window', 'projectUuid']) {
    if (typeof input[key] !== 'string' || !input[key].trim()) throw new Error(`${key} is required`);
  }
  if (input.project || input.doc) throw new Error('Use projectUuid/window, not project/doc routing');
  const args = ['project', input.operation, '--window', input.window, '--project-uuid', input.projectUuid];
  if (input.operation === 'open') {
    if (input.allowDiscardUnsaved !== true) throw new Error('Save all documents first and explicitly acknowledge allowDiscardUnsaved');
    if (input.out) throw new Error('out applies only to export');
    args.push('--allow-discard-unsaved');
    if (input.pageUuid) args.push('--page-uuid', input.pageUuid);
  } else if (input.operation === 'export') {
    if (typeof input.out !== 'string' || !input.out.toLowerCase().endsWith('.epro2')) throw new Error('out must be a new .epro2 file');
    if (input.pageUuid) throw new Error('pageUuid applies only to open');
    if (input.allowDiscardUnsaved) throw new Error('allowDiscardUnsaved applies only to open');
    args.push('--out', input.out);
  } else throw new Error('operation must be open or export');
  return args;
}

// ── PCB layout/routing composites (CLI commands, not single typed actions) ──
// Each is pinned to an explicit project + PCB doc so a write can never land on
// whatever page happens to be in front. Inputs are validated into a fixed argv;
// no free-form CLI options are accepted.

function requireRoute(input, what) {
  for (const key of ['project', 'doc']) {
    if (typeof input[key] !== 'string' || !input[key].trim()) throw new Error(`${what} requires ${key}`);
  }
  const args = ['--project', input.project, '--doc', input.doc];
  if (input.window) args.push('--window', input.window);
  return args;
}

function positiveNumber(value, name) {
  if (value === undefined) return undefined;
  if (typeof value !== 'number' || !Number.isFinite(value) || value <= 0) throw new Error(`${name} must be a positive number`);
  return String(value);
}

function designatorList(value, name) {
  if (value === undefined) return [];
  if (!Array.isArray(value) || value.some((item) => typeof item !== 'string' || !/^[^\s,-][^\s,]*$/.test(item))) {
    throw new Error(`${name} must be an array of names without spaces/commas or a leading dash`);
  }
  return value;
}

// pcb tidy: plan (default) or apply. Apply re-reads and rolls back on regression.
export function buildPcbTidyArgs(input = {}) {
  const args = [...requireRoute(input, 'pcb tidy'), 'pcb', 'tidy', '--json'];
  if (input.apply === true) args.push('--apply');
  const gap = positiveNumber(input.gapMil, 'gapMil');
  if (gap) args.push('--gap', gap);
  const shift = positiveNumber(input.maxShiftMil, 'maxShiftMil');
  if (shift) args.push('--max-shift', shift);
  if (input.compact === false) args.push('--no-compact');
  const fixed = designatorList(input.fixed, 'fixed');
  if (fixed.length) args.push('--fixed', fixed.join(','));
  if (input.moveConnectors === true) args.push('--move-connectors');
  if (input.allowRouted === true) args.push('--allow-routed');
  return args;
}

export function buildPcbLayoutLintArgs(input = {}) {
  const args = [...requireRoute(input, 'pcb layout-lint'), 'pcb', 'layout-lint', '--json'];
  const gap = positiveNumber(input.minGapMil, 'minGapMil');
  if (gap) args.push('--min-gap', gap);
  return args;
}

// Official router only, a named net set per call (the Skill routes one or two
// nets at a time); existing copper is kept by the CLI.
export function buildPcbAutorouteArgs(input = {}) {
  const args = [...requireRoute(input, 'pcb autoroute'), 'pcb', 'autoroute'];
  const nets = designatorList(input.nets, 'nets');
  if (nets.length === 0) throw new Error('pcb autoroute requires nets: route a named net set per call');
  const userRequest = typeof input.userRequest === 'string' ? input.userRequest.trim() : '';
  if (!userRequest) {
    throw new Error('pcb autoroute is off by default: route with the agent (route-critical / route solve / track / via) unless the user explicitly asked for autorouting; then pass their words as userRequest');
  }
  args.push('--net', nets.join(','));
  const ignore = designatorList(input.ignoreNets, 'ignoreNets');
  if (ignore.length) args.push('--ignore-net', ignore.join(','));
  if (input.layers !== undefined) {
    if (!Array.isArray(input.layers) || input.layers.some((layer) => !Number.isInteger(layer) || layer <= 0)) {
      throw new Error('layers must be an array of positive layer ids');
    }
    if (input.layers.length) args.push('--layers', input.layers.join(','));
  }
  if (input.corner !== undefined) {
    if (!['45', '90'].includes(String(input.corner))) throw new Error('corner must be 45 or 90');
    args.push('--corner', String(input.corner));
  }
  if (input.optimize !== undefined) {
    if (!['completion', 'faster'].includes(input.optimize)) throw new Error('optimize must be completion or faster');
    args.push('--optimize', input.optimize);
  }
  if (input.timeoutSeconds !== undefined) {
    if (!Number.isInteger(input.timeoutSeconds) || input.timeoutSeconds <= 0 || input.timeoutSeconds > 1800) {
      throw new Error('timeoutSeconds must be an integer between 1 and 1800');
    }
    args.push('--timeout', `${input.timeoutSeconds}s`);
  }
  args.push('--user-requested', userRequest);
  return args;
}

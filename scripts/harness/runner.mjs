// No shell or evaluation of hook input. Only the two fixed CLI verbs below run.
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { readFileSync, realpathSync } from 'node:fs';
import { basename, isAbsolute, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const bundled = fileURLToPath(new URL('../skills', import.meta.url));
const sha = bytes => createHash('sha256').update(bytes).digest('hex');
const version = root => readFileSync(join(root, 'easyeda-agent', 'SKILL.md'), 'utf8')
  .match(/^  version: "([^"]+)"\s*$/m)?.[1];
const clean = value => value?.replace(/^v/, '');

export function execute(env, tool, input = '{}') {
  const desk = ['EDADESK_TERMINAL','EDADESK_DAEMON_HOST','EDADESK_DAEMON_PORT','EDADESK_WINDOW_ID','EDADESK_PROJECT_UUID'].some(k => k in env);
  const bin = desk ? env.EDADESK_CLI_PATH : env.EASYEDA_PLUGIN_BIN;
  if (!bin || !isAbsolute(bin)) throw Error('请配置绝对路径 EASYEDA_PLUGIN_BIN，桌面端请重新打开已连接工程的终端');
  const skills = desk ? env.EASYEDA_SKILLS_DIR : bundled;
  if (!skills || !isAbsolute(skills)) throw Error('Skill 目录缺失');
  const skill = version(skills);
  if (!skill || (desk && (skill !== env.EDADESK_SKILL_VERSION || sha(readFileSync(bin)) !== env.EDADESK_CLI_SHA256)))
    throw Error('CLI 或 Skill 已变化，请重开终端');
  function invoke(args) {
    const r = spawnSync(bin, args, { env: { ...env, EASYEDA_SKILLS_DIR: skills, EASYEDA_NO_AUTOSTART: '1', EASYEDA_SKILL_PRESERVE: '1' },
      windowsHide: true, timeout: 4000, encoding: 'utf8', maxBuffer: 4194304 });
    if (r.status !== 0) throw Error('CLI 调用失败，请检查版本和当前工程连接');
    const data = JSON.parse(r.stdout);
    if (args[1] === 'catalog') {
      // Go hashes the exact catalog encoding before appending its final digest field.
      const body = r.stdout.trim().replace(/,"digest":"[a-f0-9]{64}"}$/, '}');
      if (sha(body) !== data.digest) throw Error('工具目录摘要不匹配');
    }
    return data;
  }
  const catalog = invoke(['plugin','catalog']);
  const { cliVersion, digest, tools } = catalog;
  const pairedDev = desk && env.EDADESK_BUNDLED_DEV === '1' &&
    /^[a-f0-9]{64}$/.test(env.EDADESK_SKILL_SHA256) && basename(skills) === env.EDADESK_SKILL_SHA256;
  if (catalog.schemaVersion !== 1 || !/^[a-f0-9]{64}$/.test(digest) || !Array.isArray(tools)
    || (!pairedDev && clean(cliVersion) !== skill) || (desk && clean(env.EDADESK_CLI_VERSION) !== clean(cliVersion)))
    throw Error('CLI、工具目录与 Skill 版本不匹配，请同步工具包');
  if (tool === 'stage') {
    const result = invoke(['skill','read','--stage',input,'--index','--skill-root',join(skills,'easyeda-agent')]);
    if (result.skillVersion !== skill || result.cliVersion !== cliVersion) throw Error('阶段规则版本不匹配');
    return result;
  }
  const target = desk ? [env.EDADESK_DAEMON_PORT,env.EDADESK_PROJECT_UUID,env.EDADESK_WINDOW_ID]
    : [env.EASYEDA_PLUGIN_PORT,env.EASYEDA_PLUGIN_PROJECT,env.EASYEDA_PLUGIN_WINDOW];
  const [port,project,window] = target;
  const status = { cliVersion, skillVersion: skill, catalog: digest, tools: tools.map(t => t.id) };
  if (tool === 'status') return status;
  if ((desk && env.EDADESK_DAEMON_HOST !== '127.0.0.1') || !/^[1-9]\d{0,4}$/.test(port) || Number(port)>65535
    || !project?.trim() || !window?.trim()) throw Error('未绑定端口、工程或窗口，不自动搜索其他目标');
  function run(id, json) {
    if (!status.tools.includes(id) || !/^[a-z_]+$/.test(id)) throw Error('未知工程工具');
    const result = invoke(['--host','127.0.0.1','--ports',port+'-'+port,'--project',project,
      'plugin','run',id,'--window',window,'--catalog',digest,'--input',json]);
    if (result.catalog !== digest || result.cliVersion !== cliVersion || result.tool !== id ||
      (result.projectUuid && result.projectUuid !== project)) throw Error('工具或工程身份发生变化');
    return result;
  }
  const context = run('project_context','{}');
  if (context.status !== 'ok' || context.project?.uuid !== project || !context.document?.uuid ||
    context.document.parentProjectUuid !== project) throw Error('工程或文档已断开，请重连并重新绑定');
  if (tool === 'probe') return { ...status, project, document: context.document.uuid };
  if (tool === 'project_context') return context;
  const args = JSON.parse(input);
  if (args.documentUuid && args.documentUuid !== context.document.uuid) throw Error('文档已变化，请重新读取');
  return run(tool, input);
}

export function hook(event, host, phase, env = process.env) {
  if (!env.EDADESK_TERMINAL && !env.EASYEDA_PLUGIN_BIN) return {};
  const args = event.tool_input ?? event.toolCall?.args;
  const command = args?.command ?? args?.CommandLine ?? args?.commandLine;
  if (phase === 'PostToolUse' && (typeof command !== 'string' || !/\b(?:easyeda(?:\.exe)?|runner\.mjs)\b/i.test(command))) return {};
  let message;
  try {
    const { cliVersion, skillVersion, tools, document } = execute(env,'probe');
    message = 'EasyEDA CLI ' + cliVersion + ' / Skill ' + skillVersion + '，' + tools.length +
      ' 个只读工具，已回读活动文档 ' + String(document).replace(/[^a-zA-Z0-9_-]/g,'').slice(0,80) +
      '。仅核实连接，写入结果仍需按对象回读。';
  } catch (error) {
    message = 'EasyEDA 未就绪。' + (error.code || error instanceof SyntaxError ? '请核对工具包和连接' : error.message);
  }
  if (host === 'agy') return phase === 'SessionStart' ? { injectSteps: [{ systemMessage: { systemMessage: message } }] }
    : typeof event.result === 'string' ? { overwriteResult: event.result + '\n' + message } : {};
  return { hookSpecificOutput: { hookEventName: phase, additionalContext: message } };
}
if (process.argv[1] && realpathSync(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const [, , action = 'status', arg, phase] = process.argv;
  try {
    const result = action === 'hook' ? hook(JSON.parse(readFileSync(0,'utf8')), arg, phase) : execute(process.env, action, arg);
    console.log(JSON.stringify(result));
  } catch (error) {
    if (action === 'hook') console.log('{}');
    else { console.error(error.message); process.exitCode = 1; }
  }
}

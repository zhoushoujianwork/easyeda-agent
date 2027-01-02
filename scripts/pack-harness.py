"""Generate local plugin marketplaces from the tracked public Skill."""
import json
from pathlib import Path
import re
import runpy
import sys
import shutil

repo = Path(__file__).resolve().parents[1]
pack = runpy.run_path(str(repo / 'scripts/pack-skill.py'))
files = pack['check_skill'](repo)
skill = repo / pack['SKILL']
name = 'easyeda-agent'
version = re.search(r'^  version: "([^"]+)"', (skill/'SKILL.md').read_text(), re.M)[1]
description = '嘉立创 EDA 专业版设计 Skill 与只读工程工具，需安装 easyeda CLI 和连接器。'


def write(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(data, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')


def generate(host, directory, script):
    base = output / host
    root = base / 'plugins' / name
    root.mkdir(parents=True, exist_ok=False)
    for path in files:
        source = repo / path
        target = root / 'skills' / name / source.relative_to(skill)
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(source, target)
    shutil.copyfile(repo/'LICENSE', root/'LICENSE')
    (root/'scripts').mkdir()
    shutil.copyfile(repo/'scripts/harness/runner.mjs', root/'scripts/runner.mjs')
    manifest = dict(name=name, version=version, description=description)
    (root/'assets').mkdir()
    shutil.copyfile(repo/'docs/assets/easyeda-agent-logo.png', root/'assets/icon.png')
    if host == 'agy':
        manifest['logo'] = 'assets/icon.png'
    else:
        manifest['author'] = dict(name='zhoushoujianwork')
    if host == 'codex':
        manifest['skills'] = './skills/'
    write(root/directory/'plugin.json', manifest)

    def handler(phase):
        return dict(type='command', command=f'node {script} hook {host} {phase}', timeout=10)
    start = handler('SessionStart')
    post = dict(matcher='^run_command$' if host == 'agy' else '^Bash$', hooks=[handler('PostToolUse')])
    if host == 'agy':
        write(root/'hooks.json', {name: dict(SessionStart=[start], PostToolUse=[post])})
        return
    write(root/'hooks/hooks.json', dict(hooks=dict(SessionStart=[dict(hooks=[start])], PostToolUse=[post])))
    source = './plugins/' + name
    if host == 'codex':
        item = dict(name=name, source=dict(source='local', path=source), policy=dict(installation='AVAILABLE', authentication='ON_INSTALL'), category='Developer Tools')
        write(base/'.agents/plugins/marketplace.json', dict(name='easyeda', plugins=[item]))
    else:
        write(base/directory/'marketplace.json', dict(name='easyeda', owner=dict(name='zhoushoujianwork'), plugins=[dict(name=name, source=source)]))


output = Path(sys.argv[1]) if len(sys.argv) == 2 else repo/'dist/harness'
if output.exists():
    sys.exit(f'Output already exists: {output}. Choose a fresh output directory.')
generate('codex', '.codex-plugin', '"${PLUGIN_ROOT}/scripts/runner.mjs"')
generate('claude', '.claude-plugin', '"${CLAUDE_PLUGIN_ROOT}/scripts/runner.mjs"')
generate('agy', '', './scripts/runner.mjs')

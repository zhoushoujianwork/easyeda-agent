import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


class HarnessPackaging(unittest.TestCase):
    def test_manifests_hooks_and_shared_skill(self):
        repo = Path(__file__).resolve().parents[2]
        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp) / 'plugin packs'
            subprocess.run([sys.executable, repo/'scripts/pack-harness.py', output], check=True)
            entry = (repo/'.agents/skills/easyeda-agent/SKILL.md').read_bytes()
            for host, folder in [('agy', ''), ('claude', '.claude-plugin'), ('codex', '.codex-plugin')]:
                root = output/host/'plugins/easyeda-agent'
                manifest = json.loads((root/folder/'plugin.json').read_text())
                self.assertEqual(manifest['name'], 'easyeda-agent')
                self.assertEqual((root/'skills/easyeda-agent/SKILL.md').read_bytes(), entry)
                self.assertTrue((root/'scripts/runner.mjs').is_file())
                hooks = root/('hooks.json' if host == 'agy' else 'hooks/hooks.json')
                body = json.loads(hooks.read_text())['easyeda-agent' if host == 'agy' else 'hooks']
                self.assertEqual(set(body), {'SessionStart', 'PostToolUse'})
                self.assertIn('runner.mjs', str(body))
                self.assertNotIn('mcpServers', manifest)

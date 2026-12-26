import importlib.util
from pathlib import Path
import tempfile
import unittest


SCRIPT = Path(__file__).resolve().parents[1] / "cli-basic-contract-check.py"
spec = importlib.util.spec_from_file_location("cli_basic_contract", SCRIPT)
contract = importlib.util.module_from_spec(spec)
spec.loader.exec_module(contract)


class SkillSignatureTests(unittest.TestCase):
    def test_net_color_checks_child_flags_and_rejects_unknown_children(self):
        child = "pcb config net-color"
        self.assertIn(child, contract.COMMANDS)
        self.assertIn("--dry-run", contract.SIGNATURES[child])
        catalog = {"pcb config": "--parent-only", child: "--role --net --color --dry-run"}
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "flow.md").write_text(
                "`easyeda pcb config net-color --role power --color '#FF8000' --dry-run`\n"
                "`easyeda pcb config net-color --parent-only`\n"
                "`easyeda pcb config bogus --color default`\n",
                encoding="utf-8",
            )
            valid, invalid, unknown = contract.skill_signatures(root, catalog)
        self.assertTrue(valid["passed"])
        self.assertEqual(valid["command"], child)
        self.assertEqual(invalid["missingFlags"], ["--parent-only"])
        self.assertEqual(unknown["reason"], "uncatalogued child command")

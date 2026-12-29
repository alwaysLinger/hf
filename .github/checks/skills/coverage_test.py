"""Offline regressions for the component and skill inventory checks."""
from contextlib import redirect_stdout
import importlib.util
import io
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch


def load(name):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).with_name(name + ".py"))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


components = load("check-components")
skills = load("skills-catalog")


class ComponentEvents(unittest.TestCase):
    def verify(self, *actions, lane="离线"):
        events = [{"Package": "pkg", "Test": "TestExample", "Action": action}
                  if isinstance(action, str) else action for action in actions]
        with redirect_stdout(io.StringIO()):
            return components.verify_events(events, {("pkg", "TestExample"): lane})

    def test_requires_one_complete_run_in_the_right_package(self):
        self.assertEqual(self.verify("run", "pass"), {"pass": 1})
        wrong = {"Package": "other", "Test": "TestExample", "Action": "pass"}
        for actions in ((), ("run",), ("pass",), ("run", wrong), ("run", "fail"),
                        ("run", "pass", "run", "pass")):
            with self.subTest(actions=actions), self.assertRaisesRegex(SystemExit, "TestExample"):
                self.verify(*actions)

    def test_skips_are_not_passes(self):
        self.assertEqual(self.verify("run", "skip", lane="PHP"), {"skip": 1})
        with self.assertRaisesRegex(SystemExit, "unexpected skip"):
            self.verify("run", "skip")
        child = {"Package": "pkg", "Test": "TestExample/sub", "Action": "skip"}
        with self.assertRaisesRegex(SystemExit, "TestExample/sub"):
            self.verify("run", child, "pass")


class SkillsCoverage(unittest.TestCase):
    def test_same_size_wrong_topic(self):
        routing = json.loads((skills.DATA / "routing.json").read_text(encoding="utf-8"))
        skills.inventory(routing, None)
        routing["hf-project"]["topics"] = ["quick-start/missing"]
        with self.assertRaisesRegex(SystemExit, "manual coverage"):
            skills.inventory(routing, None)

    def test_manifest_requires_version_bump_when_contents_change(self):
        with tempfile.TemporaryDirectory() as tmp, redirect_stdout(io.StringIO()):
            root = Path(tmp)
            version = root / "catalog.version"
            version.write_text("1.0.0")
            catalog = root / "catalog"
            catalog.mkdir()
            page = catalog / "SKILL.md"
            page.write_text("original")
            with patch.object(skills, "DATA", root), patch.object(skills, "CATALOG", catalog):
                skills.manifest([page.name], write=True)
                page.write_text("changed")
                with self.assertRaisesRegex(SystemExit, "manifest.json differs"):
                    skills.manifest([page.name], write=False)
                with self.assertRaisesRegex(SystemExit, "increase catalog.version"):
                    skills.manifest([page.name], write=True)
                version.write_text("1.0.1")
                skills.manifest([page.name], write=True)
                skills.manifest([page.name], write=False)


if __name__ == "__main__":
    unittest.main()

"""Offline regressions for the component and skill inventory checks."""
from contextlib import redirect_stdout
import importlib.util
import io
import json
import shutil
import sys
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
examples = load("examples")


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
    def test_single_entry_preserves_every_legacy_topic(self):
        matrix = json.loads(skills.read(skills.DATA / "routing.json"))
        entry = skills.render(matrix)
        self.assertEqual(entry, skills.read(skills.CATALOG / skills.ENTRY))
        for key in matrix:
            self.assertEqual(entry.count(f"(references/{key}.md)"), 1, key)
        self.assertEqual(tuple(examples.EXAMPLES), skills.EXAMPLES)
        for key, steps in examples.EXAMPLES.items():
            self.assertEqual(entry.count(f"(references/example-{key}.md)"), 1, key)
            examples.read_example(key, steps)

    def test_generation_and_drift(self):
        with tempfile.TemporaryDirectory() as tmp, redirect_stdout(io.StringIO()):
            root = Path(tmp)
            catalog, data = root / "catalog", root / "testdata"
            shutil.copytree(skills.CATALOG, catalog)
            shutil.copytree(skills.DATA, data)
            for name in ("catalog.version", "SKILL.md.tmpl"):
                shutil.copy(skills.CATALOG.parent / name, root)
            entry = catalog / skills.ENTRY
            snapshot = data / "manifest.json"
            expected = entry.read_bytes(), snapshot.read_bytes()
            entry.unlink()
            with patch.object(skills, "DATA", data), patch.object(skills, "CATALOG", catalog):
                with patch.object(sys, "argv", ["skills-catalog.py", "--write"]):
                    for _ in range(2):
                        skills.main()
                        self.assertEqual((entry.read_bytes(), snapshot.read_bytes()), expected)
                with patch.object(sys, "argv", ["skills-catalog.py"]):
                    entry.write_text("stale")
                    with self.assertRaisesRegex(SystemExit, "generated SKILL.md"):
                        skills.main()
                    self.assertEqual(entry.read_text(), "stale")
                    entry.write_bytes(expected[0])
                    topic = skills.reference("hf-http")
                    body = skills.read(topic)
                    topic.write_text(body + "[bad](../SKILL.md)")
                    with self.assertRaisesRegex(SystemExit, "unsafe link"):
                        skills.main()
                    topic.write_text(body)
                    missing = skills.reference("example-http")
                    missing.unlink()
                    with self.assertRaisesRegex(SystemExit, "missing files"):
                        skills.main()
                    missing.symlink_to(topic)
                    with self.assertRaisesRegex(SystemExit, "symlink"):
                        skills.main()

    def test_unreviewed_example_is_rejected(self):
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp).resolve()
            name = "example-http.md"
            original = skills.read(examples.REFERENCES / name)
            with patch.object(examples, "REFERENCES", directory):
                for old, new, reason in (("hf generate .", "hf version", "command"),
                                         ("package app", "package other", "Go snippet")):
                    (directory / name).write_text(original.replace(old, new, 1))
                    with self.assertRaisesRegex(SystemExit, reason):
                        examples.read_example("http", examples.EXAMPLES["http"])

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

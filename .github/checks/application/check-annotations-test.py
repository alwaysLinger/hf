"""The offline check must reject gaps even when CSV inputs remain syntactically valid."""
import csv
import importlib.util
from pathlib import Path
import shutil
import tempfile
import unittest

spec = importlib.util.spec_from_file_location('audit', Path(__file__).with_name('check-annotations.py'))
audit = importlib.util.module_from_spec(spec)
spec.loader.exec_module(audit)
SOURCE = audit.DATA


class Controls(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        audit.DATA = Path(temp.name) / 'annotations'
        shutil.copytree(SOURCE, audit.DATA)
        (audit.DATA.parent / 'components').mkdir()
        shutil.copyfile(SOURCE.parent / 'components/inventory.csv', audit.DATA.parent / 'components/inventory.csv')

    def reject(self, name, mutate, reason):
        path = audit.DATA / (name + '.csv')
        with path.open(newline='') as f:
            rows = list(csv.DictReader(f))
        mutate(rows)
        path.write_bytes(audit.csv_data(rows))
        with self.assertRaisesRegex(ValueError, reason):
            audit.build(False)

    def test_order(self):
        self.reject('matrix', lambda rows: rows.reverse(), 'order or coverage')

    def test_gap(self):
        self.reject('matrix', lambda rows: rows.pop(), 'order or coverage')

    def test_duplicate(self):
        self.reject('declarations', lambda rows: rows.append(rows[0]), 'duplicate')

    def test_bad_source(self):
        self.reject('references', lambda rows: rows[0].update(source='missing.php#L1'), 'invalid source')

    def test_unlinked_test(self):
        self.reject('cases', lambda rows: rows[0].update(go_test='TestMissing'), 'missing Go test')

    def test_missing_external_defaults(self):
        self.reject('swagger-defaults', lambda rows: rows.pop(), 'external defaults')

    def test_registration(self):
        self.reject('aspects', lambda rows: rows[0].update(registration='unregistered'), 'matrix.csv')

    def test_tampered_summary(self):
        (audit.DATA / 'summary.json').write_text('{}')
        with self.assertRaisesRegex(ValueError, 'summary.json'):
            audit.build(False)


if __name__ == '__main__':
    unittest.main()

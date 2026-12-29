"""Keep the targeted service, failure and consumer tests available, even when run offline."""
from pathlib import Path
import re

src = Path(__file__).resolve().parents[3]
required = src / "internal/acceptance/testdata/required-tests.txt"
for line in required.read_text().splitlines():
    folder, *names = line.split()
    found = {name for path in (src / folder).glob("*_test.go*")
             for name in re.findall(r"^func (Test\w+)\(", path.read_text(), re.M)}
    if missing := set(names) - found:
        raise SystemExit(f"{folder}: missing tests {sorted(missing)}")
if 't.Run("TestM37PositionSwitch"' not in (src / "database/replica_test.go").read_text():
    raise SystemExit("database: missing GTID position switch subtest")
print("Service and failure test definitions present (static check only)")

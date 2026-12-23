"""Verify original and generated PHP source digests and all observed call traces."""
import hashlib
import json
from pathlib import Path
import sys

root = Path(__file__).resolve().parent
raw = Path(sys.argv[1]) if len(sys.argv) > 1 else root / 'raw'


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def verify(name, actual, expected):
    if actual != expected:
        raise SystemExit(f'{name}: got {actual!r}, expected {expected!r}')


source = root / 'src' / 'Target.php'
generated = raw / 'generated.php'
proxy = generated.read_text()
verify('proxied method count', proxy.count('self::__proxyCall('), 1)
verify('original self call', 'return $this->step($error);' in proxy, True)
report = {'raw_sha256': {}, 'calls_checked': {}, 'self_calls_with_advice': {}}
for mode in ('plain', 'woven'):
    file = raw / (mode + '.json')
    record = json.loads(file.read_text())
    woven = mode == 'woven'
    verify(mode + '.hyperf/di', record['di'].lstrip('v'), '3.2.9')
    verify(mode + '.source', record['source_sha256'], digest(source))
    loaded = 'runtime/container/proxy/LocalAspectProbe_Target.proxy.php' if woven else 'app/Target.php'
    verify(mode + '.loaded_from', record['loaded_from'], loaded)
    verify(mode + '.loaded_hash', record['loaded_sha256'], digest(generated if woven else source))
    expected = {}
    for owner in ('container', 'new_after_init'):
        for path in ('direct', 'self'):
            for state in ('ok', 'throw'):
                trace = ['outer'] if path == 'self' else []
                if woven:
                    trace.append('before:step')
                trace.append('body')
                if woven:
                    trace.extend(['after:ok' if state == 'ok' else 'catch:abort', 'finally'])
                case = '.'.join([owner, path, state])
                expected[case] = {'trace': trace, 'result': 'ok' if state == 'ok' else None,
                                  'throw': 'same_exception' if state == 'throw' else None}
                verify(mode + '.' + case, record['cases'][case], expected[case])
    verify(mode + '.inventory', sorted(record['cases']), sorted(expected))
    report['raw_sha256'][file.name] = digest(file)
    report['calls_checked'][mode] = len(expected)
    report['self_calls_with_advice'][mode] = sum(
        '.self.' in key and 'before:step' in item['trace'] for key, item in record['cases'].items())
report['raw_sha256']['generated.php'] = digest(generated)
report['status'] = 'observed_as_expected'
print(json.dumps(report, indent=2))

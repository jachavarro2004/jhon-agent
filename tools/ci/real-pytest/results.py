"""Select the real tests, or check their go test -json stream (including subtests)."""
import json
from pathlib import Path
import re
import sys

PACKAGE = 'github.com/jachavarro2004/jhon-agent/test/ldd/executions'
expected = set(Path(__file__).with_name('tests.txt').read_text().splitlines())
top = sorted(n for n in expected if '/' not in n)
if not top or any(not re.fullmatch(r'Test\w+', n) for n in top):
    sys.exit('invalid top-level selector')

if sys.argv[1:] == ['selector']:
    print('^(' + '|'.join(top) + ')$')
elif sys.argv[1:] == ['check']:
    passed = set()
    rejected = False
    for line in sys.stdin:
        event = json.loads(line)
        if event.get('Package') != PACKAGE:
            continue
        action, name = event['Action'], event.get('Test', PACKAGE)
        if action in ('skip', 'fail'):
            print(f'{action}: {name}', file=sys.stderr)
            rejected = True
        elif action == 'pass':
            passed.add(name)
        elif action == 'output':
            print(event['Output'], end='')
    missing = (expected | {PACKAGE}) - passed
    if missing:
        print('missing pass: ' + ', '.join(sorted(missing)), file=sys.stderr)
    sys.exit(int(rejected or bool(missing)))
else:
    sys.exit('usage: results.py selector | check')

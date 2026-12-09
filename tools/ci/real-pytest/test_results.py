"""Run with python3 tools/ci/real-pytest/test_results.py."""
import json
from pathlib import Path
import re
import subprocess
import sys
import unittest

HERE = Path(__file__).resolve().parent
NAMES = (HERE / 'tests.txt').read_text().splitlines()
PACKAGE = 'github.com/jachavarro2004/jhon-agent/test/ldd/executions'
LEAF = next(name for name in NAMES if '/' in name)


def event(action, name=None):
    fields = {'Package': PACKAGE, 'Action': action}
    if name is not None:
        fields['Test'] = name
    return json.dumps(fields) + '\n'


def check(events):
    return subprocess.run([sys.executable, HERE / 'results.py', 'check'], input=events,
                          text=True, capture_output=True)


class RealPytestResults(unittest.TestCase):
    def test_selector_matches_only_exact_top_level_names(self):
        run = subprocess.run([sys.executable, HERE / 'results.py', 'selector'],
                             capture_output=True, text=True, check=True)
        pattern = re.compile(run.stdout.strip())
        self.assertEqual(len([n for n in NAMES if '/' not in n]), 21)
        self.assertEqual(len(NAMES), 31)
        for name in NAMES:
            self.assertEqual(bool(pattern.search(name)), '/' not in name)
            self.assertIsNone(pattern.search('Not' + name))
            self.assertIsNone(pattern.search(name + 'Extra'))

    def test_complete_stream(self):
        result = check(''.join(event('pass', n) for n in NAMES) + event('pass'))
        self.assertEqual((result.returncode, result.stdout, result.stderr), (0, '', ''))

    def test_rejects_a_skip_or_failure_even_with_package_pass(self):
        for action in ('skip', 'fail'):
            stream = ''.join(event(action if n == LEAF else 'pass', n) for n in NAMES)
            result = check(stream + event('pass'))
            self.assertEqual(result.returncode, 1)
            self.assertIn(f'{action}: {LEAF}', result.stderr)

    def test_missing_top_level_or_leaf(self):
        for missing in (NAMES[0], LEAF):
            result = check(''.join(event('pass', n) for n in NAMES if n != missing) + event('pass'))
            self.assertEqual(result.returncode, 1)
            self.assertIn(missing, result.stderr)

    def test_empty_or_truncated_stream(self):
        for stream in ('', '{', ''.join(event('pass', n) for n in NAMES)):
            self.assertNotEqual(check(stream).returncode, 0)

    def test_unlisted_subtest_skip_extra_only_and_cut_line(self):
        full = ''.join(event('pass', n) for n in NAMES) + event('pass')
        parent = 'TestExecutionsACutBetweenTwoTestsKeepsEveryFinishedTest'
        for stream in (full + event('skip', parent + '/T299_BETWEEN=test_13_fork/interrupt'),
                       event('pass', 'TestSomethingElse') + event('pass'),
                       full[:-10]):
            self.assertEqual(check(stream).returncode, 1)


if __name__ == '__main__':
    unittest.main()

"""Jhon's pytest plugin for a run of `jhon executions` (T299).

Jhon writes it into its cache as `_jhon_progress_plugin.py` (a module name
no project uses), beside a dist-info whose `pytest11` entry point pytest
loads when Jhon put that folder first on PYTHONPATH for a pytest command; it
acts only when JHON_PYTEST_FD names the pipe Jhon reads (JHON_PYTEST_PIPE
its device and inode). Then it:

- moves that pipe off fd 3 to a high descriptor closed on exec, so a test
  that uses fd 3 has it to itself and nothing the tests start inherits it,
  and checks the pipe's device and inode before every write;
- writes one JSON line of how far the run is when pytest has collected, at
  a test's setup when its module is not the last one's, at each test's
  teardown, and at the session's end: the tests
  collected and finished, the module of the last one started, the seconds
  the tests left took when pytest-testmon recorded them in an earlier run
  (read once, before any test of this run finished, of the run's
  environment; for a test it has none of there, of the nearest earlier
  environment: a new uv.lock is a new one) and how many no environment has
  a duration of, the seconds the finished ones took, the name of pytest-testmon's environment for the run (T336),
  said even when nothing was selected, and under pytest-xdist how many
  workers its --tx specs start (0 for a serial run). No thread: a process
  that forks stays single-threaded;
- turns the first SIGTERM or SIGINT into the KeyboardInterrupt pytest ends a
  session on: at once in a test's setup or call (pytest-testmon writes the
  tests it finished and leaves out the one interrupted); in a test's
  teardown or between two tests, at the next test's start, where
  pytest-testmon does the same. Raised in a teardown it can break
  pytest-testmon's write of its batch of 250, which happens there, and
  raised between two tests it finds no test to leave out: either way
  pytest-testmon wrote nothing of the batch since its last write (L131 B5).
  After the last test's call no test starts: the session ends as it would,
  every test written. Its hooks are the few a progress line needs: a
  run under pytest-testmon traces every Python call. The signals
  after it are ignored (`uv run` forwards the group's: a second one would
  interrupt that end); Jhon kills the group past its grace, or at once on a
  second interrupt of its own. This replaces a conftest's own SIGTERM and
  SIGINT handlers for the run.

It leaves no trace in the run: its folder leaves sys.path once it is loaded
(pytest-testmon keys its record by the installed packages, and this
dist-info must never be one), the JHON_PYTEST_* variables leave the
environment, the project's own PYTHONPATH is put back for what the tests
start, and it is not listed in pytest's header.
"""
import fcntl
import json
import os
import signal
import stat
import sys

import pytest

_here = os.path.dirname(os.path.abspath(__file__))
sys.path[:] = [p for p in sys.path if os.path.abspath(p or os.curdir) != _here]

_raw = os.environ.pop("JHON_PYTEST_FD", None)
_pipe = os.environ.pop("JHON_PYTEST_PIPE", "")
_old = os.environ.pop("JHON_PYTEST_PYTHONPATH", None)
_fd = None
if _raw is not None:
    if _old is None:
        os.environ.pop("PYTHONPATH", None)
    else:
        os.environ["PYTHONPATH"] = _old
    try:
        _given = int(_raw)
        _st = os.fstat(_given)
        if stat.S_ISFIFO(_st.st_mode) and "%d:%d" % (_st.st_dev, _st.st_ino) == _pipe:
            _fd = fcntl.fcntl(_given, fcntl.F_DUPFD_CLOEXEC, 512)
            os.close(_given)
            fcntl.fcntl(_fd, fcntl.F_SETFL, fcntl.fcntl(_fd, fcntl.F_GETFL) | os.O_NONBLOCK)
    except (ValueError, OSError):
        _fd = None

_state = {"collected": None, "done": 0, "module": "", "recorded_left": 0.0, "unrecorded_left": 0, "spent": 0.0, "environment": "", "earlier_left": 0.0, "earlier_tests": 0, "earlier": False, "workers": 0}
_left = {}
_spent = {}


def _send():
    """Writes the state as it is now, one line, whole (under PIPE_BUF), to
    Jhon's pipe only: never to a descriptor a test reused."""
    global _fd
    if _fd is None:
        return
    try:
        st = os.fstat(_fd)
        if not stat.S_ISFIFO(st.st_mode) or "%d:%d" % (st.st_dev, st.st_ino) != _pipe:
            _fd = None
            return
        os.write(_fd, (
            '{"collected":%s,"done":%d,"module":%s,"recorded_left":%r,"unrecorded_left":%d,"spent":%r,"environment":%s,"earlier_left":%r,"earlier_tests":%d,"earlier":%s,"workers":%d}\n'
            % ("null" if _state["collected"] is None else "%d" % _state["collected"], _state["done"], json.dumps(_state["module"]), float(_state["recorded_left"]), _state["unrecorded_left"], float(_state["spent"]), json.dumps(_state["environment"][:64]), float(_state["earlier_left"]), _state["earlier_tests"], "true" if _state["earlier"] else "false", _state["workers"])
        ).encode())
    except BlockingIOError:
        pass
    except BrokenPipeError:
        # Jhon is gone: the session ends at the next test's start, as on an
        # interrupt between two tests, what finished written (L144).
        _fd = None
        _pending[0] = True
    except OSError:
        _fd = None


# The other environments' rows with a duration, the nearest last: an
# environment is the nearer the later its rows were written (its highest id).
_EARLIER = (
    "select t.test_name, t.duration from test_execution t"
    " join (select environment_id, max(id) last from test_execution group by environment_id) w using (environment_id)"
    " where t.duration is not null and t.environment_id not in (select id from environment where environment_name = ?)"
    " order by w.last, t.id"
)


def _recorded(environment, ids):
    """Each test's last recorded duration in pytest-testmon's record, by node
    id, in the run's environment (T336); for the tests of ids it has none of
    there, the duration the nearest earlier environment that has one
    recorded (read only then); and whether another environment recorded any
    duration. Read only; on an error, what was read before it."""
    path = os.environ.get("TESTMON_DATAFILE")
    if not path or not os.path.exists(path):
        return {}, {}, False
    current = {}
    try:
        import sqlite3

        c = sqlite3.connect("file:" + path + "?mode=ro", uri=True, timeout=1)
        try:
            try:
                current = dict(c.execute("select test_name, duration from test_execution where duration is not null and environment_id in (select id from environment where environment_name = ?) order by id", (environment,)))
            except sqlite3.OperationalError:
                return dict(c.execute("select test_name, duration from test_execution where duration is not null order by id")), {}, False
            missing = set(ids).difference(current)
            if not environment or not missing:
                return current, {}, False
            earlier, other = {}, False
            for name, duration in c.execute(_EARLIER, (environment,)):
                other = True
                if name in missing:
                    earlier[name] = duration
            return current, earlier, other
        finally:
            c.close()
    except Exception:
        return current, {}, False


def _environment(config):
    """The name of pytest-testmon's environment for this run, "" without one."""
    try:
        return str(config.testmon_data.environment or "")
    except Exception:
        return ""


def _collected(ids):
    recorded, earlier, other = _recorded(_state["environment"], ids)
    for i in ids:
        # (duration, of an earlier environment), or None.
        _left[i] = (recorded[i], False) if i in recorded else (earlier[i], True) if i in earlier else None
    _state["collected"] = len(ids)
    _state["recorded_left"] = sum(v[0] for v in _left.values() if v is not None and not v[1])
    _state["earlier_left"] = sum(v[0] for v in _left.values() if v is not None and v[1])
    _state["earlier_tests"] = sum(1 for v in _left.values() if v is not None and v[1])
    _state["unrecorded_left"] = sum(1 for v in _left.values() if v is None)
    _state["earlier"] = other
    _send()


# Where pytest is: "in" a test's setup or call, "between" two tests (from
# the end of a test's call, its teardown included, or of a setup that did
# not pass), or "outside" them (collecting); an interrupt that came between
# two tests waits for the next one's start, and after the last test none
# starts: the session ends as it would, every test written.
_phase = ["outside"]
_pending = [False]


def _cut(signum, frame):
    signal.signal(signal.SIGTERM, signal.SIG_IGN)
    signal.signal(signal.SIGINT, signal.SIG_IGN)
    if _phase[0] == "between":
        _pending[0] = True
        return
    raise KeyboardInterrupt


def pytest_configure(config):
    if _raw is None:
        return
    try:
        signal.signal(signal.SIGTERM, _cut)
        signal.signal(signal.SIGINT, _cut)
    except ValueError:
        pass
    try:
        me = sys.modules[__name__]
        pm = config.pluginmanager
        pm._plugin_distinfo[:] = [(p, d) for (p, d) in pm._plugin_distinfo if p is not me]
    except Exception:
        pass


def pytest_collection_finish(session):
    if _fd is None:
        return
    _state["environment"] = _environment(session.config)
    if session.items:
        _collected([item.nodeid for item in session.items])
    else:
        # Nothing selected (or xdist's controller, which collects nothing):
        # the environment is said all the same.
        _send()


@pytest.hookimpl(optionalhook=True)
def pytest_xdist_node_collection_finished(node, ids):
    if _fd is not None and _state["collected"] is None:
        config = getattr(node, "config", None)
        _state["environment"] = _environment(config)
        try:
            # -n N is N specs "popen"; --tx "3*popen" is three.
            _state["workers"] = sum(int(s.split("*", 1)[0]) if "*" in s else 1 for s in config.getoption("tx", None) or [])
        except Exception:
            pass
        _collected(list(ids))


def pytest_runtest_logstart(nodeid, location):
    # Inside the test's protocol, pytest-testmon's wrapper around it
    # included: an interrupt raised here leaves this test out of its record
    # and writes the ones that finished.
    if _pending[0]:
        _pending[0] = False
        raise KeyboardInterrupt
    _phase[0] = "in"


def pytest_runtest_logreport(report):
    when = report.when
    if when == "call" or when == "setup" and not report.passed:
        _phase[0] = "between"
    if _fd is None:
        return
    _spent[report.nodeid] = _spent.get(report.nodeid, 0.0) + (report.duration or 0.0)
    if when == "setup":
        # The module of the test starting, sent when it changed: the line
        # then says the module a long test is in; the count goes at teardown.
        module = report.nodeid.split("::", 1)[0]
        if module != _state["module"]:
            _state["module"] = module
            _send()
        return
    if when != "teardown":
        return
    _state["done"] += 1
    _state["spent"] += _spent.pop(report.nodeid, 0.0)
    if report.nodeid in _left:
        v = _left.pop(report.nodeid)
        if v is None:
            _state["unrecorded_left"] -= 1
        elif v[1]:
            _state["earlier_left"] -= v[0]
            _state["earlier_tests"] -= 1
        else:
            _state["recorded_left"] -= v[0]
    _send()


def pytest_sessionfinish(session):
    _send()

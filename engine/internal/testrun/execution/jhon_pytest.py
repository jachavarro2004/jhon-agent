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
  said even when nothing was selected, the environment it narrowed from
  (below) with how many packages only either side has, and under
  pytest-xdist how many workers its --tx specs start (0 for a serial run).
  No thread: a process that forks stays single-threaded;
- before pytest-testmon reads its record, when the run's environment (the
  name and packages pytest-testmon's own functions give in this Python) is
  not in it, copies under that name and those packages the tests and
  fingerprints of the first environment JHON_PYTEST_SIBLINGS names (those
  of the checkout's uv.lock, .python-version and test command, the last
  used first) whose Python is this one and whose packages differ from the
  run's only by which are installed, none in version: pytest-testmon then
  narrows from its tests instead of running every test. The tests that
  environment's runs skipped (for a package missing there, a skip marker or
  any other reason) are left out of the copy, so they run here once: at the
  session's end it keeps, in pytest-testmon's metadata table under
  `jhon:skipped:<environment>`, the tests of the run's environment a run
  skipped, those an earlier run skipped and this one did not run included,
  an empty list when none; an environment without that key (recorded by a
  jhon from before) is never copied from;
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
import re
import signal
import stat
import sys

import pytest

_here = os.path.dirname(os.path.abspath(__file__))
sys.path[:] = [p for p in sys.path if os.path.abspath(p or os.curdir) != _here]

_raw = os.environ.pop("JHON_PYTEST_FD", None)
_pipe = os.environ.pop("JHON_PYTEST_PIPE", "")
_old = os.environ.pop("JHON_PYTEST_PYTHONPATH", None)
_siblings = os.environ.pop("JHON_PYTEST_SIBLINGS", "").split()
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

_state = {"collected": None, "done": 0, "module": "", "recorded_left": 0.0, "unrecorded_left": 0, "spent": 0.0, "environment": "", "earlier_left": 0.0, "earlier_tests": 0, "earlier": False, "workers": 0, "narrowed_from": "", "only_here": 0, "only_there": 0, "sibling_skipped": 0}
_left = {}
_spent = {}
_ran, _skipped = set(), set()
_called = set()
_SKIPPED = "jhon:skipped:"


def _send(completed=None):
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
        if completed:
            event = (json.dumps({"completed": completed, "environment": _state["environment"]}) + "\n").encode()
            if len(event) <= 4096:
                os.write(_fd, event)
        os.write(_fd, (
            '{"collected":%s,"done":%d,"module":%s,"recorded_left":%r,"unrecorded_left":%d,"spent":%r,"environment":%s,"earlier_left":%r,"earlier_tests":%d,"earlier":%s,"workers":%d,"narrowed_from":%s,"only_here":%d,"only_there":%d,"sibling_skipped":%d}\n'
            % ("null" if _state["collected"] is None else "%d" % _state["collected"], _state["done"], json.dumps(_state["module"]), float(_state["recorded_left"]), _state["unrecorded_left"], float(_state["spent"]), json.dumps(_state["environment"][:64]), float(_state["earlier_left"]), _state["earlier_tests"], "true" if _state["earlier"] else "false", _state["workers"], json.dumps(_state["narrowed_from"][:64]), _state["only_here"], _state["only_there"], _state["sibling_skipped"])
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


def _duration_view(c):
    if c.execute("pragma user_version").fetchone()[0] == 17:
        # Native test has no rowid. For an earlier duration prefer the most
        # recently created environment, not an unrelated file's row order.
        c.execute("create temp view test_execution as select t.environment_id as id,"
                  " t.environment_id, f.path || t.name as test_name, t.duration from test t"
                  " join file f on f.id=t.file_id and f.environment_id=t.environment_id")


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

        from pathlib import Path

        c = sqlite3.connect(Path(path).absolute().as_uri() + "?mode=ro", uri=True, timeout=1)
        try:
            _duration_view(c)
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


def _versions(packages):
    """pytest-testmon's string of packages ("name M.m, ...") as each name's
    versions, the name normalised as PEP 503 does (`Pillow` is `pillow`,
    `zope.interface` is `zope-interface`): one distribution spelled two ways
    is one package. None means the package list cannot be compared."""
    if not isinstance(packages, str):
        return None
    out = {}
    if packages == "":
        return out
    for p in packages.split(", "):
        pair = re.fullmatch(r"([a-zA-Z0-9](?:[a-zA-Z0-9._-]*[a-zA-Z0-9])?) ([vV]?[0-9][a-zA-Z0-9.!+_-]*)", p)
        if not pair:
            return None
        name, version = pair.groups()
        out.setdefault(re.sub(r"[-_.]+", "-", name).lower(), set()).add(version)
    return out


def _skip_ids(data):
    ids = json.loads(data)
    if not isinstance(ids, list) or not all(isinstance(i, str) and i for i in ids):
        raise ValueError("invalid skip metadata")
    return set(ids)


def _copy17(c, source, new, skipped):
    """Translate the source's local file and fingerprint references together.
    An unresolved ID (including one belonging to another environment) or a
    malformed dependency blob rolls the whole private-copy transaction back.
    """
    from array import array

    files, fps = {}, {}
    for fid, path, sha in c.execute("select id,path,fsha from file where environment_id=?", (source,)):
        copied = c.execute("insert into file(environment_id,path,fsha) values(?,?,?)", (new, path, sha)).lastrowid
        files[fid] = copied, path
    for fp, fid, checksums, stale in c.execute("select p.id,p.file_id,p.checksums,p.stale from fp p join file f on f.id=p.file_id where f.environment_id=?", (source,)):
        fps[fp] = c.execute("insert into fp(file_id,checksums,stale) values(?,?,?)", (files[fid][0], checksums, stale)).lastrowid
    left = set()
    for fid, name, duration, failed, forced, deps in c.execute("select file_id,name,duration,failed,forced,deps from test where environment_id=?", (source,)):
        copied, path = files[fid]
        if deps is not None:
            old = array("I")
            old.frombytes(deps)
            deps = array("I", sorted(fps[i] for i in old)).tobytes()
        if path + name in skipped:
            left.add(path + name)
            continue
        c.execute("insert into test(environment_id,file_id,name,duration,failed,forced,deps) values(?,?,?,?,?,?,?)", (new, copied, name, duration, failed, forced, deps))
    return left


def _narrow_from_sibling(config):
    """Copies, in the run's record, a sibling environment's tests under the
    run's environment when the record lacks it (the module's docstring)."""
    path = os.environ.get("TESTMON_DATAFILE")
    if not _siblings or not path or not os.path.isfile(path):
        return
    try:
        from testmon.common import drop_patch_version, get_system_packages
        from testmon.testmon_core import eval_environment

        # What pytest-testmon's init_testmon_data and TestmonData store.
        name = str(config.getoption("environment_expression") or eval_environment(config.getini("environment_expression")))
        packages = drop_patch_version(get_system_packages(ignore=config.getini("testmon_ignore_dependencies")))
        python = "%d.%d.%d" % tuple(sys.version_info[:3])
        if not name:
            return
        import sqlite3

        c = sqlite3.connect(path, timeout=5)
    except Exception:
        return
    try:
        with c:
            c.execute("begin")
            rows = c.execute("select id, environment_name, system_packages, python_version from environment").fetchall()
            envs = {r[1]: r for r in rows}
            if len(envs) != len(rows) or name in envs:
                return
            here = _versions(packages)
            if here is None:
                return
            for sibling in _siblings:
                e = envs.get(sibling)
                if e is None or e[3] != python:
                    continue
                there = _versions(e[2])
                if there is None or any(here[n] != there[n] for n in here.keys() & there.keys()):
                    continue
                try:
                    row = c.execute("select data from metadata where dataid = ?", (_SKIPPED + sibling,)).fetchone()
                except sqlite3.OperationalError:
                    row = None
                # A sibling whose record does not say which tests its runs
                # skipped (a jhon from before kept none) is never copied from.
                if row is None:
                    continue
                try:
                    skipped = _skip_ids(row[0])
                except (ValueError, TypeError):
                    continue
                new = c.execute("insert into environment (environment_name, system_packages, python_version) values (?, ?, ?)", (name, packages, python)).lastrowid
                if c.execute("pragma user_version").fetchone()[0] == 17:
                    left = _copy17(c, e[0], new, skipped)
                else:
                    left = set()
                    for tid, test, duration, failed, forced in c.execute("select id, test_name, duration, failed, forced from test_execution where environment_id = ? order by id", (e[0],)).fetchall():
                        if test in skipped:
                            left.add(test)
                            continue
                        copy = c.execute("insert into test_execution (environment_id, test_name, duration, failed, forced) values (?, ?, ?, ?, ?)", (new, test, duration, failed, forced)).lastrowid
                        c.execute("insert into test_execution_file_fp (test_execution_id, fingerprint_id) select ?, fingerprint_id from test_execution_file_fp where test_execution_id = ?", (copy, tid))
                _state.update(narrowed_from=sibling, only_here=len(here.keys() - there.keys()), only_there=len(there.keys() - here.keys()), sibling_skipped=len(left))
                return
    except Exception:
        # The copy is rolled back whole: pytest-testmon runs as it would.
        _state.update(narrowed_from="", only_here=0, only_there=0, sibling_skipped=0)
    finally:
        c.close()


# First, so the copy is in the record before pytest-testmon reads it.
@pytest.hookimpl(tryfirst=True)
def pytest_configure(config):
    if _raw is None:
        return
    _narrow_from_sibling(config)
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
    _ran.add(report.nodeid)
    if getattr(report, "skipped", False) and not hasattr(report, "wasxfail"):
        _skipped.add(report.nodeid)
    if _fd is None:
        return
    if when == "call" and getattr(report, "skipped", None) is False:
        _called.add(report.nodeid)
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
    _send(report.nodeid if report.nodeid in _called else None)
    _called.discard(report.nodeid)


def _note_skipped():
    """Keeps the tests of the run's environment a run skipped in its record
    (the module's docstring)."""
    path, env = os.environ.get("TESTMON_DATAFILE"), _state["environment"]
    if _raw is None or not path or not env or not os.path.isfile(path):
        return
    try:
        import sqlite3

        c = sqlite3.connect(path, timeout=5)
        try:
            with c:
                row = c.execute("select data from metadata where dataid = ?", (_SKIPPED + env,)).fetchone()
                if row is None and not _state["narrowed_from"]:
                    # No prior skip evidence. A partial selection cannot vouch
                    # for results recorded by a runner that didn't track skips.
                    _duration_view(c)
                    known = c.execute("select test_name from test_execution where duration is not null and environment_id in (select id from environment where environment_name=?)", (env,))
                    if any(test not in _ran for test, in known):
                        return
                old = _skip_ids(row[0]) if row else set()
                new = (old - _ran) | _skipped
                # Written even when empty: a record without it says nothing.
                if row is None or new != old:
                    c.execute("insert or replace into metadata values (?, ?)", (_SKIPPED + env, json.dumps(sorted(new))))
        finally:
            c.close()
    except Exception:
        pass


def pytest_sessionfinish(session):
    _note_skipped()
    _send()

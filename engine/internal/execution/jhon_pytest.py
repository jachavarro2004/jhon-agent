"""Jhon's pytest plugin for a run of `jhon executions` (T299).

pytest loads it by its own plugin entry points (the dist-info jhon writes
beside this file) only when jhon put this folder first on PYTHONPATH for a
pytest command; it acts only when JHON_PYTEST_FD names the pipe jhon reads
(JHON_PYTEST_PIPE its device and inode). Then it:

- writes to that pipe one JSON line of how far the run is when pytest has
  collected, then once a second when it changed (a thread of its own, so a
  test that runs for an hour is reported as the one running), and at the
  session's end: the tests collected and finished, the module of the last one
  started, the seconds the tests left took when pytest-testmon recorded them
  in an earlier run (read once, before any test of this run finished) and how
  many it has no duration of, and the seconds the finished ones took;
- turns the first SIGTERM or SIGINT into the KeyboardInterrupt pytest ends a
  session on, so a run jhon cuts ends as a stopped one does and
  pytest-testmon writes what it holds; the signals after it are ignored
  (uv run forwards the one the group got: a second one would interrupt that
  end), and jhon kills the group past its grace.

It leaves no trace in the run: its folder leaves sys.path once it is loaded
(pytest-testmon keys its record by the installed packages, and this
dist-info must never be one), the project's own PYTHONPATH is put back for
what the tests start, and it is not listed in pytest's header.
"""
import json
import os
import signal
import stat
import sys
import threading
import time

_here = os.path.dirname(os.path.abspath(__file__))
sys.path[:] = [p for p in sys.path if os.path.abspath(p or os.curdir) != _here]

_fd = None
_raw = os.environ.pop("JHON_PYTEST_FD", None)
_pipe = os.environ.pop("JHON_PYTEST_PIPE", "")
if _raw is not None:
    _old = os.environ.pop("JHON_PYTEST_PYTHONPATH", None)
    if _old is None:
        os.environ.pop("PYTHONPATH", None)
    else:
        os.environ["PYTHONPATH"] = _old
    try:
        _fd = int(_raw)
        _st = os.fstat(_fd)
        if not stat.S_ISFIFO(_st.st_mode) or "%d:%d" % (_st.st_dev, _st.st_ino) != _pipe:
            _fd = None
    except (ValueError, OSError):
        _fd = None

_state = {"collected": None, "done": 0, "module": "", "recorded_left": 0.0, "unrecorded_left": 0, "spent": 0.0}
_left = {}
_spent = {}
_lock = threading.Lock()
_dirty = [False]
_sender = [None]


def _send():
    """Writes the state as it is now, one line, whole (under PIPE_BUF)."""
    global _fd
    with _lock:
        if _fd is None:
            return
        _dirty[0] = False
        try:
            os.write(_fd, (json.dumps(_state, separators=(",", ":")) + "\n").encode())
        except (OSError, RuntimeError, ValueError):
            _fd = None


def _sending():
    """Once a second, the state when it changed: what jhon reads is never more
    than a second behind, whatever test pytest is in, and no test pays for a
    write of its own."""
    while _fd is not None:
        time.sleep(1.0)
        if _dirty[0]:
            _send()


def _recorded():
    """Each test's last recorded duration in pytest-testmon's record, by node id."""
    path = os.environ.get("TESTMON_DATAFILE")
    if not path or not os.path.exists(path):
        return {}
    try:
        import sqlite3

        c = sqlite3.connect("file:" + path + "?mode=ro", uri=True, timeout=1)
        try:
            return dict(c.execute("select test_name, duration from test_execution where duration is not null order by id"))
        finally:
            c.close()
    except Exception:
        return {}


def _collected(ids):
    recorded = _recorded()
    for i in ids:
        _left[i] = recorded.get(i)
    _state["collected"] = len(ids)
    _state["recorded_left"] = sum(v for v in _left.values() if v is not None)
    _state["unrecorded_left"] = sum(1 for v in _left.values() if v is None)
    _send()
    if _sender[0] is None:
        _sender[0] = threading.Thread(target=_sending, name="jhon-progress", daemon=True)
        _sender[0].start()


def _cut(signum, frame):
    signal.signal(signal.SIGTERM, signal.SIG_IGN)
    signal.signal(signal.SIGINT, signal.SIG_IGN)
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
    if _fd is not None and session.items:
        _collected([item.nodeid for item in session.items])


try:
    import pytest

    @pytest.hookimpl(optionalhook=True)
    def pytest_xdist_node_collection_finished(node, ids):
        if _fd is not None and _state["collected"] is None:
            _collected(list(ids))
except Exception:
    pass


def pytest_runtest_logreport(report):
    if _fd is None:
        return
    _spent[report.nodeid] = _spent.get(report.nodeid, 0.0) + (report.duration or 0.0)
    if report.when == "setup":
        _state["module"] = report.nodeid.split("::", 1)[0]
        _dirty[0] = True
        return
    if report.when != "teardown":
        return
    _state["done"] += 1
    _state["spent"] += _spent.pop(report.nodeid, 0.0)
    if report.nodeid in _left:
        v = _left.pop(report.nodeid)
        if v is None:
            _state["unrecorded_left"] -= 1
        else:
            _state["recorded_left"] -= v
    _dirty[0] = True


def pytest_sessionfinish(session):
    _send()

"""Check a private schema-17 snapshot before replacing its shared source."""
import json
import math
import sqlite3
import struct
import sys
from pathlib import Path

candidate, source, environment = sys.argv[1:]


def refuse(why):
    """Keep the source, saying why the snapshot may not replace it."""
    print(why)
    sys.exit(1)


completed = set(json.load(sys.stdin) or ())
conn = sqlite3.connect(Path(candidate).as_uri() + "?mode=ro", uri=True)
conn.execute("attach database ? as old", (Path(source).as_uri() + "?mode=ro",))
conn.execute("begin")

# Native testmon judges a file whose version on disk is not file.fsha, or whose
# fsha is NULL (to be judged), and stores the version it judged with the stale
# flag of each fingerprint. Only those files' rows are this run's verdict, and
# only in the environment the run used.
judged = {i for i, in conn.execute("""
    select o.id from old.file o join main.file n using (id)
    join old.environment e on e.id=o.environment_id
    where e.environment_name=? and (o.fsha is null and n.fsha is not null or o.fsha <> n.fsha)
""", (environment or None,))}

if conn.execute("select * from old.environment except select * from main.environment limit 1").fetchone():
    refuse("it would change the record's environments")

# Native cumulative statistics advance even when testmon deselects every
# test. Require the old keys to survive, and never permit a reset.
counters = {"None:tests_all": int, "None:tests_saved": int,
            "None:time_all": float, "None:time_saved": float}
for key, prior, new in conn.execute("""
        select o.dataid, o.data, n.data from old.metadata o
        left join main.metadata n using (dataid) where n.dataid is null or o.data is not n.data"""):
    if key not in counters or new is None:
        refuse("it would lose the saved statistics the record holds")
    start, end = counters[key](prior), counters[key](new)
    if not (math.isfinite(end) and 0 <= start <= end):
        refuse("it would lose the saved statistics the record holds")


def history(db):
    envs = dict(conn.execute(f"select id, environment_name from {db}.environment"))
    files = {i: (e, envs[e], path, None if i in judged else sha)
             for i, e, path, sha in conn.execute(f"select id, environment_id, path, fsha from {db}.file")}
    yield from files.items()
    # A judged file's fingerprints are what the run made of it: it retires the
    # ones the change invalidated and records the ones the tests ran. Every
    # other file's are the record's, stale flag included.
    fps = {(files[f][0], i): (f,) if f in judged else (f, stale, i, checksums)
           for i, f, checksums, stale in conn.execute(f"select id, file_id, checksums, stale from {db}.fp")}
    yield from fps.values()
    for e, f, name, duration, failed, forced, deps in conn.execute(
            f"select environment_id, file_id, name, duration, failed, forced, deps from {db}.test"):
        owner, env, path, _ = files[f]
        if owner != e:
            raise ValueError("unresolved test file")
        test = (e, f, name)
        yield test
        # Always resolve all references, including those of a completed test.
        edges = [fps[e, i] for i, in struct.iter_unpack("=I", b"" if deps is None and duration is None else deps)]
        if duration is None:
            continue
        yield ("finished", test)
        node = path + ("" if name.startswith("::") else "::") + name
        if env == environment and node in completed and edges:
            # The run observed this case's call and teardown, so its current
            # result and measured coverage replace its previous measurement.
            yield ("measured", test)
            continue
        yield ("outcome", test, duration, failed, forced or 0)
        for edge in edges:
            yield ("edge", test, edge)


if not set(history("main")).issuperset(history("old")):
    refuse("it would lose a test or a fingerprint the record holds")

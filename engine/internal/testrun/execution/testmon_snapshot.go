package execution

import (
	"os"
	"strconv"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
)

// Descriptor 3 pins the source that openSQLiteRecord checked; SQLite must
// open it by name to participate in its WAL protocol. Descriptor 4 is the
// exclusive destination. Don't give SQLite its name, even for a sidecar.
const snapshotSQL = `import errno, os, pathlib, resource, sqlite3, stat, sys
path, limit = pathlib.Path(sys.argv[1]), int(sys.argv[2])
# The backup uses SQLite's auto-deleted temp database and bounded page
# caches. serialize() can hold two image-sized buffers (SQLite and Python)
# at once. Bound the entire process, including schema parsing and overhead.
cap = 2 * limit + (128 << 20)
soft, hard = resource.getrlimit(resource.RLIMIT_AS)
resource.setrlimit(resource.RLIMIT_AS, (min([cap] + [v for v in (soft, hard) if v != resource.RLIM_INFINITY]), hard))

def descriptors():
    held = {}
    for fd in map(int, os.listdir('/dev/fd')):
        try: held[fd] = os.fstat(fd)
        except OSError as e:
            if e.errno != errno.EBADF: raise
    return held

def checked_files():
    if path.resolve(strict=True) != path: raise ValueError('redirected source')
    allowed = {}
    for suffix in ('', '-wal', '-shm', '-journal'):
        try: st = os.lstat(str(path) + suffix)
        except FileNotFoundError:
            if not suffix: raise
            continue
        if not stat.S_ISREG(st.st_mode) or st.st_uid != os.getuid() or st.st_size > limit:
            raise ValueError('unsafe source file')
        allowed[suffix] = st
    if not os.path.samestat(allowed[''], os.fstat(3)): raise ValueError('replaced source')
    return allowed

before = checked_files()
base = descriptors()
src = sqlite3.connect(path.as_uri() + '?mode=ro', uri=True)
opened = descriptors()
db, = opened.keys() - base.keys()
if not os.path.samestat(opened[db], before['']): raise ValueError('wrong database descriptor')
src.execute('pragma trusted_schema=off')
src.execute('begin')
pages = src.execute('pragma page_count').fetchone()[0]  # establish the read transaction
page = src.execute('pragma page_size').fetchone()[0]
size = pages * page
if not 0 < size <= limit: raise ValueError('snapshot outside record limit')
# A WAL reader can also open a WAL and shared-memory file (possibly new).
# Check the descriptors actually in use, not just names checked before open.
after = checked_files()
if any(k not in after or not os.path.samestat(v, after[k]) for k, v in before.items()):
    raise ValueError('replaced source sidecar')
for fd, st in descriptors().items():
    if fd not in base and not any(os.path.samestat(st, v) for v in after.values()):
        raise ValueError('unexpected source descriptor')
tmp = sqlite3.connect('')
tmp.execute('pragma page_size=' + str(page))
tmp.execute('pragma cache_size=-2048')
src.backup(tmp)
src.close()
image = tmp.serialize()
if len(image) != size: raise ValueError('incomplete snapshot')
with os.fdopen(4, 'wb') as out: out.write(image)`

func snapshotRecord(src *boundedfile.File, dst *os.File) error {
	_, err := recordPythonFiles(nil, []*os.File{src.File, dst}, snapshotSQL, src.Real, strconv.Itoa(boundedfile.TestmonRecordLimit))
	return err
}

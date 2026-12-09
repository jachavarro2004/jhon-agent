"""Populate a cold wheelhouse, or verify an exact cache hit without networking."""
import hashlib
from pathlib import Path
import shutil
import sys
from urllib.parse import urlsplit
from urllib.request import urlopen

if len(sys.argv) != 3 or sys.argv[1] not in ('download', 'verify'):
    sys.exit('usage: wheels.py download|verify DIRECTORY')
root = Path(sys.argv[2])
root.mkdir(exist_ok=True)
expected = set()
for line in Path(__file__).with_name('wheels.lock').read_text().splitlines():
    digest, url = line.split()
    location = urlsplit(url)
    name = Path(location.path).name
    if (location.scheme, location.netloc) != ('https', 'files.pythonhosted.org') or not name.endswith('.whl'):
        sys.exit(f'invalid wheel URL: {name}')
    expected.add(name)
    wheel = root / name
    if sys.argv[1] == 'download':
        with wheel.open('xb') as output, urlopen(url, timeout=60) as response:
            shutil.copyfileobj(response, output)
    if not wheel.is_file() or wheel.is_symlink():
        sys.exit(f'missing or invalid wheel: {name}')
    with wheel.open('rb') as src:
        if hashlib.file_digest(src, 'sha256').hexdigest() != digest:
            sys.exit(f'wrong SHA256: {name}')
if expected != {entry.name for entry in root.iterdir()}:
    sys.exit('unexpected wheelhouse contents')
print(f'Verified {len(expected)} pinned wheels')

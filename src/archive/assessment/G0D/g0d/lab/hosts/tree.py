import hashlib, json, os, stat, sys
from pathlib import Path
root = Path(sys.argv[1])
out = Path(sys.argv[2])
phase = sys.argv[3]
pkg, test = sys.argv[4:]
d = hashlib.sha256()
added = []
files = 0
for p in sorted(root.rglob("*")):
    rel = str(p.relative_to(root))
    if phase=="mounted" and rel in {pkg+"/zz_hfd_capture_test.go",pkg+"/zz_hfd_record_test.go"}:
        assert p.is_file()
        added.append(p.name)
        continue
    meta = p.lstat()
    rec = [rel, meta.st_mode & 0o170111]
    if stat.S_ISREG(meta.st_mode):
        files += 1
        rec.append(hashlib.sha256(p.read_bytes()).hexdigest())
    elif stat.S_ISLNK(meta.st_mode):
        rec.append(os.readlink(p))
    elif not stat.S_ISDIR(meta.st_mode):
        raise ValueError(rel)
    d.update(json.dumps(rec,ensure_ascii=True).encode()+b"\n")
key = dict(files=files,sha256=d.hexdigest())
data = {} if phase=="before" else json.loads(out.read_text())
if phase=="mounted":
    assert key==data["before"] and len(added)==2
    data["added"]=added
else:
    data[phase]=key
    data["expected_test"]=test
    assert data["before"]==key
out.write_text(json.dumps(data,indent=2)+"\n")

# Keep original hidden tests separate. Run the same mutations against the revised app.
import tempfile,os,json
from pathlib import Path
import probe as g
os.chdir(g.ROOT)
g.APP=g.ROOT/'app'
with tempfile.TemporaryDirectory(dir=g.ROOT,prefix=".guard-after-") as tmp,(g.HERE/'after.log').open("w") as f:
    result=g.probe(Path(tmp).relative_to(g.ROOT),f)
for row in result["cases"]:
    for mode in ["manual","kit"]:
        if (row[mode]=='pass')!=(row['case']=='control'):raise RuntimeError(row)
(g.HERE/'after.json').write_text(json.dumps(result,indent=2)+'\n')

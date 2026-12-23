"""Copy the frozen examples to a standalone Go test corpus, without live inputs."""
from pathlib import Path
import json
here=Path(__file__).resolve().parent
from samples import make
records=[]
for mode,group in json.loads((here/'plan.json').read_text()).items():
    for name,want in group.items():
        x,y=make(mode,name)
        records.append(dict(name=mode+'/'+name,mode=mode,left=x,right=y,want=want))
d=here.parent/'product'/'testdata'
d.mkdir(exist_ok=True)
(d/'cases.json').write_text(json.dumps(records,ensure_ascii=False,indent=2)+'\n')

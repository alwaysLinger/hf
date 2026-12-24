"""Recheck the archived PHP tree and the public M6 guides without overwriting evidence."""
import csv
import hashlib
import os
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from urllib.request import urlopen

root = Path(__file__).resolve().parents[1]
src = Path(os.environ["HYPERF_PHP_HOME"]) / "hyperf"
with (root / "plans/m6/sources.csv").open(encoding="utf-8-sig") as f:
    sources = list(csv.DictReader(f))

def sha(body):
    return hashlib.sha256(body).hexdigest()

def verify_online(item):
    url, digest = item
    if not url.startswith("https://hyperf.wiki/3.1/zh-cn/"):
        raise ValueError(url)
    with urlopen(url, timeout=30) as response:
        if sha(response.read()) != digest:
            raise ValueError("online guide changed: "+url)

online = {}
total = 0
for r in sources:
    name = r["Composer 包"].split("/")[-1]
    files = sorted((src / "src" / name / "src").rglob("*.php"))
    entries = "".join(f"{p.relative_to(src)} {sha(p.read_bytes())}\n" for p in files)
    if len(files) != int(r["源文件数"]) or sha(entries.encode()) != r["源码摘要"]:
        raise ValueError("PHP source changed: "+name)
    total += len(files)
    link = r["在线文档"]
    if sha((src / "docs/zh-cn" / link.split("/")[-1]).read_bytes()) != r["固定 SHA256"]:
        raise ValueError("fixed guide changed: "+link)
    online[link] = r["在线 SHA256"]
with ThreadPoolExecutor(max_workers=6) as pool:
    list(pool.map(verify_online, online.items()))
print(f"Verified {total} PHP sources, {len(sources)} packages and {len(online)} public guides")

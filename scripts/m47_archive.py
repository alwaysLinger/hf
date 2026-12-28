"""Losslessly transport one M47 or M48 evidence set as one Base64/XZ file per trial.

Inside XZ, a JSON manifest names each file, hashes its original bytes and
lists (type, length) for its consecutive chunks. CSV is transposed to separate
unrelated measurements. Grouping the bytes of each integer by significance
lets XZ compress shared high bits and repeated zeroes.
"""
import argparse
import base64
from contextlib import contextmanager
from hashlib import sha256
from itertools import accumulate, islice
import json
import lzma
from pathlib import Path
import re
import struct
import tempfile

BUILD = {"app_sha256", "candidate", "config_sha256", "go", "module", "redis", "sources", "version"}
KEYS = {
    "stock.json": BUILD, "detail.json": BUILD,
    "clocks.json": {"reference", "anchors", "idle_image"},
    "run.json": {"clock_ticks", "disk", "drains", "finished", "gomaxprocs", "images", "ledger",
                 "limits", "mode", "mysql", "platform", "started", "windows"},
}
FILES = set(KEYS) | {"events.csv", "latency.csv", "bursts.csv", "timeline.csv", "samples.csv"}
PHASES = ("pre12", "post12", "post4", "online")
FILES.update(phase + suffix for phase in PHASES for suffix in (".csv", "-queues.csv"))
WATCH = {phase + "-watch.csv" for phase in (*PHASES, "warm")}
WATCH_HEADER = b"seq,start_ns,span_ns,late_ns,cpu_ns,clients,changes,port,present,tx,rx,ambiguous"
CELL = re.compile(rb"-?[0-9]+|pre12|post4|post12|online|offline|redis|idle|wake|stock|detail|"
                  rb"16/0/shop-[0-9]{6}-[0-9]{2}|"
                  rb"c[0-9]+-(stock|detail)-0(?:-(pre12|post4|post12|online)-[0-9]{6}-[0-9]{2})?")
WARM_CELL = re.compile(CELL.pattern + rb"|warm|c[0-9]+-(stock|detail)-0-warm-[0-9]{6}-[0-9]{2}")
SUFFIX = ".xz.b64"
RAW_LIMIT = 24 << 20
FRAME_LIMIT = 32 << 20
VOLUME_LIMIT = 8 << 20
MAX_ROWS = 100_000
MAX_COLUMNS = 128
MAX_CELLS = 2_000_000
MAX_TRIALS = 16


class Layout:
    """M48 is opt-in. Never pick limits from the untrusted archive itself."""

    run_limit = 1 << 20

    def __init__(self, m48):
        self.version = "M48/1" if m48 else "M47/1"
        self.raw = 48 << 20 if m48 else RAW_LIMIT
        self.frame = 64 << 20 if m48 else FRAME_LIMIT
        self.volume = 12 << 20 if m48 else VOLUME_LIMIT
        self.rows = 300_000 if m48 else MAX_ROWS
        self.cells = 4_000_000 if m48 else MAX_CELLS
        self.trials = 21 if m48 else MAX_TRIALS
        self.trial = r"k[0-8]|r(?:[0-9]|1[01])" if m48 else r"[rk](0|[1-9][0-9]?)"
        self.files = FILES | WATCH | {"warm.csv", "warm-queues.csv"} if m48 else FILES
        self.cell = WARM_CELL if m48 else CELL


def check(condition, reason):
    if not condition:
        raise ValueError("trial archive: " + reason)


def validate(name, data, *, run_limit=1 << 20):
    if name.endswith(".csv"):
        end = data.find(b"\n", 0, 8192)
        check(end > 0 and re.fullmatch(rb"[a-z0-9_]+(,[a-z0-9_]+)*\r?", data[:end]), "invalid CSV header")
        data = data[:end]
        if name in WATCH:
            check(data.removesuffix(b"\r") == WATCH_HEADER, "wrong watch header")
    else:
        check(len(data) <= (run_limit if name == "run.json" else 1 << 20), "oversized metadata")
    check(data and re.fullmatch(rb"[ -~\r\n]+", data), "expected ASCII records in " + name)
    check(not re.search(rb"token|secret|password|credential|private[ _-]?key|authorization|"
                        rb"bearer |gh[pousr]_|github_pat_|user[_-]?input|payload|://|@|\\", data.lower()),
          "unexpected sensitive or escaped field in " + name)
    if name in KEYS:
        obj = json.loads(data)
        check(isinstance(obj, dict) and obj.keys() <= KEYS[name], "unexpected metadata in " + name)


def check_text(column, layout, name):
    check(name not in WATCH, "watch requires unsigned integer columns")
    check(all(layout.cell.fullmatch(v) for v in column), "unexpected non-measurement field")


def columns(data, layout, name):
    # The fixtures write rectangular, unquoted records with one consistent line ending.
    eol = b"\r\n" if b"\r" in data else b"\n"
    n, width = data.count(b"\n") - 1, data.split(b"\n", 1)[0].count(b",") + 1
    check(data.endswith(eol) and 0 <= n <= layout.rows and width <= MAX_COLUMNS and
          n * width <= layout.cells and data.count(b",") == (width-1)*(n+1), "invalid CSV dimensions")
    header, *rows = data[:-len(eol)].split(eol)
    check(len(rows) == n and data.count(b"\r") == (n+1 if len(eol) == 2 else 0),
          "mixed line endings")
    yield "header", header + eol
    if not rows:
        return
    fields = [row.split(b",") for row in rows]
    check(all(len(row) == width for row in fields), "inconsistent CSV width")
    for column in zip(*fields):
        if not all(v.isdigit() and len(v) <= 19 and (len(v) == 1 or not v.startswith(b"0")) for v in column):
            check_text(column, layout, name)
            yield "text", b",".join(column)
            continue
        values = list(map(int, column))
        check(max(values) < 1 << 63, "integer outside measurement range")
        # Only absolute clock readings benefit consistently from differencing.
        delta = max(values) >= 10**12
        if delta:
            values = [v - prev for v, prev in zip(values, [0] + values)]
        packed = struct.pack(f"<{n}q", *values)
        yield "delta" if delta else "int", b"".join(packed[i::8] for i in range(8))


def restore(parts, layout, name, remaining):
    kind, header = parts[0]
    check(kind == "header" and header.count(b"\n") == 1 and header.endswith(b"\n") and
          header.count(b",") < MAX_COLUMNS, "bad CSV header")
    if len(parts) == 1:
        return header
    eol = b"\r\n" if header.endswith(b"\r\n") else b"\n"
    width = len(parts)-1
    check(header.count(b",") + 1 == width, "wrong CSV width")
    fields = []
    for kind, data in parts[1:]:
        n = data.count(b",") + 1 if kind == "text" else len(data) // 8
        check(0 < n <= layout.rows and n * width <= layout.cells, "invalid column length")
        if kind == "text":
            fields.append(data.split(b","))
            check_text(fields[-1], layout, name)
        else:
            check(kind in ("int", "delta") and len(data) == n*8, "invalid integer column")
            packed = bytearray(len(data))
            for i in range(8):
                packed[i::8] = data[i*n:(i+1)*n]
            values = struct.unpack(f"<{n}q", packed)
            numbers = accumulate(values) if kind == "delta" else values
            # Packed columns originate only from non-negative signed 64-bit
            # readings. Validate the reconstructed values after differencing.
            column = []
            for v in numbers:
                check(0 <= v < 1 << 63, "integer outside measurement range")
                column.append(str(v).encode())
            fields.append(column)
    # Decimal output can be larger than the packed columns.
    result = bytearray(header)
    for row in zip(*fields, strict=True):
        result.extend(b",".join(row) + eol)
        check(len(result) <= remaining, "oversized CSV")
    return result


def armor(blob):
    encoded = base64.b64encode(blob)
    return b"".join(encoded[i:i+128] + b"\n" for i in range(0, len(encoded), 128))


def children(path, limit):
    entries = list(islice(path.iterdir(), limit+1))
    check(0 < len(entries) <= limit, "unexpected entry count in " + str(path))
    return sorted(entries)


def read(path, budget):
    check(not path.is_symlink() and path.is_file() and path.stat().st_nlink == 1,
          "expected a regular file " + str(path))
    check(0 < path.stat().st_size <= budget, "size limit for " + str(path))
    with path.open("rb") as stream:
        data = stream.read(budget + 1)
    check(0 < len(data) <= budget, "size changed during read")
    return data


def encode(folder, target, layout, *, selected=False):
    entries, payload = [], bytearray()
    remaining = layout.raw
    paths = [folder / name for name in sorted(layout.files)] if selected else children(folder, len(layout.files))
    for path in paths:
        name = path.name
        check(name in layout.files, "unknown file " + name)
        data = read(path, remaining)
        remaining -= len(data)
        validate(name, data, run_limit=layout.run_limit)
        chunks = []
        for kind, block in columns(data, layout, name) if name.endswith(".csv") else [("json", data)]:
            chunks.append((kind, len(block)))
            payload.extend(block)
            check(len(payload) <= layout.frame, "oversized frame")
        entries.append([name, sha256(data).hexdigest(), chunks])
    manifest = json.dumps([layout.version, folder.name, entries]).encode()
    frame = manifest + b"\n" + payload
    check(len(frame) <= layout.frame and len(manifest) <= 65536, "oversized manifest or frame")
    text = armor(lzma.compress(frame, preset=6))
    check(len(text) <= layout.volume, "oversized volume")
    target.write_bytes(text)


def decode(path, folder, layout, *, merge=False):
    text = read(path, layout.volume)
    binary = base64.b64decode(text.replace(b"\n", b""), validate=True)
    check(armor(binary) == text, "invalid Base64 wrapping")
    decoder = lzma.LZMADecompressor(format=lzma.FORMAT_XZ, memlimit=32 << 20)
    try:
        frame = decoder.decompress(binary, max_length=layout.frame + 1)
    except lzma.LZMAError as exc:
        raise ValueError("trial archive: damaged XZ stream") from exc
    check(len(frame) <= layout.frame and decoder.eof and not decoder.unused_data, "invalid XZ stream")
    pos = frame.find(b"\n", 0, 65537)
    check(pos > 0, "missing manifest")
    manifest = json.loads(frame[:pos])
    check(isinstance(manifest, list) and len(manifest) == 3, "malformed manifest")
    version, trial, entries = manifest
    check((version, trial) == (layout.version, folder.name), "wrong volume or version")
    check(isinstance(entries, list) and 0 < len(entries) <= len(layout.files), "bad manifest")
    pos += 1
    folder.mkdir(exist_ok=merge)
    remaining = layout.raw
    for entry in entries:
        check(isinstance(entry, list) and len(entry) == 3, "malformed file entry")
        name, digest, chunks = entry
        check(isinstance(name, str) and name in layout.files and not (folder / name).exists(), "bad file name")
        check(isinstance(chunks, list) and 0 < len(chunks) <= MAX_COLUMNS + 1, "bad chunks")
        parts = []
        for chunk in chunks:
            check(isinstance(chunk, list) and len(chunk) == 2, "malformed chunk entry")
            kind, length = chunk
            check(type(length) is int and 0 <= length <= len(frame) - pos, "invalid chunk length")
            parts.append((kind, frame[pos:pos+length]))
            pos += length
        if name.endswith(".csv"):
            data = restore(parts, layout, name, remaining)
        else:
            check(len(parts) == 1 and parts[0][0] == "json", "invalid JSON entry")
            data = parts[0][1]
        remaining -= len(data)
        check(remaining >= 0 and sha256(data).hexdigest() == digest, "invalid size or digest for " + name)
        validate(name, data, run_limit=layout.run_limit)
        (folder / name).write_bytes(data)
    check(pos == len(frame), "unexpected trailing data")


@contextmanager
def staging(source, dest):
    check(not any(p.is_symlink() for p in (source, dest, *source.parents, *dest.parents)), "symlink")
    source, dest = source.resolve(), dest.resolve()
    check(source.is_dir() and not source.is_relative_to(dest) and not dest.is_relative_to(source),
          "invalid or overlapping directories")
    check(not dest.exists() or (dest.is_dir() and not any(dest.iterdir())), "destination is not empty")
    dest.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=dest.parent) as temp:
        stage = Path(temp) / "validated"
        stage.mkdir()
        yield source, stage
        stage.replace(dest)


def convert(source, dest, unpacking, layout):
    with staging(source, dest) as (source, stage):
        for path in children(source, layout.trials):
            name = path.name.removesuffix(SUFFIX) if unpacking else path.name
            check(re.fullmatch(layout.trial, name), "invalid round")
            if unpacking:
                check(path.name == name + SUFFIX, "invalid volume name")
                decode(path, stage / name, layout)
            else:
                check(path.is_dir() and not path.is_symlink(), "invalid trial directory")
                encode(path, stage / (name + SUFFIX), layout)


def pack(source: Path, dest: Path, *, m48=False):
    convert(source, dest, False, Layout(m48))


def unpack(source: Path, dest: Path, *, m48=False):
    convert(source, dest, True, Layout(m48))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("pack", "unpack"))
    parser.add_argument("source", type=Path)
    parser.add_argument("dest", type=Path)
    parser.add_argument("--m48", action="store_true", help="use the M48 format and its larger trial limits")
    args = parser.parse_args()
    (pack if args.mode == "pack" else unpack)(args.source, args.dest, m48=args.m48)

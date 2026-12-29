"""Losslessly pack or unpack one toolchain's M51 quiet and sync evidence.

Reuse M49's trial and cycle volumes. Split the continuous observer at complete
rows, repeating the header only inside the volumes. The outer manifest binds
the original bytes of every trial, including the entire unsplit observer.
"""
import argparse
from hashlib import file_digest
import json
from pathlib import Path
import re
import tempfile

import m47_archive as codec
import m49_archive as previous
from m47_archive import check

VOLUME_LIMIT = previous.VOLUME_LIMIT
# A 3,648 s run has ~912k frames. Many connections may change in one scan.
OBSERVER_LIMIT = 512 << 20
MAX_FRAMES = 1_500_000
FRAME_ROWS = 65536
FRAME_BYTES = 8 << 20
MAX_PARTS = 65
HEADER = b"seq,wall_ns,mono_ns,span_ns,mono_span_ns,late_ns,cpu_ns,active,changes\n"
CHANGE = rb"[DS][0-9]{1,19}:[0-9]{1,19}:[0-9]{1,19}"
CELL = re.compile(rb"(?:begin|end|" + CHANGE + rb"(?:\|" + CHANGE + rb")*)?")
ROW = re.compile(rb"(?:[0-9]{1,19},){8}" + CELL.pattern + rb"\n")
HEADERS = {
    "bindings.csv": b"id,gen",
    "lifecycle.csv": b"arm,pid,gen,port,peer,open_ns,open_mono_ns,close_ns,close_mono_ns,first_seq,end_seq",
    "sync.csv": b"seq,scheduled_ns,start_ns,end_ns,result",
}
KEYS = {"base", "protocol", "sources", "trial", "load", "profile", "smoke", "pids", "peer", "windows"}
MANIFEST = "manifest.json"


def inventory(root, packed):
    previous.members(root, {"quiet", "sync"} | ({MANIFEST} if packed else set()))
    for load in ("quiet", "sync"):
        check(not (root/load).is_symlink() and (root/load).is_dir(), "invalid load directory")
    smoke = not (root/"sync/k3").exists()
    short = {f"k{i}" for i in range(3 if smoke else 9)}
    extended = {f"r{i}" for i in range(6 if not smoke and (root/"quiet/r2").exists() else 2)}
    for load in ("quiet", "sync"):
        names = short | extended if load == "quiet" and (root/"quiet/r0").exists() else short
        previous.members(root/load, names)
        for name in sorted(names):
            trial = root/load/name
            check(not trial.is_symlink() and trial.is_dir(), "invalid trial directory")
            yield load, name, smoke


def groups(raw, core, load, profile, smoke):
    records, clock = previous.cycles(raw)
    groups = {part: names - codec.WATCH for part, names in records.items()}
    mode = json.loads(codec.read(raw/"run.json", previous.RUN_LIMIT))["mode"]
    data = codec.read(raw/"m51.json", 1 << 20)
    codec.validate("m51.json", data)
    meta = json.loads(data)
    check(isinstance(meta, dict) and meta.keys() == KEYS and meta["trial"] == raw.name
          and meta["profile"] == profile and meta["load"] == load
          and meta["smoke"] is smoke and smoke == (mode == "smoke"), "wrong M51 trial metadata")
    for name in core & HEADERS.keys():
        check(codec.read(raw/name, 48 << 20).split(b"\n", 1)[0].removesuffix(b"\r") == HEADERS[name],
              "wrong header in " + name)
    return groups, clock


def blocks(path):
    check(not path.is_symlink() and path.is_file() and path.stat().st_nlink == 1
          and path.stat().st_size <= OBSERVER_LIMIT, "unsafe or oversized observer")
    with path.open("rb") as stream:
        check(stream.readline(8192) == HEADER, "wrong observer header")
        part = bytearray(HEADER)
        rows, total, frames, ended = 0, len(HEADER), 0, False
        while line := stream.readline(8192):
            total += len(line)
            frames += 1
            check(total <= OBSERVER_LIMIT and frames <= MAX_FRAMES and ROW.fullmatch(line) and not ended
                  and (frames == 1) == line.endswith(b",begin\n"), "invalid observer frame")
            ended = line.endswith(b",end\n")
            if rows == FRAME_ROWS or len(part) + len(line) > FRAME_BYTES:
                yield part
                part, rows = bytearray(HEADER), 0
            part.extend(line)
            rows += 1
        check(ended, "missing observer end")
        yield part


def observer(raw, data, prefix, unpacking, names):
    # One bounded shard at a time keeps the column codec independent of run length.
    layout = previous.Layout(raw.name, names={"observer.csv"})
    layout.raw, layout.frame, layout.volume = FRAME_BYTES, 16 << 20, VOLUME_LIMIT
    layout.rows, layout.cells, layout.cell = FRAME_ROWS, 9*FRAME_ROWS, CELL

    def volume(i):
        check(i < MAX_PARTS, "too many observer volumes")
        part = f"observer-{i:03d}"
        layout.version = prefix + part
        return data/(part + codec.SUFFIX)

    path = raw/"observer.csv"
    with tempfile.TemporaryDirectory(dir=raw if unpacking else data) as work:
        folder = Path(work)/"frames"
        folder.mkdir()
        piece = folder/path.name
        if not unpacking:
            for i, chunk in enumerate(blocks(path)):
                piece.write_bytes(chunk)
                codec.encode(folder, volume(i), layout, selected=True)
            return
        check(0 < len(names) <= MAX_PARTS, "missing or excessive observer volumes")
        with path.open("xb") as stream:
            stream.write(HEADER)
            for i in range(len(names)):
                source = volume(i)
                check(source.name in names, "missing or unexpected observer volume")
                codec.decode(source, folder, layout, merge=True)
                chunk = codec.read(piece, FRAME_BYTES)
                check(chunk.startswith(HEADER) and len(chunk) > len(HEADER) and
                      stream.tell()+len(chunk)-len(HEADER) <= OBSERVER_LIMIT, "invalid observer block")
                stream.write(chunk[len(HEADER):])
                piece.unlink()
        for _ in blocks(path):
            pass


def trial(raw, data, load, smoke, unpacking):
    name = raw.name
    profile = "ABCBCACAB"[int(name[1:])] if name.startswith("k") else "C"
    core = previous.CORE | {"m51.json"}
    if load == "sync":
        core.add("sync.csv")
    if profile == "C":
        core.update({"bindings.csv", "lifecycle.csv"})
    prefix = f"M51/1/{load}/{name}/"
    volumes = set()
    if unpacking:
        limit = 1 + len(previous.METRICS) + previous.MAX_CYCLES + MAX_PARTS
        volumes = {p.name for p in codec.children(data, limit)}
    else:
        data.mkdir(parents=True)

    def transfer(folder, part, names, clock=""):
        layout = previous.Layout(name, part, names, clock)
        layout.version = prefix + part + "/" + clock
        layout.volume = VOLUME_LIMIT
        path = data/(part + codec.SUFFIX)
        if unpacking:
            check(path.name in volumes, "missing volume " + path.name)
            volumes.remove(path.name)
            codec.decode(path, folder, layout, merge=part in previous.METRICS)
        else:
            codec.encode(folder, path, layout, selected=True)

    if unpacking:
        raw.parent.mkdir(exist_ok=True)
        transfer(raw, "core", core)
        previous.members(raw, core)
    cycles, clock = groups(raw, core, load, profile, smoke)
    if not unpacking:
        transfer(raw, "core", core)
    for part, names in (previous.METRICS | cycles).items():
        folder = raw/part if part in cycles else raw
        if unpacking:
            transfer(folder, part, names, clock)
        if part in cycles:
            previous.members(folder, names)
        if not unpacking:
            transfer(folder, part, names, clock)
    expected = core | previous.ROOT | cycles.keys()
    if profile == "C":
        observer(raw, data, prefix+clock+"/", unpacking, volumes)
        expected.add("observer.csv")
    else:
        check(not volumes, "unexpected volume")
    previous.members(raw, expected)


def convert(source, dest, unpacking):
    with codec.staging(Path(source), Path(dest)) as (source, stage):
        raw, data = (stage, source) if unpacking else (source, stage)
        if unpacking:
            expected = codec.read(data/MANIFEST, 1 << 20)
        for load, name, smoke in inventory(source, unpacking):
            trial(raw/load/name, data/load/name, load, smoke, unpacking)
        # No paths from the manifest are ever opened.
        files = {}
        for path in raw.rglob("*"):
            if path.is_file():
                with path.open("rb") as stream:
                    files[path.relative_to(raw).as_posix()] = file_digest(stream, "sha256").hexdigest()
        manifest = (json.dumps({"format": "M51/1", "sha256": files}, sort_keys=True, indent=2)+"\n").encode()
        if unpacking:
            check(manifest == expected, "wrong M51 manifest or trial bytes")
        else:
            (data/MANIFEST).write_bytes(manifest)


def pack(raw, data):
    convert(raw, data, False)


def unpack(data, raw):
    convert(data, raw, True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("pack", "unpack"))
    parser.add_argument("source", type=Path)
    parser.add_argument("dest", type=Path)
    args = parser.parse_args()
    (pack if args.mode == "pack" else unpack)(args.source, args.dest)

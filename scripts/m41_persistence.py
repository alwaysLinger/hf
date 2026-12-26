"""Window-boundary observations for the disposable M41 Redis 8 server."""
import json
import re
import subprocess

EVENTS = ("aof-write", "aof-write-alone", "aof-write-pending-fsync",
          "aof-write-active-child", "aof-fsync-always")
COUNTERS = ("server_time_usec", "aof_enabled", "aof_current_size", "aof_pending_bio_fsync",
            "aof_delayed_fsync", "aof_rewrites", "aof_rewrite_in_progress")


def _cli(cid, commands):
    # One connection per invocation. Never persist the raw INFO output.
    return subprocess.check_output(
        ["docker", "exec", "-i", cid, "redis-cli", "--json"],
        input="\n".join(commands) + "\n", text=True, timeout=15,
    ).splitlines()


def _micros(reply):
    seconds, fraction = reply
    return int(seconds) * 1_000_000 + int(fraction)


def snapshot(cid, *, probe=False):
    """Use probe=True only after a load window, outside measured requests."""
    lines = _cli(cid, ["CONFIG GET appendonly appendfsync auto-aof-rewrite-percentage latency-monitor-threshold",
                       *("LATENCY HISTORY " + event for event in EVENTS),
                       "INFO server persistence"])
    # redis-cli --json renders INFO verbatim, unlike CONFIG GET and HISTORY.
    config = json.loads(lines[0])
    info = dict(line.split(":", 1) for line in lines[1+len(EVENTS):] if ":" in line)
    fields = ("appendonly", "appendfsync", "auto-aof-rewrite-percentage", "latency-monitor-threshold")
    data = {name: config[name] for name in fields}
    data.update({key: info[key] for key in ("redis_version", "run_id", "aof_last_write_status")})
    data.update({key: int(info[key]) for key in COUNTERS})
    data["history"] = {event: json.loads(lines[i]) for i, event in enumerate(EVENTS, 1)}
    data["waitaof_us"] = None
    if probe and data["appendfsync"] == "everysec":
        # WAITAOF tracks the last write on THIS connection. The server TIME
        # interval includes scheduling and the wait for a local fsync cycle,
        # not just fdatasync. Do not add it to a job or to its ACK latency.
        replies = _cli(cid, ["SET m41:fsync-probe 1", "TIME", "WAITAOF 1 0 3000", "TIME"])
        ok, start, ack, end = map(json.loads, replies)
        if ok != "OK" or ack != [1, 0]:
            raise ValueError("M41: local Redis fsync not confirmed")
        data["waitaof_us"] = _micros(end) - _micros(start)
    return data


def validate(before, after, policy):
    """Validate a non-empty write window. Reset the baseline after restarting Redis."""
    if policy not in ("everysec", "no"):
        raise ValueError("M41: unsupported appendfsync policy")
    for point in (before, after):
        if (not isinstance(point, dict) or point.get("appendonly") != "yes"
                or point.get("appendfsync") != policy or point.get("latency-monitor-threshold") != "1"
                or point.get("auto-aof-rewrite-percentage") != "0"
                or point.get("aof_enabled") != 1 or point.get("aof_last_write_status") != "ok"
                or not re.fullmatch(r"8\.\d+\.\d+", str(point.get("redis_version")))
                or not re.fullmatch("[0-9a-f]{40}", str(point.get("run_id")))):
            raise ValueError("M41: Redis AOF configuration or status mismatch")
        if any(type(point.get(k)) is not int or point[k] < 0 for k in COUNTERS):
            raise ValueError("M41: invalid Redis persistence counter")
        history = point.get("history")
        if not isinstance(history, dict) or set(history) != set(EVENTS):
            raise ValueError("M41: missing Redis latency histories")
        for samples in history.values():
            if not isinstance(samples, list) or len(samples) > 160:
                raise ValueError("M41: invalid Redis latency history")
            last = 0
            for sample in samples:
                if (not isinstance(sample, list) or len(sample) != 2
                        or any(type(n) is not int for n in sample)
                        or not last < sample[0] <= point["server_time_usec"] // 1_000_000
                        or sample[1] < 1):
                    raise ValueError("M41: invalid Redis latency sample")
                last = sample[0]
    if (before["run_id"] != after["run_id"] or before["redis_version"] != after["redis_version"]
            or before["server_time_usec"] >= after["server_time_usec"]
            or before["aof_delayed_fsync"] > after["aof_delayed_fsync"]
            or before["aof_rewrites"] != after["aof_rewrites"]
            or before["aof_rewrite_in_progress"] or after["aof_rewrite_in_progress"]
            or before["aof_current_size"] >= after["aof_current_size"]):
        raise ValueError("M41: AOF growth, process or rewrite boundary mismatch")
    wait = after.get("waitaof_us")
    if (before.get("waitaof_us") is not None
            or (policy == "everysec" and (type(wait) is not int or wait <= 0))
            or (policy == "no" and wait is not None)):
        raise ValueError("M41: misplaced or missing local fsync probe")

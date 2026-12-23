"""Run a disposable etcd member and, optionally, one standalone ZooKeeper."""
import os
import signal
import socket
import subprocess
import sys
import time
from pathlib import Path

root = Path(sys.argv[1]).resolve()
children = []
ports = set()


def allocate():
    while True:
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
            if port not in ports:
                ports.add(port)
                return port


def start(name, port, *args):
    log = root / (name + ".log")
    with log.open("wb") as stream:
        child = subprocess.Popen(args, cwd=root, stdout=stream, stderr=stream)
    children.append(child)
    for _ in range(300):
        if child.poll() is not None:
            break
        try:
            with socket.create_connection(("127.0.0.1", port), timeout=0.2):
                return
        except OSError:
            time.sleep(0.05)
    raise RuntimeError(log.read_text(errors="replace")[-1100:])


def stop(*_):
    raise SystemExit(130)


signal.signal(signal.SIGTERM, stop)
try:
    port = allocate()
    url = f"http://127.0.0.1:{port}"
    peer = f"http://127.0.0.1:{allocate()}"
    os.environ["M5_CONFIG_ETCD"] = url
    start("etcd", port, "./etcd", "--name=m5", "--data-dir=data",
          "--listen-client-urls=" + url, "--advertise-client-urls=" + url,
          "--listen-peer-urls=" + peer, "--initial-advertise-peer-urls=" + peer,
          "--initial-cluster=m5=" + peer)
    if libs := os.environ.get("M5_CONFIG_ZK_LIBS"):
        port = allocate()
        os.environ["M5_CONFIG_ZK"] = f"http://127.0.0.1:{port}"
        cfg = root / "zoo.cfg"
        cfg.write_text(f"dataDir={root}/zk\nclientPort={port}\n"
                       "clientPortAddress=127.0.0.1\nadmin.enableServer=false\n")
        start("zk", port, "java", "-Xmx128m", "-XX:ActiveProcessorCount=2",
              "-cp", libs, "org.apache.zookeeper.server.quorum.QuorumPeerMain", str(cfg))
    subprocess.run(["go", "test", "-race", "-count=1", "-v", "-timeout=90s",
                    "-skip", "^TestLive(Nacos|Apollo)$" if libs else "^TestLive(Nacos|Apollo|ZooKeeper)$",
                    "./src/configcenter"], check=True)
finally:
    for child in reversed(children):
        if child.poll() is None:
            child.terminate()
        try:
            child.wait(7)
        except subprocess.TimeoutExpired:
            child.kill()
            child.wait()

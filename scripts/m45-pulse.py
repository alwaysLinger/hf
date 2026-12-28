"""Three independent samplers on the loopback test host. No application data."""
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
import socket
import sys
import threading
import time

PERIOD = 10_000_000


def sample(kind, port, ready, stop, stream, lock):
    with ExitStack() as stack:
        if port:
            client = stack.enter_context(socket.create_connection(("127.0.0.1", port), timeout=5))
            client.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
            file = stack.enter_context(client.makefile("rb"))
        ready.wait(timeout=15)
        while not stop.is_set():
            start, wall = time.monotonic_ns(), time.time_ns()
            if port:
                client.sendall(b"*1\r\n$4\r\nPING\r\n")
                if file.readline(32) != b"+PONG\r\n":
                    raise ValueError("M45: PING failed")
                length = time.monotonic_ns()-start
            else:
                # Only count time after the target wakeup as a stall.
                time.sleep(PERIOD/1e9)
                wall += PERIOD
                length = max(0, time.monotonic_ns()-start-PERIOD)
            with lock:
                stream.write(f"{kind},{wall},{length}\n")
            if port:
                stop.wait(max(0, PERIOD-(time.monotonic_ns()-start))/1e9)


def main(busy, idle, path):
    stop, ready, lock = threading.Event(), threading.Barrier(4), threading.Lock()
    with open(path, "x") as stream, ThreadPoolExecutor(max_workers=3) as pool:
        stream.write("source,start_ns,elapsed_ns\n")
        tasks = [pool.submit(sample, kind, port, ready, stop, stream, lock)
                 for kind, port in (("redis", busy), ("idle", idle), ("wake", None))]
        try:
            ready.wait(timeout=15)
            print("ready", flush=True)
            sys.stdin.readline()
        finally:
            stop.set()
        for task in tasks:
            task.result()


if __name__ == "__main__":
    if len(sys.argv) == 5:
        PERIOD = int(sys.argv[4])
        if PERIOD not in (10_000_000, 20_000_000):
            raise ValueError("unexpected probe period")
    main(int(sys.argv[1]), int(sys.argv[2]), sys.argv[3])

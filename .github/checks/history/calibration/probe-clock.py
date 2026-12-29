"""Compare the Go application clock and the Python M53 observer on one host."""
import subprocess
import sys

from m53_observer import stamp


def compare(binary):
    low, high, width = None, None, 0
    with subprocess.Popen([binary, "-test.run=^TestM53Clock$", "-test.timeout=15s"],
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE) as go:
        try:
            for i in range(128):
                before = stamp()
                go.stdin.write(bytes([i]))
                go.stdin.flush()
                received, *app = map(int, go.stdout.readline().split())
                after = stamp()
                if received != i or not before[2] <= app[0] <= app[2] <= after[0]:
                    raise ValueError("Go monotonic reading outside Python request/reply interval")
                for left, wall, right in (before, app, after):
                    width = max(width, right-left)
                    low = min(low, wall-right) if low is not None else wall-right
                    high = max(high, wall-left) if high is not None else wall-left
            if go.stdout.read() != b"PASS\n" or go.wait() != 0:
                raise ValueError("clock child failed")
        finally:
            if go.poll() is None:
                go.kill()
    print(f"M53 monotonic 128/128 enclosed, maximum bracket {width} ns, offset spread {high-low} ns")
    if high-low > 1_000_000:
        raise ValueError("cross-process offset spread exceeded 1 ms")


if __name__ == "__main__":
    compare(sys.argv[1])

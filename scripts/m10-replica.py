"""Run a real, private MySQL GTID pair. No pre-existing server is configured."""
import contextlib
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
import time

base = Path(os.getenv("M10_MYSQL_BASE", "/usr")).resolve()
env = dict(os.environ, LD_LIBRARY_PATH=str(base / "lib/x86_64-linux-gnu"))
root = secrets.token_hex(18)
password = secrets.token_hex(18)
replication = secrets.token_hex(12)
os.umask(0o077)


def sql(port, query):
    result = subprocess.run([base / "bin/mysql", "--no-defaults", "-uhf_probe", "--protocol=TCP", "-h127.0.0.1",
                             f"-P{port}", "-BN"],
                            env=dict(env, MYSQL_PWD=password), input=query, capture_output=True,
                            text=True, timeout=8)
    if result.returncode:
        message = result.stderr
        for key in (root, password, replication):
            message = message.replace(key, "***")
        raise RuntimeError(message.strip())
    return result.stdout.strip()


@contextlib.contextmanager
def server(directory, port, server_id):
    directory.mkdir()
    opts = [base / "sbin/mysqld", "--no-defaults", f"--basedir={base}", f"--datadir={directory}/db",
            "--socket=", f"--pid-file={directory}/pid", f"--port={port}",
            "--bind-address=127.0.0.1", "--skip-name-resolve", "--mysqlx=OFF", "--secure-file-priv=NULL",
            "--innodb-buffer-pool-size=64M", "--max-connections=25", f"--server-id={server_id}",
            "--gtid-mode=ON", "--enforce-gtid-consistency=ON", "--log-bin=bin", "--relay-log=relay",
            f"--log-error={directory}/server.log"]
    subprocess.run(opts + ["--initialize-insecure"], cwd=directory, env=env, check=True, timeout=90)
    init = directory / "setup.sql"
    init.write_text(f"""SET SESSION sql_log_bin=0;
ALTER USER 'root'@'localhost' IDENTIFIED BY '{root}';
CREATE DATABASE m10;
CREATE USER 'hf_probe'@'127.0.0.1' IDENTIFIED BY '{password}';
GRANT ALL ON m10.* TO 'hf_probe'@'127.0.0.1';
GRANT SYSTEM_VARIABLES_ADMIN ON *.* TO 'hf_probe'@'127.0.0.1';
""")
    with init.open("a") as setup:
        if server_id == 101:
            setup.write(f"CREATE USER 'hf_repl'@'127.0.0.1' IDENTIFIED BY '{replication}';\n")
            setup.write("GRANT REPLICATION SLAVE ON *.* TO 'hf_repl'@'127.0.0.1';\n")
        else:
            setup.write("GRANT REPLICATION_SLAVE_ADMIN ON *.* TO 'hf_probe'@'127.0.0.1';\n")
            setup.write("SET GLOBAL super_read_only=ON;\n")
    proc = subprocess.Popen(opts + [f"--init-file={init}"], cwd=directory, env=env)
    try:
        for _ in range(200):
            if proc.poll() is not None:
                for line in (directory / "server.log").read_text().splitlines():
                    if "[ERROR]" in line:
                        print(line.replace(root, "***").replace(password, "***").replace(replication, "***"))
                raise RuntimeError("private mysqld failed to start")
            if (directory / "pid").exists():
                try:
                    if sql(port, "SELECT @@server_id") == str(server_id):
                        break
                except RuntimeError:
                    pass
            time.sleep(.1)
        else:
            raise TimeoutError("mysqld startup")
        init.unlink()
        yield
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=20)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()


def run(tmp):
    with socket.socket() as a, socket.socket() as b:
        # Sequential toolchains can encounter TIME_WAIT from the previous pair.
        # This still refuses a port held by an active TCP listener.
        for sock, port in ((a, 14306), (b, 14307)):
            sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            sock.bind(("127.0.0.1", port))
            sock.listen()
    with server(tmp / "primary", 14306, 101), server(tmp / "replica", 14307, 102):
        sql(14307, f"""CHANGE REPLICATION SOURCE TO SOURCE_HOST='127.0.0.1', SOURCE_PORT=14306,
                SOURCE_USER='hf_repl', SOURCE_PASSWORD='{replication}', GET_SOURCE_PUBLIC_KEY=1,
                SOURCE_AUTO_POSITION=1, SOURCE_CONNECT_RETRY=1;
            START REPLICA;""")
        subprocess.run(["go", "test", "-mod=readonly", "-race", "-count=1", "-v",
                        "./src/database", "-run", "^TestLiveReplica$"],
                       check=True, timeout=240, env=dict(os.environ, M10_REPLICA="1", M22_SWITCH="1",
                                                        M10_REPLICA_PASSWORD=password))


if __name__ == "__main__":
    if os.geteuid() == 0:
        raise SystemExit("run this disposable pair as an unprivileged user")
    with tempfile.TemporaryDirectory() as work:
        run(Path(work))

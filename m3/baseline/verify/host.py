"""Isolated loopback hosts. Never write to the user's PHP installation."""
import contextlib, http.client, os, pathlib, shutil, socket, subprocess, time, email.parser, signal
Path = pathlib.Path
BASE = Path(__file__).resolve().parent
ROOT = BASE.parent
HOME = Path(os.environ.get("HYPERF_PHP_HOME", "/tmp/hfphp-app")).resolve()
PHP = str(HOME/"bin/php")
PHP_FLAGS = [PHP, "-d", "swoole.use_shortname=Off"]
AUTOLOAD = str(HOME/"root/vendor/autoload.php")

def prepare_php(target):
    src = HOME/"root"
    for f in ["composer.lock", "composer.json"]:
        if (src/f).read_bytes() != (BASE/"php-runtime"/f).read_bytes():
            raise ValueError("unexpected dependency file: "+f)
    shutil.copytree(BASE/"php", target)
    (target/"runtime").mkdir()
    for f in ["composer.lock", "composer.json", "config/config.php", "config/container.php",
              "config/autoload/annotations.php", "config/autoload/logger.php", "bin/hyperf.php"]:
        (target/f).parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(src/f, target/f)
    shutil.copytree(src/"vendor", target/"vendor", symlinks=False)
    return target

@contextlib.contextmanager
def server(cmd, wd, trace, out):
    with socket.socket() as s:
        s.bind(("127.0.0.1",0))
        port = s.getsockname()[1]
    env = dict(os.environ, PORT=str(port), TRACE_FILE=str(trace), APP_ENV="dev", SCAN_CACHEABLE="false")
    with open(out,"wb") as log:
        p = subprocess.Popen(cmd, cwd=wd, stdout=log, stderr=subprocess.STDOUT, env=env)
        try:
            for _ in range(400):
                if p.poll() is not None: break
                try:
                    with socket.create_connection(("127.0.0.1",port),0.3): pass
                except OSError:
                    time.sleep(0.05)
                    continue
                yield port
                if p.poll() is not None: raise RuntimeError("host exited early")
                return
            raise RuntimeError(Path(out).read_text()[-2300:])
        finally:
            if p.poll() is None:
                p.terminate()
                try: p.wait(timeout=4)
                except subprocess.TimeoutExpired:
                    p.kill()
                    p.wait()
                    raise RuntimeError("host did not exit before timeout")
                acceptable=(0,-signal.SIGTERM) if cmd[0]==PHP else (0,)
                if p.returncode not in acceptable:
                    raise RuntimeError("bad host exit: "+str(p.returncode)+"\n"+Path(out).read_text()[-1000:])
                trace.with_suffix(".exit").write_text(str(p.returncode))

def fetch(port, spec):
    key, method, path, mode = spec
    if method=="HEAD":
        # http.client intentionally hides any bytes in a HEAD body.
        with socket.create_connection(("127.0.0.1",port),6) as wire:
            wire.sendall(f"HEAD {path} HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\nX-Id: {key}\r\nX-Mode: {mode}\r\nConnection: close\r\n\r\n".encode("ascii"))
            raw=bytearray()
            while chunk:=wire.recv(16384):
                raw.extend(chunk)
            start,rest=bytes(raw).split(b"\r\n",1)
            head,body=rest.split(b"\r\n\r\n",1)
            headers=email.parser.BytesHeaderParser().parsebytes(head+b"\r\n\r\n")
            return dict(status=int(start.split()[1]),body=body.decode(),id=headers["X-Id"],outer=headers["X-Outer"])
    c = http.client.HTTPConnection("127.0.0.1",port, timeout=6)
    try:
        c.request(method,path,headers={"X-Id":key,"X-Mode":mode,"Connection":"close"})
        r=c.getresponse()
        return dict(status=r.status,body=r.read().decode(),id=r.getheader("X-Id"),outer=r.getheader("X-Outer"))
    finally:
        c.close()

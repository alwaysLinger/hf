"""Start an isolated RustFS server, presign a disposable object and run Go tests."""
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import time
import boto3
from botocore.config import Config


def run():
    endpoint = "http://127.0.0.1:19176"
    access, secret = secrets.token_hex(10), secrets.token_hex(20)
    binary = Path(os.environ["M6_RUSTFS_BIN"]).resolve(strict=True)
    package = Path(__file__).resolve().parents[3]
    with tempfile.TemporaryDirectory(prefix="hf-object-") as tmp:
        env = dict(PATH=os.environ["PATH"], HOME=tmp, RUSTFS_ACCESS_KEY=access,
                   RUSTFS_SECRET_KEY=secret, RUSTFS_CONSOLE_ENABLE="false",
                   RUSTFS_ADDRESS="127.0.0.1:19176", RUSTFS_OBS_LOG_DIRECTORY=tmp)
        volume = Path(tmp) / "objects"
        volume.mkdir()
        server = subprocess.Popen([binary, "server", volume], cwd=tmp, env=env,
                                  stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            # Never write signed URLs to the console, repository or a test report.
            s3 = boto3.client("s3", endpoint_url=endpoint, region_name="us-east-1",
                              aws_access_key_id=access, aws_secret_access_key=secret,
                              config=Config(signature_version="s3v4", proxies={},
                                            retries={"max_attempts": 0}, connect_timeout=1))
            for _ in range(80):
                if server.poll() is not None:
                    raise RuntimeError("RustFS startup failed")
                try:
                    s3.list_buckets()
                    break
                except Exception:
                    time.sleep(.25)
            else:
                raise RuntimeError("RustFS readiness timeout")
            bucket = "hf-" + secrets.token_hex(8)
            s3.create_bucket(Bucket=bucket)
            params = dict(Bucket=bucket, Key="orders/1.txt")
            urls = {method: s3.generate_presigned_url(method.lower() + "_object",
                                                      Params=params, ExpiresIn=300)
                    for method in ("PUT", "GET", "DELETE")}
            print("S3 endpoint", subprocess.check_output([binary, "--version"],
                  text=True).splitlines()[0], "boto3", boto3.__version__, flush=True)
            subprocess.run(["go", "test", "-race", "-count=1", "-v", "./elasticsearch",
                            "./elasticsearch/projection", "./filesystem"], cwd=package,
                           env=dict(os.environ, M6_OBJECT_URLS=json.dumps(urls)), check=True)
            if s3.list_objects_v2(Bucket=bucket)["KeyCount"]:
                raise RuntimeError("object not removed")
        finally:
            server.terminate()
            try:
                server.wait(timeout=10)
            except subprocess.TimeoutExpired:
                server.kill()
                server.wait()


if __name__ == "__main__":
    run()

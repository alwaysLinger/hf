"""One application binary, three commands, a real HTTP request and a repeated relay."""
import http.client
import json
import select
import subprocess
import sys

app = sys.argv[1]
order = dict(id="9007199254741105", tenant="demo", note="跨阶段验证",
             amount="1234567890123456.7890", placed_at="2024-02-29 23:59:59.123456",
             payload={"source":"ci"}, version=1)
event = "order:" + order["id"] + ":1"

def expect(actual, wanted):
    if actual != wanted:
        raise ValueError((actual, wanted))

def cli(*args):
    raw = subprocess.check_output([app,*args], text=True, timeout=12)
    return json.loads(raw)["status"]

with subprocess.Popen([app, "serve", "127.0.0.1:0"], stdout=subprocess.PIPE, text=True) as server:
    try:
        if not select.select([server.stdout],[],[],12)[0]:
            raise TimeoutError("HTTP listener")
        host = server.stdout.readline().strip().split()[-1]
        if not host.startswith("127.0.0.1:"):
            raise RuntimeError(host)
        for status in (201, 200):
            connection = http.client.HTTPConnection(host,timeout=8)
            try:
                connection.request("POST", "/orders", json.dumps(order).encode(), {"Content-Type":"application/json"})
                response = connection.getresponse()
                body = json.loads(response.read())
                expect(response.status,status)
                expect(body["id"],order["id"])
            finally:
                connection.close()
        expect(cli("relay",event),"published")
        expect(cli("relay",event),"already_published")
        expect(cli("consume"),"applied")
        expect(cli("consume"),"empty")
    finally:
        if server.poll() is None:
            server.terminate()
        try:
            server.wait(8)
        except subprocess.TimeoutExpired:
            server.kill()
            raise
    expect(server.returncode,0)
print("shop: HTTP 201/200, relay published/already_published, consume applied/empty, exit 0")

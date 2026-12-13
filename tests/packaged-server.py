"""Isolated Linux smoke test for a production ELF, with a simulated TOS gateway."""
import http.client
import http.server
import json
import os
from pathlib import Path
import signal
import socket
import sys
import threading
import urllib.parse


SHARES = ["/Volume1/video", "/Volume2/backups"]
DATA = b"sample content\n"


def item(name, kind):
    return dict(name=Path(name).name, path=name, f_type=kind, size=len(DATA), m_time_stamp=1620000000)


class Gateway(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        if self.headers.get("X-Csrf-Token") != "fake" or "TMSESSNAME=fixture" not in self.headers.get("Cookie", ""):
            self.send_error(401)
            return
        url = urllib.parse.urlparse(self.path)
        query = urllib.parse.parse_qs(url.query)
        path = query.get("path", [""])[0]
        if url.path == "/v2/fileManage/homeList":
            data = [item(p, "folder") for p in SHARES]
        elif url.path == "/v2/fileManage/folderInfoAll":
            data = item(path, "folder" if path in SHARES else "file")
        elif url.path == "/v2/fileManage/list" and path in SHARES:
            data = dict(total=1, data=[item(path + "/clip.mkv", "file")])
        elif url.path == "/v2/fileManage/fileDownload" and query["paths"][0] in [p + "/clip.mkv" for p in SHARES]:
            self.send_response(200)
            self.send_header("Content-Type", "application/octet-stream")
            self.send_header("Content-Length", str(len(DATA)))
            self.end_headers()
            self.wfile.write(DATA)
            return
        else:
            self.send_error(404)
            return
        body = json.dumps(dict(is_login=True, code=True, code_num=0, data=data)).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def call(endpoint, payload, auth=True):
    conn = http.client.HTTPConnection("localhost", timeout=10)
    conn.sock = socket.socket(socket.AF_UNIX)
    conn.sock.settimeout(10)
    conn.sock.connect(listener.getsockname())
    headers = {"Content-Type": "application/json"}
    if auth:
        headers.update({"Cookie": "TMSESSNAME=fixture; X-Csrf-Token=fake", "X-Csrf-Token": "fake"})
    conn.request("POST", "/v2/proxy/space-analyzer/api/" + endpoint, json.dumps(payload), headers)
    res = conn.getresponse()
    body = json.loads(res.read())
    conn.close()
    assert res.status == (200 if auth else 401), (endpoint, res.status, body)
    return body


if __name__ == "__main__":
    if sys.platform != "linux" or os.getuid() == 0 or os.getenv("SPACE_TEST_CONTAINER") != "1":
        sys.exit("Use an isolated unprivileged Linux container with no external network")
    with socket.socket(socket.AF_UNIX) as listener:
        listener.bind("/tmp/test-%s.sock" % os.getpid())
        listener.listen()
        pid = os.fork()
        if not pid:
            os.dup2(listener.fileno(), 3)
            os.set_inheritable(3, True)
            os.environ.update(LISTEN_PID=str(os.getpid()), LISTEN_FDS="1")
            os.execl(sys.argv[1], "space-analyzer")
        try:
            with http.server.ThreadingHTTPServer(("127.0.0.1", 8181), Gateway) as gateway:
                threading.Thread(target=gateway.serve_forever, daemon=True).start()
                call("browse", {}, auth=False)
                roots = call("browse", {})
                assert sorted(r["path"] for r in roots) == SHARES
                job = dict(id=call("start", dict(paths=SHARES))["id"])
                scan = call("run", job)
                assert scan["total"] == len(DATA) * 2 and scan["errors"] == 0, scan
                comparison = call("compare", job)
                assert comparison["groups"] == 1 and comparison["redundant"] == len(DATA), comparison
                view = call("view", dict(**job, query=dict(mode="duplicates")))
                assert view["rowCount"] == 2
                gateway.shutdown()
        finally:
            os.kill(pid, signal.SIGTERM)
            _, status = os.waitpid(pid, 0)
        assert status == 0, status
        print("PASS production server", sys.argv[1], "UID", os.getuid(),
              "inherited socket, login rejection, two simulated shares, file download and duplicate group")

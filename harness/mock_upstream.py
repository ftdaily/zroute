"""Local mock HTTP upstream server for ZRoute Phase 0 golden replay harness."""
import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Any


class MockUpstreamServer:
    def __init__(self) -> None:
        self._routes: dict[str, dict[str, Any]] = {}
        self._lock = threading.Lock()
        server = self

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self) -> None:  # noqa: N802
                length = int(self.headers.get("Content-Length", "0"))
                _ = self.rfile.read(length) if length > 0 else b""
                with server._lock:
                    spec = server._routes.get(self.path)
                if spec is None:
                    self.send_response(404)
                    self.end_headers()
                    self.wfile.write(b'{"error":"mock route not registered"}')
                    return

                mock = spec["mock_upstream"]
                self.send_response(int(mock.get("status", 200)))
                for k, v in mock.get("headers", {}).items():
                    self.send_header(k, str(v))
                self.end_headers()

                if "sse_events" in mock:
                    for ev in mock["sse_events"]:
                        self.wfile.write(ev.encode("utf-8"))
                        self.wfile.flush()
                else:
                    payload = json.dumps(mock.get("body", {})).encode("utf-8")
                    self.wfile.write(payload)

            def log_message(self, format: str, *args: Any) -> None:
                return

        self._httpd = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.port = self._httpd.server_address[1]
        self._thread = threading.Thread(target=self._httpd.serve_forever, daemon=True)
        self._thread.start()

    def register(self, path: str, fixture: dict[str, Any]) -> None:
        with self._lock:
            self._routes[path] = fixture

    def url(self, path: str) -> str:
        return f"http://127.0.0.1:{self.port}{path}"

    def close(self) -> None:
        self._httpd.shutdown()
        self._httpd.server_close()

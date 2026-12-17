"""Receives the webhook deliveries of the MLflow test servers.

A POST to any path is recorded and answered with 200 at once: MLflow sends a
delivery that fails again and again, which takes about seven seconds. A GET
of the same path returns what was recorded for it, oldest first, as a JSON
list. A query counts for neither. Each test uses a path of its own, so nothing
is ever cleared.

The body is returned in base64, because the signature of a delivery is over
its exact bytes.
"""

import base64
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = 8080

recorded = {}


class Receiver(BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        delivery = {
            "method": self.command,
            "headers": {name.lower(): value for name, value in self.headers.items()},
            "body": base64.b64encode(body).decode("ascii"),
        }
        recorded.setdefault(self.without_query(), []).append(delivery)
        self.answer({})

    def do_GET(self):
        self.answer(recorded.get(self.without_query(), []))

    def without_query(self):
        return self.path.partition("?")[0]

    def answer(self, value):
        content = json.dumps(value).encode("utf-8")
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(content)))
        self.end_headers()
        self.wfile.write(content)


if __name__ == "__main__":
    ThreadingHTTPServer(("0.0.0.0", PORT), Receiver).serve_forever()

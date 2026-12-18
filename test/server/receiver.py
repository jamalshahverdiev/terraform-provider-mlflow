"""Receives what the MLflow test servers send out: webhook deliveries, and the
calls of the AI Gateway to a model.

A POST to any path is recorded and answered with 200 at once: MLflow sends a
delivery that fails again and again, which takes about seven seconds. A GET
of the same path returns what was recorded for it, oldest first, as a JSON
list. A query counts for neither. Each test uses a path of its own, so nothing
is ever cleared.

The body is returned in base64, because the signature of a delivery is over
its exact bytes.

The answer to a POST is a chat completion in the shape of the OpenAI API. A
webhook delivery does not look at it. A gateway endpoint whose secret has
this receiver for its `api_base` is called through the server, which sends
the request here with the value of the secret in its headers and passes the
answer on: the tests of a secret read those headers.
"""

import base64
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = 8080

COMPLETION = {
    "id": "chatcmpl-receiver",
    "object": "chat.completion",
    "created": 0,
    "model": "receiver",
    "choices": [
        {
            "index": 0,
            "message": {"role": "assistant", "content": "received"},
            "finish_reason": "stop",
        }
    ],
    "usage": {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
}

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
        self.answer(COMPLETION)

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

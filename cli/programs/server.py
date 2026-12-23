# Answers each request with a new value from every generator of Python's.
import http.server, json, random, secrets, ssl, uuid
own = random.Random()
make = {
    "secrets.token_hex": lambda: secrets.token_hex(16),
    "uuid.uuid4": lambda: str(uuid.uuid4()),
    "ssl.RAND_bytes": lambda: ssl.RAND_bytes(16).hex(),
    "random.random": random.random,
    "random.Random()": own.random,
}
class Answer(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        body = json.dumps({name: one() for name, one in make.items()}).encode()
        self.send_response(200); self.send_header("content-length", str(len(body))); self.end_headers(); self.wfile.write(body)
    def log_message(self, *_): pass
http.server.ThreadingHTTPServer(("127.0.0.1", 8080), Answer).serve_forever()

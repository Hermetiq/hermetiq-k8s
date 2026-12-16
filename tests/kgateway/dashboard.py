"""Check the gRPC-web request as it arrives at the dashboard's HTTP/1 backend."""
from http.server import BaseHTTPRequestHandler, HTTPServer


class Dashboard(BaseHTTPRequestHandler):
    def do_POST(self):
        if (self.path != "/grpc/fixture.Dashboard/Read"
                or self.request_version != "HTTP/1.1"
                or self.headers.get("Content-Type") != "application/grpc-web+proto"
                or self.rfile.read(int(self.headers["Content-Length"])) != bytes(5)):
            self.send_error(415)
            return
        # A gRPC-web data frame and a trailers frame carrying the status.
        trailer = b"grpc-status: 0\r\n"
        body = bytes(5) + b"\x80" + len(trailer).to_bytes(4, "big") + trailer
        self.send_response(200)
        self.send_header("Content-Type", "application/grpc-web+proto")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


HTTPServer(("", 8888), Dashboard).serve_forever()

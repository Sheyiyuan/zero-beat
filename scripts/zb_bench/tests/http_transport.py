"""Run HTTP tests on loopback, or on paired pipes when socket creation is denied."""
from __future__ import annotations

from http.client import HTTPConnection
from http.server import ThreadingHTTPServer
from itertools import count
import os
from queue import Queue
import socket
from socketserver import BaseServer
import sys
import unittest
from unittest.mock import patch


class _Connection:
    """File descriptors for the reader and writer of one end of a duplex pipe."""

    def __init__(self, reader, writer):
        self.reader = os.fdopen(reader, "rb", buffering=0)
        self.writer = os.fdopen(writer, "wb", buffering=0)

    def makefile(self, mode, buffering=-1):
        return os.fdopen(os.dup(self.reader.fileno()), mode, buffering)

    def settimeout(self, value):
        pass

    def sendall(self, data):
        remaining = memoryview(data)
        while remaining:
            remaining = remaining[self.writer.write(remaining):]

    def shutdown(self, how):
        self.writer.close()

    def close(self):
        self.writer.close()
        self.reader.close()


class _Listener:
    """Keep the standard serve_forever loop, request threads and HTTP codecs."""

    def __init__(self):
        self.pending = Queue()
        self.reader, self.writer = os.pipe()

    def fileno(self):
        return self.reader

    def accept(self):
        os.read(self.reader, 1)
        return self.pending.get(), ("127.0.0.1", 0)

    def connect(self):
        request, send = os.pipe()
        response, reply = os.pipe()
        self.pending.put(_Connection(request, reply))
        os.write(self.writer, b".")
        return _Connection(response, send)

    def close(self):
        os.close(self.reader)
        os.close(self.writer)


class LocalHTTPTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        try:
            with socket.socket(socket.AF_INET):
                return
        except PermissionError:
            print(f"{cls.__name__}: TCP denied, exercising HTTP over local pipes", file=sys.stderr)

        listeners = {}
        ports = count(40000)

        def init_server(server, address, handler):
            host, port = address
            port = port or next(ports)
            BaseServer.__init__(server, (host, port), handler)
            server.server_name, server.server_port = host, port
            listeners[port] = server.socket = _Listener()

        def connect(client):
            client.sock = listeners[client.port].connect()

        for target, name, method in [(ThreadingHTTPServer, "__init__", init_server),
                                     (HTTPConnection, "connect", connect)]:
            replacement = patch.object(target, name, method)
            replacement.start()
            cls.addClassCleanup(replacement.stop)

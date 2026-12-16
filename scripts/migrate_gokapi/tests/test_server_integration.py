# SPDX-License-Identifier: Apache-2.0
# Copyright 2026 <COPYRIGHT HOLDER>
"""Integration test with the SecureHands server: a synthetic Gokapi v2.2.4
installation is migrated into a data directory made by the setup command of
the server built from the repository, and the running server then forwards
the old links and accepts the old passwords. Skipped when Go is not on PATH
or the web interface (frontend/dist) is not built."""

import http.client
import importlib
import json
import os
import shutil
import socket
import sqlite3
import subprocess
import sys
import tempfile
import time
import unittest
from dataclasses import dataclass
from pathlib import Path

HERE = Path(__file__).resolve()
sys.path.insert(0, str(HERE.parent))
support = importlib.import_module("support")
migrate = support.migrate
GokapiFile = support.GokapiFile

EXE = "secure_hands.exe" if os.name == "nt" else "secure_hands"
# Seconds to wait for the server to answer /healthz, for a command, and for
# a change of compat.enabled to reach the running server.
START_TIMEOUT = 30
COMMAND_TIMEOUT = 60
SWITCH_TIMEOUT = 5

PASSWORD = "correct horse battery staple"
DOC_ID = "DocumentLongId01"
SECRET_ID = "SecretLongId0001"
ONCE_ID = "OnceLongId000001"
PICTURE_ID = "PictureLongId001"
HOTLINK_ID = "HotlinkLongId" + "0" * 27 + ".png"
SECRET_CONTENT = support.PDF + b"secret"
ONCE_CONTENT = support.PDF + b"once"
NOT_FOUND = b"Not Found\n"


class Build:
    """The server built from the repository into a temporary directory."""

    tmp: tempfile.TemporaryDirectory | None = None
    binary: Path | None = None


def setUpModule():
    """Builds the server once for the module."""
    go = shutil.which("go")
    if go is None:
        raise unittest.SkipTest("go is not on PATH, so the server cannot be built")
    if not (support.REPO / "frontend" / "dist" / "index.html").is_file():
        raise unittest.SkipTest("frontend/dist is missing; run make frontend")
    Build.tmp = tempfile.TemporaryDirectory()
    Build.binary = Path(Build.tmp.name) / EXE
    subprocess.run(
        [go, "build", "-o", str(Build.binary), "."],
        cwd=support.REPO,
        check=True,
        timeout=600,
    )


def tearDownModule():
    """Removes the built server."""
    if Build.tmp is not None:
        Build.tmp.cleanup()


def free_port() -> int:
    """Returns a TCP port of 127.0.0.1 that is free at the moment."""
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def command(
    data_dir: Path, *args: str, timeout: int = COMMAND_TIMEOUT
) -> subprocess.CompletedProcess:
    """Runs a command of the built server on data_dir."""
    return subprocess.run(
        [str(Build.binary), "--data-dir", str(data_dir), *args],
        capture_output=True,
        text=True,
        timeout=timeout,
        check=False,
    )


def set_up(data_dir: Path, port: int) -> None:
    """Runs setup with arguments only: no administrator, and the public URL
    and the listen address on 127.0.0.1:port."""
    done = command(
        data_dir,
        "-q",
        "setup",
        "--public-url",
        f"http://127.0.0.1:{port}",
        "--exposure",
        "proxy",
        "--port",
        str(port),
        "--no-admin",
        "-y",
    )
    if done.returncode != 0:
        raise AssertionError(f"setup failed ({done.returncode}): {done.stderr}")


@dataclass
class Reply:
    """A response of the server, with the header names in lower case."""

    status: int
    headers: dict[str, str]
    body: bytes

    def comparable(self) -> tuple:
        """Returns the status, the headers other than Date and the body."""
        headers = {k: v for k, v in self.headers.items() if k != "date"}
        return self.status, headers, self.body


def fetch(
    port: int,
    method: str,
    path: str,
    headers: dict[str, str] | None = None,
    body: bytes | None = None,
) -> Reply:
    """Sends one request to the server without following redirects."""
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=COMMAND_TIMEOUT)
    try:
        conn.request(method, path, body=body, headers=headers or {})
        response = conn.getresponse()
        data = response.read()
        found = {k.lower(): v for k, v in response.getheaders()}
        return Reply(response.status, found, data)
    finally:
        conn.close()


class Server:
    """The built server running "service start" on a data directory, with
    its output in a log file next to the data directory."""

    def __init__(self, data_dir: Path, port: int) -> None:
        self.data_dir = data_dir
        self.log_path = data_dir.parent / "server.log"
        with open(self.log_path, "wb") as log:
            self.process = subprocess.Popen(
                [str(Build.binary), "--data-dir", str(data_dir), "service", "start"],
                stdout=log,
                stderr=subprocess.STDOUT,
            )
        deadline = time.monotonic() + START_TIMEOUT
        while True:
            if self.process.poll() is not None:
                raise AssertionError(f"the server stopped:\n{self.output()}")
            try:
                if fetch(port, "GET", "/healthz").status == 200:
                    return
            except OSError:
                pass
            if time.monotonic() > deadline:
                self.stop()
                raise AssertionError(f"the server did not start:\n{self.output()}")
            time.sleep(0.1)

    def output(self) -> str:
        """Returns what the server printed."""
        return self.log_path.read_text("utf-8", errors="replace")

    def stop(self) -> None:
        """Stops the server through its control socket, or kills it."""
        if self.process.poll() is None:
            command(self.data_dir, "service", "stop")
            try:
                self.process.wait(timeout=START_TIMEOUT)
            except subprocess.TimeoutExpired:
                self.process.kill()
                self.process.wait()


class MigratedServerTest(unittest.TestCase):
    """Migrates four files and a hotlink, then starts the server."""

    @classmethod
    def setUpClass(cls):
        tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        root = Path(tmp.name)
        cls.port = free_port()
        cls.base = f"http://127.0.0.1:{cls.port}"
        cls.data_dir = root / "securehands"
        set_up(cls.data_dir, cls.port)
        cls.gokapi = support.Gokapi(root / "gokapi")
        cls.gokapi.add(
            GokapiFile(DOC_ID, name="report.pdf"),
            GokapiFile(
                SECRET_ID,
                name="secret.pdf",
                content=SECRET_CONTENT,
                password_hash=support.password_sha1(PASSWORD),
            ),
            GokapiFile(
                ONCE_ID,
                name="once.pdf",
                content=ONCE_CONTENT,
                downloads_remaining=1,
                unlimited_downloads=0,
            ),
            GokapiFile(PICTURE_ID, name="picture.png", content=support.PNG),
        )
        cls.gokapi.add_hotlink(HOTLINK_ID, PICTURE_ID)
        result = support.run(*cls.args("--json", "--apply"))
        if result.code != 0:
            raise AssertionError(f"migration failed ({result.code}): {result.err}")
        cls.migration = result.json()
        cls.server = Server(cls.data_dir, cls.port)
        cls.addClassCleanup(cls.server.stop)

    @classmethod
    def args(cls, *extra: str) -> tuple[str, ...]:
        """Returns the arguments of the migration script for both
        directories."""
        return (
            "--gokapi",
            str(cls.gokapi.root),
            "--data-dir",
            str(cls.data_dir),
            *extra,
        )

    def query(self, sql: str, params: tuple = ()) -> list[tuple]:
        """Reads the database of the running server."""
        uri = (self.data_dir / migrate.DB_FILE_NAME).as_uri() + "?mode=ro"
        db = sqlite3.connect(uri, uri=True, timeout=5)
        try:
            return db.execute(sql, params).fetchall()
        finally:
            db.close()

    def token(self, kind: str, legacy_id: str) -> str:
        """Returns the share token (download) or the hotlink token (hotlink)
        of the file that the legacy link leads to."""
        column = "share_token" if kind == "download" else "hotlink_token"
        rows = self.query(
            f"SELECT f.{column} FROM legacy_links l JOIN files f ON f.id = l.file_id "
            "WHERE l.kind = ? AND l.legacy_id = ?",
            (kind, legacy_id),
        )
        self.assertEqual(len(rows), 1, f"{kind} {legacy_id}")
        return rows[0][0]

    def get(self, path: str, headers: dict[str, str] | None = None) -> Reply:
        """Sends a GET request."""
        return fetch(self.port, "GET", path, headers)

    def assert_redirect(self, path: str, location: str) -> None:
        """Checks the 302 of a legacy link: the absolute location, no
        caching and an empty body."""
        reply = self.get(path)
        self.assertEqual(reply.status, 302, path)
        self.assertEqual(reply.headers.get("location"), location, path)
        self.assertEqual(reply.headers.get("cache-control"), "no-store", path)
        self.assertEqual(reply.body, b"", path)

    def follow(self, path: str, headers: dict[str, str] | None = None) -> Reply:
        """Requests a legacy link that must redirect, then its location."""
        reply = self.get(path)
        self.assertEqual(reply.status, 302, path)
        location = reply.headers["location"]
        self.assertTrue(location.startswith(self.base + "/"), location)
        return self.get(location.removeprefix(self.base), headers)

    def unknown(self) -> Reply:
        """Returns the response to a legacy link that leads nowhere."""
        return self.get("/d/UnknownLongId001")

    def test_migration_summary(self):
        s = self.migration["summary"]
        self.assertEqual(s["hotlinks_recreated"], 1)
        rows = self.query(
            "SELECT actor_type, details FROM audit_logs WHERE action = ?",
            ("legacy_links.import",),
        )
        self.assertEqual(len(rows), 1)
        self.assertEqual(rows[0][0], "cli_local")
        details = json.loads(rows[0][1])
        self.assertEqual((details["files"], details["hotlinks"]), (4, 1))

    def test_compat_status(self):
        done = command(self.data_dir, "--json", "compat", "status")
        self.assertEqual(done.returncode, 0, done.stderr)
        doc = json.loads(done.stdout)
        self.assertTrue(doc["enabled"])
        self.assertEqual(
            doc["links"], {"download": 4, "hotlink": 1, "detached": 0}, doc
        )
        ids = sorted([DOC_ID, SECRET_ID, ONCE_ID, PICTURE_ID, HOTLINK_ID])
        done = command(self.data_dir, "-q", "compat", "links")
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertEqual(sorted(done.stdout.split()), [i[:4] + "\u2026" for i in ids])
        done = command(self.data_dir, "-q", "compat", "links", "--show-ids")
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertEqual(sorted(done.stdout.split()), ids)

    def test_download_page(self):
        location = f"{self.base}/s/{self.token('download', DOC_ID)}"
        for path in (
            f"/d?id={DOC_ID}",
            f"/d?id={DOC_ID}&id=other&x=1",
            f"/d/{DOC_ID}",
            f"/d/{DOC_ID}/",
            f"/d/{DOC_ID}/report.pdf",
            f"/d/{DOC_ID}/a/b",
        ):
            self.assert_redirect(path, location)
        self.assertEqual(self.follow(f"/d/{DOC_ID}").status, 200)
        head = fetch(self.port, "HEAD", f"/d/{DOC_ID}")
        self.assertEqual((head.status, head.body), (302, b""))
        self.assertEqual(head.headers.get("location"), location)
        post = fetch(self.port, "POST", f"/d/{DOC_ID}", body=b"")
        self.assertEqual(post.status, 405)
        self.assertEqual(post.headers.get("allow"), "GET, HEAD")

    def test_direct_download(self):
        location = f"{self.base}/dl/{self.token('download', DOC_ID)}"
        for path in (
            f"/downloadFile?id={DOC_ID}",
            f"/dh/{DOC_ID}",
            f"/dh/{DOC_ID}/report.pdf",
        ):
            self.assert_redirect(path, location)
        reply = self.follow(f"/dh/{DOC_ID}")
        self.assertEqual((reply.status, reply.body), (200, support.PDF))

    def test_hotlink(self):
        token = self.token("hotlink", HOTLINK_ID)
        for path in (
            f"/h/{HOTLINK_ID}",
            f"/h/{HOTLINK_ID}/",
            f"/hotlink/{HOTLINK_ID}",
            f"/hotlink/{HOTLINK_ID}/",
        ):
            reply = self.get(path)
            self.assertEqual(reply.status, 302, path)
            location = reply.headers["location"]
            self.assertTrue(location.startswith(f"{self.base}/i/{token}"), location)
        reply = self.follow(f"/h/{HOTLINK_ID}")
        self.assertEqual((reply.status, reply.body), (200, support.PNG))

    def test_legacy_password(self):
        token = self.token("download", SECRET_ID)
        locked = self.follow(f"/dh/{SECRET_ID}")
        self.assertEqual(locked.status, 401)
        self.assertIn(b'"code":"password_required"', locked.body)

        def unlock(password: str) -> Reply:
            return fetch(
                self.port,
                "POST",
                f"/api/v1/public/shares/{token}/unlock",
                {"Content-Type": "application/json"},
                json.dumps({"password": password}).encode(),
            )

        wrong = unlock(PASSWORD + "x")
        self.assertEqual(wrong.status, 401)
        self.assertIn(b'"code":"password_incorrect"', wrong.body)
        reply = unlock(PASSWORD)
        self.assertEqual(reply.status, 200, reply.body)
        unlocked = json.loads(reply.body)["unlock_token"]
        download = self.follow(f"/dh/{SECRET_ID}", {"X-SH-Unlock": unlocked})
        self.assertEqual((download.status, download.body), (200, SECRET_CONTENT))
        rows = self.query(
            "SELECT f.password_hash FROM legacy_links l JOIN files f "
            "ON f.id = l.file_id WHERE l.kind = 'download' AND l.legacy_id = ?",
            (SECRET_ID,),
        )
        self.assertTrue(rows[0][0].startswith("$argon2id$"), rows)
        self.assertEqual(unlock(PASSWORD).status, 200)

    def test_download_limit(self):
        reply = self.follow(f"/dh/{ONCE_ID}")
        self.assertEqual((reply.status, reply.body), (200, ONCE_CONTENT))
        again = self.get(f"/dh/{ONCE_ID}")
        if again.status == 302:
            again = self.get(again.headers["location"].removeprefix(self.base))
        self.assertEqual(again.status, 404)

    def test_unknown_links_alike(self):
        expected = self.unknown()
        self.assertEqual(expected.status, 404)
        self.assertEqual(expected.body, NOT_FOUND)
        self.assertEqual(
            expected.headers.get("content-type"), "text/plain; charset=utf-8"
        )
        self.assertEqual(expected.headers.get("cache-control"), "no-store")
        for path in (
            f"/d/{DOC_ID.lower()}",
            "/d?id=",
            "/dh/bad%2Fid",
            "/h/UnknownLongId001",
            f"/hotlink/{HOTLINK_ID}/extra",
            "/d/" + "a" * 129,
        ):
            self.assertEqual(self.get(path).comparable(), expected.comparable(), path)

    def test_compat_switch(self):
        path = f"/d/{DOC_ID}"
        expected = self.unknown().comparable()
        try:
            done = command(self.data_dir, "-q", "compat", "disable")
            self.assertEqual((done.returncode, done.stdout), (0, "disabled\n"))
            self.assertEqual(self.wait_for(path, 404).comparable(), expected)
        finally:
            done = command(self.data_dir, "-q", "compat", "enable")
            self.assertEqual((done.returncode, done.stdout), (0, "enabled\n"))
        self.wait_for(path, 302)

    def wait_for(self, path: str, status: int) -> Reply:
        """Requests path until the server answers with status."""
        deadline = time.monotonic() + SWITCH_TIMEOUT
        while True:
            reply = self.get(path)
            if reply.status == status or time.monotonic() > deadline:
                self.assertEqual(reply.status, status, path)
                return reply
            time.sleep(0.5)

    def test_migration_refused_while_running(self):
        result = support.run(*self.args("--apply"))
        self.assertEqual(result.code, migrate.EXIT_PRECONDITION, result.err)
        self.assertIn("SecureHands is running", result.err)


class LockTest(unittest.TestCase):
    def test_server_refuses_the_locked_data_directory(self):
        with tempfile.TemporaryDirectory() as tmp:
            data_dir = Path(tmp) / "securehands"
            set_up(data_dir, free_port())
            lock = migrate.DataDirLock(str(data_dir / migrate.LOCK_FILE_NAME))
            self.assertTrue(lock.acquire(create=False))
            try:
                done = command(data_dir, "service", "start", timeout=START_TIMEOUT)
            finally:
                lock.release()
            self.assertEqual(done.returncode, 3, done.stderr)
            self.assertIn("in use by another secure_hands process", done.stderr)


if __name__ == "__main__":
    unittest.main()

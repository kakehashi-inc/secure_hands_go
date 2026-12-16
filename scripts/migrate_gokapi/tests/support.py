# SPDX-License-Identifier: Apache-2.0
# Copyright 2026 <COPYRIGHT HOLDER>
"""Test helpers: a stopped Gokapi v2.2.4 installation made of a minimal
schema with synthetic rows, a set-up SecureHands data directory made from
the schema migrations of the repository, and a runner of migrate.main."""

from __future__ import annotations

import hashlib
import importlib
import io
import json
import os
import sqlite3
import sys
import time
from contextlib import redirect_stderr, redirect_stdout
from dataclasses import dataclass
from pathlib import Path

HERE = Path(__file__).resolve()
sys.path.insert(0, str(HERE.parents[1]))
migrate = importlib.import_module("migrate")

REPO = HERE.parents[3]
TESTDATA = REPO / "testdata"
MIGRATIONS = REPO / "app" / "migrations"

# The Encryption values that tests/gobfixture/main.go prints: one message
# with the type definition followed by one message with the value.
GOB_TYPE_HEX = (
    "5f7f0301010e656e6372797074696f6e496e666f01ff80000104010b4973456e63727970"
    "74656401020001134973456e64546f456e64456e63727970746564010200010d44656372"
    "797074696f6e4b6579010a0001054e6f6e6365010a000000"
)
GOB_HEX = {
    "plain": GOB_TYPE_HEX + "03ff8000",
    "server_side": GOB_TYPE_HEX
    + "35ff8001010220"
    + "a5" * 32
    + "010c"
    + "5a" * 12
    + "00",
    "end_to_end": GOB_TYPE_HEX + "07ff800101010100",
    "key_only": GOB_TYPE_HEX + "25ff800320" + "a5" * 32 + "00",
}
# The values of tests/gobfixture/main.go whose types the script rejects (a
# field that the Encryption value does not have, with and without a value,
# and DecryptionKey as a boolean), each with its own type definition.
GOB_INVALID_HEX = {
    "extra_field": "32ff810301010a65787472614669656c6401ff82000102010b4973456e63"
    "72797074656401020001054578747261010c00000008ff82010101017800",
    "extra_zero_field": "32ff810301010a65787472614669656c6401ff82000102010b4973"
    "456e6372797074656401020001054578747261010c00000005ff82010100",
    "bool_key": "37ff8303010107626f6f6c4b657901ff84000102010b4973456e6372797074"
    "6564010200010d44656372797074696f6e4b6579010200000005ff84020100",
}
GOB_PLAIN = bytes.fromhex(GOB_HEX["plain"])
GOB_SERVER_SIDE = bytes.fromhex(GOB_HEX["server_side"])
GOB_END_TO_END = bytes.fromhex(GOB_HEX["end_to_end"])

# The tables and columns of the data mapping table of the migration guide.
SOURCE_DDL = """
CREATE TABLE FileMetaData (
    Id TEXT PRIMARY KEY,
    Name TEXT,
    SHA1 TEXT,
    ExpireAt INTEGER,
    SizeBytes INTEGER,
    DownloadsRemaining INTEGER,
    DownloadCount INTEGER,
    PasswordHash TEXT,
    HotlinkId TEXT,
    AwsBucket TEXT,
    Encryption BLOB,
    UnlimitedDownloads INTEGER,
    UnlimitedTime INTEGER,
    UploadDate INTEGER,
    PendingDeletion INTEGER,
    UploadRequestId TEXT
);
CREATE TABLE Hotlinks (Id TEXT PRIMARY KEY, FileId TEXT);
"""


def load_vectors(name: str) -> dict:
    """Returns the content of testdata/<name>."""
    with open(TESTDATA / name, encoding="utf-8") as f:
        return json.load(f)


LEGACY_VECTORS = load_vectors("legacy_password_vectors.json")
SALT_FILES = LEGACY_VECTORS["salt_setting"]["plaintext"]
SECRET_KEY = LEGACY_VECTORS["salt_setting"]["secret_key"]

PDF = b"%PDF-1.7 synthetic document\n"
PNG = b"\x89PNG\r\n\x1a\n" + b"\x00\x00\x00\rIHDR" + bytes(range(64))
JPEG = b"\xff\xd8\xff\xe0\x00\x10JFIF\x00" + bytes(range(48))
MP4 = b"\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isommp41" + bytes(40)
SVG = b'<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"/>'


def file_sha1(content: bytes) -> str:
    """Returns the name of a stored file of Gokapi: the SHA-1 of its
    content."""
    return hashlib.sha1(content, usedforsecurity=False).hexdigest()


def password_sha1(password: str, salt: str = SALT_FILES) -> str:
    """Returns the password hash that Gokapi stores for a file password."""
    return migrate.legacy_inner_hash(password, salt)


@dataclass
class GokapiFile:
    """A row of FileMetaData and its stored file (None for none)."""

    id: str
    name: str = "report.pdf"
    content: bytes | None = PDF
    password_hash: str = ""
    expire_at: int = 0
    unlimited_time: int = 1
    downloads_remaining: int = 0
    unlimited_downloads: int = 1
    download_count: int = 0
    upload_date: int = 1_700_000_000
    pending_deletion: int = 0
    upload_request_id: str = ""
    aws_bucket: str = ""
    encryption: bytes = GOB_PLAIN
    hotlink_id: str = ""
    size_bytes: int | None = None
    sha1: str | None = None


class Gokapi:
    """A stopped Gokapi installation below root, in the standard layout
    (config/ and data/) or the docker-compose layout (gokapi-config/ and
    gokapi-data/)."""

    def __init__(
        self,
        root: Path,
        layout: str = "standard",
        config: dict | None = None,
        user_version: int = 14,
    ) -> None:
        self.root = root
        if layout == "standard":
            self.config_dir = root / "config"
            self.data_dir = root / "data"
            defaults = {
                "DataDir": "data",
                "DatabaseUrl": "sqlite://./data/gokapi.sqlite",
            }
        else:
            self.config_dir = root / "gokapi-config"
            self.data_dir = root / "gokapi-data"
            defaults = {
                "DataDir": "/app/data",
                "DatabaseUrl": "sqlite:///app/data/gokapi.sqlite",
            }
        self.config_dir.mkdir(parents=True)
        self.data_dir.mkdir(parents=True)
        doc = {
            "ConfigVersion": 22,
            "Authentication": {"SaltFiles": SALT_FILES},
            **defaults,
        }
        doc.update(config or {})
        self.write_config(doc)
        self.db_path = self.data_dir / "gokapi.sqlite"
        with sqlite3.connect(self.db_path) as db:
            db.executescript(SOURCE_DDL)
            db.execute(f"PRAGMA user_version = {user_version}")
        db.close()

    def write_config(self, doc: dict) -> None:
        """Writes config.json."""
        (self.config_dir / "config.json").write_text(json.dumps(doc), "utf-8")

    def add(self, *files: GokapiFile) -> None:
        """Adds rows and writes their stored files."""
        db = sqlite3.connect(self.db_path)
        try:
            for f in files:
                sha1 = f.sha1
                if sha1 is None:
                    sha1 = file_sha1(f.content or f.id.encode())
                if f.content is not None:
                    (self.data_dir / sha1).write_bytes(f.content)
                size = f.size_bytes
                if size is None:
                    size = len(f.content or b"")
                db.execute(
                    "INSERT INTO FileMetaData VALUES "
                    "(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
                    (
                        f.id,
                        f.name,
                        sha1,
                        f.expire_at,
                        size,
                        f.downloads_remaining,
                        f.download_count,
                        f.password_hash,
                        f.hotlink_id,
                        f.aws_bucket,
                        f.encryption,
                        f.unlimited_downloads,
                        f.unlimited_time,
                        f.upload_date,
                        f.pending_deletion,
                        f.upload_request_id,
                    ),
                )
            db.commit()
        finally:
            db.close()

    def add_hotlink(self, hotlink_id: str, file_id: str) -> None:
        """Adds a row of Hotlinks and sets HotlinkId of the file."""
        db = sqlite3.connect(self.db_path)
        try:
            db.execute("INSERT INTO Hotlinks VALUES (?, ?)", (hotlink_id, file_id))
            db.execute(
                "UPDATE FileMetaData SET HotlinkId = ? WHERE Id = ?",
                (hotlink_id, file_id),
            )
            db.commit()
        finally:
            db.close()

    def execute(self, sql: str, params: tuple = ()) -> None:
        """Runs a statement on the database."""
        db = sqlite3.connect(self.db_path)
        try:
            db.execute(sql, params)
            db.commit()
        finally:
            db.close()


def goose_up(path: Path) -> str:
    """Returns the statements of the Up section of a goose migration."""
    lines = []
    section = None
    for line in path.read_text("utf-8").splitlines():
        if line.startswith("-- +goose Up"):
            section = "up"
        elif line.startswith("-- +goose Down"):
            section = "down"
        elif section == "up" and not line.startswith("-- +goose"):
            lines.append(line)
    return "\n".join(lines)


class SecureHands:
    """A SecureHands data directory at root, set up unless setup is false,
    with the database made from the migrations of the repository."""

    def __init__(self, root: Path, setup: bool = True) -> None:
        self.root = root
        root.mkdir(mode=0o700)
        self.db_path = root / migrate.DB_FILE_NAME
        key_path = root / migrate.SECRET_KEY_FILE_NAME
        key_path.write_text(SECRET_KEY, "utf-8")
        key_path.chmod(0o600)
        self.keyring = migrate.parse_keyring(SECRET_KEY.encode("utf-8"))
        db = sqlite3.connect(self.db_path, isolation_level=None)
        try:
            db.execute("PRAGMA journal_mode = WAL")
            db.execute(
                "CREATE TABLE goose_db_version (id INTEGER PRIMARY KEY "
                "AUTOINCREMENT, version_id INTEGER NOT NULL, is_applied INTEGER "
                "NOT NULL, tstamp TIMESTAMP DEFAULT (datetime('now')))"
            )
            db.execute(
                "INSERT INTO goose_db_version (version_id, is_applied) VALUES (0, 1)"
            )
            for path in sorted(MIGRATIONS.glob("*.sql")):
                db.executescript(goose_up(path))
                version = int(path.name.split("_", 1)[0])
                db.execute(
                    "INSERT INTO goose_db_version (version_id, is_applied) "
                    "VALUES (?, 1)",
                    (version,),
                )
            if setup:
                canary = migrate.seal_value(
                    self.keyring,
                    migrate.PURPOSE_KEK,
                    migrate.CANARY_AAD,
                    migrate.CANARY_PLAINTEXT,
                )
                db.execute(
                    "UPDATE system_state SET setup_completed_at = ?, keyring_id = ?, "
                    "key_canary = ? WHERE id = 1",
                    (int(time.time()), self.keyring.id_hex, canary),
                )
                db.execute(
                    "INSERT INTO settings (key, value) VALUES (?, ?)",
                    (migrate.SETTING_PUBLIC_URL, "https://files.example.org"),
                )
        finally:
            db.close()
        lock = root / migrate.LOCK_FILE_NAME
        lock.touch(mode=0o600)

    def query(self, sql: str, params: tuple = ()) -> list[tuple]:
        """Returns the rows of a query on the database."""
        db = sqlite3.connect(self.db_path)
        try:
            return db.execute(sql, params).fetchall()
        finally:
            db.close()

    def execute(self, sql: str, params: tuple = ()) -> None:
        """Runs a statement on the database."""
        db = sqlite3.connect(self.db_path)
        try:
            db.execute(sql, params)
            db.commit()
        finally:
            db.close()

    def setting(self, key: str) -> str | None:
        """Returns the stored value of a setting."""
        rows = self.query("SELECT value FROM settings WHERE key = ?", (key,))
        return rows[0][0] if rows else None


@dataclass
class Result:
    """The exit code and the output of one run of migrate.main."""

    code: int
    out: str
    err: str

    def json(self) -> dict:
        """Returns stdout as JSON."""
        return json.loads(self.out)


def run(*argv: str) -> Result:
    """Runs migrate.main with argv and captures its output."""
    out, err = io.StringIO(), io.StringIO()
    with redirect_stdout(out), redirect_stderr(err):
        try:
            code = migrate.main(list(argv))
        except SystemExit as e:
            code = e.code
    return Result(code, out.getvalue(), err.getvalue())


def snapshot(root: Path) -> dict:
    """Returns the SHA-256, size and modification time of every file below
    root, by relative path, and the directories."""
    found = {}
    for dirpath, dirnames, filenames in os.walk(root):
        for name in dirnames:
            found[os.path.relpath(os.path.join(dirpath, name), root)] = "dir"
        for name in filenames:
            path = os.path.join(dirpath, name)
            st = os.stat(path)
            with open(path, "rb") as f:
                digest = hashlib.sha256(f.read()).hexdigest()
            found[os.path.relpath(path, root)] = (digest, st.st_size, st.st_mtime_ns)
    return found

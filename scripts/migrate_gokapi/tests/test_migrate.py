# SPDX-License-Identifier: Apache-2.0
# Copyright 2026 <COPYRIGHT HOLDER>
"""End-to-end tests of migrate.main on a synthetic Gokapi v2.2.4
installation and a SecureHands data directory made from the schema
migrations of the repository."""

import importlib
import json
import os
import socket
import sqlite3
import sys
import tempfile
import time
import unittest
from pathlib import Path
from unittest import mock

HERE = Path(__file__).resolve()
sys.path.insert(0, str(HERE.parent))
support = importlib.import_module("support")
fcntl = None if os.name == "nt" else importlib.import_module("fcntl")
migrate = support.migrate
GokapiFile = support.GokapiFile

NOW = int(time.time())
FUTURE = NOW + 86400 * 30


class MigrationCase(unittest.TestCase):
    """Creates a Gokapi installation and a SecureHands data directory in a
    temporary directory."""

    layout = "standard"

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.gokapi = support.Gokapi(self.root / "gokapi", layout=self.layout)
        self.target = support.SecureHands(self.root / "securehands")

    def args(self, *extra):
        """Returns the arguments that point at both directories."""
        return (
            "--gokapi",
            str(self.gokapi.root),
            "--data-dir",
            str(self.target.root),
            *extra,
        )

    def run_json(self, *extra):
        """Runs the script with --json and returns the result and the
        document."""
        result = support.run(*self.args("--json", *extra))
        return result, result.json()

    def assert_stops(self, result, code, text):
        """Checks the exit code and that stderr names the problem."""
        self.assertEqual(result.code, code, result.err)
        self.assertIn(text, result.err)


class DryRunTest(MigrationCase):
    def test_lists_without_writing(self):
        self.gokapi.add(
            GokapiFile("FileWithLongId0001", name="report.pdf"),
            GokapiFile("FileWithLongId0002", name="photo.png", content=support.PNG),
        )
        before = support.snapshot(self.target.root)
        source = support.snapshot(self.gokapi.root)
        result = support.run(*self.args())
        self.assertEqual(result.code, 0, result.err)
        self.assertIn("Gokapi locations:", result.out)
        self.assertIn("(config DatabaseUrl)", result.out)
        self.assertIn("dry run: 2 files", result.out)
        self.assertNotIn("FileWithLongId0001", result.out)
        self.assertIn("File" + migrate.ELLIPSIS, result.out)
        self.assertEqual(support.snapshot(self.target.root), before)
        self.assertEqual(support.snapshot(self.gokapi.root), source)
        self.assertEqual(self.target.query("SELECT COUNT(*) FROM files"), [(0,)])

    def test_show_ids(self):
        self.gokapi.add(GokapiFile("FileWithLongId0001"))
        result = support.run(*self.args("--show-ids"))
        self.assertEqual(result.code, 0, result.err)
        self.assertIn("FileWithLongId0001", result.out)

    def test_json_and_quiet(self):
        self.gokapi.add(GokapiFile("FileWithLongId0001"))
        result, doc = self.run_json()
        self.assertEqual(result.code, 0)
        self.assertFalse(doc["apply"])
        self.assertEqual(doc["exit_code"], 0)
        self.assertEqual(doc["summary"]["files_to_migrate"], 1)
        self.assertEqual(doc["locations"]["config"]["source"], "default")
        self.assertEqual(doc["files"][0]["result"], "migrate")
        self.assertEqual(result.err, "")
        quiet = support.run(*self.args("-q"))
        self.assertEqual(quiet.code, 0)
        self.assertEqual(len(quiet.out.splitlines()), 1)
        self.assertTrue(quiet.out.startswith("dry run: 1 files"))

    def test_nothing_to_migrate(self):
        result = support.run(*self.args("--apply"))
        self.assertEqual(result.code, 0, result.err)
        self.assertIn("nothing to migrate", result.out)
        self.assertFalse((self.target.root / "backups").exists())

    def test_short_ids_warn(self):
        self.gokapi.add(GokapiFile("abc123"), GokapiFile("LongEnoughId123"))
        result = support.run(*self.args())
        self.assertEqual(result.code, 0)
        self.assertIn("WARN 1 old download IDs are shorter than 10", result.err)
        self.assertIn("(shortest 6)", result.err)


class ClassificationTest(MigrationCase):
    def test_reasons(self):
        gob_garbage = b"\x05\x7f\x03\x01"
        self.gokapi.add(
            GokapiFile("Migrated00000001"),
            GokapiFile("Expired000000001", expire_at=NOW - 10, unlimited_time=0),
            GokapiFile(
                "UsedUp0000000001", downloads_remaining=0, unlimited_downloads=0
            ),
            GokapiFile("Unreadable000001"),
            GokapiFile("Pending000000001", pending_deletion=NOW + 5),
            GokapiFile("Missing000000001", content=None),
            GokapiFile("Request000000001", upload_request_id="req1"),
            GokapiFile("EndToEnd00000001", encryption=support.GOB_END_TO_END),
            GokapiFile("OnS3000000000001", aws_bucket="bucket"),
            GokapiFile("SizeOff000000001", size_bytes=3),
            GokapiFile("Password00000001", password_hash="$2a$10$notsha1"),
            GokapiFile("Upper0000000001", password_hash="A" * 40),
            GokapiFile("bad/id"),
            GokapiFile("."),
            GokapiFile("x" * 129),
            # Encrypted or unreadable rows that are skipped for another
            # reason do not stop the migration.
            GokapiFile(
                "ExpiredSecret001",
                expire_at=NOW - 10,
                unlimited_time=0,
                encryption=support.GOB_SERVER_SIDE,
            ),
            GokapiFile("OnS3Garbage00001", aws_bucket="b", encryption=gob_garbage),
        )
        self.gokapi.execute(
            "UPDATE FileMetaData SET DownloadCount = NULL WHERE Id = ?",
            ("Unreadable000001",),
        )
        result, doc = self.run_json()
        self.assertEqual(result.code, 0, result.err)
        summary = doc["summary"]
        self.assertEqual(summary["files_total"], 17)
        self.assertEqual(summary["files_to_migrate"], 1)
        self.assertEqual(
            summary["skipped"],
            {
                "content_missing": 1,
                "end_to_end": 1,
                "expired": 3,
                "file_request": 1,
                "legacy_id": 3,
                "password_format": 2,
                "pending_deletion": 1,
                "s3": 2,
                "size_mismatch": 1,
                "unreadable_row": 1,
            },
        )

    def test_expiry_boundary(self):
        self.gokapi.add(
            GokapiFile("ValidUntilNow001", expire_at=FUTURE, unlimited_time=0),
            GokapiFile(
                "OneLeft000000001", downloads_remaining=1, unlimited_downloads=0
            ),
        )
        result, doc = self.run_json()
        self.assertEqual(doc["summary"]["files_to_migrate"], 2, result.err)

    def test_symlinked_content_is_missing(self):
        target = self.root / "elsewhere"
        target.write_bytes(support.PDF)
        self.gokapi.add(GokapiFile("LinkedFile000001", content=None))
        os.symlink(
            target, self.gokapi.data_dir / support.file_sha1(b"LinkedFile000001")
        )
        result, doc = self.run_json()
        self.assertEqual(doc["summary"]["skipped"], {"content_missing": 1})

    @unittest.skipUnless(hasattr(os, "mkfifo"), "needs FIFOs")
    def test_fifo_content_is_missing(self):
        self.gokapi.add(GokapiFile("FifoFile00000001", content=None))
        os.mkfifo(self.gokapi.data_dir / support.file_sha1(b"FifoFile00000001"))
        result, doc = self.run_json()
        self.assertEqual(doc["summary"]["skipped"], {"content_missing": 1})

    def test_server_side_encryption_stops(self):
        self.gokapi.add(
            GokapiFile("Plain00000000001"),
            GokapiFile("Encrypted0000001", encryption=support.GOB_SERVER_SIDE),
        )
        result = support.run(*self.args("--apply"))
        self.assert_stops(result, 3, "use Gokapi's server-side encryption")
        self.assertEqual(self.target.query("SELECT COUNT(*) FROM files"), [(0,)])

    def test_unreadable_encryption_stops(self):
        self.gokapi.add(GokapiFile("Garbage000000001", encryption=b"\x00\x01"))
        result = support.run(*self.args())
        self.assert_stops(result, 3, "Encryption value that cannot be read")

    def test_names(self):
        self.gokapi.add(
            GokapiFile("NameSanitized001", name="a/b\u202egpj.exe"),
            GokapiFile("NameReserved0001", name="CON.txt", content=b"text"),
            GokapiFile("NameKept00000001", name="\u5831\u544a.PDF"),
        )
        result = support.run(*self.args("--apply", "-q"))
        self.assertEqual(result.code, 0, result.err)
        rows = dict(
            self.target.query(
                "SELECT l.legacy_id, f.name || '|' || f.name_fold || '|' || "
                "f.content_type FROM legacy_links l JOIN files f ON f.id = l.file_id"
            )
        )
        self.assertEqual(
            rows["NameSanitized001"], "a_bgpj.exe|a_bgpj.exe|application/pdf"
        )
        self.assertEqual(rows["NameReserved0001"], "_CON.txt|_con.txt|text/plain")
        self.assertEqual(
            rows["NameKept00000001"],
            "\u5831\u544a.PDF|\u5831\u544a.pdf|application/pdf",
        )

    def test_values(self):
        self.gokapi.add(
            GokapiFile(
                "Limited000000001",
                expire_at=FUTURE,
                unlimited_time=0,
                downloads_remaining=4,
                unlimited_downloads=0,
                download_count=-2,
                upload_date=0,
            ),
            GokapiFile(
                "Unlimited0000001",
                content=b"other",
                expire_at=1,
                downloads_remaining=0,
                download_count=7,
                upload_date=1_600_000_000,
            ),
        )
        result, doc = self.run_json("--apply")
        self.assertEqual(result.code, 0, result.err)
        self.assertEqual(doc["summary"]["upload_dates_replaced"], 1)
        self.assertEqual(doc["summary"]["download_counts_reset"], 1)
        rows = {
            r[0]: r[1:]
            for r in self.target.query(
                "SELECT l.legacy_id, f.expires_at, f.downloads_remaining, "
                "f.download_count, f.created_at, f.updated_at, f.owner_user_id, "
                "f.owner_group_id, f.uploaded_by_user_id, f.received, "
                "f.password_hash, f.last_downloaded_at "
                "FROM legacy_links l JOIN files f ON f.id = l.file_id"
            )
        }
        limited = rows["Limited000000001"]
        self.assertEqual(limited[:3], (FUTURE + 1, 4, 0))
        self.assertGreaterEqual(limited[3], NOW)
        self.assertEqual(limited[3], limited[4])
        self.assertEqual(limited[5:], (None, None, None, 0, None, None))
        self.assertEqual(rows["Unlimited0000001"][:4], (None, None, 7, 1_600_000_000))


class HotlinkTest(MigrationCase):
    def test_conditions(self):
        g = self.gokapi
        g.add(
            GokapiFile("PngFile000000001", name="a.png", content=support.PNG),
            GokapiFile(
                "PngPassword00001",
                name="b.png",
                content=support.PNG + b"1",
                password_hash=support.password_sha1("secret-pass"),
            ),
            GokapiFile("SvgFile000000001", name="c.svg", content=support.SVG),
            GokapiFile("JpegAsPng0000001", name="d.png", content=support.JPEG),
            GokapiFile(
                "VideoLimited0001",
                name="e.mp4",
                content=support.MP4,
                downloads_remaining=3,
                unlimited_downloads=0,
            ),
            GokapiFile("VideoFree0000001", name="f.mp4", content=support.MP4 + b"1"),
            GokapiFile(
                "ExpiredPng000001",
                name="g.png",
                content=support.PNG + b"2",
                expire_at=1,
                unlimited_time=0,
            ),
            GokapiFile("BadHotlinkId0001", name="h.png", content=support.PNG + b"3"),
            GokapiFile("MismatchHot00001", name="i.png", content=support.PNG + b"4"),
        )
        hotlinks = {
            "HotA" + "0" * 36 + ".png": "PngFile000000001",
            "HotB" + "0" * 36 + ".png": "PngPassword00001",
            "HotC" + "0" * 36 + ".svg": "SvgFile000000001",
            "HotD" + "0" * 36 + ".png": "JpegAsPng0000001",
            "HotE" + "0" * 36 + ".mp4": "VideoLimited0001",
            "HotF" + "0" * 36 + ".mp4": "VideoFree0000001",
            "HotG" + "0" * 36 + ".png": "ExpiredPng000001",
            "Hot/H": "BadHotlinkId0001",
        }
        for hotlink_id, file_id in hotlinks.items():
            g.add_hotlink(hotlink_id, file_id)
        g.execute(
            "UPDATE FileMetaData SET HotlinkId = 'stale' WHERE Id = 'MismatchHot00001'"
        )
        result, doc = self.run_json("--apply")
        self.assertEqual(result.code, 0, result.err)
        s = doc["summary"]
        self.assertEqual(s["hotlinks_total"], 8)
        self.assertEqual(s["hotlinks_recreated"], 2)
        self.assertEqual(
            s["hotlinks_skipped"],
            {
                "content_mismatch": 1,
                "file_not_migrated": 1,
                "legacy_id": 1,
                "limited_video": 1,
                "password": 1,
                "unsupported_format": 1,
            },
        )
        self.assertEqual(s["hotlinks_unsupported_extensions"], {"svg": 1})
        self.assertEqual(s["hotlink_id_mismatches"], 1)
        self.assertIn("differs from the Hotlinks table", result.err)
        self.assertNotIn("MismatchHot00001", result.err)
        tokens = dict(
            self.target.query(
                "SELECT l.legacy_id, f.hotlink_token FROM legacy_links l "
                "JOIN files f ON f.id = l.file_id WHERE l.kind = 'download'"
            )
        )
        with_token = {k for k, v in tokens.items() if v is not None}
        self.assertEqual(with_token, {"PngFile000000001", "VideoFree0000001"})
        registered = {
            r[0]
            for r in self.target.query(
                "SELECT legacy_id FROM legacy_links WHERE kind = 'hotlink'"
            )
        }
        self.assertEqual(
            registered, {"HotA" + "0" * 36 + ".png", "HotF" + "0" * 36 + ".mp4"}
        )
        self.assertEqual(doc["result"]["hotlink_tokens"], 2)

    def test_mismatch_ids_with_show_ids(self):
        self.gokapi.add(GokapiFile("MismatchHot00001", hotlink_id="stale"))
        result = support.run(*self.args("--show-ids"))
        self.assertIn(
            "differs from the Hotlinks table, which is used: Mismatch", result.err
        )


class ApplyTest(MigrationCase):
    def test_apply(self):
        password = "correct horse battery staple"
        self.gokapi.add(
            GokapiFile("SharedContent001", name="one.pdf"),
            GokapiFile("SharedContent002", name="two.pdf"),
            GokapiFile(
                "WithPassword0001",
                name="pw.pdf",
                content=b"%PDF-protected",
                password_hash=support.password_sha1(password),
            ),
        )
        revision = self.target.query("SELECT settings_revision FROM system_state")
        source = support.snapshot(self.gokapi.root)
        result, doc = self.run_json("--apply")
        self.assertEqual(result.code, 0, result.err)
        self.assertTrue(doc["apply"])
        self.assertEqual(support.snapshot(self.gokapi.root), source)
        res = doc["result"]
        self.assertEqual((res["files"], res["blobs"]), (3, 2))
        self.assertEqual(res["bytes_copied"], len(support.PDF) + len(b"%PDF-protected"))
        # Two rows with the same stored file share one blob.
        blobs = self.target.query(
            "SELECT id, object_key, content_size, stored_size, stored_digest, "
            "digest_chunk_bytes, ref_count, server_header FROM blobs ORDER BY id"
        )
        self.assertEqual([b[6] for b in blobs], [2, 1])
        for blob in blobs:
            key = blob[1]
            path = self.target.root / "blobs" / key[:2] / key[2:4] / key
            data = path.read_bytes()
            self.assertEqual(len(data), blob[2])
            self.assertEqual(blob[3], blob[2])
            self.assertEqual(blob[4], migrate.stored_digest(data))
            self.assertEqual(blob[5], migrate.DIGEST_CHUNK_BYTES)
            self.assertIsNone(blob[7])
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
        stored = list((self.target.root / "blobs").rglob("*"))
        self.assertEqual(sum(1 for p in stored if p.is_file()), 2)
        self.assertEqual(list((self.target.root / "tmp").iterdir()), [])
        # Password in the legacy form, salt encrypted in the settings.
        (hashed,) = self.target.query(
            "SELECT f.password_hash FROM files f JOIN legacy_links l "
            "ON l.file_id = f.id WHERE l.legacy_id = 'WithPassword0001'"
        )[0]
        sealed = self.target.setting(migrate.LEGACY_SALT_SETTING)
        salt = migrate.open_setting(
            self.target.keyring, migrate.LEGACY_SALT_SETTING, sealed
        ).decode()
        self.assertEqual(salt, support.SALT_FILES)
        self.assertTrue(migrate.verify_legacy_password(password, hashed, salt))
        self.assertFalse(migrate.verify_legacy_password("wrong", hashed, salt))
        self.assertEqual(self.target.setting(migrate.SETTING_COMPAT_ENABLED), "true")
        self.assertEqual(
            self.target.query("SELECT settings_revision FROM system_state"),
            [(revision[0][0] + 1,)],
        )
        (audit,) = self.target.query(
            "SELECT actor_type, actor_user_id, actor_name, action, result, details "
            "FROM audit_logs"
        )
        self.assertEqual(
            audit[:5], ("cli_local", None, None, "legacy_links.import", "success")
        )
        self.assertEqual(
            json.loads(audit[5]),
            {
                "files": 3,
                "blobs": 2,
                "bytes_copied": res["bytes_copied"],
                "hotlinks": 0,
                "hotlink_tokens": 0,
                "skipped": {},
            },
        )
        backups = list((self.target.root / "backups").iterdir())
        self.assertEqual(len(backups), 1)
        self.assertRegex(backups[0].name, r"^pre-import-\d{8}T\d{6}Z-v1\.db$")
        self.assertEqual(backups[0].stat().st_mode & 0o777, 0o600)
        # No column holds the name of a stored file of Gokapi.
        names = {support.file_sha1(support.PDF), support.file_sha1(b"%PDF-protected")}
        self.assertFalse(self.find_values(names))

    def find_values(self, needles):
        """Returns the cells of the SecureHands database that contain one of
        needles."""
        found = []
        db = sqlite3.connect(self.target.root / migrate.DB_FILE_NAME)
        try:
            tables = [
                r[0]
                for r in db.execute("SELECT name FROM sqlite_master WHERE type='table'")
            ]
            for table in tables:
                for row in db.execute(f'SELECT * FROM "{table}"'):
                    for cell in row:
                        text = cell.hex() if isinstance(cell, bytes) else str(cell)
                        found.extend(n for n in needles if n in text)
        finally:
            db.close()
        return found

    def test_rerun(self):
        self.gokapi.add(GokapiFile("FirstRun00000001"))
        first = support.run(*self.args("--apply", "-q"))
        self.assertEqual(first.code, 0, first.err)
        before = self.target.query("SELECT * FROM files")
        again = support.run(*self.args("--apply", "-q"))
        self.assertEqual(again.code, 0, again.err)
        self.assertEqual(again.out, "nothing to migrate\n")
        self.assertEqual(self.target.query("SELECT * FROM files"), before)
        self.assertEqual(len(list((self.target.root / "backups").iterdir())), 1)
        # A new row with the same stored file gets a blob of its own.
        self.gokapi.add(
            GokapiFile("SecondRun0000001", sha1=support.file_sha1(support.PDF))
        )
        third, doc = self.run_json("--apply")
        self.assertEqual(third.code, 0, third.err)
        self.assertEqual(doc["summary"]["files_already_migrated"], 1)
        self.assertEqual(doc["result"]["files"], 1)
        self.assertEqual(self.target.query("SELECT * FROM files")[:1], before)
        blobs = self.target.query("SELECT stored_digest, ref_count FROM blobs")
        self.assertEqual(len(blobs), 2)
        self.assertEqual(blobs[0], blobs[1])
        self.assertEqual(blobs[0][1], 1)

    def test_deleted_file_is_not_restored(self):
        self.gokapi.add(GokapiFile("Deleted000000001"))
        self.assertEqual(support.run(*self.args("--apply", "-q")).code, 0)
        db = sqlite3.connect(self.target.root / migrate.DB_FILE_NAME)
        db.execute("PRAGMA foreign_keys = ON")
        db.execute("DELETE FROM files")
        db.commit()
        db.close()
        self.assertEqual(
            self.target.query("SELECT file_id FROM legacy_links"), [(None,)]
        )
        again = support.run(*self.args("--apply", "-q"))
        self.assertEqual(again.out, "nothing to migrate\n")
        self.assertEqual(self.target.query("SELECT COUNT(*) FROM files"), [(0,)])

    def test_other_salt_stops(self):
        self.gokapi.add(
            GokapiFile("Protected0000001", password_hash=support.password_sha1("pw-1"))
        )
        self.assertEqual(support.run(*self.args("--apply", "-q")).code, 0)
        other = support.Gokapi(
            self.root / "other",
            config={"Authentication": {"SaltFiles": "z" * 30}},
        )
        other.add(
            GokapiFile(
                "Protected0000002",
                password_hash=support.password_sha1("pw-2", "z" * 30),
            )
        )
        result = support.run(
            "--gokapi", str(other.root), "--data-dir", str(self.target.root), "--apply"
        )
        self.assert_stops(result, 3, "a different compat.legacy_password_salt")

    def test_rollback_on_database_error(self):
        self.gokapi.add(GokapiFile("RolledBack000001"))
        with mock.patch.object(
            migrate.Migration, "new_token", side_effect=sqlite3.OperationalError("boom")
        ):
            result = support.run(*self.args("--apply"))
        self.assert_stops(result, 5, "rolled back: boom")
        self.assertEqual(self.target.query("SELECT COUNT(*) FROM blobs"), [(0,)])
        self.assertEqual(self.target.setting(migrate.SETTING_COMPAT_ENABLED), None)
        stored = [p for p in (self.target.root / "blobs").rglob("*") if p.is_file()]
        self.assertEqual(stored, [])
        self.assertEqual(list((self.target.root / "tmp").iterdir()), [])

    def test_copy_failure(self):
        self.gokapi.add(GokapiFile("CopyFails0000001"))
        opened = []
        real_open = migrate.open_no_follow

        def fail_on_copy(path):
            # The first open reads the head, the second one copies.
            opened.append(path)
            if len(opened) > 1:
                raise OSError(5, "Input/output error")
            return real_open(path)

        with mock.patch.object(migrate, "open_no_follow", side_effect=fail_on_copy):
            result = support.run(*self.args("--apply"))
        self.assert_stops(result, 6, "copying the stored files failed")
        self.assertEqual(self.target.query("SELECT COUNT(*) FROM files"), [(0,)])
        self.assertEqual(list((self.target.root / "tmp").iterdir()), [])

    def test_works_without_network(self):
        self.gokapi.add(GokapiFile("NoNetwork0000001"))

        def refuse(*args, **kwargs):
            raise AssertionError("network access")

        with (
            mock.patch.object(socket, "socket", side_effect=refuse),
            mock.patch.object(socket, "create_connection", side_effect=refuse),
            mock.patch.object(socket, "getaddrinfo", side_effect=refuse),
        ):
            result = support.run(*self.args("--apply"))
        self.assertEqual(result.code, 0, result.err)


class ComposeLayoutTest(MigrationCase):
    layout = "compose"

    def test_compose_paths(self):
        self.gokapi.add(GokapiFile("ComposeFile00001"))
        result, doc = self.run_json()
        self.assertEqual(result.code, 0, result.err)
        locations = doc["locations"]
        self.assertTrue(
            locations["config"]["path"].endswith("gokapi-config/config.json")
        )
        self.assertTrue(locations["data"]["path"].endswith("gokapi-data"))
        self.assertEqual(locations["data"]["source"], "config DataDir")
        self.assertTrue(
            locations["database"]["path"].endswith("gokapi-data/gokapi.sqlite")
        )
        self.assertEqual(doc["summary"]["files_to_migrate"], 1)

    def test_outside_mounts(self):
        doc = json.loads((self.gokapi.config_dir / "config.json").read_text())
        doc["DataDir"] = "/srv/data"
        self.gokapi.write_config(doc)
        result = support.run(*self.args())
        self.assert_stops(result, 2, "outside /app/data and /app/config")


class LocationTest(MigrationCase):
    def test_explicit_paths(self):
        self.gokapi.add(GokapiFile("ExplicitPath0001"))
        result = support.run(
            "--gokapi-config",
            str(self.gokapi.config_dir / "config.json"),
            "--gokapi-data",
            str(self.gokapi.data_dir),
            "--data-dir",
            str(self.target.root),
            "--json",
        )
        self.assertEqual(result.code, 0, result.err)
        doc = result.json()
        self.assertEqual(doc["locations"]["config"]["source"], "argument")
        self.assertEqual(doc["locations"]["database"]["source"], "config DatabaseUrl")

    def test_missing_arguments(self):
        self.assertEqual(support.run("--gokapi", str(self.gokapi.root)).code, 2)
        result = support.run("--data-dir", str(self.target.root))
        self.assert_stops(result, 2, "give --gokapi PATH")

    def test_no_config(self):
        result = support.run(
            "--gokapi", str(self.root), "--data-dir", str(self.target.root)
        )
        self.assert_stops(result, 2, "cannot find the Gokapi configuration")

    def test_missing_database(self):
        self.gokapi.db_path.unlink()
        result = support.run(*self.args())
        self.assert_stops(result, 3, "not found")
        self.assertIn("--gokapi-db FILE", result.err)

    def test_nested_directories(self):
        nested = self.gokapi.data_dir / "securehands"
        support.SecureHands(nested)
        result = support.run(
            "--gokapi", str(self.gokapi.root), "--data-dir", str(nested)
        )
        self.assert_stops(result, 2, "must not contain one another")


class StopTest(MigrationCase):
    def test_user_version(self):
        for version in (13, 15):
            with self.subTest(version):
                self.gokapi.execute(f"PRAGMA user_version = {version}")
                result = support.run(*self.args())
                self.assert_stops(result, 3, f"user_version {version}")
        self.assertIn("newer than v2.2.4", result.err)

    def test_config_version(self):
        for version, text in ((21, "older than v2.2.4"), (23, "newer than v2.2.4")):
            with self.subTest(version):
                doc = json.loads((self.gokapi.config_dir / "config.json").read_text())
                doc["ConfigVersion"] = version
                self.gokapi.write_config(doc)
                result = support.run(*self.args())
                self.assert_stops(result, 3, text)

    def test_short_salt_with_passwords(self):
        salt = "s" * 19
        doc = json.loads((self.gokapi.config_dir / "config.json").read_text())
        doc["Authentication"]["SaltFiles"] = salt
        self.gokapi.write_config(doc)
        self.gokapi.add(GokapiFile("NoPassword000001"))
        self.assertEqual(support.run(*self.args()).code, 0)
        self.gokapi.add(
            GokapiFile(
                "Protected0000001",
                content=b"x",
                password_hash=support.password_sha1("pw", salt),
            )
        )
        result = support.run(*self.args())
        self.assert_stops(result, 3, "shorter than 20 bytes")

    def test_redis(self):
        doc = json.loads((self.gokapi.config_dir / "config.json").read_text())
        doc["DatabaseUrl"] = "redis://127.0.0.1:6379"
        self.gokapi.write_config(doc)
        result = support.run(*self.args())
        self.assert_stops(result, 3, "Redis")

    def test_wal(self):
        wal = Path(str(self.gokapi.db_path) + "-wal")
        wal.write_bytes(b"")
        self.assertEqual(support.run(*self.args()).code, 0)
        wal.write_bytes(b"x" * 32)
        result = support.run(*self.args())
        self.assert_stops(result, 3, "is not empty")

    def test_target_wal(self):
        # A dry run reads the database as immutable and writes no file of the
        # data directory, so a log left by an abnormal end stops it.
        self.gokapi.add(GokapiFile("FileWithLongId0001"))
        wal = self.target.root / (migrate.DB_FILE_NAME + "-wal")
        wal.write_bytes(b"")
        self.assertEqual(support.run(*self.args()).code, 0)
        wal.write_bytes(b"x" * 32)
        before = support.snapshot(self.target.root)
        result = support.run(*self.args())
        self.assert_stops(result, 3, "start SecureHands and stop it normally")
        self.assertEqual(support.snapshot(self.target.root), before)

    @unittest.skipIf(fcntl is None, "flock is not available on Windows")
    def test_running(self):
        fd = os.open(self.target.root / migrate.LOCK_FILE_NAME, os.O_RDWR)
        self.addCleanup(os.close, fd)
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        result = support.run(*self.args())
        self.assert_stops(result, 3, "SecureHands is running")
        fcntl.flock(fd, fcntl.LOCK_UN)
        self.assertEqual(support.run(*self.args()).code, 0)

    def test_control_socket_left(self):
        (self.target.root / migrate.CONTROL_SOCKET_NAME).write_bytes(b"")
        result = support.run(*self.args())
        self.assertEqual(result.code, 0)
        self.assertIn("control.sock remains", result.err)

    def test_not_set_up(self):
        bare = support.SecureHands(self.root / "bare", setup=False)
        result = support.run(
            "--gokapi", str(self.gokapi.root), "--data-dir", str(bare.root)
        )
        self.assert_stops(result, 3, "not set up")

    def test_wrong_secret_key(self):
        key = json.loads(support.SECRET_KEY)
        key["keyring_id"] = "AAAAAAAAAAAAAAAAAAAAAA"
        (self.target.root / "secret.key").write_text(json.dumps(key))
        result = support.run(*self.args())
        self.assert_stops(result, 3, "does not belong to this database")

    def test_schema_version(self):
        self.target.execute(
            "INSERT INTO goose_db_version (version_id, is_applied) VALUES (2, 1)"
        )
        result = support.run(*self.args())
        self.assert_stops(result, 3, "schema version 2")

    def test_other_user(self):
        with mock.patch.object(migrate, "owner_matches", return_value=False):
            result = support.run(*self.args())
        self.assert_stops(result, 3, "run this script as the user that owns")

    def test_free_space(self):
        self.gokapi.add(GokapiFile("NeedsSpace000001"))
        usage = mock.Mock(free=1024)
        with mock.patch.object(migrate.shutil, "disk_usage", return_value=usage):
            result = support.run(*self.args("--apply"))
        self.assert_stops(result, 3, "not enough free space")
        self.assertFalse((self.target.root / "backups").exists())

    def test_versions(self):
        with mock.patch.object(migrate.sqlite3, "sqlite_version_info", (3, 33, 0)):
            self.assert_stops(support.run(*self.args()), 2, "SQLite 3.34.0")
        with mock.patch.object(migrate.sys, "version_info", (3, 10, 9)):
            self.assert_stops(support.run(*self.args()), 2, "Python 3.11")


if __name__ == "__main__":
    unittest.main()

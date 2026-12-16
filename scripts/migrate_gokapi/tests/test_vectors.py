# SPDX-License-Identifier: Apache-2.0
# Copyright 2026 <COPYRIGHT HOLDER>
"""Tests of the conversions that must give the same results as SecureHands:
file names against testdata/sanitize_vectors.json, link tokens against
testdata/token_vectors.json, and media types, digests, old IDs and the
Encryption values of FileMetaData against fixed cases."""

import hashlib
import importlib
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
support = importlib.import_module("support")
migrate = support.migrate
GOB_HEX = support.GOB_HEX
GOB_TYPE_HEX = support.GOB_TYPE_HEX
load_vectors = support.load_vectors


class NameTest(unittest.TestCase):
    def test_sanitize_vectors(self):
        for case in load_vectors("sanitize_vectors.json")["cases"]:
            with self.subTest(case["name"]):
                self.assertEqual(
                    migrate.sanitize_file_name(case["input"]), case["expected"]
                )

    def test_invalid_utf8_becomes_one_replacement_per_byte(self):
        cases = [
            (b"report.pdf", "report.pdf"),
            (b"a\xffb", "a\ufffdb"),
            (b"\xe3\x81.txt", "\ufffd\ufffd.txt"),
            (b"\xc0\xaf", "\ufffd\ufffd"),
            (b"\xed\xa0\x80", "\ufffd\ufffd\ufffd"),
            ("\u5831\u544a".encode(), "\u5831\u544a"),
        ]
        for data, expected in cases:
            with self.subTest(data=data):
                self.assertEqual(migrate.decode_utf8_per_byte(data), expected)

    def test_fold(self):
        cases = [
            ("Report.PDF", "report.pdf"),
            ("\u0130stanbul", "istanbul"),
            ("\u03a3\u039f\u03a6\u0399\u0391", "\u03c3\u03bf\u03c6\u03b9\u03b1"),
            ("\uff21\uff22\uff23", "abc"),
            ("\u2460.txt", "1.txt"),
            ("\u30ac", "\u30ac"),
            ("A\u030a", "\u00e5"),
            ("STRASSE", "strasse"),
        ]
        for name, expected in cases:
            with self.subTest(name=name):
                self.assertEqual(migrate.fold_name(name), expected)


class ContentTypeTest(unittest.TestCase):
    def test_detect(self):
        cases = [
            (b"", "text/plain"),
            (b"%PDF-1.7\n", "application/pdf"),
            (b"\x89PNG\r\n\x1a\n" + bytes(8), "image/png"),
            (b"\xff\xd8\xff\xe0", "image/jpeg"),
            (b"GIF89a" + bytes(4), "image/gif"),
            (b"RIFF\x00\x00\x00\x00WEBPVP8 ", "image/webp"),
            (b"PK\x03\x04" + bytes(26), "application/zip"),
            (b"\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isommp41", "video/mp4"),
            (b"\x00\x00\x00\x1cftypavif\x00\x00\x00\x00avifmif1miaf", "image/avif"),
            (b"\x00\x00\x00\x1cftypmif1\x00\x00\x00\x00mif1avifmiaf", "image/avif"),
            (b"  <!DOCTYPE html><title>x</title>", "text/html"),
            (b"<?xml version='1.0'?><a/>", "text/xml"),
            (b'<svg xmlns="http://www.w3.org/2000/svg"/>', "text/plain"),
            (b"plain words\n", "text/plain"),
            (b"\x00\x01\x02\x03", "application/octet-stream"),
        ]
        for head, expected in cases:
            with self.subTest(head=head):
                self.assertEqual(migrate.detect_content_type(head), expected)

    def test_resolve(self):
        cases = [
            ("a.png", "image/png", "image/png"),
            ("a.jpg", "image/png", "image/png"),
            ("a.docx", "application/zip", self.docx()),
            ("a.zip", "application/zip", "application/zip"),
            ("a.csv", "text/plain", "text/csv"),
            ("a.svg", "text/plain", "text/plain"),
            ("a.svg", "text/xml", "text/xml"),
            ("a.html", "text/html", "text/html"),
            ("a.mov", "application/octet-stream", "video/quicktime"),
            ("a.mov", "image/png", "image/png"),
            ("a.bin", "application/octet-stream", "application/octet-stream"),
            ("a", "text/plain", "text/plain"),
            ("A.PNG", "image/png", "image/png"),
        ]
        for name, sniffed, expected in cases:
            with self.subTest(name=name, sniffed=sniffed):
                self.assertEqual(migrate.resolve_content_type(name, sniffed), expected)

    @staticmethod
    def docx():
        return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

    def test_category(self):
        cases = [
            ("image/png", "image"),
            ("video/mp4", "video"),
            ("audio/mpeg", "audio"),
            ("application/ogg", "audio"),
            ("application/pdf", "document"),
            ("text/plain", "document"),
            (self.docx(), "document"),
            ("application/vnd.oasis.opendocument.text", "document"),
            ("application/zip", "archive"),
            ("application/octet-stream", "other"),
        ]
        for content_type, expected in cases:
            with self.subTest(content_type=content_type):
                self.assertEqual(migrate.type_category(content_type), expected)

    def test_hotlink_format(self):
        cases = [
            ("image/png", "a.png", ("png", False)),
            ("image/png", "a.APNG", ("png", False)),
            ("image/jpeg", "a.jfif", ("jpg", False)),
            ("video/mp4", "a.m4v", ("mp4", True)),
            ("video/webm", "a.webm", ("webm", True)),
            ("image/png", "a.jpg", None),
            ("image/png", "png", None),
            ("image/svg+xml", "a.svg", None),
            ("application/pdf", "a.pdf", None),
        ]
        for content_type, name, expected in cases:
            with self.subTest(content_type=content_type, name=name):
                self.assertEqual(migrate.hotlink_format(content_type, name), expected)


class TokenTest(unittest.TestCase):
    def test_link_token_vectors(self):
        for case in load_vectors("token_vectors.json")["link_tokens"]:
            with self.subTest(case["input_hex"]):
                self.assertEqual(
                    migrate.link_token(bytes.fromhex(case["input_hex"])),
                    case["token"],
                )

    def test_new_values(self):
        token = migrate.new_link_token()
        self.assertEqual(len(token), migrate.LINK_TOKEN_BYTES)
        self.assertTrue(set(token) <= set(migrate.LINK_TOKEN_ALPHABET))
        key = migrate.new_object_key()
        self.assertRegex(key, r"\A[0-9a-f]{32}\Z")
        self.assertNotEqual(key, migrate.new_object_key())


class DigestTest(unittest.TestCase):
    @staticmethod
    def expected(*pieces):
        outer = hashlib.sha256()
        for piece in pieces:
            outer.update(hashlib.sha256(piece).digest())
        return outer.hexdigest()

    def test_pieces(self):
        self.assertEqual(migrate.stored_digest(b""), self.expected(b""))
        self.assertEqual(migrate.stored_digest(b"abc", 4), self.expected(b"abc"))
        self.assertEqual(migrate.stored_digest(b"abcd", 4), self.expected(b"abcd"))
        self.assertEqual(
            migrate.stored_digest(b"abcdefghij", 4),
            self.expected(b"abcd", b"efgh", b"ij"),
        )

    def test_updates_of_any_size(self):
        data = bytes(range(256)) * 5
        digest = migrate.ChunkDigest(100)
        for start in range(0, len(data), 37):
            digest.update(data[start : start + 37])
        self.assertEqual(digest.size, len(data))
        self.assertEqual(digest.hexdigest(), migrate.stored_digest(data, 100))

    def test_default_piece_size(self):
        self.assertEqual(migrate.DIGEST_CHUNK_BYTES, 8388608)


class LegacyIdTest(unittest.TestCase):
    def test_accepted(self):
        for value in ("a", "AbC123._~-", "x" * 128, "...", ".a"):
            with self.subTest(value=value):
                self.assertTrue(migrate.is_legacy_id(value))

    def test_rejected(self):
        for value in (None, "", ".", "..", "x" * 129, "a/b", "a b", "\u00e9", "a%2F"):
            with self.subTest(value=value):
                self.assertFalse(migrate.is_legacy_id(value))


class GobTest(unittest.TestCase):
    def test_encryption_values(self):
        cases = {
            "plain": (False, False),
            "server_side": (True, False),
            "end_to_end": (True, True),
            "key_only": (False, False),
        }
        for name, expected in cases.items():
            with self.subTest(name):
                value = bytes.fromhex(GOB_HEX[name])
                self.assertEqual(migrate.decode_encryption_info(value), expected)

    def test_fields(self):
        value = migrate.decode_gob_struct(bytes.fromhex(GOB_HEX["server_side"]))
        self.assertEqual(
            value,
            {"IsEncrypted": True, "DecryptionKey": b"\xa5" * 32, "Nonce": b"Z" * 12},
        )

    def test_invalid(self):
        server_side = bytes.fromhex(GOB_HEX["server_side"])
        cases = {
            "empty": b"",
            "type only": bytes.fromhex(GOB_TYPE_HEX),
            "value only": bytes.fromhex("07ff800101010100"),
            "truncated": server_side[:-5],
            "data after the value": server_side + b"\x00",
            "undefined field": bytes.fromhex(GOB_TYPE_HEX + "03ff800900"),
            "not gob": b"\x01\x02\x03",
        }
        for name, hex_value in support.GOB_INVALID_HEX.items():
            cases[name] = bytes.fromhex(hex_value)
        for name, data in cases.items():
            with self.subTest(name), self.assertRaises(migrate.GobError):
                migrate.decode_encryption_info(data)


if __name__ == "__main__":
    unittest.main()

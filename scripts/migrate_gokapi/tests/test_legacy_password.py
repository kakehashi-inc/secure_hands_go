# SPDX-License-Identifier: Apache-2.0
# Copyright 2026 <COPYRIGHT HOLDER>
"""Tests of the legacy password hashes and of the encrypted legacy salt
against testdata/legacy_password_vectors.json, which the Go tests share."""

import importlib
import json
import struct
import sys
import unicodedata
import unittest
from pathlib import Path

HERE = Path(__file__).resolve()
sys.path.insert(0, str(HERE.parents[1]))
migrate = importlib.import_module("migrate")

VECTORS_PATH = HERE.parents[3] / "testdata" / "legacy_password_vectors.json"

try:
    from cryptography.hazmat.primitives.kdf.argon2 import Argon2id
except ImportError:
    Argon2id = None


def load_vectors():
    """Returns the content of the shared vectors."""
    with open(VECTORS_PATH, encoding="utf-8") as f:
        return json.load(f)


def b64_std(data):
    """Returns data in standard base64 without padding."""
    return migrate._b64_encode(data, False)


class LegacyHashTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.v = load_vectors()

    def test_format(self):
        f = self.v["format"]
        self.assertEqual(f["prefix"], migrate.LEGACY_HASH_PREFIX)
        self.assertEqual(
            f["prefix"] + f["version"] + "$" + f["params"] + "$",
            migrate.LEGACY_HASH_HEAD,
        )
        self.assertEqual(
            (
                f["scrypt_n"],
                f["scrypt_r"],
                f["scrypt_p"],
                f["salt_bytes"],
                f["hash_bytes"],
            ),
            (
                migrate.LEGACY_SCRYPT_N,
                migrate.LEGACY_SCRYPT_R,
                migrate.LEGACY_SCRYPT_P,
                migrate.LEGACY_SALT_BYTES,
                migrate.LEGACY_HASH_BYTES,
            ),
        )

    def test_hashes(self):
        for h in self.v["hashes"]:
            with self.subTest(h["name"]):
                inner = migrate.legacy_inner_hash(h["password"], h["legacy_salt"])
                self.assertEqual(inner, h["inner_sha1_hex"])
                self.assertTrue(migrate.is_legacy_sha1(inner))
                salt = bytes.fromhex(h["scrypt_salt_hex"])
                self.assertEqual(migrate.wrap_legacy_sha1(inner, salt), h["encoded"])
                self.assertEqual(migrate.parse_legacy_hash(h["encoded"])[0], salt)
                self.assertTrue(
                    migrate.verify_legacy_password(
                        h["password"], h["encoded"], h["legacy_salt"]
                    )
                )

    def test_verify(self):
        for c in self.v["verify"]:
            with self.subTest(c["name"]):
                got = migrate.verify_legacy_password(
                    c["password"], c["encoded"], c["legacy_salt"]
                )
                self.assertEqual(got, c["match"])

    def test_normalized(self):
        # normalized is the NFKC form, or null when it holds a control character.
        for h in self.v["hashes"]:
            with self.subTest(h["name"]):
                nfkc = unicodedata.normalize("NFKC", h["password"])
                control = any(ord(c) <= 0x1F or 0x7F <= ord(c) <= 0x9F for c in nfkc)
                self.assertEqual(h["normalized"], None if control else nfkc)
                self.assertEqual(h["rehash"] is None, control)

    @unittest.skipIf(Argon2id is None, "this cryptography has no Argon2id")
    def test_rehash(self):
        for h in self.v["hashes"]:
            if h["normalized"] is None:
                continue
            with self.subTest(h["name"]):
                salt = bytes.fromhex(h["rehash_salt_hex"])
                kdf = Argon2id(
                    salt=salt, length=32, iterations=2, lanes=1, memory_cost=19456
                )
                key = kdf.derive(h["normalized"].encode("utf-8"))
                params = "$argon2id$v=19$m=19456,t=2,p=1$"
                want = f"{params}{b64_std(salt)}${b64_std(key)}"
                self.assertEqual(h["rehash"], want)

    def test_wrap_rejects(self):
        inner = self.v["hashes"][0]["inner_sha1_hex"]
        for bad in [
            inner.upper(),
            inner[:-1],
            inner + "0",
            inner + "\n",
            "g" * 40,
            inner.encode(),
            None,
        ]:
            with self.subTest(repr(bad)):
                self.assertFalse(migrate.is_legacy_sha1(bad))
                with self.assertRaises(ValueError):
                    migrate.wrap_legacy_sha1(bad)
        for size in (15, 17):
            with self.assertRaises(ValueError):
                migrate.wrap_legacy_sha1(inner, bytes(size))

    def test_wrap_random_salt(self):
        h = self.v["hashes"][0]
        first = migrate.wrap_legacy_sha1(h["inner_sha1_hex"])
        second = migrate.wrap_legacy_sha1(h["inner_sha1_hex"])
        self.assertNotEqual(first, second)
        for encoded in (first, second):
            self.assertEqual(
                len(migrate.parse_legacy_hash(encoded)[0]), migrate.LEGACY_SALT_BYTES
            )
            self.assertTrue(
                migrate.verify_legacy_password(h["password"], encoded, h["legacy_salt"])
            )


class SaltSettingTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.v = load_vectors()
        cls.s = cls.v["salt_setting"]
        cls.keyring = migrate.parse_keyring(cls.s["secret_key"].encode("utf-8"))

    def test_keyring(self):
        self.assertEqual(self.s["key"], migrate.LEGACY_SALT_SETTING)
        self.assertEqual(self.s["purpose"], migrate.PURPOSE_SETTINGS)
        self.assertEqual(
            self.s["aad"].encode("ascii"), migrate.setting_aad(self.s["key"])
        )
        self.assertEqual(self.keyring.id_hex, self.s["keyring_id_hex"])
        self.assertEqual(self.keyring.current, self.s["current"])
        for g in self.s["settings_keys"]:
            key = self.keyring.purpose_key(g["generation"], migrate.PURPOSE_SETTINGS)
            self.assertEqual(key.hex(), g["key_hex"])

    def test_seal(self):
        aad = migrate.setting_aad(self.s["key"])
        plaintext = self.s["plaintext"].encode("utf-8")
        for e in self.s["seal"]:
            with self.subTest(e["name"]):
                sealed = migrate._seal_with_nonce(
                    self.keyring,
                    e["generation"],
                    migrate.PURPOSE_SETTINGS,
                    bytes.fromhex(e["nonce_hex"]),
                    aad,
                    plaintext,
                )
                self.assertEqual(migrate.encode_text(sealed), e["text"])
                self.assertEqual(
                    migrate.open_setting(self.keyring, self.s["key"], e["text"]),
                    plaintext,
                )

    def test_seal_current_generation(self):
        plaintext = self.s["plaintext"].encode("utf-8")
        first = migrate.seal_setting(self.keyring, self.s["key"], plaintext)
        second = migrate.seal_setting(self.keyring, self.s["key"], plaintext)
        self.assertNotEqual(first, second)
        for text in (first, second):
            self.assertTrue(text.startswith("enc:v1:"))
            self.assertFalse(set(text[len("enc:v1:") :]) & set("+/="))
            sealed = migrate.decode_text(text)
            self.assertEqual(struct.unpack(">I", sealed[:4])[0], self.keyring.current)
            self.assertEqual(
                migrate.open_setting(self.keyring, self.s["key"], text), plaintext
            )

    def test_open_fail(self):
        errors = {
            "malformed": migrate.MalformedValueError,
            "unknown_generation": migrate.UnknownGenerationError,
            "decrypt": migrate.DecryptError,
        }
        for e in self.s["open_fail"]:
            with self.subTest(e["name"]), self.assertRaises(errors[e["error"]]):
                migrate.open_setting(self.keyring, self.s["key"], e["text"])

    def test_salt_verifies_hashes(self):
        for e in self.s["seal"]:
            salt = migrate.open_setting(self.keyring, self.s["key"], e["text"]).decode(
                "utf-8"
            )
            for h in self.v["hashes"]:
                with self.subTest(seal=e["name"], hash=h["name"]):
                    self.assertEqual(salt, h["legacy_salt"])
                    self.assertTrue(
                        migrate.verify_legacy_password(
                            h["password"], h["encoded"], salt
                        )
                    )

    def test_canary(self):
        canary = migrate.seal_value(
            self.keyring,
            migrate.PURPOSE_KEK,
            migrate.CANARY_AAD,
            migrate.CANARY_PLAINTEXT,
        )
        self.assertTrue(migrate.canary_matches(self.keyring, canary))
        altered = canary[:-1] + bytes([canary[-1] ^ 1])
        self.assertFalse(migrate.canary_matches(self.keyring, altered))
        settings_key = migrate.seal_value(
            self.keyring,
            migrate.PURPOSE_SETTINGS,
            migrate.CANARY_AAD,
            migrate.CANARY_PLAINTEXT,
        )
        self.assertFalse(migrate.canary_matches(self.keyring, settings_key))

    def test_keyring_rejects(self):
        base = json.loads(self.s["secret_key"])
        key = base["keys"][0]["key"]

        def entry(**changes):
            e = {"generation": 1, "created_at": "2026-12-15T00:00:00Z", "key": key}
            e.update(changes)
            return e

        cases = {
            "unknown member": {"extra": 1},
            "wrong format": {"format": "other"},
            "wrong version": {"version": 2},
            "version as a boolean": {"version": True},
            "version as a fraction": {"version": 1.0},
            "short keyring_id": {"keyring_id": "AQEB"},
            "padded keyring_id": {"keyring_id": base["keyring_id"] + "=="},
            "line break in keyring_id": {
                "keyring_id": base["keyring_id"][:8] + "\n" + base["keyring_id"][8:]
            },
            "current not in keys": {"current": 2},
            "no keys": {"keys": []},
            "generation zero": {"keys": [entry(generation=0)], "current": 0},
            "generation too large": {
                "keys": [entry(generation=2147483648)],
                "current": 2147483648,
            },
            "duplicate generation": {"keys": [entry(), entry()], "current": 1},
            "short key": {"keys": [entry(key="AQID")], "current": 1},
            "missing created_at": {
                "keys": [{"generation": 1, "key": key}],
                "current": 1,
            },
            "null created_at": {"keys": [entry(created_at=None)], "current": 1},
            "created_at without offset": {
                "keys": [entry(created_at="2026-12-15T00:00:00")],
                "current": 1,
            },
            "unknown key member": {"keys": [entry(x=1)], "current": 1},
        }
        for name, changes in cases.items():
            with self.subTest(name):
                doc = dict(base)
                doc.update(changes)
                with self.assertRaises(migrate.KeyringError):
                    migrate.parse_keyring(json.dumps(doc).encode("utf-8"))
        text = self.s["secret_key"].encode("utf-8")
        for name, data in {
            "trailing data": text + b" {}",
            "not JSON": b"secret",
            "not an object": b"[]",
            "byte order mark": b"\xef\xbb\xbf" + text,
        }.items():
            with self.subTest(name), self.assertRaises(migrate.KeyringError):
                migrate.parse_keyring(data)
        self.assertEqual(migrate.parse_keyring(text + b"\n").current, self.s["current"])


if __name__ == "__main__":
    unittest.main()

#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
# Copyright 2026 <COPYRIGHT HOLDER>
"""Migration of the files of Gokapi v2.2.4 into SecureHands.

Reads the configuration, the SQLite database and the stored files of a
stopped Gokapi installation without changing them. Without --apply it only
shows where it found them, which files it would migrate and why it skips
the others. With --apply it backs up the database of a stopped SecureHands
data directory, copies the files that can be downloaded publicly into its
local storage, and in one transaction adds them as shared files, registers
their old download and hotlink IDs for the redirection of old URLs, keeps
their password hashes in the legacy form and turns the redirection on.
The procedure is in the migration guide in the Documents directory.
"""

from __future__ import annotations

import argparse
import base64
import binascii
import contextlib
import datetime
import errno
import hashlib
import hmac
import json
import logging
import os
import posixpath
import re
import secrets
import shutil
import sqlite3
import stat
import struct
import sys
import time
import unicodedata
from dataclasses import dataclass, field
from pathlib import Path

try:
    from cryptography.exceptions import InvalidTag
    from cryptography.hazmat.primitives import hashes
    from cryptography.hazmat.primitives.ciphers.aead import AESGCM
    from cryptography.hazmat.primitives.kdf.hkdf import HKDF
except ImportError as e:
    CRYPTOGRAPHY_IMPORT_ERROR = e
else:
    CRYPTOGRAPHY_IMPORT_ERROR = None

# ---------------------------------------------------------------------------
# Constants
# ---------------------------------------------------------------------------

EXIT_OK = 0
EXIT_USAGE = 2
EXIT_PRECONDITION = 3
EXIT_ROLLED_BACK = 5
EXIT_FILE_IO = 6

MIN_PYTHON = (3, 11)
MIN_SQLITE = (3, 34, 0)

# The supported Gokapi data: v2.2.4 writes ConfigVersion 22 to config.json
# and the user_version 14 to its SQLite database.
SOURCE_CONFIG_VERSION = 22
SOURCE_USER_VERSION = 14
# Gokapi replaces a SaltFiles shorter than this many UTF-8 bytes when it
# starts, so no stored password hash was made with such a value.
MIN_SALT_FILES_BYTES = 20
SQLITE_URL_PREFIX = "sqlite://"
DEFAULT_SOURCE_DB_NAME = "gokapi.sqlite"
# The Docker image of Gokapi runs in /app and keeps its configuration in
# /app/config and its data in /app/data; the docker-compose file mounts them
# from gokapi-config and gokapi-data next to it.
CONTAINER_WORKDIR = "/app"
COMPOSE_MOUNTS = (("/app/data", "gokapi-data"), ("/app/config", "gokapi-config"))
LAYOUT_STANDARD = "standard"
LAYOUT_COMPOSE = "compose"

# How each location was decided.
FROM_ARGUMENT = "argument"
FROM_DATA_DIR = "config DataDir"
FROM_DATABASE_URL = "config DatabaseUrl"
FROM_DEFAULT = "default"

SOURCE_FILE_COLUMNS = (
    "Id",
    "Name",
    "SHA1",
    "ExpireAt",
    "SizeBytes",
    "DownloadsRemaining",
    "DownloadCount",
    "PasswordHash",
    "HotlinkId",
    "AwsBucket",
    "Encryption",
    "UnlimitedDownloads",
    "UnlimitedTime",
    "UploadDate",
    "PendingDeletion",
    "UploadRequestId",
)
SOURCE_INT_COLUMNS = (
    "ExpireAt",
    "SizeBytes",
    "DownloadsRemaining",
    "DownloadCount",
    "UnlimitedDownloads",
    "UnlimitedTime",
    "UploadDate",
    "PendingDeletion",
)
SOURCE_HOTLINK_COLUMNS = ("Id", "FileId")

# The SecureHands data directory.
DB_FILE_NAME = "secure_hands.db"
LOCK_FILE_NAME = "secure_hands.lock"
CONTROL_SOCKET_NAME = "control.sock"
SECRET_KEY_FILE_NAME = "secret.key"
BLOBS_DIR_NAME = "blobs"
TMP_DIR_NAME = "tmp"
BACKUPS_DIR_NAME = "backups"
IMPORT_DIR_PREFIX = "import-"
BACKUP_PREFIX = "pre-import"
BACKUP_GENERATIONS = 3
BACKUP_NAME_RETRIES = 5
# The schema versions (goose_db_version) whose tables this script writes.
SUPPORTED_SCHEMA_VERSIONS = frozenset({1})
TARGET_COLUMNS = {
    "storage_backends": ("id", "kind", "is_upload_target"),
    "blobs": (
        "id",
        "storage_backend_id",
        "object_key",
        "content_size",
        "stored_size",
        "stored_digest",
        "digest_chunk_bytes",
        "server_header",
        "kek_id",
        "wrapped_dek",
        "e2e_header",
        "ref_count",
        "created_at",
    ),
    "files": (
        "id",
        "share_token",
        "hotlink_token",
        "blob_id",
        "name",
        "name_fold",
        "content_type",
        "type_category",
        "size_bytes",
        "password_hash",
        "password_version",
        "expires_at",
        "downloads_remaining",
        "download_count",
        "created_at",
        "updated_at",
    ),
    "legacy_links": ("kind", "legacy_id", "file_id", "imported_at"),
    "settings": ("key", "value"),
    "system_state": (
        "id",
        "settings_revision",
        "keyring_id",
        "key_canary",
        "setup_completed_at",
    ),
    "audit_logs": (
        "occurred_at",
        "actor_type",
        "actor_user_id",
        "actor_name",
        "action",
        "result",
        "details",
    ),
}
SETTING_PUBLIC_URL = "server.public_url"
SETTING_MIN_FREE_BYTES = "upload.min_free_bytes"
SETTING_SERVER_POLICY = "encryption.server_policy"
SETTING_COMPAT_ENABLED = "compat.enabled"
DEFAULT_MIN_FREE_BYTES = 1 << 30
MAX_MIN_FREE_BYTES = 1 << 40
DEFAULT_SERVER_POLICY = "optional_on"
# Server-side encryption policies under which every file must be encrypted
# after the migration with storage encrypt-existing.
ENCRYPTING_POLICIES = frozenset({"optional_on", "required"})
AUDIT_ACTION = "legacy_links.import"
AUDIT_ACTOR = "cli_local"
LINK_DOWNLOAD = "download"
LINK_HOTLINK = "hotlink"

# Link tokens: 26 random bytes, each selecting LINK_TOKEN_ALPHABET[b & 31].
LINK_TOKEN_BYTES = 26
LINK_TOKEN_ALPHABET = "abcdefghijklmnopqrstuvwxyz234567"
# Object keys: 16 random bytes in lower-case hexadecimal.
OBJECT_KEY_BYTES = 16
# A new token or key that is already used is replaced this many times.
TOKEN_RETRIES = 3
# stored_digest of a migrated blob: the SHA-256 of the SHA-256 digests of
# its consecutive pieces of this many bytes.
DIGEST_CHUNK_BYTES = 8 * 1024 * 1024
COPY_BUFFER_BYTES = 1024 * 1024
# Old download IDs shorter than this are reported as easy to guess.
SHORT_LEGACY_ID = 10
# Hidden old IDs show this many leading characters, at most half of the ID.
SHOWN_ID_CHARS = 4
ELLIPSIS = "\u2026"
FILE_ATTRIBUTE_REPARSE_POINT = 0x400

# Old IDs that the redirection accepts: 1 to 128 of A-Z a-z 0-9 - . _ ~,
# other than "." and "..".
_LEGACY_ID = re.compile(r"[A-Za-z0-9._~-]{1,128}")

# Legacy password hashes. Gokapi stores a file password as the lower-case
# hexadecimal SHA-1 of the password followed by its SaltFiles value.
# SecureHands stores that digest wrapped in scrypt as
# $sh-legacy-sha1-scrypt$v=1$ln=15,r=8,p=3$<salt>$<hash> (standard base64
# without padding, 16-byte salt, 32-byte hash) and keeps SaltFiles, the
# legacy salt, encrypted in the setting compat.legacy_password_salt.
LEGACY_HASH_PREFIX = "$sh-legacy-sha1-scrypt$"
LEGACY_HASH_HEAD = LEGACY_HASH_PREFIX + "v=1$ln=15,r=8,p=3$"
LEGACY_SCRYPT_N = 1 << 15
LEGACY_SCRYPT_R = 8
LEGACY_SCRYPT_P = 3
LEGACY_SALT_BYTES = 16
LEGACY_HASH_BYTES = 32
# scrypt with N = 2^15 and r = 8 needs 32 MiB, above the OpenSSL default
# limit of hashlib.scrypt.
LEGACY_SCRYPT_MAXMEM = 64 * 1024 * 1024
LEGACY_SALT_SETTING = "compat.legacy_password_salt"

# secret.key and encrypted values (AES-256-GCM): generation (u32,
# big-endian) || nonce 12 || ciphertext and tag 16, with keys derived per
# purpose by HKDF-SHA256.
KEYRING_FORMAT = "secure_hands.keyring"
KEYRING_VERSION = 1
KEYRING_ID_BYTES = 16
KEY_BYTES = 32
MAX_GENERATION = 2147483647
MAX_KEYRING_FILE_BYTES = 1 << 20
HKDF_SALT = b"secure_hands/keyring/v1"
PURPOSE_KEK = "kek"
PURPOSE_SETTINGS = "settings"
GENERATION_BYTES = 4
NONCE_BYTES = 12
TAG_BYTES = 16
SEALED_OVERHEAD = GENERATION_BYTES + NONCE_BYTES + TAG_BYTES
SEALED_TEXT_PREFIX = "enc:v1:"
CANARY_PLAINTEXT = b"secure_hands"
CANARY_AAD = b"system_state/key_canary/1"

_SHA1_HEX = re.compile(r"[0-9a-f]{40}")
_B64_STD = re.compile(r"[A-Za-z0-9+/]*")
_B64_URL = re.compile(r"[A-Za-z0-9_-]*")
_RFC3339 = re.compile(r"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})")

# Why a file is not migrated (JSON key and text).
SKIP_REASONS = {
    "file_request": "received through a file request",
    "pending_deletion": "pending deletion",
    "expired": "expired",
    "s3": "stored in S3",
    "end_to_end": "end-to-end encrypted",
    "legacy_id": "legacy ID out of supported format",
    "password_format": "unknown password format",
    "content_missing": "stored file missing",
    "size_mismatch": "size does not match SizeBytes",
    "unreadable_row": "unreadable row",
}
# Files that stop the migration when no other reason skips them.
ABORT_REASONS = {
    "server_side": "server-side encrypted",
    "encryption_unreadable": "unreadable Encryption value",
}
# Why a hotlink is not recreated.
HOTLINK_REASONS = {
    "file_not_migrated": "file not migrated",
    "legacy_id": "legacy ID out of supported format",
    "password": "password protected",
    "unsupported_format": "unsupported format",
    "content_mismatch": "content does not match the extension",
    "limited_video": "video with a download limit",
}

OUTCOME_MIGRATE = "migrate"
OUTCOME_SKIP = "skip"
OUTCOME_DONE = "already_migrated"
OUTCOME_ABORT = "abort"
OUTCOME_RECREATE = "recreate"

MODE_TEXT = "text"
MODE_QUIET = "quiet"
MODE_JSON = "json"

LOG = logging.getLogger("migrate_gokapi")


class Abort(Exception):
    """Stops the run with an exit code and a message for stderr."""

    def __init__(self, code: int, message: str) -> None:
        super().__init__(message)
        self.code = code
        self.message = message


# ---------------------------------------------------------------------------
# Encodings
# ---------------------------------------------------------------------------


def _b64_encode(data: bytes, url: bool) -> str:
    """Returns data in base64 without padding, URL-safe when url is true."""
    encoded = base64.urlsafe_b64encode(data) if url else base64.b64encode(data)
    return encoded.rstrip(b"=").decode("ascii")


def _b64_decode(text: str, url: bool) -> bytes:
    """Decodes base64 without padding, URL-safe when url is true. Padding,
    line breaks, other characters and set bits after the last byte raise
    ValueError."""
    pattern = _B64_URL if url else _B64_STD
    if (
        not isinstance(text, str)
        or pattern.fullmatch(text) is None
        or len(text) % 4 == 1
    ):
        raise ValueError("not base64 without padding")
    padded = text + "=" * (-len(text) % 4)
    try:
        data = (
            base64.urlsafe_b64decode(padded)
            if url
            else base64.b64decode(padded, validate=True)
        )
    except binascii.Error as e:
        raise ValueError("not base64 without padding") from e
    if _b64_encode(data, url) != text:
        raise ValueError("not in canonical base64")
    return data


def decode_utf8_per_byte(data: bytes) -> str:
    """Decodes UTF-8 and replaces each byte that is not part of a valid
    sequence with U+FFFD, one replacement per byte."""
    parts = []
    while True:
        try:
            parts.append(data.decode("utf-8"))
            return "".join(parts)
        except UnicodeDecodeError as e:
            parts.append(data[: e.start].decode("utf-8"))
            parts.append("\ufffd")
            data = data[e.start + 1 :]


# ---------------------------------------------------------------------------
# Legacy password hashes
# ---------------------------------------------------------------------------


def is_legacy_sha1(value: object) -> bool:
    """Reports whether value is a Gokapi file password hash that can be
    migrated: exactly 40 lower-case hexadecimal digits."""
    return isinstance(value, str) and _SHA1_HEX.fullmatch(value) is not None


def legacy_inner_hash(password: str, legacy_salt: str) -> str:
    """Returns the lower-case hexadecimal SHA-1 of the UTF-8 password, as
    given and not normalized, followed by the UTF-8 legacy salt."""
    # SHA-1 reproduces the stored digest; scrypt protects it.
    digest = hashlib.sha1(usedforsecurity=False)
    digest.update(password.encode("utf-8"))
    digest.update(legacy_salt.encode("utf-8"))
    return digest.hexdigest()


def _legacy_scrypt(inner_hex: str, scrypt_salt: bytes) -> bytes:
    """Returns the scrypt hash of a legacy digest with the legacy
    parameters."""
    return hashlib.scrypt(
        inner_hex.encode("ascii"),
        salt=scrypt_salt,
        n=LEGACY_SCRYPT_N,
        r=LEGACY_SCRYPT_R,
        p=LEGACY_SCRYPT_P,
        maxmem=LEGACY_SCRYPT_MAXMEM,
        dklen=LEGACY_HASH_BYTES,
    )


def wrap_legacy_sha1(sha1_hex: str, scrypt_salt: bytes | None = None) -> str:
    """Returns the legacy hash that SecureHands stores for a Gokapi file
    password hash (is_legacy_sha1): the digest wrapped in scrypt with
    scrypt_salt, 16 random bytes unless given. Raises ValueError for any
    other digest or salt length."""
    if not is_legacy_sha1(sha1_hex):
        raise ValueError("the password hash is not 40 lower-case hexadecimal digits")
    if scrypt_salt is None:
        scrypt_salt = secrets.token_bytes(LEGACY_SALT_BYTES)
    if len(scrypt_salt) != LEGACY_SALT_BYTES:
        raise ValueError(f"the scrypt salt must be {LEGACY_SALT_BYTES} bytes")
    key = _legacy_scrypt(sha1_hex, scrypt_salt)
    return (
        LEGACY_HASH_HEAD
        + _b64_encode(scrypt_salt, False)
        + "$"
        + _b64_encode(key, False)
    )


def parse_legacy_hash(encoded: str) -> tuple[bytes, bytes]:
    """Returns the scrypt salt and hash of a legacy hash with exactly the
    version and parameters of LEGACY_HASH_HEAD, a 16-byte salt and a 32-byte
    hash. Raises ValueError for any other text."""
    if not isinstance(encoded, str) or not encoded.startswith(LEGACY_HASH_HEAD):
        raise ValueError("not a legacy password hash")
    parts = encoded[len(LEGACY_HASH_HEAD) :].split("$")
    if len(parts) != 2:
        raise ValueError("not a legacy password hash")
    salt = _b64_decode(parts[0], False)
    key = _b64_decode(parts[1], False)
    if len(salt) != LEGACY_SALT_BYTES or len(key) != LEGACY_HASH_BYTES:
        raise ValueError("not a legacy password hash")
    return salt, key


def verify_legacy_password(password: str, encoded: str, legacy_salt: str) -> bool:
    """Reports whether password, used as given without normalization,
    matches the legacy hash encoded made with legacy_salt. A malformed hash,
    other parameters and an empty legacy_salt never match."""
    try:
        salt, key = parse_legacy_hash(encoded)
    except ValueError:
        return False
    if not legacy_salt:
        return False
    return hmac.compare_digest(
        _legacy_scrypt(legacy_inner_hash(password, legacy_salt), salt), key
    )


# ---------------------------------------------------------------------------
# secret.key and encrypted values
# ---------------------------------------------------------------------------


class KeyringError(ValueError):
    """secret.key whose content cannot be used."""


class SealedValueError(ValueError):
    """An encrypted value that cannot be opened."""


class MalformedValueError(SealedValueError):
    """An encrypted value that is too short or not in the text form."""


class UnknownGenerationError(SealedValueError):
    """An encrypted value of a key generation that secret.key does not hold."""


class DecryptError(SealedValueError):
    """An encrypted value whose authentication failed: a wrong key, a wrong
    AAD or altered bytes."""


@dataclass(frozen=True)
class Keyring:
    """The content of secret.key: the keyring identifier, the current
    generation and the 32-byte key of every generation."""

    keyring_id: bytes
    current: int
    keys: dict[int, bytes]

    @property
    def id_hex(self) -> str:
        """The identifier in lower-case hexadecimal, the form of
        system_state.keyring_id."""
        return self.keyring_id.hex()

    def purpose_key(self, generation: int, purpose: str) -> bytes:
        """Returns the key for purpose of generation; UnknownGenerationError
        when the keyring does not hold the generation."""
        ikm = self.keys.get(generation)
        if ikm is None:
            raise UnknownGenerationError(
                f"key generation {generation} is not in secret.key"
            )
        return derive_key(ikm, purpose)


def derive_key(ikm: bytes, purpose: str) -> bytes:
    """Returns the key for purpose of a generation key: HKDF-SHA256 with the
    salt secure_hands/keyring/v1 and the info secure_hands/<purpose>/v1."""
    info = f"secure_hands/{purpose}/v1".encode("ascii")
    return HKDF(
        algorithm=hashes.SHA256(), length=KEY_BYTES, salt=HKDF_SALT, info=info
    ).derive(ikm)


def _int_member(obj: dict, name: str, where: str) -> int:
    """Returns the JSON integer obj[name]; KeyringError otherwise."""
    value = obj.get(name)
    if type(value) is not int:
        raise KeyringError(f"{where}{name} must be an integer")
    return value


def _str_member(obj: dict, name: str, where: str) -> str:
    """Returns the JSON string obj[name]; KeyringError otherwise."""
    value = obj.get(name)
    if not isinstance(value, str):
        raise KeyringError(f"{where}{name} must be a string")
    return value


def _key_bytes(text: str, size: int, where: str) -> bytes:
    """Decodes base64url without padding of size bytes; KeyringError
    otherwise."""
    try:
        data = _b64_decode(text, True)
    except ValueError:
        raise KeyringError(f"{where}: not base64url without padding") from None
    if len(data) != size:
        raise KeyringError(f"{where}: decodes to {len(data)} bytes, expected {size}")
    return data


def _valid_time(text: str) -> bool:
    """Reports whether text is an RFC 3339 date and time with an offset."""
    if _RFC3339.fullmatch(text) is None:
        return False
    try:
        datetime.datetime.fromisoformat(text)
    except ValueError:
        return False
    return True


def parse_keyring(data: bytes) -> Keyring:
    """Decodes and validates the JSON content of secret.key: no unknown
    members, the expected format and version, a 16-byte identifier,
    generations from 1 to MAX_GENERATION without duplicates, each with an
    RFC 3339 created_at and a 32-byte key, and a current generation that is
    present. Raises KeyringError."""
    try:
        doc = json.loads(data.decode("utf-8"))
    except (UnicodeDecodeError, ValueError) as e:
        raise KeyringError(f"malformed JSON: {e}") from None
    if not isinstance(doc, dict):
        raise KeyringError("malformed JSON: not an object")
    unknown = set(doc) - {"format", "version", "keyring_id", "current", "keys"}
    if unknown:
        raise KeyringError(f"unknown member {min(unknown)}")
    if doc.get("format") != KEYRING_FORMAT:
        raise KeyringError(
            f"format is {doc.get('format')!r}, expected {KEYRING_FORMAT!r}"
        )
    if _int_member(doc, "version", "") != KEYRING_VERSION:
        raise KeyringError(
            f"version is {doc.get('version')!r}, expected {KEYRING_VERSION}"
        )
    keyring_id = _key_bytes(
        _str_member(doc, "keyring_id", ""), KEYRING_ID_BYTES, "keyring_id"
    )
    entries = doc.get("keys")
    if not isinstance(entries, list):
        raise KeyringError("keys must be an array")
    keys: dict[int, bytes] = {}
    for i, entry in enumerate(entries):
        where = f"keys[{i}]."
        if not isinstance(entry, dict):
            raise KeyringError(f"keys[{i}] must be an object")
        unknown = set(entry) - {"generation", "created_at", "key"}
        if unknown:
            raise KeyringError(f"{where}unknown member {min(unknown)}")
        generation = _int_member(entry, "generation", where)
        if not 1 <= generation <= MAX_GENERATION:
            raise KeyringError(
                f"{where}generation {generation} is outside 1 to {MAX_GENERATION}"
            )
        if generation in keys:
            raise KeyringError(f"{where}generation {generation} appears more than once")
        created_at = entry.get("created_at")
        if not isinstance(created_at, str) or not _valid_time(created_at):
            raise KeyringError(f"{where}created_at is missing")
        keys[generation] = _key_bytes(
            _str_member(entry, "key", where), KEY_BYTES, where + "key"
        )
    current = _int_member(doc, "current", "")
    if current not in keys:
        raise KeyringError(f"current generation {current} is not in keys")
    return Keyring(keyring_id=keyring_id, current=current, keys=keys)


def load_keyring(path: Path) -> Keyring:
    """Reads and validates secret.key at path (parse_keyring). A file larger
    than MAX_KEYRING_FILE_BYTES raises KeyringError; read errors raise
    OSError."""
    with open(path, "rb") as f:
        data = f.read(MAX_KEYRING_FILE_BYTES + 1)
    if len(data) > MAX_KEYRING_FILE_BYTES:
        raise KeyringError(f"the file is larger than {MAX_KEYRING_FILE_BYTES} bytes")
    return parse_keyring(data)


def _seal_with_nonce(
    keyring: Keyring,
    generation: int,
    purpose: str,
    nonce: bytes,
    aad: bytes,
    plaintext: bytes,
) -> bytes:
    """Encrypts plaintext with the key for purpose of generation, nonce and
    aad."""
    key = keyring.purpose_key(generation, purpose)
    return (
        struct.pack(">I", generation)
        + nonce
        + AESGCM(key).encrypt(nonce, plaintext, aad)
    )


def seal_value(keyring: Keyring, purpose: str, aad: bytes, plaintext: bytes) -> bytes:
    """Encrypts plaintext with the key for purpose of the current generation,
    a random nonce and aad, and returns the encrypted value."""
    nonce = secrets.token_bytes(NONCE_BYTES)
    return _seal_with_nonce(keyring, keyring.current, purpose, nonce, aad, plaintext)


def open_value(keyring: Keyring, purpose: str, aad: bytes, sealed: bytes) -> bytes:
    """Decrypts an encrypted value sealed for purpose and aad with the
    generation recorded in it. Raises MalformedValueError for a value shorter
    than SEALED_OVERHEAD, UnknownGenerationError for a generation that the
    keyring does not hold and DecryptError when the authentication fails."""
    if len(sealed) < SEALED_OVERHEAD:
        raise MalformedValueError("malformed encrypted value")
    (generation,) = struct.unpack(">I", sealed[:GENERATION_BYTES])
    key = keyring.purpose_key(generation, purpose)
    nonce = sealed[GENERATION_BYTES : GENERATION_BYTES + NONCE_BYTES]
    try:
        return AESGCM(key).decrypt(nonce, sealed[GENERATION_BYTES + NONCE_BYTES :], aad)
    except InvalidTag:
        raise DecryptError("encrypted value cannot be decrypted") from None


def encode_text(sealed: bytes) -> str:
    """Returns the text form of an encrypted value: SEALED_TEXT_PREFIX and
    base64url without padding."""
    return SEALED_TEXT_PREFIX + _b64_encode(sealed, True)


def decode_text(text: str) -> bytes:
    """Returns the encrypted value of a text form. A text without
    SEALED_TEXT_PREFIX, with characters outside base64url without padding
    (line breaks included) or shorter than SEALED_OVERHEAD bytes raises
    MalformedValueError."""
    if not isinstance(text, str) or not text.startswith(SEALED_TEXT_PREFIX):
        raise MalformedValueError("malformed encrypted value")
    try:
        sealed = _b64_decode(text[len(SEALED_TEXT_PREFIX) :], True)
    except ValueError:
        raise MalformedValueError("malformed encrypted value") from None
    if len(sealed) < SEALED_OVERHEAD:
        raise MalformedValueError("malformed encrypted value")
    return sealed


def setting_aad(key: str) -> bytes:
    """Returns the AAD of the value of the secret setting key:
    settings/value/<key>."""
    return ("settings/value/" + key).encode("ascii")


def seal_setting(keyring: Keyring, key: str, plaintext: bytes) -> str:
    """Encrypts the value of the secret setting key in the text form, for the
    purpose settings and the AAD setting_aad(key)."""
    return encode_text(
        seal_value(keyring, PURPOSE_SETTINGS, setting_aad(key), plaintext)
    )


def open_setting(keyring: Keyring, key: str, text: str) -> bytes:
    """Decrypts the text form of the secret setting key (open_value)."""
    return open_value(keyring, PURPOSE_SETTINGS, setting_aad(key), decode_text(text))


def canary_matches(keyring: Keyring, canary: bytes) -> bool:
    """Reports whether system_state.key_canary opens to CANARY_PLAINTEXT
    with the keyring."""
    try:
        return open_value(keyring, PURPOSE_KEK, CANARY_AAD, canary) == CANARY_PLAINTEXT
    except SealedValueError:
        return False


# ---------------------------------------------------------------------------
# File names
# ---------------------------------------------------------------------------

MAX_FILE_NAME_BYTES = 255
MAX_KEPT_EXTENSION_BYTES = 16
FALLBACK_FILE_NAME = "file"
# Characters that sanitize_file_name drops besides the C0 and C1 controls
# and DEL: the bidirectional controls, the zero width space, the line and
# paragraph separators and the byte order mark. The zero width non-joiner
# and joiner are kept.
_REMOVED_CHARS = frozenset(
    {0x061C, 0x200E, 0x200F, 0x200B, 0x2028, 0x2029, 0xFEFF}
    | set(range(0x202A, 0x202F))
    | set(range(0x2066, 0x206A))
)
# The characters with the Unicode White_Space property.
_WHITE_SPACE = frozenset(
    {0x20, 0x85, 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000}
    | set(range(0x09, 0x0E))
    | set(range(0x2000, 0x200B))
)
# The device names of Windows, in upper case.
_RESERVED_NAMES = frozenset(
    {"CON", "PRN", "AUX", "NUL"}
    | {prefix + d for prefix in ("COM", "LPT") for d in "0123456789\u00b9\u00b2\u00b3"}
)


def _simple_upper(text: str) -> str:
    """Upper-cases text one character at a time with the one-character
    mappings only; a character whose upper case is longer stays."""
    out = []
    for ch in text:
        upper = ch.upper()
        out.append(upper if len(upper) == 1 else ch)
    return "".join(out)


def _simple_lower(text: str) -> str:
    """Lower-cases text one character at a time with the one-character
    mappings of UnicodeData (U+0130 becomes "i"), without the final sigma
    rule."""
    out = []
    for ch in text:
        lower = ch.lower()
        if len(lower) == 1:
            out.append(lower)
        elif ch == "\u0130":
            out.append("i")
        else:
            out.append(ch)
    return "".join(out)


def sanitize_file_name(name: str) -> str:
    """Returns name made safe to store and to offer for download, in this
    order: control, bidirectional and invisible separator characters are
    dropped; "/" and "\\" become "_"; the result is put in NFC; leading and
    trailing white space and trailing dots are removed; a Windows device
    name before the first dot gets a leading "_"; a name over 255 UTF-8
    bytes is cut at a character boundary, keeping an extension of up to 16
    bytes; an empty result becomes "file"."""
    kept = []
    for ch in name:
        cp = ord(ch)
        if cp <= 0x1F or 0x7F <= cp <= 0x9F or cp in _REMOVED_CHARS:
            continue
        kept.append("_" if ch in "/\\" else ch)
    text = unicodedata.normalize("NFC", "".join(kept))
    start, end = 0, len(text)
    while start < end and ord(text[start]) in _WHITE_SPACE:
        start += 1
    while end > start and (text[end - 1] == "." or ord(text[end - 1]) in _WHITE_SPACE):
        end -= 1
    text = text[start:end]
    if _simple_upper(text.split(".", 1)[0]) in _RESERVED_NAMES:
        text = "_" + text
    text = _truncate_name(text)
    return text or FALLBACK_FILE_NAME


def _truncate_name(text: str) -> str:
    """Cuts text to MAX_FILE_NAME_BYTES UTF-8 bytes at a character boundary.
    An extension (after the last dot) of 1 to MAX_KEPT_EXTENSION_BYTES bytes
    is kept and the part before it is cut."""
    data = text.encode("utf-8")
    if len(data) <= MAX_FILE_NAME_BYTES:
        return text
    ext = b""
    dot = data.rfind(b".")
    if dot > 0 and 1 <= len(data) - dot - 1 <= MAX_KEPT_EXTENSION_BYTES:
        ext = data[dot:]
        data = data[:dot]
    limit = MAX_FILE_NAME_BYTES - len(ext)
    if len(data) > limit:
        while limit > 0 and data[limit] & 0xC0 == 0x80:
            limit -= 1
        data = data[:limit]
    return (data + ext).decode("utf-8")


def fold_name(name: str) -> str:
    """Returns the form of a name that names are compared and sorted by
    (files.name_fold): NFKC, then lower case one character at a time."""
    return _simple_lower(unicodedata.normalize("NFKC", name))


# ---------------------------------------------------------------------------
# Content types
# ---------------------------------------------------------------------------

OCTET_STREAM = "application/octet-stream"
TEXT_PLAIN = "text/plain"
SNIFF_BYTES = 512
CATEGORY_IMAGE = "image"
CATEGORY_VIDEO = "video"
CATEGORY_AUDIO = "audio"
CATEGORY_DOCUMENT = "document"
CATEGORY_ARCHIVE = "archive"
CATEGORY_OTHER = "other"

_SNIFF_WHITESPACE = b"\t\n\x0c\r "
_SNIFF_BINARY = frozenset(
    set(range(0x00, 0x09)) | {0x0B} | set(range(0x0E, 0x1B)) | set(range(0x1C, 0x20))
)
# HTML tags of the MIME Sniffing Standard: matched after leading white
# space, letters in any case, followed by a space or ">".
_SNIFF_HTML_TAGS = (
    b"<!DOCTYPE HTML",
    b"<HTML",
    b"<HEAD",
    b"<SCRIPT",
    b"<IFRAME",
    b"<H1",
    b"<DIV",
    b"<FONT",
    b"<TABLE",
    b"<A",
    b"<STYLE",
    b"<TITLE",
    b"<B",
    b"<BODY",
    b"<BR",
    b"<P",
    b"<!--",
)
_RIFF_MASK = b"\xff\xff\xff\xff\x00\x00\x00\x00\xff\xff\xff\xff"
# Signatures as (pattern, mask, media type), tried in order. With a mask,
# the content must be at least as long as the pattern and its leading bytes
# ANDed with the mask must equal the pattern; without one, the content must
# start with the pattern. The MP4 check comes between the two tuples.
_SNIFF_SIGNATURES = (
    (b"%PDF-", None, "application/pdf"),
    (b"%!PS-Adobe-", None, "application/postscript"),
    (b"\xfe\xff\x00\x00", b"\xff\xff\x00\x00", TEXT_PLAIN),
    (b"\xff\xfe\x00\x00", b"\xff\xff\x00\x00", TEXT_PLAIN),
    (b"\xef\xbb\xbf\x00", b"\xff\xff\xff\x00", TEXT_PLAIN),
    (b"\x00\x00\x01\x00", None, "image/x-icon"),
    (b"\x00\x00\x02\x00", None, "image/x-icon"),
    (b"BM", None, "image/bmp"),
    (b"GIF87a", None, "image/gif"),
    (b"GIF89a", None, "image/gif"),
    (b"RIFF\x00\x00\x00\x00WEBPVP", _RIFF_MASK + b"\xff\xff", "image/webp"),
    (b"\x89PNG\r\n\x1a\n", None, "image/png"),
    (b"\xff\xd8\xff", None, "image/jpeg"),
    (b"FORM\x00\x00\x00\x00AIFF", _RIFF_MASK, "audio/aiff"),
    (b"ID3", None, "audio/mpeg"),
    (b"OggS\x00", None, "application/ogg"),
    (b"MThd\x00\x00\x00\x06", None, "audio/midi"),
    (b"RIFF\x00\x00\x00\x00AVI ", _RIFF_MASK, "video/avi"),
    (b"RIFF\x00\x00\x00\x00WAVE", _RIFF_MASK, "audio/wave"),
)
_SNIFF_SIGNATURES_AFTER_MP4 = (
    (b"\x1a\x45\xdf\xa3", None, "video/webm"),
    (b"\x00" * 34 + b"LP", b"\x00" * 34 + b"\xff\xff", "application/vnd.ms-fontobject"),
    (b"\x00\x01\x00\x00", None, "font/ttf"),
    (b"OTTO", None, "font/otf"),
    (b"ttcf", None, "font/collection"),
    (b"wOFF", None, "font/woff"),
    (b"wOF2", None, "font/woff2"),
    (b"\x1f\x8b\x08", None, "application/x-gzip"),
    (b"PK\x03\x04", None, "application/zip"),
    (b"Rar!\x1a\x07\x00", None, "application/x-rar-compressed"),
    (b"Rar!\x1a\x07\x01\x00", None, "application/x-rar-compressed"),
    (b"\x00asm", None, "application/wasm"),
)

# Media types of the file name extensions (lower case, without the dot),
# with a mark: "zip" for a document stored as a ZIP archive, "text" for a
# text format and "undetectable" for a format that content sniffing does
# not recognize.
_EXTENSION_TYPES = {
    "png": ("image/png", ""),
    "apng": ("image/png", ""),
    "jpg": ("image/jpeg", ""),
    "jpeg": ("image/jpeg", ""),
    "jpe": ("image/jpeg", ""),
    "jfif": ("image/jpeg", ""),
    "gif": ("image/gif", ""),
    "webp": ("image/webp", ""),
    "bmp": ("image/bmp", ""),
    "ico": ("image/x-icon", ""),
    "avif": ("image/avif", ""),
    "svg": ("image/svg+xml", ""),
    "tif": ("image/tiff", "undetectable"),
    "tiff": ("image/tiff", "undetectable"),
    "heic": ("image/heic", "undetectable"),
    "heif": ("image/heif", "undetectable"),
    "mp4": ("video/mp4", ""),
    "m4v": ("video/mp4", ""),
    "webm": ("video/webm", ""),
    "mov": ("video/quicktime", "undetectable"),
    "mkv": ("video/x-matroska", ""),
    "avi": ("video/avi", ""),
    "mp3": ("audio/mpeg", ""),
    "wav": ("audio/wave", ""),
    "aif": ("audio/aiff", ""),
    "aiff": ("audio/aiff", ""),
    "ogg": ("application/ogg", ""),
    "oga": ("application/ogg", ""),
    "ogv": ("application/ogg", ""),
    "flac": ("audio/flac", "undetectable"),
    "m4a": ("audio/mp4", "undetectable"),
    "pdf": ("application/pdf", ""),
    "txt": (TEXT_PLAIN, "text"),
    "log": (TEXT_PLAIN, "text"),
    "ini": (TEXT_PLAIN, "text"),
    "csv": ("text/csv", "text"),
    "tsv": ("text/tab-separated-values", "text"),
    "md": ("text/markdown", "text"),
    "json": ("application/json", "text"),
    "yaml": ("application/yaml", "text"),
    "yml": ("application/yaml", "text"),
    "rtf": ("application/rtf", ""),
    "doc": ("application/msword", "undetectable"),
    "xls": ("application/vnd.ms-excel", "undetectable"),
    "ppt": ("application/vnd.ms-powerpoint", "undetectable"),
    "docx": (
        "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
        "zip",
    ),
    "xlsx": (
        "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
        "zip",
    ),
    "pptx": (
        "application/vnd.openxmlformats-officedocument.presentationml.presentation",
        "zip",
    ),
    "odt": ("application/vnd.oasis.opendocument.text", "zip"),
    "ods": ("application/vnd.oasis.opendocument.spreadsheet", "zip"),
    "odp": ("application/vnd.oasis.opendocument.presentation", "zip"),
    "epub": ("application/epub+zip", "zip"),
    "zip": ("application/zip", ""),
    "gz": ("application/x-gzip", ""),
    "tgz": ("application/x-gzip", ""),
    "rar": ("application/x-rar-compressed", ""),
    "7z": ("application/x-7z-compressed", "undetectable"),
    "tar": ("application/x-tar", "undetectable"),
    "bz2": ("application/x-bzip2", "undetectable"),
    "xz": ("application/x-xz", "undetectable"),
    "zst": ("application/zstd", "undetectable"),
    "html": ("text/html", ""),
    "htm": ("text/html", ""),
    "xml": ("text/xml", ""),
    "js": ("text/javascript", ""),
    "css": ("text/css", ""),
    "wasm": ("application/wasm", ""),
}
_ARCHIVE_TYPES = frozenset(
    {
        "application/zip",
        "application/x-gzip",
        "application/gzip",
        "application/x-rar-compressed",
        "application/vnd.rar",
        "application/x-7z-compressed",
        "application/x-tar",
        "application/x-bzip2",
        "application/x-xz",
        "application/zstd",
    }
)
_DOCUMENT_TYPES = frozenset(
    {
        "application/pdf",
        "application/msword",
        "application/vnd.ms-excel",
        "application/vnd.ms-powerpoint",
        "application/epub+zip",
        "application/rtf",
    }
)
# The media types that a hotlink serves: (extension of the URL, extensions
# that the file name may have, video).
_HOTLINK_TYPES = {
    "image/png": ("png", ("png", "apng"), False),
    "image/jpeg": ("jpg", ("jpg", "jpeg", "jpe", "jfif"), False),
    "image/gif": ("gif", ("gif",), False),
    "image/webp": ("webp", ("webp",), False),
    "image/bmp": ("bmp", ("bmp",), False),
    "image/x-icon": ("ico", ("ico",), False),
    "image/avif": ("avif", ("avif",), False),
    "video/mp4": ("mp4", ("mp4", "m4v"), True),
    "video/webm": ("webm", ("webm",), True),
}
HOTLINK_NAME_EXTENSIONS = frozenset(
    ext for _, names, _ in _HOTLINK_TYPES.values() for ext in names
)


def _signature_matches(data: bytes, pattern: bytes, mask: bytes | None) -> bool:
    """Reports whether data matches a sniffing signature (_SNIFF_SIGNATURES)."""
    if mask is None:
        return data.startswith(pattern)
    if len(data) < len(pattern):
        return False
    return all(data[i] & mask[i] == pattern[i] for i in range(len(pattern)))


def _html_tag_matches(data: bytes, tag: bytes) -> bool:
    """Reports whether data starts with tag, letters in any case, followed
    by a space or ">"."""
    if len(data) < len(tag) + 1:
        return False
    for i, want in enumerate(tag):
        got = data[i]
        if 0x41 <= want <= 0x5A:
            got &= 0xDF
        if got != want:
            return False
    return data[len(tag)] in b" >"


def _is_mp4(data: bytes) -> bool:
    """Reports whether data starts with an ftyp box of a length that is a
    multiple of 4 and that data holds, with a brand starting with "mp4"
    (the minor version at bytes 12 to 15 is not a brand)."""
    if len(data) < 12:
        return False
    box = int.from_bytes(data[0:4], "big")
    if len(data) < box or box % 4 != 0 or data[4:8] != b"ftyp":
        return False
    return any(data[i : i + 3] == b"mp4" for i in range(8, box, 4) if i != 12)


def sniff_content_type(head: bytes) -> str:
    """Returns the media type, without parameters, that the content
    sniffing of the MIME Sniffing Standard finds for content that starts
    with head (at most SNIFF_BYTES are read): text/plain for content without
    binary bytes, application/octet-stream when nothing matches."""
    data = head[:SNIFF_BYTES]
    start = 0
    while start < len(data) and data[start] in _SNIFF_WHITESPACE:
        start += 1
    rest = data[start:]
    if any(_html_tag_matches(rest, tag) for tag in _SNIFF_HTML_TAGS):
        return "text/html"
    if rest.startswith(b"<?xml"):
        return "text/xml"
    for pattern, mask, media_type in _SNIFF_SIGNATURES:
        if _signature_matches(data, pattern, mask):
            return media_type
    if _is_mp4(data):
        return "video/mp4"
    for pattern, mask, media_type in _SNIFF_SIGNATURES_AFTER_MP4:
        if _signature_matches(data, pattern, mask):
            return media_type
    if any(b in _SNIFF_BINARY for b in rest):
        return OCTET_STREAM
    return TEXT_PLAIN


def is_avif(head: bytes) -> bool:
    """Reports whether head is the start of an AVIF file: at least 12
    bytes, "ftyp" at bytes 4 to 7, a box length of 16 to 512 in the first 4
    bytes, and avif or avis as the major brand (bytes 8 to 11) or as one of
    the compatible brands (every 4 bytes from byte 16 to the end of the
    box)."""
    if len(head) < 12 or head[4:8] != b"ftyp":
        return False
    box = int.from_bytes(head[0:4], "big")
    if box < 16 or box > 512:
        return False
    brands = (b"avif", b"avis")
    if head[8:12] in brands:
        return True
    end = min(box, len(head))
    return any(head[i : i + 4] in brands for i in range(16, end - 3, 4))


def detect_content_type(head: bytes) -> str:
    """Returns the media type of content that starts with head (at most
    SNIFF_BYTES are read): image/avif for an AVIF file, otherwise the result
    of sniff_content_type."""
    head = head[:SNIFF_BYTES]
    if is_avif(head):
        return "image/avif"
    return sniff_content_type(head)


def extension_of(name: str) -> str:
    """Returns the extension of name (after the last dot of the part after
    the last "/") in lower case, without the dot, or ""."""
    dot = name.rfind(".")
    if dot < 0 or "/" in name[dot:] or "\\" in name[dot:]:
        return ""
    return _simple_lower(name[dot + 1 :])


def resolve_content_type(name: str, sniffed: str) -> str:
    """Returns the media type of a file from its name and the sniffed type
    of its content: the type of the extension when it agrees with the
    sniffed type, else the sniffed type when it says more than
    application/octet-stream or text/plain, else text/plain for text, else
    application/octet-stream. The extension agrees when the sniffed type is
    its type, application/zip for a ZIP based document, text/plain for a
    text format, or application/octet-stream for a format that cannot be
    sniffed."""
    known = _EXTENSION_TYPES.get(extension_of(name))
    if known is not None:
        media_type, mark = known
        if (
            sniffed == media_type
            or (sniffed == "application/zip" and mark == "zip")
            or (sniffed == TEXT_PLAIN and mark == "text")
            or (sniffed == OCTET_STREAM and mark == "undetectable")
        ):
            return media_type
    if sniffed in (OCTET_STREAM, ""):
        return OCTET_STREAM
    return sniffed


def type_category(content_type: str) -> str:
    """Returns the category of a media type: image, video, audio (with
    application/ogg), document (PDF, text, Office, OpenDocument, EPUB, RTF),
    archive, or other."""
    major = content_type.split("/", 1)[0]
    if major == "image":
        return CATEGORY_IMAGE
    if major == "video":
        return CATEGORY_VIDEO
    if major == "audio" or content_type == "application/ogg":
        return CATEGORY_AUDIO
    if (
        major == "text"
        or content_type in _DOCUMENT_TYPES
        or content_type.startswith("application/vnd.openxmlformats-officedocument.")
        or content_type.startswith("application/vnd.oasis.opendocument.")
    ):
        return CATEGORY_DOCUMENT
    if content_type in _ARCHIVE_TYPES:
        return CATEGORY_ARCHIVE
    return CATEGORY_OTHER


def hotlink_format(content_type: str, name: str) -> tuple[str, bool] | None:
    """Returns the extension of the hotlink URL of a file with the stored
    type and name and whether it is a video, or None when the type is not
    one that a hotlink serves or the extension of the name does not match
    it."""
    entry = _HOTLINK_TYPES.get(content_type)
    if entry is None or extension_of(name) not in entry[1]:
        return None
    return entry[0], entry[2]


# ---------------------------------------------------------------------------
# Tokens, keys and digests
# ---------------------------------------------------------------------------


def link_token(random: bytes) -> str:
    """Returns the link token made of random: each byte selects
    LINK_TOKEN_ALPHABET[byte & 31]."""
    return "".join(LINK_TOKEN_ALPHABET[b & 31] for b in random)


def new_link_token() -> str:
    """Returns a new random link token (share_token, hotlink_token)."""
    return link_token(secrets.token_bytes(LINK_TOKEN_BYTES))


def new_object_key() -> str:
    """Returns a new random object key: 16 bytes in lower-case
    hexadecimal."""
    return secrets.token_hex(OBJECT_KEY_BYTES)


class ChunkDigest:
    """Computes stored_digest: the SHA-256, in lower-case hexadecimal, of the
    SHA-256 digests of the consecutive pieces of chunk_bytes bytes (the last
    piece may be shorter; no bytes make one empty piece)."""

    def __init__(self, chunk_bytes: int = DIGEST_CHUNK_BYTES) -> None:
        self.chunk_bytes = chunk_bytes
        self.outer = hashlib.sha256()
        self.piece = hashlib.sha256()
        self.piece_len = 0
        self.pieces = 0
        self.size = 0

    def update(self, data: bytes) -> None:
        """Adds data to the content."""
        view = memoryview(data)
        self.size += len(view)
        while view:
            take = min(len(view), self.chunk_bytes - self.piece_len)
            self.piece.update(view[:take])
            self.piece_len += take
            view = view[take:]
            if self.piece_len == self.chunk_bytes:
                self._close_piece()

    def _close_piece(self) -> None:
        """Adds the digest of the current piece and starts a new one."""
        self.outer.update(self.piece.digest())
        self.pieces += 1
        self.piece = hashlib.sha256()
        self.piece_len = 0

    def hexdigest(self) -> str:
        """Returns the digest of the content added so far."""
        if self.piece_len > 0 or self.pieces == 0:
            self._close_piece()
        return self.outer.hexdigest()


def stored_digest(data: bytes, chunk_bytes: int = DIGEST_CHUNK_BYTES) -> str:
    """Returns the stored_digest of data (ChunkDigest)."""
    digest = ChunkDigest(chunk_bytes)
    digest.update(data)
    return digest.hexdigest()


def is_legacy_id(value: str | None) -> bool:
    """Reports whether value is an old ID that the redirection accepts."""
    return (
        value is not None
        and _LEGACY_ID.fullmatch(value) is not None
        and value not in (".", "..")
    )


# ---------------------------------------------------------------------------
# encoding/gob
# ---------------------------------------------------------------------------


class GobError(ValueError):
    """Data that is not an encoding/gob stream of the expected form."""


# Type IDs that encoding/gob predefines.
_GOB_BOOL = 1
_GOB_INT = 2
_GOB_UINT = 3
_GOB_FLOAT = 4
_GOB_BYTES = 5
_GOB_STRING = 6
_GOB_MAX_DEPTH = 8
# The fields, by field number, of the types that describe the types of a
# gob stream: (name, kind) with kind "int", "string", the name of another
# of these types, or "[]" and the name of one for a slice of them.
_GOB_WIRE_SCHEMAS = {
    "wireType": (
        ("ArrayT", "arrayType"),
        ("SliceT", "sliceType"),
        ("StructT", "structType"),
        ("MapT", "mapType"),
        ("GobEncoderT", "gobEncoderType"),
        ("BinaryMarshalerT", "gobEncoderType"),
        ("TextMarshalerT", "gobEncoderType"),
    ),
    "CommonType": (("Name", "string"), ("Id", "int")),
    "arrayType": (("CommonType", "CommonType"), ("Elem", "int"), ("Len", "int")),
    "sliceType": (("CommonType", "CommonType"), ("Elem", "int")),
    "structType": (("CommonType", "CommonType"), ("Field", "[]fieldType")),
    "fieldType": (("Name", "string"), ("Id", "int")),
    "mapType": (("CommonType", "CommonType"), ("Key", "int"), ("Elem", "int")),
    "gobEncoderType": (("CommonType", "CommonType"),),
}


class _GobReader:
    """Reads the primitive values of a gob stream from a byte string."""

    def __init__(self, data: bytes) -> None:
        self.data = data
        self.pos = 0

    def done(self) -> bool:
        """Reports whether every byte has been read."""
        return self.pos >= len(self.data)

    def take(self, count: int) -> bytes:
        """Returns the next count bytes."""
        if count > len(self.data) - self.pos:
            raise GobError("truncated gob data")
        chunk = self.data[self.pos : self.pos + count]
        self.pos += count
        return chunk

    def read_uint(self) -> int:
        """Reads an unsigned integer: one byte below 128, otherwise the
        negated byte count and the big-endian bytes."""
        first = self.take(1)[0]
        if first < 0x80:
            return first
        count = 0x100 - first
        if count > 8:
            raise GobError("malformed gob integer")
        return int.from_bytes(self.take(count), "big")

    def read_int(self) -> int:
        """Reads a signed integer: the unsigned value shifted left by one,
        complemented for a negative value, with the sign in the low bit."""
        value = self.read_uint()
        return ~(value >> 1) if value & 1 else value >> 1

    def read_bytes(self) -> bytes:
        """Reads a byte slice or a string: the length and the bytes."""
        return self.take(self.read_uint())

    def read_string(self) -> str:
        """Reads a string in UTF-8."""
        try:
            return self.read_bytes().decode("utf-8")
        except UnicodeDecodeError:
            raise GobError("malformed gob string") from None


def _gob_wire_value(reader: _GobReader, schema: str, depth: int) -> dict:
    """Reads a value of one of the types of _GOB_WIRE_SCHEMAS."""
    if depth > _GOB_MAX_DEPTH:
        raise GobError("gob type definition nested too deeply")
    fields = _GOB_WIRE_SCHEMAS[schema]
    out: dict = {}
    index = -1
    while True:
        delta = reader.read_uint()
        if delta == 0:
            return out
        index += delta
        if index >= len(fields):
            raise GobError("unknown field in a gob type definition")
        name, kind = fields[index]
        if kind == "int":
            out[name] = reader.read_int()
        elif kind == "string":
            out[name] = reader.read_string()
        elif kind.startswith("[]"):
            count = reader.read_uint()
            if count > len(reader.data):
                raise GobError("malformed gob slice length")
            out[name] = [
                _gob_wire_value(reader, kind[2:], depth + 1) for _ in range(count)
            ]
        else:
            out[name] = _gob_wire_value(reader, kind, depth + 1)


def _gob_value(
    reader: _GobReader, type_id: int, structs: dict[int, list], depth: int
) -> object:
    """Reads a value of a predefined basic type or of a struct type defined
    in the stream."""
    if type_id == _GOB_BOOL:
        value = reader.read_uint()
        if value > 1:
            raise GobError("malformed gob boolean")
        return value == 1
    if type_id == _GOB_INT:
        return reader.read_int()
    if type_id in (_GOB_UINT, _GOB_FLOAT):
        return reader.read_uint()
    if type_id in (_GOB_BYTES, _GOB_STRING):
        return reader.read_bytes()
    fields = structs.get(type_id)
    if fields is None:
        raise GobError(f"unsupported gob type {type_id}")
    return _gob_struct(reader, fields, structs, depth + 1)


def _gob_struct(
    reader: _GobReader, fields: list, structs: dict[int, list], depth: int
) -> dict:
    """Reads a struct value: pairs of a field number delta and a value,
    ending with a zero delta. Fields with zero values are absent."""
    if depth > _GOB_MAX_DEPTH:
        raise GobError("gob value nested too deeply")
    out: dict = {}
    index = -1
    while True:
        delta = reader.read_uint()
        if delta == 0:
            return out
        index += delta
        if index >= len(fields):
            raise GobError("gob value has an undefined field")
        name, type_id = fields[index]
        out[name] = _gob_value(reader, type_id, structs, depth)


def decode_gob_struct(data: bytes, allowed: dict[str, int] | None = None) -> dict:
    """Decodes an encoding/gob stream of one struct value whose fields are
    booleans, integers, floats, byte slices, strings or such structs, and
    returns its fields that are not zero by name (byte slices and strings as
    bytes, floats undecoded). With allowed (field name to gob type id), the
    type of the value may declare only those fields with those types.
    Raises GobError for anything else, for a stream without a value and for
    data after the value."""
    reader = _GobReader(data)
    structs: dict[int, list] = {}
    while not reader.done():
        message = _GobReader(reader.take(reader.read_uint()))
        type_id = message.read_int()
        if type_id < 0:
            wire = _gob_wire_value(message, "wireType", 0)
            struct_type = wire.get("StructT")
            if struct_type is not None:
                structs[-type_id] = [
                    (f.get("Name", ""), f.get("Id", 0))
                    for f in struct_type.get("Field", [])
                ]
            if not message.done():
                raise GobError("data after a gob type definition")
            continue
        fields = structs.get(type_id)
        if fields is None:
            raise GobError("gob value of an undefined struct type")
        if allowed is not None:
            for name, field_type in fields:
                if allowed.get(name) != field_type:
                    raise GobError(f"unexpected gob field {name!r}")
        value = _gob_struct(message, fields, structs, 0)
        if not message.done() or not reader.done():
            raise GobError("data after the gob value")
        return value
    raise GobError("gob data without a value")


# The fields that the type of an Encryption value may declare, with their
# gob type ids.
_ENCRYPTION_FIELDS = {
    "IsEncrypted": _GOB_BOOL,
    "IsEndToEndEncrypted": _GOB_BOOL,
    "DecryptionKey": _GOB_BYTES,
    "Nonce": _GOB_BYTES,
}


def decode_encryption_info(data: bytes) -> tuple[bool, bool]:
    """Returns IsEncrypted and IsEndToEndEncrypted of an Encryption value of
    FileMetaData (decode_gob_struct; absent fields are false). Raises
    GobError when the value cannot be decoded or its type declares a field
    other than those of _ENCRYPTION_FIELDS or one of another type."""
    value = decode_gob_struct(data, _ENCRYPTION_FIELDS)
    return value.get("IsEncrypted", False), value.get("IsEndToEndEncrypted", False)


# ---------------------------------------------------------------------------
# Output
# ---------------------------------------------------------------------------


class _LineFormatter(logging.Formatter):
    """Formats a record as "YYYY-MM-DD HH:MM:SS LEVEL message" in the local
    time zone (WARNING as WARN), or as a JSON object with the members time,
    level and message."""

    def __init__(self, as_json: bool) -> None:
        super().__init__()
        self.as_json = as_json

    def format(self, record: logging.LogRecord) -> str:
        """Returns the line of record."""
        when = time.strftime("%Y-%m-%d %H:%M:%S", time.localtime(record.created))
        level = "WARN" if record.levelno == logging.WARNING else record.levelname
        message = record.getMessage()
        if self.as_json:
            doc = {"time": when, "level": level, "message": message}
            return json.dumps(doc, ensure_ascii=False)
        return f"{when} {level} {message}"


class _BelowWarning(logging.Filter):
    """Passes the records below WARNING."""

    def filter(self, record: logging.LogRecord) -> bool:
        """Reports whether record is below WARNING."""
        return record.levelno < logging.WARNING


class _CollectWarnings(logging.Handler):
    """Adds the message of each WARNING record to a list."""

    def __init__(self, sink: list) -> None:
        super().__init__(logging.WARNING)
        self.sink = sink

    def emit(self, record: logging.LogRecord) -> None:
        """Adds the message of record when it is a warning."""
        if record.levelno == logging.WARNING:
            self.sink.append(record.getMessage())


class Output:
    """Writes the results: lines of text in the text mode, only the result
    line with -q, and one JSON document with everything with --json."""

    def __init__(self, mode: str, stream) -> None:
        self.mode = mode
        self.stream = stream
        self.doc: dict = {
            "apply": False,
            "locations": {},
            "data_dir": None,
            "files": [],
            "hotlinks": [],
            "summary": None,
            "notices": [],
            "warnings": [],
            "result": None,
            "error": None,
        }

    def line(self, text: str = "") -> None:
        """Prints a line in the text mode."""
        if self.mode == MODE_TEXT:
            print(text, file=self.stream)

    def result(self, message: str, **values) -> None:
        """Records the result and prints it in the text mode."""
        self.doc["result"] = {"message": message, **values}
        self.line("Result: " + message)

    def finish(self, code: int) -> None:
        """Prints the result line with -q after success, or the JSON
        document with --json."""
        if self.mode == MODE_JSON:
            self.doc["exit_code"] = code
            print(json.dumps(self.doc, ensure_ascii=False, indent=2), file=self.stream)
        elif self.mode == MODE_QUIET and code == EXIT_OK and self.doc["result"]:
            print(self.doc["result"]["message"], file=self.stream)


def configure_logging(mode: str, stdout, stderr, warnings: list) -> list:
    """Sends Info records to stdout in the text mode and warnings and errors
    to stderr in every mode, collects the warnings in warnings, and returns
    the handlers."""
    LOG.setLevel(logging.INFO)
    LOG.propagate = False
    for handler in list(LOG.handlers):
        LOG.removeHandler(handler)
    formatter = _LineFormatter(mode == MODE_JSON)
    handlers: list[logging.Handler] = []
    if mode == MODE_TEXT:
        info = logging.StreamHandler(stdout)
        info.addFilter(_BelowWarning())
        handlers.append(info)
    problems = logging.StreamHandler(stderr)
    problems.setLevel(logging.WARNING)
    handlers.append(problems)
    for handler in handlers:
        handler.setFormatter(formatter)
    handlers.append(_CollectWarnings(warnings))
    for handler in handlers:
        LOG.addHandler(handler)
    return handlers


def printable(text: str) -> str:
    """Returns text with the characters that are not printable escaped."""
    return "".join(
        ch if ch.isprintable() else ch.encode("unicode_escape").decode("ascii")
        for ch in text
    )


def raw_text(value: bytes) -> str:
    """Returns a byte string of the Gokapi database as text for messages."""
    return printable(decode_utf8_per_byte(value))


# ---------------------------------------------------------------------------
# Platform specific operations
# ---------------------------------------------------------------------------

IS_WINDOWS = os.name == "nt"


def open_no_follow(path: str) -> int:
    """Opens the regular file path for reading without following a symbolic
    link (Unix), or after refusing a reparse point (Windows), and returns
    the descriptor. A link, a reparse point or anything that is not a
    regular file raises FileNotFoundError; other errors raise OSError. On
    Unix the file is opened without blocking, so that a FIFO in its place
    does not stop the run."""
    if IS_WINDOWS:
        st = os.lstat(path)
        if getattr(st, "st_file_attributes", 0) & FILE_ATTRIBUTE_REPARSE_POINT:
            raise FileNotFoundError(errno.ENOENT, "a reparse point", path)
        if not stat.S_ISREG(st.st_mode):
            raise FileNotFoundError(errno.ENOENT, "not a regular file", path)
        return os.open(path, os.O_RDONLY | getattr(os, "O_BINARY", 0))
    flags = (
        os.O_RDONLY
        | getattr(os, "O_NOFOLLOW", 0)
        | getattr(os, "O_NONBLOCK", 0)
        | getattr(os, "O_CLOEXEC", 0)
    )
    try:
        fd = os.open(path, flags)
    except OSError as e:
        if e.errno in (errno.ELOOP, errno.EMLINK):
            raise FileNotFoundError(errno.ENOENT, "a symbolic link", path) from None
        raise
    if not stat.S_ISREG(os.fstat(fd).st_mode):
        os.close(fd)
        raise FileNotFoundError(errno.ENOENT, "not a regular file", path)
    return fd


def owner_matches(path: str) -> bool:
    """Reports whether the user that runs the script owns path: the
    effective UID on Unix, the SID of the process user on Windows."""
    if IS_WINDOWS:
        return _windows_owner_matches(path)
    return os.stat(path).st_uid == os.geteuid()


def _windows_owner_matches(path: str) -> bool:
    """Compares the owner SID of path (GetNamedSecurityInfoW) with the user
    SID of the process token (GetTokenInformation, TokenUser)."""
    import ctypes
    from ctypes import wintypes

    advapi32 = ctypes.WinDLL("advapi32", use_last_error=True)
    kernel32 = ctypes.WinDLL("kernel32", use_last_error=True)
    se_file_object = 1
    owner_security_information = 0x1
    token_query = 0x0008
    token_user = 1
    advapi32.GetNamedSecurityInfoW.argtypes = [
        wintypes.LPCWSTR,
        ctypes.c_int,
        wintypes.DWORD,
        ctypes.POINTER(ctypes.c_void_p),
        ctypes.POINTER(ctypes.c_void_p),
        ctypes.POINTER(ctypes.c_void_p),
        ctypes.POINTER(ctypes.c_void_p),
        ctypes.POINTER(ctypes.c_void_p),
    ]
    advapi32.GetNamedSecurityInfoW.restype = wintypes.DWORD
    advapi32.OpenProcessToken.argtypes = [
        wintypes.HANDLE,
        wintypes.DWORD,
        ctypes.POINTER(wintypes.HANDLE),
    ]
    advapi32.OpenProcessToken.restype = wintypes.BOOL
    advapi32.GetTokenInformation.argtypes = [
        wintypes.HANDLE,
        ctypes.c_int,
        ctypes.c_void_p,
        wintypes.DWORD,
        ctypes.POINTER(wintypes.DWORD),
    ]
    advapi32.GetTokenInformation.restype = wintypes.BOOL
    advapi32.EqualSid.argtypes = [ctypes.c_void_p, ctypes.c_void_p]
    advapi32.EqualSid.restype = wintypes.BOOL
    kernel32.GetCurrentProcess.restype = wintypes.HANDLE
    kernel32.CloseHandle.argtypes = [wintypes.HANDLE]
    kernel32.LocalFree.argtypes = [ctypes.c_void_p]
    kernel32.LocalFree.restype = ctypes.c_void_p

    owner = ctypes.c_void_p()
    descriptor = ctypes.c_void_p()
    status = advapi32.GetNamedSecurityInfoW(
        path,
        se_file_object,
        owner_security_information,
        ctypes.byref(owner),
        None,
        None,
        None,
        ctypes.byref(descriptor),
    )
    if status != 0:
        raise ctypes.WinError(status)
    try:
        token = wintypes.HANDLE()
        if not advapi32.OpenProcessToken(
            kernel32.GetCurrentProcess(), token_query, ctypes.byref(token)
        ):
            raise ctypes.WinError(ctypes.get_last_error())
        try:
            size = wintypes.DWORD()
            advapi32.GetTokenInformation(token, token_user, None, 0, ctypes.byref(size))
            buffer = ctypes.create_string_buffer(size.value)
            if not advapi32.GetTokenInformation(
                token, token_user, buffer, size, ctypes.byref(size)
            ):
                raise ctypes.WinError(ctypes.get_last_error())
            # TOKEN_USER starts with the SID pointer of SID_AND_ATTRIBUTES.
            user = ctypes.cast(buffer, ctypes.POINTER(ctypes.c_void_p))[0]
            return bool(advapi32.EqualSid(owner, user))
        finally:
            kernel32.CloseHandle(token)
    finally:
        kernel32.LocalFree(descriptor)


class Running(Exception):
    """Another process holds the lock of the data directory."""


class DataDirLock:
    """The lock of the data directory that the SecureHands server holds
    while it runs: flock on Unix, a lock of the first byte on Windows."""

    def __init__(self, path: str) -> None:
        self.path = path
        self.fd: int | None = None

    def acquire(self, create: bool) -> bool:
        """Takes the lock without waiting. A missing lock file is created
        (mode 0600) when create is true and otherwise leaves the lock
        untaken (returns false). Raises Running when the lock is held."""
        flags = os.O_RDWR | getattr(os, "O_BINARY", 0) | getattr(os, "O_CLOEXEC", 0)
        flags |= getattr(os, "O_NOFOLLOW", 0)
        if create:
            flags |= os.O_CREAT
        try:
            fd = os.open(self.path, flags, 0o600)
        except FileNotFoundError:
            if create:
                raise
            return False
        try:
            self._lock(fd)
        except OSError:
            os.close(fd)
            raise Running() from None
        self.fd = fd
        return True

    @staticmethod
    def _lock(fd: int) -> None:
        """Locks fd without waiting; OSError when the lock is held."""
        if IS_WINDOWS:
            import msvcrt

            os.lseek(fd, 0, os.SEEK_SET)
            msvcrt.locking(fd, msvcrt.LK_NBLCK, 1)
        else:
            import fcntl

            fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)

    def release(self) -> None:
        """Releases the lock when it is held."""
        if self.fd is None:
            return
        try:
            if IS_WINDOWS:
                import msvcrt

                os.lseek(self.fd, 0, os.SEEK_SET)
                msvcrt.locking(self.fd, msvcrt.LK_UNLCK, 1)
            else:
                import fcntl

                fcntl.flock(self.fd, fcntl.LOCK_UN)
        except OSError:
            pass
        finally:
            os.close(self.fd)
            self.fd = None


def fsync_file(path: str) -> None:
    """Writes the content of the file path to the disk."""
    fd = os.open(path, os.O_RDWR | getattr(os, "O_BINARY", 0))
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def fsync_dir(path: str) -> None:
    """Writes the entries of the directory path to the disk (Unix only)."""
    if IS_WINDOWS:
        return
    fd = os.open(path, os.O_RDONLY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def make_private_dir(path: str) -> None:
    """Creates the directory path with mode 0700 when it is missing and
    writes its entry in the parent to the disk."""
    if os.path.isdir(path):
        return
    os.mkdir(path, 0o700)
    fsync_dir(os.path.dirname(path))


def same_or_within(inner: str, outer: str) -> bool:
    """Reports whether the real path inner is outer or below it (without
    regard to case on Windows)."""
    inner = os.path.normcase(inner)
    outer = os.path.normcase(outer)
    return inner == outer or inner.startswith(outer.rstrip(os.sep) + os.sep)


def sqlite_uri(path: str, query: str) -> str:
    """Returns the SQLite URI of the file path with query."""
    return Path(os.path.abspath(path)).as_uri() + "?" + query


# ---------------------------------------------------------------------------
# Migration
# ---------------------------------------------------------------------------


@dataclass
class Located:
    """A path and how it was decided."""

    path: str
    source: str


@dataclass
class SourceHotlink:
    """A row of the Hotlinks table and what the migration does with it."""

    raw_id: bytes
    legacy_id: str | None
    raw_file_id: bytes
    outcome: str = ""
    reason: str = ""
    extension: str = ""
    token: str | None = None


@dataclass
class SourceFile:
    """A row of FileMetaData and what the migration does with it."""

    raw_id: bytes
    legacy_id: str | None
    values: dict
    outcome: str = ""
    reason: str = ""
    sha1: str = ""
    content_path: str = ""
    size: int = 0
    name: str = ""
    name_changed: bool = False
    name_fold: str = ""
    content_type: str = ""
    category: str = ""
    password_sha1: str | None = None
    expires_at: int | None = None
    downloads_remaining: int | None = None
    download_count: int = 0
    count_reset: bool = False
    created_at: int = 0
    date_replaced: bool = False
    hotlink: SourceHotlink | None = None


@dataclass
class Plan:
    """The classified rows of the Gokapi database."""

    files: list[SourceFile] = field(default_factory=list)
    hotlinks: list[SourceHotlink] = field(default_factory=list)
    hotlink_mismatches: list[str] = field(default_factory=list)

    def migrating(self) -> list[SourceFile]:
        """Returns the files to migrate."""
        return [f for f in self.files if f.outcome == OUTCOME_MIGRATE]

    def recreating(self) -> list[SourceHotlink]:
        """Returns the hotlinks to recreate."""
        return [h for h in self.hotlinks if h.outcome == OUTCOME_RECREATE]

    def contents(self) -> dict[str, int]:
        """Returns the size of each stored file to copy, by its SHA1 name."""
        out: dict[str, int] = {}
        for f in self.migrating():
            out.setdefault(f.sha1, f.size)
        return out


def read_head(fd: int, count: int) -> bytes:
    """Reads up to count bytes from the start of fd."""
    parts = []
    remaining = count
    while remaining > 0:
        chunk = os.read(fd, remaining)
        if not chunk:
            break
        parts.append(chunk)
        remaining -= len(chunk)
    return b"".join(parts)


def classify_files(
    rows: list[tuple],
    hotlink_rows: list[tuple],
    source_data_dir: str,
    now: int,
    migrated_downloads: set[str],
    migrated_hotlinks: set[str],
) -> Plan:
    """Decides for each FileMetaData row (in the order of
    SOURCE_FILE_COLUMNS, text as bytes) and each Hotlinks row whether it is
    migrated, already migrated, skipped and why, or stops the migration, and
    prepares the values of the migrated files. Reads the first bytes of each
    stored file to migrate. Raises Abort when a stored file cannot be
    read for another reason than its absence."""
    plan = Plan()
    hotlinks_by_file: dict[bytes, SourceHotlink] = {}
    for raw_id, raw_file_id in hotlink_rows:
        hotlink = SourceHotlink(
            raw_id=_as_bytes(raw_id),
            legacy_id=_decode_id(raw_id),
            raw_file_id=_as_bytes(raw_file_id),
        )
        plan.hotlinks.append(hotlink)
        hotlinks_by_file[hotlink.raw_file_id] = hotlink
    files_by_id: dict[bytes, SourceFile] = {}
    for row in rows:
        values = dict(zip(SOURCE_FILE_COLUMNS, row, strict=True))
        f = SourceFile(
            raw_id=_as_bytes(values["Id"]),
            legacy_id=_decode_id(values["Id"]),
            values=values,
        )
        plan.files.append(f)
        files_by_id[f.raw_id] = f
        listed = hotlinks_by_file.get(f.raw_id)
        if _as_bytes(values["HotlinkId"]) != (listed.raw_id if listed else b""):
            plan.hotlink_mismatches.append(f.legacy_id or raw_text(f.raw_id))
        if f.legacy_id is not None and f.legacy_id in migrated_downloads:
            f.outcome = OUTCOME_DONE
            continue
        _classify_file(f, source_data_dir, now)
    for h in plan.hotlinks:
        owner = files_by_id.get(h.raw_file_id)
        if owner is not None and owner.outcome != OUTCOME_MIGRATE:
            owner = None
        _classify_hotlink(h, owner, migrated_hotlinks)
    return plan


def _as_bytes(value: object) -> bytes:
    """Returns a text value of the Gokapi database as bytes (b"" for NULL
    or another type)."""
    if isinstance(value, bytes):
        return value
    if isinstance(value, str):
        return value.encode("utf-8")
    return b""


def _decode_id(value: object) -> str | None:
    """Returns an ID of the Gokapi database as text, or None when it is not
    text in UTF-8."""
    if isinstance(value, str):
        return value
    if not isinstance(value, bytes):
        return None
    try:
        return value.decode("utf-8")
    except UnicodeDecodeError:
        return None


def _skip(f: SourceFile, reason: str) -> None:
    """Marks f as skipped for reason."""
    f.outcome = OUTCOME_SKIP
    f.reason = reason


def _classify_file(f: SourceFile, source_data_dir: str, now: int) -> None:
    """Classifies one file that has not been migrated (classify_files)."""
    v = f.values
    if not isinstance(v["Id"], bytes) or any(
        type(v[c]) is not int for c in SOURCE_INT_COLUMNS
    ):
        _skip(f, "unreadable_row")
        return
    if _as_bytes(v["UploadRequestId"]):
        _skip(f, "file_request")
        return
    if v["PendingDeletion"] != 0:
        _skip(f, "pending_deletion")
        return
    unlimited_time = v["UnlimitedTime"] == 1
    unlimited_downloads = v["UnlimitedDownloads"] == 1
    if (v["ExpireAt"] < now and not unlimited_time) or (
        v["DownloadsRemaining"] < 1 and not unlimited_downloads
    ):
        _skip(f, "expired")
        return
    if _as_bytes(v["AwsBucket"]):
        _skip(f, "s3")
        return
    try:
        server_side, end_to_end = decode_encryption_info(_as_bytes(v["Encryption"]))
    except GobError:
        f.outcome, f.reason = OUTCOME_ABORT, "encryption_unreadable"
        return
    if end_to_end:
        _skip(f, "end_to_end")
        return
    if not is_legacy_id(f.legacy_id):
        _skip(f, "legacy_id")
        return
    password = _as_bytes(v["PasswordHash"]).decode("utf-8", "replace")
    if password and not is_legacy_sha1(password):
        _skip(f, "password_format")
        return
    sha1 = _as_bytes(v["SHA1"]).decode("utf-8", "replace")
    head = None
    if is_legacy_sha1(sha1):
        f.content_path = os.path.join(source_data_dir, sha1)
        try:
            fd = open_no_follow(f.content_path)
        except FileNotFoundError:
            pass
        except OSError as e:
            raise Abort(
                EXIT_PRECONDITION,
                f"cannot read {f.content_path}: {e.strerror or e}",
            ) from None
        else:
            try:
                f.size = os.fstat(fd).st_size
                head = read_head(fd, SNIFF_BYTES)
            finally:
                os.close(fd)
    if head is None:
        _skip(f, "content_missing")
        return
    if server_side:
        f.outcome, f.reason = OUTCOME_ABORT, "server_side"
        return
    if f.size != v["SizeBytes"]:
        _skip(f, "size_mismatch")
        return
    f.outcome = OUTCOME_MIGRATE
    f.sha1 = sha1
    original = decode_utf8_per_byte(_as_bytes(v["Name"]))
    f.name = sanitize_file_name(original)
    f.name_changed = f.name.encode("utf-8") != _as_bytes(v["Name"])
    f.name_fold = fold_name(f.name)
    f.content_type = resolve_content_type(f.name, detect_content_type(head))
    f.category = type_category(f.content_type)
    f.password_sha1 = password or None
    f.expires_at = None if unlimited_time else min(v["ExpireAt"] + 1, (1 << 63) - 1)
    f.downloads_remaining = None if unlimited_downloads else v["DownloadsRemaining"]
    f.download_count = max(v["DownloadCount"], 0)
    f.count_reset = v["DownloadCount"] < 0
    f.date_replaced = not 0 < v["UploadDate"] <= now
    f.created_at = now if f.date_replaced else v["UploadDate"]


def _classify_hotlink(
    h: SourceHotlink, owner: SourceFile | None, migrated_hotlinks: set[str]
) -> None:
    """Classifies one hotlink whose file owner is migrated (None when the
    file is not migrated in this run) and links a recreated hotlink to
    owner."""
    if h.legacy_id is not None and h.legacy_id in migrated_hotlinks:
        h.outcome = OUTCOME_DONE
        return
    h.outcome = OUTCOME_SKIP
    if owner is None:
        h.reason = "file_not_migrated"
        return
    if not is_legacy_id(h.legacy_id):
        h.reason = "legacy_id"
        return
    if owner.password_sha1 is not None:
        h.reason = "password"
        return
    found = hotlink_format(owner.content_type, owner.name)
    if found is None:
        h.extension = extension_of(owner.name)
        if h.extension in HOTLINK_NAME_EXTENSIONS:
            h.reason = "content_mismatch"
        else:
            h.reason = "unsupported_format"
        return
    if found[1] and owner.downloads_remaining is not None:
        h.reason = "limited_video"
        return
    h.outcome = OUTCOME_RECREATE
    h.reason = ""
    owner.hotlink = h


def summarize(plan: Plan) -> dict:
    """Returns the counts of the plan."""
    skipped: dict[str, int] = {}
    aborting: dict[str, int] = {}
    for f in plan.files:
        if f.outcome == OUTCOME_SKIP:
            skipped[f.reason] = skipped.get(f.reason, 0) + 1
        elif f.outcome == OUTCOME_ABORT:
            aborting[f.reason] = aborting.get(f.reason, 0) + 1
    hotlink_skipped: dict[str, int] = {}
    unsupported: dict[str, int] = {}
    for h in plan.hotlinks:
        if h.outcome != OUTCOME_SKIP:
            continue
        hotlink_skipped[h.reason] = hotlink_skipped.get(h.reason, 0) + 1
        if h.reason == "unsupported_format":
            key = h.extension or "(none)"
            unsupported[key] = unsupported.get(key, 0) + 1
    migrating = plan.migrating()
    contents = plan.contents()
    legacy_lengths = [len(f.legacy_id or "") for f in migrating]
    short = [n for n in legacy_lengths if n < SHORT_LEGACY_ID]
    return {
        "files_total": len(plan.files),
        "files_already_migrated": sum(
            1 for f in plan.files if f.outcome == OUTCOME_DONE
        ),
        "files_to_migrate": len(migrating),
        "files_skipped": sum(skipped.values()),
        "skipped": dict(sorted(skipped.items())),
        "files_stopping_migration": dict(sorted(aborting.items())),
        "blobs": len(contents),
        "bytes_to_copy": sum(contents.values()),
        "passwords": sum(1 for f in migrating if f.password_sha1),
        "names_changed": sum(1 for f in migrating if f.name_changed),
        "upload_dates_replaced": sum(1 for f in migrating if f.date_replaced),
        "download_counts_reset": sum(1 for f in migrating if f.count_reset),
        "short_legacy_ids": len(short),
        "shortest_legacy_id": min(short) if short else None,
        "hotlinks_total": len(plan.hotlinks),
        "hotlinks_already_migrated": sum(
            1 for h in plan.hotlinks if h.outcome == OUTCOME_DONE
        ),
        "hotlinks_recreated": len(plan.recreating()),
        "hotlinks_not_recreated": sum(hotlink_skipped.values()),
        "hotlinks_skipped": dict(sorted(hotlink_skipped.items())),
        "hotlinks_unsupported_extensions": dict(sorted(unsupported.items())),
        "hotlink_id_mismatches": len(plan.hotlink_mismatches),
    }


class Migration:
    """One run of the script."""

    def __init__(self, args: argparse.Namespace, out: Output) -> None:
        self.args = args
        self.out = out
        self.now = int(time.time())
        self.lock: DataDirLock | None = None
        self.source_db: sqlite3.Connection | None = None
        self.target_db: sqlite3.Connection | None = None
        self.config: dict = {}
        self.layout: str | None = None
        self.config_loc: Located | None = None
        self.data_loc: Located | None = None
        self.db_loc: Located | None = None
        self.data_dir = ""
        self.keyring: Keyring | None = None
        self.schema_version = 0
        self.local_backend_id = 0
        self.upload_target_kind = ""
        self.server_policy = DEFAULT_SERVER_POLICY
        self.min_free_bytes = DEFAULT_MIN_FREE_BYTES
        self.existing_salt: str | None = None
        self.plan = Plan()
        out.doc["apply"] = bool(args.apply)

    # -- display ------------------------------------------------------------

    def show_id(self, legacy_id: str) -> str:
        """Returns an old ID for display: whole with --show-ids, otherwise
        its first characters (at most half of it) and an ellipsis."""
        if self.args.show_ids:
            return printable(legacy_id)
        return (
            printable(legacy_id[: min(SHOWN_ID_CHARS, len(legacy_id) // 2)]) + ELLIPSIS
        )

    def show_raw_id(self, raw: bytes, legacy_id: str | None) -> str:
        """Returns the old ID of a row for display (show_id)."""
        return self.show_id(legacy_id if legacy_id is not None else raw_text(raw))

    # -- steps --------------------------------------------------------------

    def run(self) -> int:
        """Runs the checks and, with --apply, the migration."""
        self.locate()
        self.check_paths()
        self.check_user()
        self.take_lock()
        self.open_target()
        self.open_source()
        self.classify()
        self.report_plan()
        self.check_plan()
        self.check_space()
        migrating = self.plan.migrating()
        if not self.args.apply:
            if not migrating:
                self.out.result("dry run: nothing to migrate", files=0, hotlinks=0)
            else:
                self.out.result(
                    f"dry run: {len(migrating)} files and "
                    f"{len(self.plan.recreating())} hotlinks would be migrated; "
                    "nothing was written (run again with --apply to migrate)",
                    files=len(migrating),
                    hotlinks=len(self.plan.recreating()),
                )
            return EXIT_OK
        if not migrating:
            # Nothing is written to the database, so no backup is made.
            self.out.result("nothing to migrate", files=0, hotlinks=0)
            return EXIT_OK
        self.apply()
        return EXIT_OK

    def locate(self) -> None:
        """Decides where config.json, the data directory and the database of
        Gokapi are, shows them, and checks that they can be read."""
        args = self.args
        base = args.gokapi
        if base is None and (args.gokapi_config is None or args.gokapi_data is None):
            raise Abort(
                EXIT_USAGE,
                "give --gokapi PATH, or both --gokapi-config FILE and "
                "--gokapi-data DIR",
            )
        if base is not None:
            if os.path.isfile(os.path.join(base, "config", "config.json")):
                self.layout = LAYOUT_STANDARD
            elif os.path.isfile(os.path.join(base, "gokapi-config", "config.json")):
                self.layout = LAYOUT_COMPOSE
        if args.gokapi_config is not None:
            self.config_loc = Located(args.gokapi_config, FROM_ARGUMENT)
        elif self.layout == LAYOUT_STANDARD:
            path = os.path.join(base, "config", "config.json")
            self.config_loc = Located(path, FROM_DEFAULT)
        elif self.layout == LAYOUT_COMPOSE:
            path = os.path.join(base, "gokapi-config", "config.json")
            self.config_loc = Located(path, FROM_DEFAULT)
        else:
            raise Abort(
                EXIT_USAGE,
                f"cannot find the Gokapi configuration in {base}: neither "
                "config/config.json nor gokapi-config/config.json exists; "
                "give --gokapi-config FILE and --gokapi-data DIR",
            )
        if base is not None and self.layout is None:
            self.layout = LAYOUT_STANDARD
        self.check_location("config", self.config_loc, directory=False)
        self.config = self.read_config(self.config_loc.path)
        self.data_loc = self.locate_data()
        self.check_location("data", self.data_loc, directory=True)
        self.db_loc = self.locate_database()
        self.check_location("database", self.db_loc, directory=False)
        self.show_locations()

    def read_config(self, path: str) -> dict:
        """Reads config.json as UTF-8 JSON; Abort when it cannot be read or
        does not have the expected members."""
        try:
            with open(path, "rb") as fh:
                doc = json.loads(fh.read().decode("utf-8"))
        except OSError as e:
            raise Abort(
                EXIT_PRECONDITION, f"cannot read {path}: {e.strerror or e}"
            ) from None
        except (UnicodeDecodeError, ValueError) as e:
            raise Abort(EXIT_PRECONDITION, f"cannot parse {path}: {e}") from None
        if not isinstance(doc, dict):
            raise Abort(EXIT_PRECONDITION, f"cannot parse {path}: not a JSON object")
        for name in ("DataDir", "DatabaseUrl"):
            if not isinstance(doc.get(name, ""), str):
                raise Abort(EXIT_PRECONDITION, f"{name} in {path} is not a string")
        if type(doc.get("ConfigVersion")) is not int:
            raise Abort(
                EXIT_PRECONDITION, f"ConfigVersion in {path} is missing or not a number"
            )
        url = doc.get("DatabaseUrl", "")
        if url and not url.startswith(SQLITE_URL_PREFIX):
            if url.startswith(("redis://", "rediss://")):
                raise Abort(
                    EXIT_PRECONDITION,
                    "Gokapi uses a Redis database (DatabaseUrl is redis://); "
                    "only SQLite databases are supported",
                )
            raise Abort(
                EXIT_PRECONDITION,
                f"DatabaseUrl in {path} is not an SQLite database (sqlite://)",
            )
        return doc

    def container_path(self, path: str) -> str | None:
        """Maps a path inside the Gokapi container (relative to /app) to the
        host path of a docker-compose installation, or None when it is not
        below /app/data or /app/config."""
        full = posixpath.normpath(posixpath.join(CONTAINER_WORKDIR, path))
        for mount, host_dir in COMPOSE_MOUNTS:
            if full == mount or full.startswith(mount + "/"):
                rest = [p for p in full[len(mount) :].split("/") if p]
                return os.path.join(self.args.gokapi, host_dir, *rest)
        return None

    def locate_data(self) -> Located:
        """Decides the Gokapi data directory."""
        if self.args.gokapi_data is not None:
            return Located(self.args.gokapi_data, FROM_ARGUMENT)
        value = self.config.get("DataDir", "")
        source = FROM_DATA_DIR if value else FROM_DEFAULT
        if self.layout == LAYOUT_COMPOSE:
            path = self.container_path(value or "/app/data")
            if path is None:
                raise Abort(
                    EXIT_USAGE,
                    f"DataDir {value!r} is outside /app/data and /app/config of "
                    "the container; give --gokapi-data DIR",
                )
            return Located(path, source)
        if not value:
            return Located(os.path.join(self.args.gokapi, "data"), source)
        return Located(os.path.join(self.args.gokapi, value), source)

    def locate_database(self) -> Located:
        """Decides the Gokapi database file."""
        if self.args.gokapi_db is not None:
            return Located(self.args.gokapi_db, FROM_ARGUMENT)
        url = self.config.get("DatabaseUrl", "")
        if not url:
            path = os.path.join(self.data_loc.path, DEFAULT_SOURCE_DB_NAME)
            return Located(path, FROM_DEFAULT)
        value = url[len(SQLITE_URL_PREFIX) :]
        if not value:
            raise Abort(EXIT_PRECONDITION, "DatabaseUrl in config.json has no path")
        if self.args.gokapi_data is not None:
            name = value.replace("\\", "/").rsplit("/", 1)[-1]
            return Located(os.path.join(self.data_loc.path, name), FROM_DATABASE_URL)
        if self.layout == LAYOUT_COMPOSE:
            path = self.container_path(value)
            if path is None:
                raise Abort(
                    EXIT_USAGE,
                    f"the database {value!r} of DatabaseUrl is outside /app/data "
                    "and /app/config of the container; give --gokapi-db FILE",
                )
            return Located(path, FROM_DATABASE_URL)
        return Located(os.path.join(self.args.gokapi, value), FROM_DATABASE_URL)

    def check_location(self, item: str, loc: Located, directory: bool) -> None:
        """Resolves symbolic links in loc and checks that it is a readable
        directory or regular file; Abort with exit code 3 otherwise."""
        loc.path = os.path.realpath(loc.path)
        problem = None
        try:
            st = os.stat(loc.path)
        except FileNotFoundError:
            problem = "not found"
        except PermissionError:
            problem = "permission denied"
        except OSError as e:
            problem = e.strerror or str(e)
        else:
            if directory and not stat.S_ISDIR(st.st_mode):
                problem = "not a directory"
            elif not directory and not stat.S_ISREG(st.st_mode):
                problem = "not a regular file"
            elif not os.access(loc.path, os.R_OK | (os.X_OK if directory else 0)):
                problem = "permission denied"
        if problem is None:
            return
        self.out.doc["locations"][item] = {"path": loc.path, "source": loc.source}
        flags = {
            "config": "--gokapi-config FILE",
            "data": "--gokapi-data DIR",
            "database": "--gokapi-db FILE",
        }
        LOG.error(f"Gokapi {item}: {loc.path} ({loc.source}): {problem}")
        raise Abort(
            EXIT_PRECONDITION,
            f"give the Gokapi {item} with {flags[item]} when it is elsewhere",
        )

    def show_locations(self) -> None:
        """Shows the decided locations."""
        self.out.line("Gokapi locations:")
        for item, loc in (
            ("config", self.config_loc),
            ("data", self.data_loc),
            ("database", self.db_loc),
        ):
            self.out.doc["locations"][item] = {"path": loc.path, "source": loc.source}
            self.out.line(f"  {item:<9} {loc.path} ({loc.source})")

    def check_paths(self) -> None:
        """Checks the SecureHands data directory and that it and the Gokapi
        directories do not contain one another."""
        path = os.path.realpath(self.args.data_dir)
        if not os.path.isdir(path):
            raise Abort(EXIT_USAGE, f"--data-dir {path}: not a directory")
        self.data_dir = path
        self.out.doc["data_dir"] = path
        self.out.line(f"SecureHands data directory: {path}")
        sources = {
            os.path.dirname(self.config_loc.path),
            self.data_loc.path,
            os.path.dirname(self.db_loc.path),
        }
        for source in sorted(sources):
            if same_or_within(source, path) or same_or_within(path, source):
                raise Abort(
                    EXIT_USAGE,
                    f"the SecureHands data directory {path} and the Gokapi "
                    f"directory {source} must not contain one another",
                )

    def check_user(self) -> None:
        """Checks that the user that runs the script owns the data
        directory."""
        try:
            ok = owner_matches(self.data_dir)
        except OSError as e:
            raise Abort(
                EXIT_PRECONDITION, f"cannot read the owner of {self.data_dir}: {e}"
            ) from None
        if not ok:
            raise Abort(
                EXIT_PRECONDITION,
                f"run this script as the user that owns {self.data_dir} "
                "(the user that runs SecureHands)",
            )

    def take_lock(self) -> None:
        """Takes the lock of the data directory for the rest of the run,
        and with --apply removes the temporary directories of earlier
        imports."""
        self.lock = DataDirLock(os.path.join(self.data_dir, LOCK_FILE_NAME))
        try:
            self.lock.acquire(create=self.args.apply)
        except Running:
            raise Abort(
                EXIT_PRECONDITION, "SecureHands is running: stop it first"
            ) from None
        except OSError as e:
            raise Abort(
                EXIT_PRECONDITION, f"cannot lock {self.lock.path}: {e}"
            ) from None
        if os.path.lexists(os.path.join(self.data_dir, CONTROL_SOCKET_NAME)):
            LOG.warning(
                f"{CONTROL_SOCKET_NAME} remains from an abnormal end of "
                "SecureHands; it is removed at the next start"
            )
        if self.args.apply:
            self.remove_import_dirs()

    def remove_import_dirs(self) -> None:
        """Removes the temporary directories that interrupted imports left
        in tmp."""
        tmp = os.path.join(self.data_dir, TMP_DIR_NAME)
        try:
            names = os.listdir(tmp)
        except FileNotFoundError:
            return
        for name in names:
            if not name.startswith(IMPORT_DIR_PREFIX):
                continue
            path = os.path.join(tmp, name)
            try:
                if os.path.isdir(path) and not os.path.islink(path):
                    shutil.rmtree(path)
                else:
                    os.unlink(path)
            except OSError as e:
                LOG.warning(f"cannot remove {path}: {e}")
            else:
                LOG.info(f"removed {path} left by an interrupted migration")

    def open_target(self) -> None:
        """Opens the SecureHands database and checks that setup is done and
        that this script supports its schema. Without --apply the database
        is opened read-only and immutable, so that SQLite creates and changes
        no files next to it; a write-ahead log that holds data (SecureHands
        did not stop normally) stops the run instead, since reading it would
        write the shared-memory file of the database."""
        db_path = os.path.join(self.data_dir, DB_FILE_NAME)
        if not os.path.isfile(db_path):
            raise Abort(EXIT_PRECONDITION, "not set up: run secure_hands setup")
        if self.args.apply:
            query = "mode=rw"
        else:
            wal = db_path + "-wal"
            try:
                pending_log = os.stat(wal).st_size > 0
            except FileNotFoundError:
                pending_log = False
            except OSError as e:
                raise Abort(EXIT_PRECONDITION, f"cannot read {wal}: {e}") from None
            if pending_log:
                raise Abort(
                    EXIT_PRECONDITION,
                    f"{wal} is not empty: SecureHands was not stopped normally; "
                    "start SecureHands and stop it normally, then run this "
                    "script again",
                )
            query = "mode=ro&immutable=1"
        try:
            self.target_db = sqlite3.connect(
                sqlite_uri(db_path, query),
                uri=True,
                isolation_level=None,
                timeout=5,
            )
            self.check_setup()
            self.check_schema()
            self.read_target_settings()
        except sqlite3.Error as e:
            raise Abort(
                EXIT_PRECONDITION, f"cannot read the SecureHands database: {e}"
            ) from None

    def check_setup(self) -> None:
        """Checks system_state, the public URL and that secret.key belongs
        to the database."""
        db = self.target_db
        try:
            row = db.execute(
                "SELECT setup_completed_at, keyring_id, key_canary "
                "FROM system_state WHERE id = 1"
            ).fetchone()
            public_url = db.execute(
                "SELECT 1 FROM settings WHERE key = ?", (SETTING_PUBLIC_URL,)
            ).fetchone()
        except sqlite3.Error:
            raise Abort(
                EXIT_PRECONDITION, "not set up: run secure_hands setup"
            ) from None
        if row is None or row[0] is None or public_url is None:
            raise Abort(EXIT_PRECONDITION, "not set up: run secure_hands setup")
        key_path = os.path.join(self.data_dir, SECRET_KEY_FILE_NAME)
        try:
            self.keyring = load_keyring(Path(key_path))
        except OSError as e:
            raise Abort(EXIT_PRECONDITION, f"cannot read {key_path}: {e}") from None
        except KeyringError as e:
            raise Abort(EXIT_PRECONDITION, f"{key_path} is not valid: {e}") from None
        if row[1] != self.keyring.id_hex:
            raise Abort(
                EXIT_PRECONDITION,
                f"{key_path} does not belong to this database (keyring ID differs)",
            )
        if not isinstance(row[2], bytes) or not canary_matches(self.keyring, row[2]):
            raise Abort(
                EXIT_PRECONDITION,
                f"{key_path} cannot open the key check value of this database",
            )

    def check_schema(self) -> None:
        """Checks the schema version (goose_db_version) and the tables and
        columns that the migration writes."""
        db = self.target_db
        try:
            rows = db.execute(
                "SELECT version_id, is_applied FROM goose_db_version ORDER BY id DESC"
            ).fetchall()
        except sqlite3.Error:
            raise Abort(
                EXIT_PRECONDITION, "the SecureHands database has no schema version"
            ) from None
        undone: set[int] = set()
        version = 0
        for version_id, applied in rows:
            if not applied:
                undone.add(version_id)
            elif version_id not in undone:
                version = version_id
                break
        if version not in SUPPORTED_SCHEMA_VERSIONS:
            raise Abort(
                EXIT_PRECONDITION,
                f"the SecureHands database has schema version {version}, which "
                "this script does not support; use the script of the same "
                "SecureHands release",
            )
        self.schema_version = version
        for table, columns in TARGET_COLUMNS.items():
            present = {r[1] for r in db.execute(f"PRAGMA table_info({table})")}
            missing = [c for c in columns if c not in present]
            if missing:
                raise Abort(
                    EXIT_PRECONDITION,
                    f"the SecureHands database lacks {table}.{missing[0]}",
                )

    def read_target_settings(self) -> None:
        """Reads the local storage, the upload target, the settings that the
        migration depends on and the registered legacy salt."""
        db = self.target_db
        local = db.execute(
            "SELECT id FROM storage_backends WHERE kind = 'local' ORDER BY id LIMIT 1"
        ).fetchone()
        if local is None:
            raise Abort(
                EXIT_PRECONDITION, "the SecureHands database has no local storage"
            )
        self.local_backend_id = local[0]
        target = db.execute(
            "SELECT kind FROM storage_backends WHERE is_upload_target = 1"
        ).fetchone()
        self.upload_target_kind = target[0] if target else "local"
        settings = dict(
            db.execute(
                "SELECT key, value FROM settings WHERE key IN (?, ?, ?)",
                (SETTING_MIN_FREE_BYTES, SETTING_SERVER_POLICY, LEGACY_SALT_SETTING),
            ).fetchall()
        )
        text = settings.get(SETTING_MIN_FREE_BYTES)
        if text is not None:
            if re.fullmatch(r"[0-9]{1,13}", text) and int(text) <= MAX_MIN_FREE_BYTES:
                self.min_free_bytes = int(text)
            else:
                LOG.warning(
                    f"{SETTING_MIN_FREE_BYTES} has an invalid value; "
                    f"using {DEFAULT_MIN_FREE_BYTES}"
                )
        self.server_policy = settings.get(SETTING_SERVER_POLICY, DEFAULT_SERVER_POLICY)
        sealed = settings.get(LEGACY_SALT_SETTING)
        if sealed is not None:
            try:
                plain = open_setting(self.keyring, LEGACY_SALT_SETTING, sealed)
                self.existing_salt = plain.decode("utf-8")
            except (SealedValueError, UnicodeDecodeError):
                raise Abort(
                    EXIT_PRECONDITION,
                    f"the registered {LEGACY_SALT_SETTING} cannot be decrypted "
                    "with secret.key",
                ) from None

    def open_source(self) -> None:
        """Opens the Gokapi database without changing it and checks its
        versions and its write-ahead log."""
        path = self.db_loc.path
        version = self.config["ConfigVersion"]
        if version != SOURCE_CONFIG_VERSION:
            raise Abort(
                EXIT_PRECONDITION, self.version_message("ConfigVersion", version)
            )
        wal = path + "-wal"
        try:
            wal_size = os.stat(wal).st_size
        except FileNotFoundError:
            wal_size = 0
        except OSError as e:
            raise Abort(EXIT_PRECONDITION, f"cannot read {wal}: {e}") from None
        if wal_size > 0:
            raise Abort(
                EXIT_PRECONDITION,
                f"{wal} is not empty: Gokapi was not stopped normally or is "
                "still running; start Gokapi, stop it normally and copy its "
                "data again",
            )
        try:
            self.source_db = sqlite3.connect(
                sqlite_uri(path, "mode=ro&immutable=1"),
                uri=True,
                isolation_level=None,
            )
            self.source_db.text_factory = bytes
            (user_version,) = self.source_db.execute("PRAGMA user_version").fetchone()
        except sqlite3.Error as e:
            raise Abort(EXIT_PRECONDITION, f"cannot open {path}: {e}") from None
        if user_version != SOURCE_USER_VERSION:
            raise Abort(
                EXIT_PRECONDITION, self.version_message("user_version", user_version)
            )
        for table, columns in (
            ("FileMetaData", SOURCE_FILE_COLUMNS),
            ("Hotlinks", SOURCE_HOTLINK_COLUMNS),
        ):
            try:
                present = {
                    _decode_id(r[1])
                    for r in self.source_db.execute(f'PRAGMA table_info("{table}")')
                }
            except sqlite3.Error as e:
                raise Abort(EXIT_PRECONDITION, f"cannot read {path}: {e}") from None
            missing = [c for c in columns if c not in present]
            if missing:
                raise Abort(
                    EXIT_PRECONDITION,
                    f"{path} is not a Gokapi v2.2.4 database: {table}.{missing[0]} "
                    "is missing",
                )

    @staticmethod
    def version_message(name: str, value: int) -> str:
        """Returns the message for a Gokapi version that is not supported."""
        supported = (
            "only the data of Gokapi v2.2.4 (ConfigVersion "
            f"{SOURCE_CONFIG_VERSION}, user_version {SOURCE_USER_VERSION}) is "
            "supported"
        )
        expected = (
            SOURCE_CONFIG_VERSION if name == "ConfigVersion" else SOURCE_USER_VERSION
        )
        if value < expected:
            return (
                f"the Gokapi data is older than v2.2.4 ({name} {value}): update "
                "Gokapi to v2.2.4, start it once, stop it normally, and run this "
                "script again"
            )
        return f"the Gokapi data is newer than v2.2.4 ({name} {value}); {supported}"

    def classify(self) -> None:
        """Reads the rows of the Gokapi database and classifies them."""
        columns = ", ".join(f'"{c}"' for c in SOURCE_FILE_COLUMNS)
        try:
            rows = self.source_db.execute(
                f'SELECT {columns} FROM "FileMetaData" ORDER BY "UploadDate", "Id"'
            ).fetchall()
            hotlinks = self.source_db.execute(
                'SELECT "Id", "FileId" FROM "Hotlinks" ORDER BY "Id"'
            ).fetchall()
            downloads = {
                r[0]
                for r in self.target_db.execute(
                    "SELECT legacy_id FROM legacy_links WHERE kind = ?",
                    (LINK_DOWNLOAD,),
                )
            }
            hotlink_ids = {
                r[0]
                for r in self.target_db.execute(
                    "SELECT legacy_id FROM legacy_links WHERE kind = ?", (LINK_HOTLINK,)
                )
            }
        except sqlite3.Error as e:
            raise Abort(EXIT_PRECONDITION, f"cannot read the databases: {e}") from None
        self.plan = classify_files(
            rows, hotlinks, self.data_loc.path, self.now, downloads, hotlink_ids
        )

    def report_plan(self) -> None:
        """Shows each row and the counts."""
        out = self.out
        out.line()
        out.line("Files:")
        for f in self.plan.files:
            shown = self.show_raw_id(f.raw_id, f.legacy_id)
            entry: dict = {"legacy_id": shown, "result": f.outcome}
            if f.outcome == OUTCOME_MIGRATE:
                entry.update(
                    name=f.name,
                    size_bytes=f.size,
                    content_type=f.content_type,
                    password=f.password_sha1 is not None,
                    expires_at=f.expires_at,
                    downloads_remaining=f.downloads_remaining,
                )
                details = [f"{f.size} bytes", f.content_type]
                if f.password_sha1 is not None:
                    details.append("password")
                if f.hotlink is not None:
                    details.append("hotlink")
                out.line(
                    f"  migrate  {shown}  {printable(f.name)} ({', '.join(details)})"
                )
            elif f.outcome == OUTCOME_DONE:
                out.line(f"  done     {shown}  already migrated")
            elif f.outcome == OUTCOME_ABORT:
                entry["reason"] = f.reason
                out.line(f"  STOP     {shown}  {ABORT_REASONS[f.reason]}")
            else:
                entry["reason"] = f.reason
                out.line(f"  skip     {shown}  {SKIP_REASONS[f.reason]}")
            out.doc["files"].append(entry)
        if self.plan.hotlinks:
            out.line()
            out.line("Hotlinks:")
        for h in self.plan.hotlinks:
            shown = self.show_raw_id(h.raw_id, h.legacy_id)
            entry = {"legacy_id": shown, "result": h.outcome}
            if h.outcome == OUTCOME_RECREATE:
                out.line(f"  recreate {shown}")
            elif h.outcome == OUTCOME_DONE:
                out.line(f"  done     {shown}  already migrated")
            else:
                entry["reason"] = h.reason
                text = HOTLINK_REASONS[h.reason]
                if h.reason == "unsupported_format":
                    entry["extension"] = h.extension
                    text += f" ({h.extension or 'no extension'})"
                out.line(f"  skip     {shown}  {text}")
            out.doc["hotlinks"].append(entry)
        summary = summarize(self.plan)
        out.doc["summary"] = summary
        self.show_summary(summary)
        if self.plan.hotlink_mismatches:
            message = (
                f"{len(self.plan.hotlink_mismatches)} files have a HotlinkId that "
                "differs from the Hotlinks table, which is used"
            )
            if self.args.show_ids:
                message += ": " + ", ".join(
                    printable(i) for i in self.plan.hotlink_mismatches
                )
            LOG.warning(message)
        if summary["short_legacy_ids"]:
            LOG.warning(
                f"{summary['short_legacy_ids']} old download IDs are shorter than "
                f"{SHORT_LEGACY_ID} characters (shortest "
                f"{summary['shortest_legacy_id']}) and are easy to guess; hand out "
                "the new links and turn the redirection off with "
                "secure_hands compat disable when it is no longer needed"
            )
        self.add_notices()

    def show_summary(self, s: dict) -> None:
        """Shows the counts of the plan."""
        out = self.out
        out.line()
        out.line("Summary:")
        out.line(f"  files in the Gokapi database: {s['files_total']}")
        out.line(f"  already migrated: {s['files_already_migrated']}")
        out.line(
            f"  to migrate: {s['files_to_migrate']} ({s['blobs']} stored files, "
            f"{s['bytes_to_copy']} bytes to copy)"
        )
        out.line(f"  skipped: {s['files_skipped']}")
        for reason, count in s["skipped"].items():
            out.line(f"    {SKIP_REASONS[reason]}: {count}")
        for reason, count in s["files_stopping_migration"].items():
            out.line(f"  stopping the migration: {ABORT_REASONS[reason]}: {count}")
        out.line(f"  with a password: {s['passwords']}")
        out.line(f"  names changed by sanitizing: {s['names_changed']}")
        out.line(
            "  upload dates replaced by the migration time: "
            f"{s['upload_dates_replaced']}"
        )
        out.line(f"  negative download counts set to 0: {s['download_counts_reset']}")
        out.line(f"  hotlinks in the Gokapi database: {s['hotlinks_total']}")
        out.line(f"    already migrated: {s['hotlinks_already_migrated']}")
        out.line(f"    recreated: {s['hotlinks_recreated']}")
        out.line(f"    not recreated: {s['hotlinks_not_recreated']}")
        for reason, count in s["hotlinks_skipped"].items():
            text = f"      {HOTLINK_REASONS[reason]}: {count}"
            if reason == "unsupported_format":
                text += (
                    " ("
                    + ", ".join(
                        f"{ext} {n}"
                        for ext, n in s["hotlinks_unsupported_extensions"].items()
                    )
                    + ")"
                )
            out.line(text)
        out.line(f"  HotlinkId differing from Hotlinks: {s['hotlink_id_mismatches']}")

    def add_notices(self) -> None:
        """Adds the follow-up steps that the SecureHands configuration
        requires after the migration."""
        notices = []
        if self.plan.migrating() and self.upload_target_kind != "local":
            notices.append(
                "new uploads go to an S3 storage while migrated files are stored "
                "locally: after the migration, run secure_hands storage move"
            )
        if self.plan.migrating() and self.server_policy in ENCRYPTING_POLICIES:
            notices.append(
                f"the server-side encryption policy is {self.server_policy}: right "
                "after the migration, run secure_hands storage encrypt-existing"
            )
        if notices:
            self.out.line()
            self.out.line("Next steps:")
        for notice in notices:
            self.out.doc["notices"].append(notice)
            self.out.line("  " + notice)
        self.out.line()

    def check_plan(self) -> None:
        """Stops for files that cannot be migrated safely and checks the
        legacy salt."""
        messages = []
        for reason, text in (
            ("server_side", "use Gokapi's server-side encryption"),
            ("encryption_unreadable", "have an Encryption value that cannot be read"),
        ):
            stopping = [f for f in self.plan.files if f.reason == reason]
            if stopping:
                shown = ", ".join(
                    self.show_raw_id(f.raw_id, f.legacy_id) for f in stopping[:20]
                )
                messages.append(
                    f"{len(stopping)} files that would be migrated {text} ({shown})"
                )
        if messages:
            raise Abort(
                EXIT_PRECONDITION,
                "; ".join(messages)
                + "; this script cannot read their content: delete them in "
                "Gokapi, or download them and upload them to SecureHands, then "
                "run the script again",
            )
        if not any(f.password_sha1 for f in self.plan.migrating()):
            return
        salt = self.salt_files()
        if len(salt.encode("utf-8")) < MIN_SALT_FILES_BYTES:
            raise Abort(
                EXIT_PRECONDITION,
                f"Authentication.SaltFiles in config.json is shorter than "
                f"{MIN_SALT_FILES_BYTES} bytes, so no password hash was made with "
                "it; start Gokapi once with this configuration, stop it normally "
                "and copy its data again",
            )
        if self.existing_salt is not None and self.existing_salt != salt:
            raise Abort(
                EXIT_PRECONDITION,
                f"a different {LEGACY_SALT_SETTING} is registered: one SecureHands "
                "data directory takes the data of one Gokapi installation only",
            )

    def salt_files(self) -> str:
        """Returns Authentication.SaltFiles of config.json ("" when absent);
        Abort when it is not a string."""
        auth = self.config.get("Authentication", {})
        salt = auth.get("SaltFiles", "") if isinstance(auth, dict) else None
        if not isinstance(salt, str):
            raise Abort(
                EXIT_PRECONDITION, "Authentication.SaltFiles in config.json is not text"
            )
        return salt

    def database_size(self) -> int:
        """Returns the logical size of the SecureHands database."""
        (pages,) = self.target_db.execute("PRAGMA page_count").fetchone()
        (page_size,) = self.target_db.execute("PRAGMA page_size").fetchone()
        return pages * page_size

    def check_space(self) -> None:
        """Checks that the data directory has room for the copies, the
        backup of the database and upload.min_free_bytes."""
        contents = sum(self.plan.contents().values())
        if not self.plan.migrating():
            return
        database = self.database_size()
        need = contents + database + self.min_free_bytes
        free = shutil.disk_usage(self.data_dir).free
        if free < need:
            raise Abort(
                EXIT_PRECONDITION,
                f"not enough free space in {self.data_dir}: {need} bytes needed "
                f"(files {contents} + database backup {database} + "
                f"{SETTING_MIN_FREE_BYTES} {self.min_free_bytes}), {free} available",
            )

    # -- apply --------------------------------------------------------------

    def apply(self) -> None:
        """Backs up the database, copies the stored files and writes the
        rows in one transaction, then checks the result."""
        backup = self.backup()
        run_dir = os.path.join(
            self.data_dir, TMP_DIR_NAME, IMPORT_DIR_PREFIX + secrets.token_hex(8)
        )
        placed: list[str] = []
        try:
            blobs = self.copy_contents(run_dir, placed)
        except BaseException as e:
            self.discard(run_dir, placed)
            if isinstance(e, Abort):
                raise
            if isinstance(e, OSError):
                raise Abort(
                    EXIT_FILE_IO,
                    f"copying the stored files failed: {e}; nothing was migrated",
                ) from None
            raise
        try:
            links, counts = self.write_rows(blobs)
        except BaseException as e:
            self.discard(run_dir, placed)
            if isinstance(e, Abort | sqlite3.Error | ValueError):
                message = e.message if isinstance(e, Abort) else str(e)
                raise Abort(
                    EXIT_ROLLED_BACK,
                    f"writing to the database failed and was rolled back: {message}",
                ) from None
            raise
        self.verify(links, blobs)
        try:
            self.target_db.execute("PRAGMA wal_checkpoint(TRUNCATE)")
        except sqlite3.Error as e:
            LOG.warning(f"checkpoint of the database failed: {e}")
        shutil.rmtree(run_dir, ignore_errors=True)
        self.out.result(
            f"migrated {counts['files']} files and {counts['hotlinks']} hotlinks "
            f"({counts['blobs']} stored files, {counts['bytes_copied']} bytes "
            f"copied); backup {backup}",
            backup=backup,
            **counts,
        )

    def backup(self) -> str:
        """Writes the pre-import backup of the database and keeps the newest
        BACKUP_GENERATIONS of them."""
        backups = os.path.join(self.data_dir, BACKUPS_DIR_NAME)
        try:
            make_private_dir(backups)
        except OSError as e:
            raise Abort(EXIT_FILE_IO, f"cannot create {backups}: {e}") from None
        path = ""
        for attempt in range(BACKUP_NAME_RETRIES):
            stamp = time.strftime("%Y%m%dT%H%M%SZ", time.gmtime())
            name = f"{BACKUP_PREFIX}-{stamp}-v{self.schema_version}.db"
            candidate = os.path.join(backups, name)
            if not os.path.lexists(candidate):
                path = candidate
                break
            if attempt + 1 < BACKUP_NAME_RETRIES:
                time.sleep(1)
        if not path:
            raise Abort(
                EXIT_FILE_IO, f"cannot find a free name for a backup in {backups}"
            )
        try:
            self.target_db.execute("VACUUM INTO ?", (path,))
            if not IS_WINDOWS:
                os.chmod(path, 0o600)
            fsync_file(path)
            fsync_dir(backups)
            check = sqlite3.connect(sqlite_uri(path, "mode=ro&immutable=1"), uri=True)
            try:
                result = check.execute("PRAGMA quick_check").fetchall()
            finally:
                check.close()
            if result != [("ok",)]:
                raise sqlite3.DatabaseError(f"quick_check reported {result}")
        except (OSError, sqlite3.Error) as e:
            with contextlib.suppress(OSError):
                os.unlink(path)
            raise Abort(
                EXIT_FILE_IO,
                f"cannot back up the database to {path}: {e}; nothing was migrated",
            ) from None
        self.prune_backups(backups)
        LOG.info(f"backed up the database to {path}")
        return path

    @staticmethod
    def prune_backups(directory: str) -> None:
        """Removes the pre-import backups beyond the newest
        BACKUP_GENERATIONS; other files are left alone."""
        pattern = re.compile(
            re.escape(BACKUP_PREFIX) + r"-([0-9]{8}T[0-9]{6}Z)-v([0-9]+)\.db"
        )
        found = []
        for name in os.listdir(directory):
            m = pattern.fullmatch(name)
            if m is None:
                continue
            path = os.path.join(directory, name)
            if not stat.S_ISREG(os.lstat(path).st_mode):
                continue
            found.append((m.group(1), int(m.group(2)), path))
        found.sort(reverse=True)
        for _, _, path in found[BACKUP_GENERATIONS:]:
            try:
                os.unlink(path)
            except OSError as e:
                LOG.warning(f"cannot remove the old backup {path}: {e}")

    def blob_path(self, key: str) -> str:
        """Returns the path of the local object key."""
        return os.path.join(self.data_dir, BLOBS_DIR_NAME, key[0:2], key[2:4], key)

    def new_blob_key(self, used: set[str]) -> str:
        """Returns an object key that no blob and no file uses."""
        for _ in range(1 + TOKEN_RETRIES):
            key = new_object_key()
            taken = self.target_db.execute(
                "SELECT 1 FROM blobs WHERE storage_backend_id = ? AND object_key = ?",
                (self.local_backend_id, key),
            ).fetchone()
            if (
                key not in used
                and taken is None
                and not os.path.lexists(self.blob_path(key))
            ):
                used.add(key)
                return key
        raise Abort(EXIT_ROLLED_BACK, "cannot create an unused object key")

    def copy_contents(self, run_dir: str, placed: list[str]) -> dict[str, tuple]:
        """Copies each stored file to migrate once into the local storage
        through run_dir and returns (object key, size, digest) by SHA1
        name. Adds each final path to placed."""
        make_private_dir(os.path.join(self.data_dir, TMP_DIR_NAME))
        make_private_dir(run_dir)
        used: set[str] = set()
        blobs: dict[str, tuple] = {}
        expected = {}
        for f in self.plan.migrating():
            expected.setdefault(f.sha1, (f.content_path, f.values["SizeBytes"]))
        for sha1, (source, size) in expected.items():
            key = self.new_blob_key(used)
            temp = os.path.join(run_dir, key)
            digest = ChunkDigest()
            src = open_no_follow(source)
            try:
                dst = os.open(
                    temp,
                    os.O_WRONLY | os.O_CREAT | os.O_EXCL | getattr(os, "O_BINARY", 0),
                    0o600,
                )
                try:
                    while True:
                        chunk = os.read(src, COPY_BUFFER_BYTES)
                        if not chunk:
                            break
                        digest.update(chunk)
                        view = memoryview(chunk)
                        while view:
                            view = view[os.write(dst, view) :]
                    os.fsync(dst)
                finally:
                    os.close(dst)
            finally:
                os.close(src)
            if digest.size != size:
                raise Abort(
                    EXIT_FILE_IO,
                    f"{source} changed while it was copied ({digest.size} bytes, "
                    f"SizeBytes {size}); nothing was migrated",
                )
            final = self.blob_path(key)
            make_private_dir(os.path.join(self.data_dir, BLOBS_DIR_NAME))
            make_private_dir(os.path.dirname(os.path.dirname(final)))
            make_private_dir(os.path.dirname(final))
            os.replace(temp, final)
            placed.append(final)
            fsync_dir(os.path.dirname(final))
            blobs[sha1] = (key, digest.size, digest.hexdigest())
        LOG.info(f"copied {len(blobs)} stored files")
        return blobs

    def discard(self, run_dir: str, placed: list[str]) -> None:
        """Removes the copies of a migration that did not complete."""
        for path in placed:
            try:
                os.unlink(path)
            except OSError as e:
                LOG.warning(f"cannot remove {path}: {e}")
        shutil.rmtree(run_dir, ignore_errors=True)

    def new_token(self, column: str, used: set[str]) -> str:
        """Returns a link token that no file uses in column."""
        for _ in range(1 + TOKEN_RETRIES):
            token = new_link_token()
            taken = self.target_db.execute(
                f"SELECT 1 FROM files WHERE {column} = ?", (token,)
            ).fetchone()
            if token not in used and taken is None:
                used.add(token)
                return token
        raise Abort(EXIT_ROLLED_BACK, f"cannot create an unused {column}")

    def write_rows(self, blobs: dict[str, tuple]) -> tuple[list[tuple], dict]:
        """Writes the blobs, files, legacy links, settings, settings revision
        and audit log row in one transaction, and returns the written links
        and the counts."""
        db = self.target_db
        now = self.now
        files = self.plan.migrating()
        salt = self.salt_files() if any(f.password_sha1 for f in files) else ""
        hashes_by_file = {
            id(f): wrap_legacy_sha1(f.password_sha1) for f in files if f.password_sha1
        }
        db.execute("PRAGMA foreign_keys = ON")
        db.execute("BEGIN IMMEDIATE")
        try:
            blob_ids = {}
            for sha1, (key, size, digest) in blobs.items():
                cur = db.execute(
                    "INSERT INTO blobs (storage_backend_id, object_key, content_size, "
                    "stored_size, stored_digest, digest_chunk_bytes, created_at) "
                    "VALUES (?, ?, ?, ?, ?, ?, ?)",
                    (
                        self.local_backend_id,
                        key,
                        size,
                        size,
                        digest,
                        DIGEST_CHUNK_BYTES,
                        now,
                    ),
                )
                blob_ids[sha1] = cur.lastrowid
            share_tokens: set[str] = set()
            hotlink_tokens: set[str] = set()
            links = []
            for f in files:
                hotlink_token = None
                if f.hotlink is not None:
                    hotlink_token = self.new_token("hotlink_token", hotlink_tokens)
                cur = db.execute(
                    "INSERT INTO files (share_token, hotlink_token, blob_id, name, "
                    "name_fold, content_type, type_category, size_bytes, "
                    "password_hash, password_version, expires_at, "
                    "downloads_remaining, download_count, created_at, updated_at) "
                    "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?)",
                    (
                        self.new_token("share_token", share_tokens),
                        hotlink_token,
                        blob_ids[f.sha1],
                        f.name,
                        f.name_fold,
                        f.content_type,
                        f.category,
                        f.size,
                        hashes_by_file.get(id(f)),
                        f.expires_at,
                        f.downloads_remaining,
                        f.download_count,
                        f.created_at,
                        now,
                    ),
                )
                file_id = cur.lastrowid
                links.append((LINK_DOWNLOAD, f.legacy_id, file_id))
                if f.hotlink is not None:
                    f.hotlink.token = hotlink_token
                    links.append((LINK_HOTLINK, f.hotlink.legacy_id, file_id))
            db.executemany(
                "INSERT INTO legacy_links (kind, legacy_id, file_id, imported_at) "
                "VALUES (?, ?, ?, ?)",
                [(kind, legacy_id, file_id, now) for kind, legacy_id, file_id in links],
            )
            upsert = (
                "INSERT INTO settings (key, value) VALUES (?, ?) "
                "ON CONFLICT (key) DO UPDATE SET value = excluded.value"
            )
            db.execute(upsert, (SETTING_COMPAT_ENABLED, "true"))
            if salt and self.existing_salt is None:
                sealed = seal_setting(self.keyring, LEGACY_SALT_SETTING, salt.encode())
                db.execute(upsert, (LEGACY_SALT_SETTING, sealed))
            db.execute(
                "UPDATE system_state SET settings_revision = settings_revision + 1 "
                "WHERE id = 1"
            )
            summary = self.out.doc["summary"]
            counts = {
                "files": len(files),
                "blobs": len(blobs),
                "bytes_copied": sum(size for _, size, _ in blobs.values()),
                "hotlinks": sum(1 for kind, _, _ in links if kind == LINK_HOTLINK),
                "hotlink_tokens": len(hotlink_tokens),
            }
            details = {**counts, "skipped": summary["skipped"]}
            db.execute(
                "INSERT INTO audit_logs (occurred_at, actor_type, action, result, "
                "details) VALUES (?, ?, ?, 'success', ?)",
                (
                    now,
                    AUDIT_ACTOR,
                    AUDIT_ACTION,
                    json.dumps(details, separators=(",", ":"), sort_keys=True),
                ),
            )
            problems = db.execute("PRAGMA foreign_key_check").fetchall()
            if problems:
                raise ValueError(f"foreign key check failed: {problems[:3]}")
            db.execute("COMMIT")
        except BaseException:
            if db.in_transaction:
                db.execute("ROLLBACK")
            raise
        LOG.info(f"wrote {len(files)} files and {len(links)} legacy links")
        return links, counts

    def verify(self, links: list[tuple], blobs: dict[str, tuple]) -> None:
        """Reads back the legacy links and checks the copied files after the
        commit."""
        problems = []
        for kind, legacy_id, file_id in links:
            row = self.target_db.execute(
                "SELECT file_id FROM legacy_links WHERE kind = ? AND legacy_id = ?",
                (kind, legacy_id),
            ).fetchone()
            if row is None or row[0] != file_id:
                problems.append(f"the {kind} link {self.show_id(legacy_id)} is missing")
        for key, size, _ in blobs.values():
            path = self.blob_path(key)
            try:
                if os.stat(path).st_size != size:
                    problems.append(f"{path} has a different size")
            except OSError as e:
                problems.append(f"{path}: {e}")
        if problems:
            raise Abort(
                EXIT_FILE_IO,
                "the migration was written but the check afterwards failed: "
                + "; ".join(problems[:5])
                + "; run secure_hands maintenance verify",
            )

    def close(self) -> None:
        """Closes the databases and releases the lock."""
        for db in (self.source_db, self.target_db):
            if db is not None:
                db.close()
        self.source_db = self.target_db = None
        if self.lock is not None:
            self.lock.release()


def check_environment() -> None:
    """Checks the versions of Python and SQLite and that cryptography can be
    imported; Abort with exit code 2 otherwise."""
    if sys.version_info < MIN_PYTHON:
        raise Abort(
            EXIT_USAGE,
            "Python {}.{} or later is required (this is {}.{})".format(
                *MIN_PYTHON, *sys.version_info[:2]
            ),
        )
    if sqlite3.sqlite_version_info < MIN_SQLITE:
        raise Abort(
            EXIT_USAGE,
            f"SQLite {'.'.join(map(str, MIN_SQLITE))} or later is required "
            f"(Python uses {sqlite3.sqlite_version})",
        )
    if CRYPTOGRAPHY_IMPORT_ERROR is not None:
        raise Abort(
            EXIT_USAGE,
            f"cannot import cryptography ({CRYPTOGRAPHY_IMPORT_ERROR}): create the "
            "venv and install requirements.txt into it",
        )


def parse_args(argv: list[str] | None) -> argparse.Namespace:
    """Parses the command line; argparse exits with code 2 on errors."""
    parser = argparse.ArgumentParser(
        prog="migrate.py",
        description=(
            "Migrate the publicly downloadable files of a stopped Gokapi "
            "v2.2.4 into a stopped SecureHands data directory. Without "
            "--apply nothing is written."
        ),
    )
    parser.add_argument(
        "--gokapi",
        metavar="PATH",
        help="the working directory Gokapi ran in (its locations are found below it)",
    )
    parser.add_argument("--gokapi-config", metavar="FILE", help="Gokapi's config.json")
    parser.add_argument("--gokapi-data", metavar="DIR", help="Gokapi's data directory")
    parser.add_argument("--gokapi-db", metavar="FILE", help="Gokapi's SQLite database")
    parser.add_argument(
        "--data-dir",
        metavar="DIR",
        required=True,
        help="the SecureHands data directory",
    )
    parser.add_argument(
        "--apply", action="store_true", help="migrate (without it nothing is written)"
    )
    parser.add_argument(
        "--show-ids", action="store_true", help="show the old IDs in full"
    )
    formats = parser.add_mutually_exclusive_group()
    formats.add_argument("--json", action="store_true", help="print everything as JSON")
    formats.add_argument(
        "-q", "--quiet", action="store_true", help="print only the result line"
    )
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    """Runs the script and returns its exit code."""
    args = parse_args(argv)
    mode = MODE_JSON if args.json else MODE_QUIET if args.quiet else MODE_TEXT
    for stream in (sys.stdout, sys.stderr):
        if hasattr(stream, "reconfigure"):
            stream.reconfigure(errors="backslashreplace")
    out = Output(mode, sys.stdout)
    handlers = configure_logging(mode, sys.stdout, sys.stderr, out.doc["warnings"])
    old_umask = None if IS_WINDOWS else os.umask(0o077)
    run = None
    try:
        check_environment()
        run = Migration(args, out)
        code = run.run()
    except Abort as e:
        LOG.error(e.message)
        out.doc["error"] = {"message": e.message}
        code = e.code
    finally:
        if run is not None:
            run.close()
        if old_umask is not None:
            os.umask(old_umask)
    out.finish(code)
    for handler in handlers:
        LOG.removeHandler(handler)
    return code


if __name__ == "__main__":
    sys.exit(main())

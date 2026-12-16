# SPDX-License-Identifier: Apache-2.0
# Copyright 2026 <COPYRIGHT HOLDER>
"""Test that the name of the source of the migration appears in the
repository only in the migration script and in its guide."""

import shutil
import subprocess
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parents[3]
NAME = b"gokapi"
ALLOWED_DIRECTORY = "scripts/migrate_gokapi/"
ALLOWED_FILES = frozenset({"Documents/Gokapi\u79fb\u884c\u624b\u9806.md"})
BINARY_PROBE_BYTES = 8000


def repository_files() -> list[str]:
    """Returns the paths, relative to the repository and with "/", of the
    tracked files and of the untracked files that are not ignored."""
    result = subprocess.run(
        [
            "git",
            "-c",
            "core.quotePath=false",
            "ls-files",
            "-z",
            "--cached",
            "--others",
            "--exclude-standard",
        ],
        cwd=REPO,
        capture_output=True,
        check=True,
    )
    paths = result.stdout.decode("utf-8", "surrogateescape").split("\0")
    return sorted({p for p in paths if p})


def is_allowed(path: str) -> bool:
    """Reports whether path may contain the name of the source."""
    return path.startswith(ALLOWED_DIRECTORY) or path in ALLOWED_FILES


class RepositoryNamingTest(unittest.TestCase):
    def setUp(self):
        if shutil.which("git") is None or not (REPO / ".git").exists():
            self.skipTest("git and a repository are needed")

    def test_name_only_in_allowed_places(self):
        found = []
        for path in repository_files():
            if is_allowed(path):
                continue
            if NAME in path.encode("utf-8", "surrogateescape").lower():
                found.append(f"{path}: path")
            full = REPO / path
            if full.is_symlink() or not full.is_file():
                continue
            data = full.read_bytes()
            if b"\0" in data[:BINARY_PROBE_BYTES]:
                continue
            for number, line in enumerate(data.splitlines(), 1):
                if NAME in line.lower():
                    found.append(f"{path}:{number}")
        self.assertEqual(found, [])


if __name__ == "__main__":
    unittest.main()

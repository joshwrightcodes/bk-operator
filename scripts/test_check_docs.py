# SPDX-License-Identifier: MIT
# SPDX-FileCopyrightText: 2026 The bk-operator Authors
"""Tests of scripts/check-docs.py."""

from __future__ import annotations

import importlib.util
import pathlib
import tempfile
import unittest

SPEC = importlib.util.spec_from_file_location(
    "check_docs", pathlib.Path(__file__).with_name("check-docs.py")
)
check_docs = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(check_docs)


class CheckTest(unittest.TestCase):
    def problems(self, text: str) -> list[str]:
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            (root / "other.md").write_text(
                '# The title\n\n## A `code` heading!\n\n<a id="pr-001"></a>\n\n'
                "## Twice\n\n## Twice\n"
            )
            (root / "page.md").write_text(text)
            return check_docs.check("page.md", text, root)

    def test_links_that_resolve_pass(self) -> None:
        for link in (
            "other.md",
            "other.md#the-title",
            "other.md#a-code-heading",
            "other.md#pr-001",
            "other.md#twice-1",
            "#here",
            "https://example.org/missing",
        ):
            self.assertEqual(self.problems(f"# Here\n\n[x]({link})\n"), [], link)

    def test_links_that_do_not_resolve_fail(self) -> None:
        for link in ("missing.md", "other.md#missing", "#missing"):
            self.assertEqual(len(self.problems(f"# Here\n\n[x]({link})\n")), 1, link)
            self.assertEqual(len(self.problems(f"# Here\n\n[x]: {link}\n")), 1, link)

    def test_code_is_not_a_link(self) -> None:
        self.assertEqual(self.problems("`[x](missing.md)`\n\n```md\n[x](missing.md)\n```\n"), [])

    def test_only_prose_has_a_width(self) -> None:
        long = "a" * 101
        self.assertEqual(len(self.problems(long)), 1)
        self.assertEqual(len(self.problems(f"{long} https://example.org")), 1)
        link = f"[{'a' * 90}](other.md#a-code-heading)"
        self.assertEqual(self.problems(link), [])
        for text in (f"| {long} |", f"```\n{long}\n```", f"https://example.org/{long}"):
            self.assertEqual(self.problems(text), [], text)


if __name__ == "__main__":
    unittest.main()

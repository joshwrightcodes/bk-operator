#!/usr/bin/env python3
# SPDX-License-Identifier: MIT
# SPDX-FileCopyrightText: 2026 The bk-operator Authors
"""Check the Markdown files that git tracks. It reads only; it changes nothing.

Checks:

  1. each relative link reaches a file, and its fragment reaches a heading or an anchor;
  2. each line outside a table row or a fenced block is 100 characters or less. The target of a
     link, a URL, and an anchor do not count, because nobody can wrap them.
"""

from __future__ import annotations

import pathlib
import re
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
MAX_WIDTH = 100
LINK = re.compile(r"\[[^\]]*\]\(<?([^)\s>]+)>?(?:\s+\"[^\"]*\")?\)|^\[[^\]]+\]:\s+(\S+)", re.M)
HEADING = re.compile(r"^#{1,6}\s+(.+?)\s*#*$")
ANCHOR = re.compile(r'<a\s+(?:id|name)="([^"]+)"')
UNWRAPPABLE = re.compile(r"(?<=\])\([^)\s]*\)|https?://\S+|<a\s+[^>]*></a>")
FENCE = re.compile(r"^\s*(`{3,}|~{3,})")
CODE_SPAN = re.compile(r"(`+)(?!`).+?(?<!`)\1(?!`)", re.S)
HTML_COMMENT = re.compile(r"<!--.*?-->", re.S)


def prose(text: str) -> list[str]:
    """The lines of a document, with each line of a fenced block replaced by an empty one."""
    out, fence = [], ""
    for line in text.splitlines():
        mark = FENCE.match(line)
        if not fence and mark:
            fence = mark.group(1)
            out.append("")
        elif fence:
            if mark and mark.group(1).startswith(fence) and line.strip() == mark.group(1):
                fence = ""
            out.append("")
        else:
            out.append(line)
    return out


def anchors(text: str) -> set[str]:
    """The fragments that a link can name: each heading as GitHub names it, and each <a id>."""
    found: set[str] = set()
    for line in prose(text):
        found.update(ANCHOR.findall(line))
        heading = HEADING.match(line)
        if not heading:
            continue
        title = re.sub(r"\[([^\]]*)\]\([^)]*\)", r"\1", heading.group(1))
        title = re.sub(r"<[^>]+>", "", title)
        slug = re.sub(r"[^\w\- ]", "", title.lower()).replace(" ", "-")
        unique, number = slug, 0
        while unique in found:
            number += 1
            unique = f"{slug}-{number}"
        found.add(unique)
    return found


def check(name: str, text: str, root: pathlib.Path) -> list[str]:
    """Return the problems of one document."""
    problems = []
    lines = prose(text)
    for number, line in enumerate(lines, 1):
        width = len(UNWRAPPABLE.sub("", line))
        if width > MAX_WIDTH and not line.lstrip().startswith("|"):
            problems.append(f"{name}:{number}: {width} characters, the limit is {MAX_WIDTH}")

    body = CODE_SPAN.sub("", HTML_COMMENT.sub("", "\n".join(lines)))
    for match in LINK.finditer(body):
        target = match.group(1) or match.group(2)
        if re.match(r"[a-z][a-z0-9+.-]*:", target, re.I):
            continue
        path, _, fragment = target.partition("#")
        file = (root / name).parent / path if path else root / name
        if not file.exists():
            problems.append(f"{name}: the link {target} reaches no file")
        elif (
            fragment
            and file.suffix == ".md"
            and fragment not in anchors(file.read_text(encoding="utf-8"))
        ):
            problems.append(f"{name}: the link {target} reaches no heading or anchor")
    return problems


def main() -> int:
    listed = subprocess.run(
        ["git", "ls-files", "-z", "*.md"], cwd=ROOT, capture_output=True, text=True, check=True
    ).stdout
    names = [name for name in listed.split("\0") if name and (ROOT / name).exists()]
    if not names:
        print("check-docs: git tracks no document", file=sys.stderr)
        return 2
    problems = [p for n in names for p in check(n, (ROOT / n).read_text(encoding="utf-8"), ROOT)]
    for problem in problems:
        print(problem, file=sys.stderr)
    if problems:
        return 1
    print(f"check-docs: {len(names)} document(s) are whole")
    return 0


if __name__ == "__main__":
    sys.exit(main())

"""Every H2 and H3 of a Markdown file with a "## Contents" list is linked from it.

A section missing from the Contents is one readers can't find in a long guide
("Declared project settings" was one). Anchors follow GitHub's rule: lower
case, punctuation removed, spaces as hyphens, and -1, -2, ... on repeats.
"""

import pathlib
import re
import subprocess
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[2]


def slug(heading):
    text = re.sub(r"[^\w\- ]", "", heading.strip().lower())
    return text.replace(" ", "-")


def headings(lines):
    seen, found, in_code = {}, [], False
    for line in lines:
        if line.startswith("```"):
            in_code = not in_code
            continue
        match = None if in_code else re.match(r"^(#{2,3}) (.+)$", line)
        if not match or match.group(2).strip() == "Contents":
            continue
        base = slug(match.group(2))
        count = seen.get(base, 0)
        seen[base] = count + 1
        found.append((match.group(2).strip(), base if count == 0 else f"{base}-{count}"))
    return found


def missing_from_contents(path):
    lines = path.read_text(encoding="utf-8").splitlines()
    if "## Contents" not in lines:
        return None
    start = lines.index("## Contents")
    end = next((i for i in range(start + 1, len(lines)) if lines[i].startswith("## ")), len(lines))
    contents = "\n".join(lines[start:end])
    return [text for text, anchor in headings(lines) if f"(#{anchor})" not in contents]


def tracked_markdown():
    names = subprocess.run(
        ["git", "ls-files", "*.md"], cwd=ROOT, check=True, capture_output=True, text=True,
    ).stdout.split()
    return [ROOT / name for name in names]


class MarkdownContentsTest(unittest.TestCase):
    def test_every_section_is_in_the_contents(self):
        checked = 0
        for path in tracked_markdown():
            missing = missing_from_contents(path)
            if missing is None:
                continue
            checked += 1
            with self.subTest(path=str(path.relative_to(ROOT))):
                self.assertEqual(missing, [], "add these sections to the file's ## Contents list")
        self.assertGreater(checked, 0, "no Markdown file with a ## Contents list was found")

    def test_a_missing_section_is_reported(self):
        lines = ["## Contents", "", "- [Install](#install)", "", "## Install", "", "### Declared project settings"]
        path = ROOT / ".buildkite" / "tests" / "_contents_fixture.md"
        try:
            path.write_text("\n".join(lines), encoding="utf-8")
            self.assertEqual(missing_from_contents(path), ["Declared project settings"])
        finally:
            path.unlink(missing_ok=True)

    def test_repeated_headings_get_numbered_anchors(self):
        self.assertEqual(headings(["## Notes", "### Notes", "### Upgrading 1.0.x"]),
                         [("Notes", "notes"), ("Notes", "notes-1"), ("Upgrading 1.0.x", "upgrading-10x")])


if __name__ == "__main__":
    unittest.main()

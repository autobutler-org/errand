#!/usr/bin/env python3
"""Checks that docs/manifest.md describes exactly the keys its examples use."""
# ponytail: reads keys by indentation, because CI has no YAML parser it can rely on.
# The Go tests cover all of this too, with `errand check`, so this file can go.

import re
import unittest
from pathlib import Path

PAGE = (Path(__file__).parent.parent / "docs/manifest.md").read_text()
EXAMPLES = [
    block
    for block in re.findall(r"^```yaml\n(.*?)^```$", PAGE, re.S | re.M)
    if block.startswith("# .errand/")
]


def documented(heading):
    """The keys in the first column of the table under a heading."""
    section = re.search(rf"^### {heading}\n(.*?)(?=^##)", PAGE, re.S | re.M)[1]
    return set(re.findall(r"^\| `(\w+)` \|", section, re.M))


def keys(text, indent):
    return re.findall(rf"^ {{{indent}}}([\w-]+):", text, re.M)


def section(example, name):
    """The indented lines under a key at the top of a manifest."""
    found = re.search(rf"^{name}:[^\n]*\n((?:[ #][^\n]*\n|\n)*)", example, re.M)
    return found[1] if found else ""


def jobs(example):
    """Each job's name and lines."""
    parts = re.split(r"^  ([\w-]+):\n", section(example, "jobs"), flags=re.M)
    return dict(zip(parts[1::2], parts[2::2]))


class ManifestPage(unittest.TestCase):
    def test_keys_at_the_top(self):
        used = {key for example in EXAMPLES for key in keys(example, 0)}
        self.assertEqual(used, documented("At the top"))

    def test_keys_in_a_job(self):
        used = set()
        for example in EXAMPLES:
            used.update(keys(section(example, "defaults"), 2))
            for job in jobs(example).values():
                used.update(keys(job, 4))
        self.assertEqual(used, documented("In a job"))

    def test_events(self):
        used = set()
        for example in EXAMPLES:
            when = re.search(r"^when:(.*?)(?=^\w|\Z)", example, re.S | re.M)
            if when:
                used.update(re.findall(r"\b(change|push|tag|schedule)\b", re.sub("#.*", "", when[1])))
        self.assertEqual(used, documented("What starts a run"))

    def test_needs_name_a_job_of_the_same_manifest(self):
        for example in EXAMPLES:
            for name, job in jobs(example).items():
                for needed in re.findall(r"^    needs: \[(.*)\]", job, re.M):
                    for one in needed.split(", "):
                        self.assertIn(one, jobs(example), name)

    def test_every_job_has_steps_and_no_expression(self):
        for example in EXAMPLES:
            self.assertNotIn("${{", example)
            for name, job in jobs(example).items():
                self.assertIn("steps", keys(job, 4), name)


if __name__ == "__main__":
    unittest.main()

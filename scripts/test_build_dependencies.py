"""Fail preflight if workflows reference actions by mutable tags."""
from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parents[1]


class BuildDependencyTests(unittest.TestCase):
    def test_external_workflow_actions_use_commit_ids(self):
        for path in (ROOT / ".github/workflows").glob("*.yml"):
            for action in re.findall(r"\buses:\s+([^\s#]+)", path.read_text(encoding="utf-8")):
                if action.startswith("./"):
                    continue
                self.assertRegex(action, r"^[\w./-]+@[0-9a-f]{40}$", str(path))


if __name__ == "__main__":
    unittest.main()

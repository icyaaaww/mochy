import os
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from scope import changes, defer, manual, scope


class ScopeTest(unittest.TestCase):
    def test_combinations(self):
        catalog = "internal/model/domain/preset/models.json"
        cases = [
            (["web/src/a.ts"], {"web", "live"}),
            ([".github/workflows/web.yml"], {"web", "live"}),
            ([".github/workflows/frontend.yml"], {"web", "live"}),
            (["go.mod"], {"backend", "live"}),
            (["internal/model/httpapi/testdata/web-provider.json"], {"backend", "web", "live"}),
            ([catalog], {"catalog"}),
            ([".github/workflows/model-catalog.yml"], {"catalog"}),
            ([catalog, "web/a"], {"web", "live", "catalog"}),
            ([catalog, "go.mod", "web/a"], {"backend", "web", "live", "catalog"}),
        ]
        for paths, expected in cases:
            with self.subTest(paths=paths):
                self.assertEqual({k for k, v in scope(paths).items() if v}, expected)

    def test_revert_still_supersedes_the_previous_image(self):
        with tempfile.TemporaryDirectory() as repo:
            def git(*args):
                subprocess.run(["git", *args], cwd=repo, check=True)

            git("init", "-q")
            file = Path(repo, "web", "index.html")
            file.parent.mkdir()
            for value in ("original", "changed", "original"):
                file.write_text(value)
                git("add", "web")
                git("-c", "user.name=CI", "-c", "user.email=ci@example.org", "commit", "-qm", value)
            with patch.dict(os.environ, GIT_DIR=str(Path(repo, ".git"))):
                self.assertEqual(changes("HEAD~2..HEAD"), set())
                self.assertEqual(changes("HEAD~2..HEAD", history=True), {"web/index.html"})

    def test_manual_release_checks_the_revision_and_requested_image(self):
        with patch("scope.changes", return_value={"web/a", "internal/model/domain/preset/models.json"}) as diff:
            self.assertEqual(manual("backend", False), dict(backend=True, web=False, live=False, catalog=False))
            diff.assert_not_called()
            self.assertEqual(manual("backend", True), dict(backend=True, web=True, live=True, catalog=True))
            diff.assert_called_once_with("HEAD^..HEAD")
            self.assertFalse(manual("web", True)["backend"])
        with patch("scope.changes", return_value={"go.mod"}):
            self.assertEqual(manual("web", True), dict(backend=True, web=True, live=True, catalog=False))

    def test_only_configured_same_repo_author_and_sender(self):
        user = {"type": "User", "id": 42}
        pr = {"head": {"repo": {"id": 7}}, "base": {"ref": "main"}, "user": user}
        event = {"action": "synchronize", "repository": {"id": 7}, "sender": user, "pull_request": pr}
        paths = {"go.mod"}
        self.assertTrue(defer(event, "42", paths))
        for protected in [".github/workflows/ci.yml", "scripts/ci/scope.py"]:
            self.assertFalse(defer(event, "42", paths | {protected}))
        for config in [None, "", "0042", "42.0", "43"]:
            self.assertFalse(defer(event, config, paths))
        other = {"type": "User", "id": 43}
        for change in [{"user": other}, {"user": None}, {"base": {"ref": "dev"}},
                       {"head": {"repo": {"id": 8}}}, {"head": {"repo": None}}]:
            self.assertFalse(defer(dict(event, pull_request={**pr, **change}), "42", paths))
        for sender in [None, other, {"type": "Bot", "id": 42}]:
            self.assertFalse(defer(dict(event, sender=sender), "42", paths))

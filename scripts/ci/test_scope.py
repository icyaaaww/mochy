import csv
import os
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from scope import automatic, changes, defer, manual, scope


class ScopeTest(unittest.TestCase):
    def test_combinations(self):
        catalog = "internal/model/domain/preset/models.json"
        cases = [
            (["web/src/a.ts"], {"web", "live"}),
            ([".github/workflows/web.yml"], {"web", "live"}),
            ([".github/workflows/frontend.yml"], {"web", "live"}),
            (["go.mod"], {"backend", "live"}),
            (["Dockerfile"], {"backend", "live"}),
            ([".dockerignore"], {"backend", "live"}),
            (["internal/model/httpapi/testdata/web-provider.json"], {"backend", "web", "live"}),
            ([catalog], {"catalog"}),
            ([".github/workflows/model-catalog.yml"], {"catalog"}),
            ([catalog, "web/a"], {"web", "live", "catalog"}),
            ([catalog, "go.mod", "web/a"], {"backend", "web", "live", "catalog"}),
        ]
        for paths, expected in cases:
            with self.subTest(paths=paths):
                self.assertEqual({k for k, v in scope(paths).items() if v}, expected)

    def test_prose_keeps_commit_checks_without_selecting_an_image(self):
        for path in ["README.md", "AGENTS.md", "CLAUDE.md", "CONTRIBUTING.md", "SECURITY.md",
                     "docs/quickstart.md", "docs/architecture/00-overview.md", "docs/knowledge/go-runtime.md"]:
            for deferred in (False, True):
                with self.subTest(path=path, deferred=deferred):
                    self.assertEqual(automatic({path}, deferred), dict(
                        backend=False, web=False, live=False, catalog=False,
                        defer=deferred, root_commits=True, web_commits=False))

    def test_mixed_changes_keep_the_affected_suites_and_check_commits_once(self):
        cases = [
            ("web/a", {"web", "live", "root_commits"}),
            ("web/docs/design-system.md", {"web", "live", "root_commits"}),
            ("internal/model/domain/preset/models.json", {"catalog", "root_commits"}),
            ("internal/resourceuri/testdata/cases.json", {"backend", "web", "live"}),
        ]
        for path in ["docs/verification.md", "docs/legacy-tests.tsv", "docs/compose.yaml",
                     "docs/architecture/plan.json", "docs/testdata/case.md", "internal/resourceuri/attachment.go",
                     "internal/run/domain/loop/compaction_prompt.md", "internal/agui/testdata/spec/UPSTREAM.md",
                     "scripts/guard/hygiene-allow.txt", "scripts/ci/scope.py", ".github/workflows/ci.yml"]:
            cases.append((path, {"backend", "live"}))
        for path, expected in cases:
            with self.subTest(path=path):
                result = automatic({"README.md", path})
                self.assertEqual({k for k, v in result.items() if v}, expected)
        for path in ["web/a", "go.mod", "internal/resourceuri/testdata/cases.json"]:
            result = automatic({"README.md", path}, deferred=True)
            self.assertTrue(result["root_commits"])
            self.assertEqual(result["web_commits"], result["web"])

    def test_legacy_decision_references_still_run_the_ledger_check(self):
        ledger = Path(__file__).resolve().parents[2] / "docs/legacy-tests.tsv"
        with ledger.open() as f:
            for row in csv.reader(f, delimiter="\t"):
                if row and not row[0].startswith("#") and row[2] == "-":
                    path = os.path.normpath(row[3].split("#")[0])
                    self.assertTrue(automatic({path})["backend"], path)

    def test_moving_code_to_docs_still_supersedes_the_image(self):
        with tempfile.TemporaryDirectory() as repo:
            def git(*args):
                subprocess.run(["git", "-c", "user.name=CI", "-c", "user.email=ci@example.org", *args],
                               cwd=repo, check=True)

            git("init", "-q")
            Path(repo, "main.go").write_text("package main")
            git("add", "main.go")
            git("commit", "-qm", "original")
            git("mv", "main.go", "README.md")
            git("commit", "-qm", "rename")
            git("rm", "-q", "README.md")
            git("commit", "-qm", "remove")
            with patch.dict(os.environ, GIT_DIR=str(Path(repo, ".git"))):
                self.assertTrue(automatic(changes("HEAD~2...HEAD^"))["backend"])
                self.assertTrue(automatic(changes("HEAD~2..HEAD", history=True))["backend"])
                deleted = automatic(changes("HEAD^..HEAD", history=True))
                self.assertFalse(deleted["live"])
                self.assertTrue(deleted["root_commits"])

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
        for protected in [".github/workflows/ci.yml", ".github/actions/setup-go-cache/action.yml",
                          "scripts/ci/scope.py", "scripts/ci/start-services.sh"]:
            with self.subTest(protected=protected):
                self.assertFalse(defer(event, "42", paths | {protected}))
        for config in [None, "", "0042", "42.0", "43"]:
            self.assertFalse(defer(event, config, paths))
        other = {"type": "User", "id": 43}
        for change in [{"user": other}, {"user": None}, {"base": {"ref": "dev"}},
                       {"head": {"repo": {"id": 8}}}, {"head": {"repo": None}}]:
            self.assertFalse(defer(dict(event, pull_request={**pr, **change}), "42", paths))
        for sender in [None, other, {"type": "Bot", "id": 42}]:
            self.assertFalse(defer(dict(event, sender=sender), "42", paths))

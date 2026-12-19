import os
import unittest
from unittest.mock import patch

import ci_scope as ci


class ScopeTests(unittest.TestCase):
    def test_ci_only_keeps_scope_check_and_skips_platform_jobs(self):
        paths = [".github/workflows/ci.yml", ".github/workflows/cleanup.yml",
                 ".github/workflows/dev-release.yml", "scripts/ci_scope.py",
                 "scripts/test_ci_scope.py", "docs/release.md"]
        self.assertEqual(ci.job_plan("pull_request", *ci.select(paths)), ([], []))
        for path in ["web/index.html", "iphone/CloudChat/Chat.swift", "internal/agent/run.go",
                     ".github/workflows/release.yml", "scripts/install.sh"]:
            with self.subTest(path=path):
                self.assertEqual(ci.select(paths + [path]), ci.select([path]))
                self.assertTrue(ci.select([path])[0])

    def test_client_only(self):
        for path, jobs, modes in [
            ("web/dist/index.html", ["go-test", "web"], ["web"]),
            ("desktop/macos/Native/ChatView.swift", ["go-test-macos"], []),
            ("iphone/CloudChat/Connection.swift", ["ios"], []),
            ("docs/release.md", [], []),
        ]:
            with self.subTest(path=path):
                self.assertEqual(ci.job_plan("pull_request", *ci.select([path])), (jobs, modes))

    def test_mixed_changes_and_full_fallback(self):
        changed = ["cmd/cloud-harness/update.go", "iphone/README.md"]
        self.assertEqual(ci.select(changed), (ci.ALL, ["cmd/cloud-harness"]))
        for path in ["internal/agent/run.go", "internal/storage/sqlite/db.go",
                     "internal/schedule/task.go", "go.mod", "other/new-file"]:
            with self.subTest(path=path):
                self.assertEqual(ci.select(changed + [path]), (ci.ALL, ["./..."]))
        self.assertEqual(ci.plan("schedule", "", ""), ({"go"}, ["./..."]))
        self.assertEqual(ci.job_plan("schedule", {"go"}, ["./..."]), (["go-test"], ["race"]))

    def test_reverse_dependencies_and_deleted_package(self):
        graph = "mod/a\nmod/b mod/a\nmod/c mod/b\nmod/d\n"
        with patch("subprocess.check_output", side_effect=["mod", graph, "mod", graph]):
            self.assertEqual(ci.affected_packages(["a"]), ["mod/a", "mod/b", "mod/c"])
            self.assertEqual(ci.affected_packages(["deleted"]), ["./..."])

    @patch.dict(os.environ, GITHUB_REPOSITORY="owner/repo")
    @patch.object(ci, "merged_head", return_value="head")
    def test_reuse_requires_success_for_same_head_base_and_tree(self, _head):
        run = {"id": 1, "head_repository": {"full_name": "owner/repo"}, "head_sha": "head",
               "conclusion": "success", "html_url": "example"}
        job = {"name": "verified / base / tree", "conclusion": "success"}

        def reusable():
            with patch.object(ci, "api", side_effect=[{"workflow_runs": [run]}, {"jobs": [job]}]):
                return ci.verified_pr("base", "tree")

        self.assertTrue(reusable())
        for obj, field, value in [
            (job, "name", "verified / base / stale"), (job, "name", "verified / stale / tree"),
            (job, "conclusion", "skipped"), (run, "conclusion", "failure"),
            (run, "head_sha", "old"), (run["head_repository"], "full_name", "fork/repo"),
        ]:
            with self.subTest(field=field, value=value), patch.dict(obj, {field: value}):
                self.assertFalse(reusable())


if __name__ == "__main__":
    unittest.main()

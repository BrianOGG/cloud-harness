import os
import unittest
from unittest.mock import patch

import ci_scope as ci


class ScopeTests(unittest.TestCase):
    def test_ci_only_keeps_scope_check_and_skips_platform_jobs(self):
        paths = [".github/workflows/ci.yml", ".github/workflows/cleanup.yml",
                 ".github/workflows/dev-release.yml", "scripts/ci_scope.py",
                 "scripts/test_ci_scope.py", "docs/release.md", "apps.json"]
        self.assertEqual(ci.job_plan(*ci.select(paths)), ([], []))
        for path in ["web/index.html", "iphone/CloudChat/Chat.swift", "internal/agent/run.go",
                     ".github/workflows/release.yml", "scripts/install.sh"]:
            with self.subTest(path=path):
                self.assertEqual(ci.select(paths + [path]), ci.select([path]))
                self.assertTrue(ci.select([path])[0])

    @patch.object(ci, "git", return_value="v1.0.43 CloudChat iOS v1.0.43\nv0.0.23 Cloud Harness v0.0.23\nv0.0.1")
    def test_ios_tags_do_not_advance_the_product_release(self, _git):
        self.assertEqual(list(ci.harness_tags()), ["v0.0.23", "v0.0.1"])

    def test_client_only(self):
        for path, jobs, modes in [
            ("web/dist/index.html", ["go-test", "web"], ["web"]),
            ("desktop/macos/Native/ChatView.swift", ["go-test-macos"], []),
            ("iphone/CloudChat/Connection.swift", ["ios"], []),
            (".github/workflows/build-ios-ipa.yml", ["ios"], []),
            ("docs/release.md", [], []),
        ]:
            with self.subTest(path=path):
                self.assertEqual(ci.job_plan(*ci.select([path])), (jobs, modes))

    def test_mixed_changes_and_full_fallback(self):
        changed = ["cmd/cloud-harness/update.go", "iphone/README.md"]
        self.assertEqual(ci.select(changed), (ci.ALL, ["cmd/cloud-harness"]))
        for path in ["internal/agent/run.go", "internal/storage/sqlite/db.go",
                     "internal/schedule/task.go", "go.mod", "other/new-file"]:
            with self.subTest(path=path):
                self.assertEqual(ci.select(changed + [path]), (ci.ALL, ["./..."]))

    def test_reverse_dependencies_and_deleted_package(self):
        graph = "mod/a\nmod/b mod/a\nmod/c mod/b\nmod/d\n"
        with patch("subprocess.check_output", side_effect=["mod", graph, "mod", graph]):
            self.assertEqual(ci.affected_packages(["a"]), ["mod/a", "mod/b", "mod/c"])
            self.assertEqual(ci.affected_packages(["deleted"]), ["./..."])

    def test_manual_and_initial_runs_check_everything(self):
        self.assertEqual(ci.plan("workflow_dispatch", ""), (ci.ALL, ["./..."]))
        self.assertEqual(ci.plan("push", "0" * 40), (ci.ALL, ["./..."]))

    @patch.dict(os.environ, GITHUB_SHA="tip")
    @patch.object(ci, "git", side_effect=["v1.0.0", "base"])
    def test_direct_push_checks_the_whole_batch(self, _git):
        with patch.object(ci, "changed_paths", return_value=["web/index.html", "iphone/app.swift"]) as diff:
            self.assertEqual(ci.plan("push", "base"), ({"web", "ios"}, []))
        diff.assert_called_once_with("base", "HEAD")

    @patch.dict(os.environ, GITHUB_SHA="tip")
    @patch.object(ci, "git", side_effect=["v1.0.0", "released"])
    def test_unreleased_code_is_checked_before_publishing(self, _git):
        changes = [["internal/agent/run.go"], ["internal/agent/run.go", "docs/info.md"]]
        with patch.object(ci, "changed_paths", side_effect=changes) as diff:
            self.assertEqual(ci.plan("push", "base"), (ci.ALL, ["./..."]))
        diff.assert_called_with("released", "HEAD")


if __name__ == "__main__":
    unittest.main()

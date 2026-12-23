"""Offline regression tests for installer validation and paired eval isolation."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPTS = Path(__file__).resolve().parent


class ReleaseHelpersTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.tools = self.root / "tools"
        self.tools.mkdir()
        self.env = {
            **os.environ,
            "PATH": str(self.tools) + os.pathsep + os.environ["PATH"],
            "HOME": str(self.root),
            "CALL_LOG": str(self.root / "calls"),
        }

    def helper(self, name, script):
        path = self.tools / name
        path.write_text("#!/bin/sh\nset -eu\n" + script, encoding="utf-8")
        path.chmod(0o755)
        return path

    def run_script(self, name, *args, **extra_env):
        return subprocess.run([str(SCRIPTS / name), *args],
                              cwd=self.root, env={**self.env, **extra_env},
                              capture_output=True, text=True, timeout=5)

    def test_invalid_app_options_never_download_or_change_existing_cli(self):
        installed = self.root / "installed"
        installed.mkdir()
        cli = installed / "cloud-harness"
        cli.write_text("existing CLI\n", encoding="utf-8")
        self.helper("uname", '''case "$1" in
  -s) echo Linux ;;
  -m) echo x86_64 ;;
esac
''')
        self.helper("curl", 'touch "$CALL_LOG"\nexit 9\n')
        for options, expected in [
            (["--app"], 1), (["--app-only"], 1),
            (["--app-only", "--cli"], 2), (["--cli", "--app"], 2),
        ]:
            with self.subTest(options=options):
                run = self.run_script("install.sh", "--dir", str(installed), *options)
                self.assertEqual(run.returncode, expected, run.stderr)
                self.assertEqual(list(installed.iterdir()), [cli])
                self.assertEqual(cli.read_text(encoding="utf-8"), "existing CLI\n")
                self.assertFalse(Path(self.env["CALL_LOG"]).exists())

    def setup_eval(self):
        output = self.root / "eval parent"
        output.mkdir()
        bin = self.helper("eval-cli", '''[ "$1" = eval ]
shift
case "$1" in
compare)
  printf "compare\\n" >> "$CALL_LOG"
  shift
  [ -s "$1" ] && [ -s "$2" ]
  printf '{"comparable":true}\\n'
  exit "${COMPARE_STATUS:-0}"
  ;;
suite)
  shift
  while [ "$#" -gt 0 ]; do
    if [ "$1" = --out ]; then
      shift
      if [ "${WRITE_REPORTS:-yes}" = yes ]; then
        printf '{"fresh":true}\\n' > "$1"
      fi
    fi
    shift
  done
  exit "${PASS_STATUS:-0}"
  ;;
esac
''')
        return output, bin

    def test_missing_fresh_reports_never_compare_an_earlier_run(self):
        output, bin = self.setup_eval()
        first = self.run_script("run-live-eval-pair.sh", str(output),
                                CLOUD_HARNESS_BIN=str(bin))
        self.assertEqual(first.returncode, 0, first.stderr)
        old_dir, = output.iterdir()
        original = (old_dir / "comparison.json").read_bytes()
        run = self.run_script("run-live-eval-pair.sh", str(output),
                              CLOUD_HARNESS_BIN=str(bin), WRITE_REPORTS="no", PASS_STATUS="5")
        self.assertEqual(run.returncode, 5, run.stderr)
        new_dir, = set(output.iterdir()) - {old_dir}
        self.assertFalse((new_dir / "comparison.json").exists())
        self.assertEqual((old_dir / "comparison.json").read_bytes(), original)
        self.assertEqual(Path(self.env["CALL_LOG"]).read_text(encoding="utf-8"), "compare\n")

    def test_failed_tasks_and_regressions_keep_current_comparison(self):
        output, bin = self.setup_eval()
        for pass_status, compare_status, expected in [("4", "0", 4), ("0", "1", 1)]:
            before = set(output.iterdir())
            run = self.run_script("run-live-eval-pair.sh", str(output),
                                  CLOUD_HARNESS_BIN=str(bin), PASS_STATUS=pass_status,
                                  COMPARE_STATUS=compare_status)
            self.assertEqual(run.returncode, expected, run.stderr)
            new_dir, = set(output.iterdir()) - before
            for relative in ["a/report.json", "b/report.json", "comparison.json", "provenance.txt"]:
                self.assertTrue((new_dir / relative).is_file())
            self.assertIn("binary_source=override", (new_dir / "provenance.txt").read_text(encoding="utf-8"))

    def test_cli_cannot_override_isolation_flags(self):
        output, bin = self.setup_eval()
        run = self.run_script("run-live-eval-pair.sh", str(output), "--", "--db=old.db",
                              CLOUD_HARNESS_BIN=str(bin))
        self.assertEqual(run.returncode, 2, run.stderr)
        self.assertEqual(list(output.iterdir()), [])


if __name__ == "__main__":
    unittest.main()

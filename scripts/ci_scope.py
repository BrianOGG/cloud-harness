"""Select CI checks from the actual merge tree, including both sides of renames."""

import json
import os
from pathlib import PurePosixPath
import re
import subprocess
import sys

ALL = {"go", "web", "macos", "ios"}
# The scope job already tests these rules. Packaging workflows and build
# scripts can change release artifacts and still need platform checks.
CI_ONLY = {
    ".github/workflows/ci.yml", ".github/workflows/cleanup.yml",
    ".github/workflows/dev-release.yml", "scripts/ci_scope.py", "scripts/test_ci_scope.py",
}
SHARED = (
    "internal/agent/", "internal/agents/", "internal/runtime/", "internal/schedule/",
    "internal/storage/", "internal/domain/", "internal/config/", "internal/security/",
    "internal/childproc/", "internal/pathutil/", "internal/workspaceroot/",
    "internal/testenv/", "internal/testutil/", "migrations/",
)


def select(paths):
    checks = set()
    packages = set()
    for path in paths:
        if path in CI_ONLY:
            continue
        if path.startswith(SHARED):
            return ALL, ["./..."]
        if path.endswith(".go") or path.startswith(("cmd/", "internal/", "tests/")):
            checks.update(ALL)
            packages.add(str(PurePosixPath(path).parent))
        elif path.startswith("web/"):
            checks.add("web")
        elif path.startswith(("iphone/", "ios/")) or path == "scripts/test-ios.sh":
            checks.add("ios")
        elif path.startswith("desktop/macos/") or path in (
            "scripts/build-macos.sh", "scripts/test-macos-browser.py"
        ):
            checks.add("macos")
        elif path.startswith("docs/") or path in ("README.md", "LICENSE", "CHANGELOG.md", "NOTICE"):
            continue
        elif path.startswith(".github/workflows/") or path == "scripts/install.sh":
            checks.update(ALL)
        else:
            # Includes dependency files, build settings and new top-level directories.
            return ALL, ["./..."]
    return checks, sorted(packages)


def affected_packages(changed):
    """Resolve importers on the race runner, under the same build constraints as go test."""
    if changed == ["./..."]:
        return changed
    module = subprocess.check_output(["go", "list", "-m"], text=True).strip()
    template = '{{.ImportPath}} {{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}'
    lines = subprocess.check_output(["go", "list", "-race", "-f", template, "./..."], text=True)
    imports = {}
    for line in lines.splitlines():
        package, *deps = line.split()
        imports[package] = set(deps)
    affected = {f"{module}/{directory}" for directory in changed}
    if not affected or not affected.issubset(imports):
        # A deleted package or a non-package directory cannot be resolved reliably.
        return ["./..."]
    while True:
        callers = {pkg for pkg, deps in imports.items() if deps & affected}
        if callers <= affected:
            return sorted(affected)
        affected.update(callers)


def git(*args):
    return subprocess.check_output(["git", *args], text=True).strip()


def api(path):
    data = subprocess.check_output(
        ["gh", "api", f"repos/{os.environ['GITHUB_REPOSITORY']}/{path}"], timeout=15
    )
    return json.loads(data)


def merged_head(base):
    # Normal GitHub merge commits record the exact PR head as the second parent.
    parents = git("show", "-s", "--format=%P", "HEAD").split()
    if len(parents) == 2 and parents[0] == base:
        return parents[1]
    # Squash and rebase merges require looking up the associated PR instead.
    sha = os.environ["GITHUB_SHA"]
    for pr in api(f"commits/{sha}/pulls"):
        if (pr["merge_commit_sha"] == sha and pr["merged_at"] and pr["base"]["ref"] == "dev"
                and pr["head"]["repo"]["full_name"] == os.environ["GITHUB_REPOSITORY"]):
            return pr["head"]["sha"]
    return None


def verified_pr(base, tree):
    """Only reuse successful CI for the same repository, PR head, base and tested tree."""
    try:
        head = merged_head(base)
        if not head:
            return False
        runs = api(f"actions/workflows/ci.yml/runs?event=pull_request&status=success&head_sha={head}")
        for run in runs["workflow_runs"][:3]:
            if (run["head_repository"]["full_name"] != os.environ["GITHUB_REPOSITORY"]
                    or run["head_sha"] != head or run["conclusion"] != "success"):
                continue
            jobs = api(f"actions/runs/{run['id']}/jobs")["jobs"]
            marker = f"verified / {base} / {tree}"
            if any(j["name"] == marker and j["conclusion"] == "success" for j in jobs):
                print(f"Reusing successful PR checks from {run['html_url']}")
                return True
    except (OSError, subprocess.SubprocessError, KeyError, TypeError, ValueError) as error:
        print(f"Could not confirm PR checks, rerunning selected jobs: {error}")
    return False


def changed_paths(base, revision):
    diff = subprocess.check_output(["git", "diff", "--name-only", "--no-renames", "-z", base, revision])
    return [os.fsdecode(path) for path in diff.split(b"\0") if path]


def plan(event, base, tree):
    if event == "schedule":
        return {"go"}, ["./..."]
    if event == "pull_request":
        if not base or git("rev-parse", "HEAD^1") != base:
            raise ValueError("PR checkout does not match its base commit")
    elif event == "push" and os.environ["GITHUB_REF"] == "refs/heads/dev":
        # A previous push may have failed or been superseded before it was released.
        tags = git("tag", "--merged", "HEAD", "--sort=-v:refname").splitlines()
        latest = next((tag for tag in tags if re.fullmatch(r"v\d+\.\d+\.\d+", tag)), None)
        if not latest or not base or base == "0" * 40:
            return ALL, ["./..."]
        released = git("rev-list", "-1", latest)
        if released == os.environ["GITHUB_SHA"]:
            return ALL, ["./..."]
        if released != base:
            previous, _ = select(changed_paths(released, base))
            if previous - {"ios"}:
                return select(changed_paths(released, "HEAD"))
        if verified_pr(base, tree):
            return set(), []
    else:
        return ALL, ["./..."]

    return select(changed_paths(base, "HEAD"))


def job_plan(event, checks, packages):
    if event == "schedule":
        return ["go-test"], ["race"]
    jobs = []
    modes = []
    if "go" in checks:
        jobs.extend(["go-test", "go-lint", "go-cross-build"])
        modes.append("standard")
        if packages:
            modes.append("race")
    elif "web" in checks:
        jobs.append("go-test")
        modes.append("web")
    if "macos" in checks:
        jobs.append("go-test-macos")
    jobs.extend(sorted(checks & {"web", "ios"}))
    return jobs, modes


def main():
    if sys.argv[1:] == ["race"]:
        packages = affected_packages(json.loads(os.environ["RACE_DIRS"]))
        print("Race packages:", *packages, flush=True)
        os.execvp("go", ["go", "test", "-race", "-count=1", "-timeout", "20m", *packages])

    event = os.environ["GITHUB_EVENT_NAME"]
    base = os.environ.get("BASE_SHA", "")
    tree = git("rev-parse", "HEAD^{tree}")
    checks, packages = plan(event, base, tree)
    jobs, modes = job_plan(event, checks, packages)
    print(f"Jobs: {jobs}, Go modes: {modes}, race inputs: {packages}")
    with open(os.environ["GITHUB_OUTPUT"], "a") as output:
        print(f"jobs={json.dumps(jobs)}", file=output)
        print(f"revision={git('rev-parse', 'HEAD')}", file=output)
        print(f"tree={tree}", file=output)
        # A skipped job still needs a valid, nonempty matrix.
        print(f"modes={json.dumps(modes or ['standard'])}", file=output)
        print(f"packages={json.dumps(packages)}", file=output)


if __name__ == "__main__":
    main()

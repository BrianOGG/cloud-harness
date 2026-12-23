"""Select CI checks for a dev push, including both sides of renames."""

import json
import os
from pathlib import PurePosixPath
import re
import subprocess
import sys

ALL = {"go", "web", "macos", "ios"}
IOS_PUBLISH_PATHS = {"scripts/test-ios.sh", ".github/workflows/build-ios-ipa.yml"}
# The scope job already tests these rules. Packaging workflows and build
# scripts can change release artifacts and still need platform checks.
CI_ONLY = {
    "apps.json",
    ".github/workflows/ci.yml", ".github/workflows/cleanup.yml",
    ".github/workflows/dev-release.yml", "scripts/ci_scope.py", "scripts/test_ci_scope.py",
    "scripts/test_release_helpers.py",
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
        elif path.startswith(("iphone/", "ios/")) or path in IOS_PUBLISH_PATHS:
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


def changed_paths(base, revision):
    diff = subprocess.check_output(["git", "diff", "--name-only", "--no-renames", "-z", base, revision])
    return [os.fsdecode(path) for path in diff.split(b"\0") if path]


def harness_tags(*filters):
    """List product releases newest first, excluding annotated CloudChat builds."""
    tags = git("tag", "-l", "--sort=-v:refname", "--format=%(refname:strip=2) %(subject)", *filters)
    for line in tags.splitlines():
        tag, _, subject = line.partition(" ")
        if re.fullmatch(r"v\d+\.\d+\.\d+", tag) and subject != f"CloudChat iOS {tag}":
            yield tag


def published_ios_revision():
    """Use the source feed, not a tag that might exist before upload succeeds."""
    try:
        source = json.loads(git("show", "HEAD:apps.json"))
        for app in source["apps"]:
            if app.get("bundleIdentifier") != "com.brianogg.cloudharness.chat":
                continue
            version = app["versions"][0]["version"]
            if not re.fullmatch(r"1\.0\.\d+", version):
                return None
            tag = f"v{version}"
            subject = git("tag", "-l", "--merged", "HEAD", "--format=%(subject)", tag)
            if subject == f"CloudChat iOS {tag}":
                return git("rev-list", "-1", tag)
    except (subprocess.CalledProcessError, KeyError, IndexError, AttributeError, TypeError, ValueError):
        # Missing, damaged or pre-release feed: require simulator validation
        # rather than using an unrelated desktop tag as a test exemption.
        pass
    return None


def ios_publish_needed(event, ref):
    if event != "push" or ref != "refs/heads/dev":
        return False
    published = published_ios_revision()
    if published is None:
        return True
    return any(path in IOS_PUBLISH_PATHS or path.startswith(("iphone/", "ios/"))
               for path in changed_paths(published, "HEAD"))


def plan(event, base):
    if event != "push" or not base or base == "0" * 40:
        return ALL, ["./..."]

    # Include earlier unreleased changes if another push failed or is still running.
    latest = next(harness_tags("--merged", "HEAD"), None)
    if not latest:
        return ALL, ["./..."]
    released = git("rev-list", "-1", latest)
    if released == os.environ["GITHUB_SHA"]:
        return ALL, ["./..."]
    if released != base:
        previous, _ = select(changed_paths(released, base))
        if previous - {"ios"}:
            base = released
    return select(changed_paths(base, "HEAD"))


def job_plan(checks, packages):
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
    if sys.argv[1:2] == ["tags"]:
        for tag in harness_tags(*sys.argv[2:]):
            print(tag)
        return

    if sys.argv[1:] == ["race"]:
        packages = affected_packages(json.loads(os.environ["RACE_DIRS"]))
        print("Race packages:", *packages, flush=True)
        os.execvp("go", ["go", "test", "-race", "-count=1", "-timeout", "20m", *packages])

    event = os.environ["GITHUB_EVENT_NAME"]
    base = os.environ.get("BASE_SHA", "")
    checks, packages = plan(event, base)
    publish_ios = ios_publish_needed(event, os.environ.get("GITHUB_REF", ""))
    if publish_ios:
        checks = checks | {"ios"}
    jobs, modes = job_plan(checks, packages)
    print(f"Jobs: {jobs}, Go modes: {modes}, race inputs: {packages}")
    with open(os.environ["GITHUB_OUTPUT"], "a") as output:
        print(f"jobs={json.dumps(jobs)}", file=output)
        # A skipped job still needs a valid, nonempty matrix.
        print(f"modes={json.dumps(modes or ['standard'])}", file=output)
        print(f"packages={json.dumps(packages)}", file=output)
        print(f"publish_ios={json.dumps(publish_ios)}", file=output)


if __name__ == "__main__":
    main()

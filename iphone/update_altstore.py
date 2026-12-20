"""Update the AltStore Classic source with a published CloudChat release."""

import json
import os
from pathlib import Path
import plistlib


def update(source, info, release):
    version = info["CFBundleShortVersionString"]
    if release["tag_name"] != f"v{version}" or not release["published_at"]:
        raise ValueError("Expected a published release matching the app version")
    asset = next(a for a in release["assets"] if a["name"] == "CloudChat.ipa")
    if asset["state"] != "uploaded" or asset["size"] <= 0:
        raise ValueError("CloudChat.ipa upload is incomplete")

    bundle = info["CFBundleIdentifier"]
    apps = source["apps"]
    app = next((a for a in apps if a["bundleIdentifier"] == bundle), None)
    if app is None:
        owner, repo = os.environ["GITHUB_REPOSITORY"].split("/")
        raw = f"https://raw.githubusercontent.com/{owner}/{repo}/dev"
        app = {
            "name": "CloudChat",
            "bundleIdentifier": bundle,
            "developerName": owner,
            "localizedDescription": "在 iPhone 和 iPad 上连接 Cloud Harness，查看云端任务、处理审批和管理工作区。",
            "iconURL": f"{raw}/iphone/CloudChat/Assets.xcassets/AppIcon.appiconset/AppIcon.png",
            "versions": [],
        }
        apps.append(app)

    # Replays replace the same version. A slow build must not roll back the feed.
    versions = {entry["version"]: entry for entry in app["versions"]}
    versions[version] = {
        "version": version,
        "buildVersion": info["CFBundleVersion"],
        "date": release["published_at"],
        "size": asset["size"],
        "downloadURL": asset["browser_download_url"],
        "minOSVersion": info["MinimumOSVersion"],
    }
    app["versions"] = sorted(versions.values(), key=lambda v: int(v["buildVersion"]), reverse=True)
    latest = app["versions"][0]
    # Older AltSource clients read the newest version from the app itself.
    app.update(version=latest["version"], versionDate=latest["date"],
               size=latest["size"], downloadURL=latest["downloadURL"])
    if latest["version"] == version:
        app["appPermissions"] = {
            "entitlements": [],
            "privacy": {k: v for k, v in info.items() if k.endswith("UsageDescription")},
        }


if __name__ == "__main__":
    temp = Path(os.environ["RUNNER_TEMP"])
    release = json.loads((temp / "release.json").read_text())
    info = plistlib.loads((temp / "Payload/CloudChat.app/Info.plist").read_bytes())
    path = Path("apps.json")
    source = json.loads(path.read_text()) if path.exists() else {
        "name": "Cloud Harness",
        "identifier": "com.brianogg.cloudharness.source",
        "sourceURL": f"https://raw.githubusercontent.com/{os.environ['GITHUB_REPOSITORY']}/dev/apps.json",
        "apps": [],
        "news": [],
    }
    update(source, info, release)
    path.write_text(json.dumps(source, ensure_ascii=False, indent=2) + "\n")

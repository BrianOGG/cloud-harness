#!/usr/bin/env python3
"""Build the native browser smoke and run it against a loopback-only fixture."""
import json
import os
import platform
import shutil
import subprocess
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path


class Fixture(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path == "/redirect":
            self.send_response(302)
            self.send_header("Location", self.server.second_origin + "/second")
            self.end_headers()
            return
        if self.path == "/second":
            script = """
                const n = Number(sessionStorage.visit || 0) + 1;
                sessionStorage.visit = n;
                document.title = 'Second page ' + n;
            """
        elif self.path == "/ui/":
            # Only booleans are reflected. No cookie or header value is logged.
            has_credentials = bool(self.headers.get("Authorization") or self.headers.get("Cookie"))
            script = "const receivedCredentials = " + json.dumps(has_credentials) + ";" + """
                if (window.__cloudHarnessDesktopToken === 'fixture') {
                    window.__cloudHarnessSmokeStep = () => 'done';
                    localStorage.setItem('workspace-marker', 'present');
                    document.cookie = 'workspaceMarker=present; Path=/';
                    if (document.cookie.includes('workspaceMarker=present') &&
                        localStorage.getItem('workspace-marker') && window.__cloudHarnessTheme === 'dark') {
                        window.webkit.messageHandlers.workspaceBrowser.postMessage('open');
                    }
                } else {
                    const handlers = window.webkit?.messageHandlers;
                    const isolated = !receivedCredentials && !document.cookie &&
                        !localStorage.getItem('workspace-marker') && !('__cloudHarnessDesktopToken' in window) &&
                        !('__cloudHarnessTheme' in window) && !('__cloudHarnessSmokeStep' in window) &&
                        !handlers?.workspaceTheme && !handlers?.workspaceBrowser;
                    document.title = isolated ? 'Isolated preview' : 'Shared workspace state';
                }
            """
        else:
            self.send_error(404)
            return
        page = ("""<!doctype html><meta charset=utf-8><meta name=color-scheme content="light dark">
            <style>body{font:16px system-ui;margin:3rem auto;padding:1rem;max-width:40rem}
            p{line-height:1.6}code{font:14px monospace}</style>"""
                + "<script>" + script + "</script><main><h1>本地项目预览</h1>"
                + "<p>此示例页面由当前 Mac 上的 HTTP 服务提供。</p>"
                + "<code>" + self.path + "</code></main>").encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        self.send_header("Content-Length", str(len(page)))
        self.end_headers()
        self.wfile.write(page)

    def log_message(self, *_):
        pass


def main():
    if platform.system() != "Darwin":
        raise SystemExit("Run on macOS with Xcode command line tools and a GUI login.")
    root = Path(__file__).resolve().parents[1]
    native = root / "desktop" / "macos"
    address = ("127.0.0.1", 0)
    with tempfile.TemporaryDirectory() as tmp, ThreadingHTTPServer(address, Fixture) as server, ThreadingHTTPServer(address, Fixture) as second:
        contents = Path(tmp) / "BrowserSmoke.app" / "Contents"
        binary = contents / "MacOS" / "CloudHarness"
        binary.parent.mkdir(parents=True)
        shutil.copy(native / "Info.plist", contents)
        sources = sorted(source for source in native.glob("**/*.swift") if source.name != "main.swift")
        subprocess.run(["xcrun", "swiftc", "-target", "arm64-apple-macosx14.0",
                        *sources, root / "tests/macos-browser/main.swift", "-framework", "AppKit",
                        "-framework", "WebKit", "-framework", "Security", "-framework", "SwiftUI", "-o", binary], check=True)
        subprocess.run(["codesign", "--force", "--sign", "-", contents.parent], check=True)
        second_origin = "http://127.0.0.1:" + str(second.server_port)
        for fixture in (server, second):
            fixture.second_origin = second_origin
            threading.Thread(target=fixture.serve_forever, daemon=True).start()
        try:
            for theme in ("light", "dark"):
                env = dict(os.environ, CLOUD_HARNESS_SMOKE_THEME=theme)
                if env.get("CLOUD_HARNESS_SMOKE_EVIDENCE"):
                    env["CLOUD_HARNESS_SMOKE_EVIDENCE"] = str(Path(env["CLOUD_HARNESS_SMOKE_EVIDENCE"]) / theme)
                subprocess.run([binary, "http://127.0.0.1:" + str(server.server_port), second_origin],
                               check=True, timeout=90, env=env)
        finally:
            server.shutdown()
            second.shutdown()


if __name__ == "__main__":
    main()

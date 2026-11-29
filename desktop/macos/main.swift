import AppKit
import Darwin

// A write to a helper that exited before reading its private pipe must take
// the normal startup-error path, rather than terminate the desktop app.
signal(SIGPIPE, SIG_IGN)
let args = CommandLine.arguments
var smokeWorkspace: URL?
if let smoke = args.firstIndex(of: "--smoke-test") {
    guard smoke + 2 == args.count else {
        FileHandle.standardError.write(Data("Usage: CloudHarness --smoke-test <workspace>\n".utf8))
        exit(2)
    }
    smokeWorkspace = URL(fileURLWithPath: args[smoke + 1], isDirectory: true)
}
MainActor.assumeIsolated {
    let application = NSApplication.shared
    application.setActivationPolicy(.regular)
    let desktop = DesktopApp(smokeWorkspace: smokeWorkspace)
    application.delegate = desktop
    withExtendedLifetime(desktop) { application.run() }
}

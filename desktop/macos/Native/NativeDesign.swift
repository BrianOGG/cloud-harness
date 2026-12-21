import AppKit
import SwiftUI

/// Shared macOS shell tokens. They intentionally stay close to the platform:
/// system materials and dynamic grays carry the theme, while a small set of
/// radii, widths and type sizes keeps the app consistent.
enum NativeDesign {
    static let contentWidth: CGFloat = 760
    static let composerWidth: CGFloat = 736
    static let emptyComposerWidth: CGFloat = 620

    static let radiusSmall: CGFloat = 8
    static let radiusMedium: CGFloat = 12
    static let radiusLarge: CGFloat = 18
    static let radiusComposer: CGFloat = 22

    static let space1: CGFloat = 4
    static let space2: CGFloat = 8
    static let space3: CGFloat = 12
    static let space4: CGFloat = 16
    static let space5: CGFloat = 20
    static let space6: CGFloat = 24

    static let pendingLabel = Color(nsColor: NSColor(name: nil) { appearance in
        if appearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua { return .systemOrange }
        return NSColor(srgbRed: 0.58, green: 0.25, blue: 0, alpha: 1)
    })

    static var canvas: Color { Color(nsColor: .textBackgroundColor) }
    static let sidebarColor = NSColor(name: nil) { appearance in
        let dark = appearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua
        return NSColor(srgbRed: dark ? 0.15 : 0.96, green: dark ? 0.15 : 0.96, blue: dark ? 0.16 : 0.97, alpha: 1)
    }
    static var sidebar: Color { Color(nsColor: sidebarColor) }
    static var elevated: Color { Color(nsColor: .controlBackgroundColor) }
    static var hairline: Color { Color(nsColor: .separatorColor) }
    static var tertiaryLabel: Color { Color(nsColor: .tertiaryLabelColor) }

    /// Preserve the size and release suffix across compact model displays.
    static func modelLabel(_ name: String) -> String {
        guard name.count > 22 else { return name }
        let separators = CharacterSet(charactersIn: "-_./ ")
        let prefix = String(name.prefix(6)).trimmingCharacters(in: separators)
        let suffix = String(name.suffix(15)).trimmingCharacters(in: separators)
        return prefix + "…" + suffix
    }

    static func subtleFill(colorScheme: ColorScheme) -> Color {
        colorScheme == .dark ? .white.opacity(0.07) : .black.opacity(0.045)
    }

    static func hoverFill(colorScheme: ColorScheme) -> Color {
        colorScheme == .dark ? .white.opacity(0.10) : .black.opacity(0.065)
    }
}

struct NativeFloatingCard: ViewModifier {
    var radius: CGFloat = NativeDesign.radiusLarge
    var shadow: Bool = true

    func body(content: Content) -> some View {
        content
            .background(NativeDesign.elevated, in: RoundedRectangle(cornerRadius: radius, style: .continuous))
            .overlay {
                RoundedRectangle(cornerRadius: radius, style: .continuous)
                    .strokeBorder(NativeDesign.hairline.opacity(0.65), lineWidth: 0.5)
            }
            .shadow(color: .black.opacity(shadow ? 0.06 : 0), radius: shadow ? 14 : 0, y: shadow ? 4 : 0)
    }
}

extension View {
    func nativeFloatingCard(radius: CGFloat = NativeDesign.radiusLarge, shadow: Bool = true) -> some View {
        modifier(NativeFloatingCard(radius: radius, shadow: shadow))
    }
}

/// Compact circular action used for send/stop in the composer.
struct ComposerRoundButton: View {
    let systemImage: String
    let help: String
    var enabled = true
    let action: () -> Void
    @State private var hovered = false

    var body: some View {
        Button(action: action) {
            Image(systemName: systemImage)
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(NativeDesign.canvas)
                .frame(width: 28, height: 28)
                .background(Color.primary.opacity(enabled ? 1 : 0.42), in: Circle())
                .opacity(hovered && enabled ? 0.82 : 1)
                .contentShape(Circle())
        }
        .buttonStyle(.plain)
        .disabled(!enabled)
        .onHover { hovered = $0 }
        .accessibilityLabel(help)
        .help(help)
    }
}

/// Keep hover state local to each control, even when a whole row shares the style.
struct NativeQuietButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.modifier(QuietButtonFeedback(pressed: configuration.isPressed))
    }
}

private struct QuietButtonFeedback: ViewModifier {
    let pressed: Bool
    @State private var hovered = false
    @Environment(\.isEnabled) private var enabled
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func body(content: Content) -> some View {
        let highlighted = enabled && (hovered || pressed)
        content
            .foregroundStyle(highlighted ? .primary : .secondary)
            .frame(minWidth: 24, minHeight: 24)
            .contentShape(Rectangle())
            .background {
                if highlighted {
                    RoundedRectangle(cornerRadius: NativeDesign.radiusSmall, style: .continuous)
                        .fill(Color.primary.opacity(pressed ? 0.14 : 0.07))
                }
            }
            .opacity(enabled ? 1 : 0.45)
            .scaleEffect(pressed && !reduceMotion ? 0.96 : 1)
            .animation(reduceMotion || pressed ? nil : .easeOut(duration: 0.12), value: pressed)
            .onHover { hovered = $0 }
    }
}

/// Transparent native drag surface placed behind the custom window chrome.
/// SwiftUI content otherwise covers the hidden titlebar, so empty chrome areas
/// must explicitly forward mouse drags to the window.
struct WindowDragRegion: NSViewRepresentable {
    func makeNSView(context: Context) -> WindowDragRegionNSView {
        WindowDragRegionNSView()
    }

    func updateNSView(_ view: WindowDragRegionNSView, context: Context) {}
}

final class WindowDragRegionNSView: NSButton {
    override var isOpaque: Bool { false }

    override init(frame frameRect: NSRect) {
        super.init(frame: frameRect)
        isBordered = false
        title = ""
        imagePosition = .noImage
        focusRingType = .none
        setButtonType(.momentaryChange)
        setAccessibilityElement(false)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override func mouseDown(with event: NSEvent) {
        guard let window else { return }
        if event.clickCount == 2 {
            window.zoom(nil)
        } else {
            window.performDrag(with: event)
        }
    }
}

extension EnvironmentValues {
    @Entry var workspaceWindowSize = CGSize(width: 1180, height: 780)
}

private struct WorkspaceSheetFrame: ViewModifier {
    @Environment(\.workspaceWindowSize) private var window
    let width: CGFloat
    let height: CGFloat

    func body(content: Content) -> some View {
        content.frame(width: min(width, max(1, window.width - 48)),
                      height: min(height, max(1, window.height - 64)))
    }
}

extension View {
    func workspaceSheet(width: CGFloat, height: CGFloat) -> some View {
        modifier(WorkspaceSheetFrame(width: width, height: height))
    }

    func formField(_ label: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(label).frame(width: 116, alignment: .leading)
            self.labelsHidden().multilineTextAlignment(.leading).textFieldStyle(.roundedBorder)
        }
    }
}

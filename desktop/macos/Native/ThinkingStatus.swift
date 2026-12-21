import SwiftUI

struct ThinkingStatus: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.scenePhase) private var scenePhase
    @State private var ready = false

    var body: some View {
        HStack(spacing: 8) {
            TimelineView(.animation(minimumInterval: 1.0 / 24, paused: !animating)) { timeline in
                let phase = animating ? timeline.date.timeIntervalSinceReferenceDate * .pi * 2 / 1.8 : 0
                ZStack {
                    ForEach(0..<10, id: \.self) { index in
                        let angle = Double(index) * .pi / 5
                        Circle()
                            .frame(width: 3, height: 3)
                            .opacity(0.65 + 0.35 * cos(angle - phase))
                            .offset(y: -7.5)
                            .rotationEffect(.radians(angle))
                    }
                }
                .scaleEffect(0.94 + 0.06 * cos(phase))
            }
            .frame(width: 20, height: 20)
            .accessibilityHidden(true)
            Text("正在思考…").font(.callout)
        }
        .foregroundStyle(.secondary)
        .task {
            do {
                try await Task.sleep(for: .seconds(2))
                ready = true
            } catch { return }
        }
    }

    private var animating: Bool { ready && !reduceMotion && scenePhase == .active }
}

import SwiftUI

/// Shared by every run on screen, so two runs never pick the same phrase back to back and a phrase
/// survives a run being recycled or a later run of the same turn taking over.
@MainActor
final class WorkPhraseStore {
    static let shared = WorkPhraseStore()
    private var last = -1
    var carried: [String: (text: String, at: Date)] = [:]

    func next() -> String {
        var n = Int.random(in: 0..<WorkPhraseList.all.count)
        if n == last { n = (n + 1) % WorkPhraseList.all.count }
        last = n
        return WorkPhraseList.all[n] + "…"
    }
}

/// The cheeky line under a working run: typed out, held 20 s, struck through, faded, replaced.
struct WorkPhrase: View {
    let live: Bool
    let turnId: String
    let turnRunning: Bool
    @State private var text = ""
    @State private var typing = false
    @State private var struck = false
    @State private var gone = false
    @Environment(\.op) private var c
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.scenePhase) private var scenePhase

    private static let hold: TimeInterval = 20

    var body: some View {
        // An empty view never starts its task, so a zero-height placeholder holds the line's place.
        ZStack(alignment: .leading) {
            Color.clear.frame(height: 0)
            if !text.isEmpty {
                HStack(alignment: .firstTextBaseline, spacing: 1) {
                    Text(text).lineLimit(1).truncationMode(.tail)
                        .overlay(alignment: .leading) {
                            Rectangle().fill(c.faintForeground).frame(height: 1)
                                .scaleEffect(x: struck ? 1 : 0, anchor: .leading)
                                .animation(reduceMotion ? nil : .timingCurve(0, 0, 0.2, 1, duration: 0.38), value: struck)
                        }
                    if typing { Caret(colour: c.faintForeground).offset(y: 1) }
                }
                .font(.custom(OPFont.Face.sans, size: 11, relativeTo: .caption2).italic())
                .foregroundStyle(c.faintForeground)
                .opacity(gone ? 0 : 1)
                .animation(reduceMotion ? nil : .timingCurve(0.4, 0, 0.2, 1, duration: 0.3), value: gone)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .accessibilityHidden(true)
        .task(id: "\(live)|\(turnId)|\(turnRunning)|\(scenePhase == .active)") { await run() }
    }

    private func run() async {
        let store = WorkPhraseStore.shared
        guard live else {
            typing = false
            if turnRunning {
                text = ""
            } else {
                store.carried[turnId] = nil
                if !text.isEmpty { await leave() }
                text = ""
            }
            return
        }
        guard scenePhase == .active else { return }
        if text.isEmpty, let carried = store.carried[turnId], Date().timeIntervalSince(carried.at) < Self.hold {
            show(carried.text)
            guard await wait(Self.hold - Date().timeIntervalSince(carried.at)) else { return }
        }
        while !Task.isCancelled {
            if !text.isEmpty { await leave() }
            guard await type(store.next()) else { return }
            guard await wait(Self.hold) else { return }
        }
    }

    private func show(_ phrase: String) {
        struck = false; gone = false; typing = false
        text = phrase
    }

    private func type(_ phrase: String) async -> Bool {
        struck = false; gone = false
        if reduceMotion {
            show(phrase)
        } else {
            typing = true
            text = ""
            for character in phrase {
                guard !Task.isCancelled else { typing = false; return false }
                text.append(character)
                guard await wait(.random(in: 0.03...0.075)) else { typing = false; return false }
            }
            typing = false
        }
        WorkPhraseStore.shared.carried[turnId] = (text, Date())
        return true
    }

    private func leave() async {
        struck = true
        _ = await wait(reduceMotion ? 0 : 0.7)
        gone = true
        _ = await wait(reduceMotion ? 0 : 0.32)
    }

    private func wait(_ seconds: TimeInterval) async -> Bool {
        (try? await Task.sleep(for: .seconds(max(0, seconds)))) != nil
    }
}

private struct Caret: View {
    let colour: Color
    @State private var dim = false

    var body: some View {
        Rectangle().fill(colour).frame(width: 1, height: 10)
            .opacity(dim ? 0.5 : 1)
            .onAppear { withAnimation(.easeInOut(duration: 1).repeatForever(autoreverses: true)) { dim = true } }
    }
}

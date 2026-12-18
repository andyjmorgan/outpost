import GameController
import SwiftUI

struct ShellKeys {
    var go: @MainActor (Destination) -> Void
    var newSession: (@MainActor () -> Void)?
    var back: (@MainActor () -> Void)?
    var forward: (@MainActor () -> Void)?
    var refresh: (@MainActor () -> Void)?
}

struct SessionKeys {
    var stop: (@MainActor () -> Void)?
    var focusComposer: (@MainActor () -> Void)?
    var scrollToTop: (@MainActor () -> Void)?
    var jumpToLatest: (@MainActor () -> Void)?
    var attachImage: (@MainActor () -> Void)?
    var settings: (@MainActor () -> Void)?
    var rename: (@MainActor () -> Void)?
    var archive: (@MainActor () -> Void)?
    var archived = false
    var delete: (@MainActor () -> Void)?
    var foldSteps: (@MainActor () -> Void)?
    var quiet = false
    var details: (@MainActor () -> Void)?
    var changes: (@MainActor () -> Void)?
    var files: (@MainActor () -> Void)?
    var agents: (@MainActor () -> Void)?
    var inspector: (@MainActor () -> Void)?
    var inspectorOpen = false
}

extension FocusedValues {
    @Entry var shellKeys: ShellKeys?
    @Entry var sessionKeys: SessionKeys?
}

struct OutpostCommands: Commands {
    @FocusedValue(\.shellKeys) private var shell
    @FocusedValue(\.sessionKeys) private var session

    var body: some Commands {
        CommandGroup(replacing: .appSettings) {
            Button("Preferences…") { shell?.go(.preferences) }
                .keyboardShortcut(",", modifiers: .command)
                .disabled(shell == nil)
        }
        CommandGroup(replacing: .newItem) {
            item("New Session", shell?.newSession).keyboardShortcut("n", modifiers: .command)
        }
        CommandGroup(after: .toolbar) {
            Section {
                ForEach([Destination.activity, .agents, .machines], id: \.self) { destination in
                    Button(destination.title) { shell?.go(destination) }
                        .keyboardShortcut(destination.key, modifiers: .command)
                        .disabled(shell == nil)
                }
            }
            Section {
                item("Details", session?.details).keyboardShortcut("1", modifiers: [.command, .option])
                item("Changes", session?.changes).keyboardShortcut("2", modifiers: [.command, .option])
                item("Files", session?.files).keyboardShortcut("3", modifiers: [.command, .option])
                item("Agents", session?.agents).keyboardShortcut("4", modifiers: [.command, .option])
                item(session?.inspectorOpen == true ? "Hide Inspector" : "Show Inspector", session?.inspector)
                    .keyboardShortcut("i", modifiers: [.command, .control])
            }
            Section {
                item("Back", shell?.back).keyboardShortcut("[", modifiers: .command)
                item("Forward", shell?.forward).keyboardShortcut("]", modifiers: .command)
                item("Refresh", shell?.refresh).keyboardShortcut("r", modifiers: .command)
            }
            Section {
                item("Scroll to Top", session?.scrollToTop).keyboardShortcut(.upArrow, modifiers: .command)
                item("Jump to Latest", session?.jumpToLatest).keyboardShortcut(.downArrow, modifiers: .command)
                item(session?.quiet == true ? "Show Every Step" : "Fold the Steps", session?.foldSteps)
                    .keyboardShortcut("t", modifiers: [.command, .option])
            }
        }
        CommandMenu("Session") {
            item("Stop", session?.stop).keyboardShortcut(".", modifiers: .command)
            item("Focus Message Field", session?.focusComposer).keyboardShortcut("l", modifiers: .command)
            Divider()
            item("Attach an Image…", session?.attachImage).keyboardShortcut("a", modifiers: [.command, .shift])
            item("Model, Reasoning and Permissions…", session?.settings).keyboardShortcut("m", modifiers: [.command, .shift])
            Divider()
            item("Rename…", session?.rename).keyboardShortcut("r", modifiers: [.command, .shift])
            item(session?.archived == true ? "Reopen" : "Mark Complete", session?.archive)
                .keyboardShortcut("e", modifiers: [.command, .shift])
            item("Delete…", session?.delete).keyboardShortcut(.delete, modifiers: .command)
        }
    }

    private func item(_ title: String, _ action: (@MainActor () -> Void)?) -> some View {
        Button(title) { action?() }.disabled(action == nil)
    }
}

private extension Destination {
    var key: KeyEquivalent {
        switch self {
        case .activity: "1"
        case .agents: "2"
        case .machines: "3"
        case .triggers: "4"
        case .preferences: ","
        case .inbox: "5"
        }
    }
}

/// Key hints follow an attached keyboard, not the pointer: an iPad with a keyboard and no trackpad still takes the keys.
@MainActor @Observable
final class HardwareKeyboard {
    static let shared = HardwareKeyboard()
    private(set) var connected = GCKeyboard.coalesced != nil

    private init() {
        let center = NotificationCenter.default
        center.addObserver(forName: .GCKeyboardDidConnect, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated { HardwareKeyboard.shared.connected = true }
        }
        center.addObserver(forName: .GCKeyboardDidDisconnect, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated { HardwareKeyboard.shared.connected = GCKeyboard.coalesced != nil }
        }
    }
}

struct KeyHint: View {
    let key: String

    var body: some View {
        Text(key)
            .font(.custom("IBMPlexMono-Medm", fixedSize: 10))
            .padding(.horizontal, 4)
            .frame(minWidth: 16, minHeight: 16)
            .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(.foreground.opacity(0.25), lineWidth: 1))
            .opacity(0.6)
            .accessibilityHidden(true)
    }
}

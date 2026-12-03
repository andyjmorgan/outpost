import OutpostModel
import SwiftUI

extension TerminalStore {
    /// A shell in a session's folder, owned by the session screen: it isn't listed with the machine's shells.
    func detached(hostId: String, cwd: String) -> TerminalSession {
        TerminalSession(client: TerminalClient(hostId: hostId, cwd: cwd, connect: connectLink))
    }
}

/// The session's shell full screen on a phone. Hiding it keeps the shell until the session is left.
struct SessionTerminalCover: View {
    let session: TerminalSession
    let title: String
    let again: () -> Void
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                Button { dismiss() } label: {
                    Image(systemName: "chevron.down").font(.system(size: 14, weight: .medium))
                        .foregroundStyle(TerminalPalette.chromeMuted)
                        .frame(width: 44, height: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Hide")
                OPIcon.squareTerminal.view(size: 14).foregroundStyle(OutpostColors.outpostDark.accent)
                Text(title).font(.custom("IBMPlexSans-SmBld", fixedSize: 13)).foregroundStyle(TerminalPalette.chromeText)
                    .lineLimit(1)
                Spacer(minLength: 0)
            }
            .padding(.trailing, 12)
            .frame(height: 44)
            .background(TerminalPalette.chrome)
            .overlay(alignment: .bottom) { Rectangle().fill(TerminalPalette.hairline).frame(height: 1) }
            TerminalPane(session: session, again: again)
        }
        .background(TerminalPalette.chrome.ignoresSafeArea())
    }
}

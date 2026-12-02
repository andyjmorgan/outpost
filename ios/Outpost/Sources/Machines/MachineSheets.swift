import OutpostModel
import SwiftUI

/// The install command to run on the other computer, to copy or send.
struct AddMachineSheet: View {
    let command: String
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c
    @State private var copied = false

    var body: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: 12) {
                Text("Run this on the computer you want to reach, then sign in at the link it shows.")
                    .opFont(.footnote).foregroundStyle(c.mutedForeground)
                    .fixedSize(horizontal: false, vertical: true)
                HStack(spacing: 4) {
                    ScrollView(.horizontal, showsIndicators: false) {
                        Text(command).opFont(.mono).foregroundStyle(c.codeForeground)
                            .textSelection(.enabled).fixedSize().padding(.vertical, 8)
                    }
                    .contextMenu {
                        Button("Copy") { copy() }
                        ShareLink("Share…", item: command, subject: Text("Add a machine to Outpost"))
                    }
                    .accessibilityLabel(command)
                    Button(action: copy) {
                        (copied ? OPIcon.check : OPIcon.copy).view(size: 14)
                            .foregroundStyle(copied ? c.success : c.mutedForeground)
                    }
                    .opStyle(.ghost, size: .iconSmall)
                    .accessibilityLabel(copied ? "Copied" : "Copy the command")
                    .keyboardShortcut("c", modifiers: .command)
                    ShareLink(item: command, subject: Text("Add a machine to Outpost")) {
                        OPIcon.symbol("square.and.arrow.up").view(size: 14).foregroundStyle(c.mutedForeground)
                    }
                    .buttonStyle(OPButtonStyle(variant: .ghost, size: .iconSmall))
                    .accessibilityLabel("Share the command")
                }
                .padding(.leading, 12).padding(.trailing, 4)
                .background(c.code, in: RoundedRectangle(cornerRadius: OPRadius.md))
                Text("macOS and Linux. Sessions stay encrypted end to end.")
                    .opFont(.footnote).foregroundStyle(c.faintForeground)
                Spacer(minLength: 0)
            }
            .padding(16)
            .background(c.background)
            .navigationTitle("Add a machine")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done") { dismiss() }.opStyle(.outline, size: .small).keyboardShortcut(.cancelAction)
                }
            }
            .toolbarBackground(c.background, for: .navigationBar)
        }
        .presentationDetents([.height(250), .large])
        .presentationDragIndicator(.visible)
    }

    private func copy() {
        UIPasteboard.general.string = command
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
        UIAccessibility.post(notification: .announcement, argument: "Copied")
        copied = true
        Task {
            try? await Task.sleep(for: .seconds(2))
            copied = false
        }
    }
}

/// A name for the machine on this device. Empty goes back to its hostname.
struct RenameMachineSheet: View {
    let current: String
    let hostname: String
    let save: (String) -> Void
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c
    @State private var name = ""
    @FocusState private var focused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Rename").opFont(.bodyStrong).foregroundStyle(c.foreground)
            TextField(hostname, text: $name)
                .opField()
                .focused($focused)
                .submitLabel(.done)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .onSubmit(commit)
                .accessibilityLabel("Machine name")
            Text("Only on this device.").opFont(.footnote).foregroundStyle(c.faintForeground)
            HStack(spacing: 8) {
                Spacer()
                Button("Cancel") { dismiss() }.opStyle(.outline, size: .small).keyboardShortcut(.cancelAction)
                Button("Save", action: commit).opStyle(.accentOutline, size: .small)
                    .disabled(name.trimmingCharacters(in: .whitespaces) == current)
            }
            Spacer(minLength: 0)
        }
        .padding(16)
        .background(c.background)
        .presentationDetents([.height(200)])
        .presentationDragIndicator(.visible)
        .onAppear {
            name = current == hostname ? "" : current
            focused = true
        }
    }

    private func commit() {
        save(name)
        dismiss()
    }
}

/// A one-line question with Cancel and one red action.
struct ConfirmSheet: View {
    let title: String
    let message: String
    let action: String
    let perform: () -> Void
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title).opFont(.bodyStrong).foregroundStyle(c.foreground).lineLimit(2)
            Text(message).opFont(.footnote).foregroundStyle(c.mutedForeground)
                .fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 8) {
                Spacer()
                Button("Cancel") { dismiss() }.opStyle(.outline, size: .small).keyboardShortcut(.cancelAction)
                Button(action) {
                    dismiss()
                    perform()
                }
                .opStyle(.dangerOutline, size: .small)
            }
            .padding(.top, 8)
            Spacer(minLength: 0)
        }
        .padding(16)
        .background(c.background)
        .presentationDetents([.height(160)])
        .presentationDragIndicator(.visible)
    }
}

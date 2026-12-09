import Observation
import OutpostTransport
import SwiftUI

/// The per-user feature switches the server offers this account: work in progress it can opt in to, or out of.
/// The choice is kept with the account, so it follows the person to the web and every other device.
@MainActor @Observable
final class LabsFeatures {
    private(set) var options: [FeatureOption] = []
    @ObservationIgnored private let relay: () -> RelayAPI
    @ObservationIgnored private let changed: () async -> Void

    init(relay: @escaping () -> RelayAPI, changed: @escaping () async -> Void = {}) {
        self.relay = relay
        self.changed = changed
    }

    func load() async {
        if let fresh = try? await relay().featureOptions() { options = fresh }
    }

    /// Opts in (true), out (false) or back to the default (nil). Shows the change at once and puts it back if the
    /// server refuses it.
    func set(_ name: String, on: Bool?) async throws {
        let before = options
        options = options.map { o in
            o.name == name ? FeatureOption(name: o.name, label: o.label, description: o.description, perUser: o.perUser,
                                           enabledByDefault: o.enabledByDefault, reload: o.reload,
                                           on: on ?? o.enabledByDefault, choice: on) : o
        }
        do {
            options = try await relay().setFeatureOption(name, on: on)
            await changed()
        } catch {
            options = before
            throw error
        }
    }
}

/// Preferences → Labs. Draws nothing while the server offers no per-user switches. A changed switch says what its
/// default is; a long press puts it back.
struct LabsSection: View {
    let labs: LabsFeatures
    let toasts: ToastCenter
    @Environment(\.op) private var c

    var body: some View {
        if !labs.options.isEmpty {
            OPFormSection(title: "Labs") {
                Text("Features still being built. They may change or go away. Your choices apply on every device.")
                    .opFont(.caption).foregroundStyle(c.faintForeground)
                OPSettingsCard {
                    ForEach(labs.options) { option in
                        SwitchRow(label: option.label.isEmpty ? option.name : option.label, hint: hint(option),
                                  isOn: Binding(get: { option.on }, set: { on in set(option, on) }))
                            .contextMenu {
                                if option.choice != nil {
                                    Button("Reset to default") { set(option, nil) }
                                }
                            }
                    }
                }
            }
        }
    }

    private func set(_ option: FeatureOption, _ on: Bool?) {
        Task {
            do { try await labs.set(option.name, on: on) } catch {
                toasts.show(OPToast(id: "labs", kind: .error, title: "That could not be saved"))
            }
        }
    }

    private func hint(_ option: FeatureOption) -> String? {
        let parts = [
            option.description,
            option.choice != nil ? (option.enabledByDefault ? "On by default." : "Off by default.") : nil,
            option.reload == true ? "Takes effect after a relaunch." : nil,
        ].compactMap { $0 }
        return parts.isEmpty ? nil : parts.joined(separator: " ")
    }
}

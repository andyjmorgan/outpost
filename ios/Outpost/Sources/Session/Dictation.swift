import AVFoundation
import Observation
import Speech
import SwiftUI

/// Speech to text into the composer. The keyboard's own dictation key can't be started from a button.
@MainActor @Observable
final class Dictation {
    private(set) var listening = false
    private(set) var refusal: String?
    private var engine: AVAudioEngine?
    private var request: SFSpeechAudioBufferRecognitionRequest?
    private var task: SFSpeechRecognitionTask?

    var available: Bool { SFSpeechRecognizer()?.isAvailable == true }

    func toggle(_ heard: @escaping @MainActor (String) -> Void) async {
        if listening { stop(); return }
        refusal = nil
        guard await Self.allowed() else {
            refusal = "Allow Microphone and Speech Recognition for Outpost in Settings to dictate."
            return
        }
        guard let recognizer = SFSpeechRecognizer(), recognizer.isAvailable else {
            refusal = "Dictation isn't available right now."
            return
        }
        do {
            try start(recognizer, heard)
        } catch {
            stop()
            refusal = "Dictation couldn't start."
        }
    }

    func dismissRefusal() { refusal = nil }

    func stop() {
        engine?.stop()
        engine?.inputNode.removeTap(onBus: 0)
        request?.endAudio()
        task?.finish()
        engine = nil
        request = nil
        task = nil
        listening = false
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
    }

    private func start(_ recognizer: SFSpeechRecognizer, _ heard: @escaping @MainActor (String) -> Void) throws {
        let session = AVAudioSession.sharedInstance()
        try session.setCategory(.record, mode: .measurement, options: .duckOthers)
        try session.setActive(true, options: .notifyOthersOnDeactivation)
        let request = SFSpeechAudioBufferRecognitionRequest()
        request.shouldReportPartialResults = true
        // On the phone where it can be, so the audio never leaves it.
        request.requiresOnDeviceRecognition = recognizer.supportsOnDeviceRecognition
        request.addsPunctuation = true
        let engine = AVAudioEngine()
        let input = engine.inputNode
        input.installTap(onBus: 0, bufferSize: 1024, format: input.outputFormat(forBus: 0), block: Self.feed(request))
        engine.prepare()
        try engine.start()
        self.engine = engine
        self.request = request
        listening = true
        task = recognizer.recognitionTask(with: request, resultHandler: Self.results { [weak self] text, done in
            guard let self, self.request === request else { return }
            if let text { heard(text) }
            if done { self.stop() }
        })
    }

    // These run on audio and speech threads, so they must not inherit the main actor.
    nonisolated private static func feed(_ request: SFSpeechAudioBufferRecognitionRequest) -> AVAudioNodeTapBlock {
        { buffer, _ in request.append(buffer) }
    }

    nonisolated private static func results(_ deliver: @escaping @MainActor (String?, Bool) -> Void)
        -> @Sendable (SFSpeechRecognitionResult?, Error?) -> Void {
        { result, error in
            let text = result?.bestTranscription.formattedString
            let done = error != nil || result?.isFinal == true
            Task { @MainActor in deliver(text, done) }
        }
    }

    nonisolated private static func allowed() async -> Bool {
        let speech = await withCheckedContinuation { done in
            SFSpeechRecognizer.requestAuthorization { done.resume(returning: $0 == .authorized) }
        }
        guard speech else { return false }
        return await AVAudioApplication.requestRecordPermission()
    }
}

/// Adds what is said after the text already there, and stops when the prompt is sent or the view goes.
struct DictationButton: View {
    @Binding var text: String
    let dictation: Dictation
    @State private var from = ""
    @Environment(\.op) private var c

    var body: some View {
        Button {
            if !dictation.listening {
                from = text.isEmpty || text.hasSuffix(" ") || text.hasSuffix("\n") ? text : text + " "
            }
            Task { await dictation.toggle { text = from + $0 } }
        } label: {
            Image(systemName: dictation.listening ? "mic.fill" : "mic")
                .font(.system(size: 14))
                .foregroundStyle(dictation.listening ? c.danger : c.mutedForeground)
                .symbolEffect(.pulse, isActive: dictation.listening)
                .frame(width: 28, height: 28)
                .contentShape(Rectangle().inset(by: -8))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(dictation.listening ? "Stop dictating" : "Dictate")
        .popover(isPresented: Binding(get: { dictation.refusal != nil }, set: { if !$0 { dictation.dismissRefusal() } })) {
            Text(dictation.refusal ?? "").opFont(.footnote).foregroundStyle(c.foreground)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: 260, alignment: .leading)
                .padding(.horizontal, 12).padding(.vertical, 8)
                .presentationCompactAdaptation(.popover)
                .presentationBackground(c.card)
        }
        .onDisappear { dictation.stop() }
    }
}

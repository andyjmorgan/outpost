import SwiftUI

/// Debug galleries: a case's caption, which also names it for the gallery's search.
struct GalleryLabel: View {
    let name: String
    @Environment(\.op) private var c

    init(_ name: String) { self.name = name }

    var body: some View {
        Text(name).opFont(.overline).foregroundStyle(c.faintForeground)
            .id(GalleryLabel.anchor(name))
            .preference(key: GalleryNames.self, value: [name])
    }

    static func anchor(_ name: String) -> String { "gallery:" + name }
}

struct GalleryNames: PreferenceKey {
    static let defaultValue: [String] = []
    static func reduce(value: inout [String], nextValue: () -> [String]) { value += nextValue() }
}

private struct GallerySearch: ViewModifier {
    @State private var query = ""
    @State private var names: [String] = []

    private var matches: [String] {
        let words = query.lowercased().split(whereSeparator: \.isWhitespace)
        guard !words.isEmpty else { return [] }
        return names.filter { name in words.allSatisfy { name.lowercased().contains($0) } }
    }

    func body(content: Content) -> some View {
        ScrollViewReader { proxy in
            content
                .onPreferenceChange(GalleryNames.self) { names = $0 }
                .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: "Find a control")
                .searchSuggestions {
                    ForEach(matches.prefix(30), id: \.self) { name in
                        Button(name) { jump(to: name, proxy) }
                    }
                }
                .onSubmit(of: .search) { if let first = matches.first { jump(to: first, proxy) } }
        }
    }

    private func jump(to name: String, _ proxy: ScrollViewProxy) {
        query = ""
        withAnimation(.easeInOut(duration: 0.25)) { proxy.scrollTo(GalleryLabel.anchor(name), anchor: .top) }
    }
}

extension View {
    /// Search the gallery's case names and jump to one. Put it on the view that holds the gallery's scroll view.
    func gallerySearch() -> some View { modifier(GallerySearch()) }
}

import Testing
@testable import OutpostModel

struct AgentMessageTests {
    @Test func callerWhoAskedForAReply() {
        let msg = AgentMessage.parse("""
        <agent-message from="DevOps" session="ses_0194a7c2e81b" machine="studio-mac" reply="yes">
        0.9.4 is green on attic.
        </agent-message>
        """)
        #expect(msg?.from == "DevOps")
        #expect(msg?.session == "ses_0194a7c2e81b")
        #expect(msg?.machine == "studio-mac")
        #expect(msg?.reply == true)
        #expect(msg?.body == "0.9.4 is green on attic.")
        #expect(msg?.title == "DevOps")
    }

    @Test func mcpWithAndWithoutAName() {
        let named = AgentMessage.parse("""
        <agent-message from="Claude" source="mcp">
        Hold the public site.
        </agent-message>
        """)
        #expect(named?.source == "mcp")
        #expect(named?.reply == false)
        #expect(named?.title == "Claude")
        let unnamed = AgentMessage.parse("<agent-message source=\"mcp\">\nCheck the host.\n</agent-message>")
        #expect(unnamed?.from == nil)
        #expect(unnamed?.title == "MCP")
        #expect(unnamed?.reply == false)
    }

    @Test func closerInsideTheTextAndAQuotedName() {
        let msg = AgentMessage.parse("""
        <agent-message from="Ann &quot;A&quot; &amp; Co" source="mcp">
        see \\</agent-message>
        then more
        </agent-message>
        """)
        #expect(msg?.from == "Ann \"A\" & Co")
        #expect(msg?.body == "see </agent-message>\nthen more")
    }

    @Test func ordinaryTextIsNotABlock() {
        #expect(AgentMessage.parse("When the deploy is green, write the notes.") == nil)
        #expect(AgentMessage.parse("<agent-message from=\"DevOps\">no newline</agent-message>") == nil)
    }
}

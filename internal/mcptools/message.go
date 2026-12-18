package mcptools

import (
	"strings"
	"unicode/utf8"
)

// agentMessage is the block a session_send delivers, so the recipient can tell another agent
// or an MCP client from the person. The host writes the tag. The text sits inside it.
type agentNote struct {
	From, Session, Machine, Source string
	Reply                          bool
	// Outcome is set on a session_start reply: done, failed or stalled.
	Outcome string
}

const (
	agentMessageOpen  = "<agent-message"
	agentMessageClose = "</agent-message>"
	// agentMessageMaxName is the longest caller name the block keeps.
	agentMessageMaxName = 80
)

// agentMessage wraps text. An empty attribute is left out. Reply is written only when asked.
func agentMessage(n agentNote, text string) string {
	var b strings.Builder
	b.WriteString(agentMessageOpen)
	writeAttr(&b, "from", cleanName(n.From))
	writeAttr(&b, "session", oneLine(n.Session))
	writeAttr(&b, "machine", oneLine(n.Machine))
	writeAttr(&b, "source", oneLine(n.Source))
	if n.Reply {
		writeAttr(&b, "reply", "yes")
	}
	writeAttr(&b, "outcome", oneLine(n.Outcome))
	b.WriteString(">\n")
	b.WriteString(strings.ReplaceAll(text, agentMessageClose, `<\/agent-message>`))
	b.WriteString("\n")
	b.WriteString(agentMessageClose)
	return b.String()
}

func writeAttr(b *strings.Builder, name, value string) {
	if value == "" {
		return
	}
	b.WriteByte(' ')
	b.WriteString(name)
	b.WriteString(`="`)
	b.WriteString(escapeAttr(value))
	b.WriteByte('"')
}

// cleanName is a caller name safe to put on the tag: one line, no controls, capped.
func cleanName(s string) string {
	s = strings.TrimSpace(oneLine(s))
	if s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) > agentMessageMaxName {
		s = string([]rune(s)[:agentMessageMaxName])
	}
	return s
}

func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func escapeAttr(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, `"`, "&quot;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	return s
}

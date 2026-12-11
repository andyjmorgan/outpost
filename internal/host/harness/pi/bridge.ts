// Outpost's bridge to Pi. It registers the MCP servers the host passes in OUTPOST_PI_MCP and
// asks the host about every tool call. It keeps no state and registers no commands: what may
// run is decided by the host, and anything but the host's allow blocks the call.
const PREFIX = "outpost.gate/1 ";

export default function (pi: any) {
	const servers = process.env.OUTPOST_PI_MCP;
	delete process.env.OUTPOST_PI_MCP;
	if (servers) {
		for (const [name, config] of Object.entries(JSON.parse(servers))) pi.registerMcpServer(name, config);
	}
	pi.on("tool_call", async (event: any, ctx: any) => {
		const refuse = (reason: string) => ({ block: true, reason });
		if (!ctx.hasUI) return refuse("Outpost could not ask about this tool call.");
		const tool = pi.getAllTools().find((t: any) => t.name === event.toolName);
		const request = {
			toolCallId: event.toolCallId,
			toolName: event.toolName,
			input: event.input,
			parentToolCallId: event.parentToolCallId,
			annotations: tool?.annotations,
			sourceInfo: tool?.sourceInfo,
			namespace: tool?.namespace?.name,
		};
		let answer: any;
		try {
			answer = JSON.parse((await ctx.ui.input(PREFIX + JSON.stringify(request), "", { signal: ctx.signal })) ?? "");
		} catch {
			answer = undefined;
		}
		if (answer?.decision === "allow") return undefined;
		const reason = typeof answer?.reason === "string" && answer.reason !== "" ? answer.reason : "Outpost did not allow this tool call.";
		return refuse(reason);
	});
}

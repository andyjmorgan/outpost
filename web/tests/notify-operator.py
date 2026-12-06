#!/usr/bin/env python3
"""Calls notify_operator the way a session's agent does, for the browser tests: over the
outpost-local server the machine gave the CLI (a stdio bridge to the host agent). Run it from a
session's own command, so the host agent knows which session is calling.

    notify-operator.py <the fake CLI's log> <steer|info> <message>
"""
import json
import subprocess
import sys

log, kind, message = sys.argv[1:4]
server = None
with open(log) as f:
    for line in f:
        argv = json.loads(line).get('argv', [])
        if '--mcp-config' in argv:
            found = json.loads(argv[argv.index('--mcp-config') + 1])['mcpServers'].get('outpost-local')
            server = found or server
if not server:
    sys.exit('no session was given outpost-local')

p = subprocess.Popen([server['command'], *server['args']], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)


def call(method, params, id=None):
    m = {'jsonrpc': '2.0', 'method': method, 'params': params}
    if id is not None:
        m['id'] = id
    p.stdin.write(json.dumps(m) + '\n')
    p.stdin.flush()
    while id is not None:
        answer = json.loads(p.stdout.readline())
        if answer.get('id') == id:
            return answer


call('initialize', {'protocolVersion': '2025-06-18', 'capabilities': {}, 'clientInfo': {'name': 'e2e', 'version': '0'}}, 1)
call('notifications/initialized', {})
answer = call('tools/call', {'name': 'notify_operator', 'arguments': {'kind': kind, 'message': message}}, 2)
p.stdin.close()
result = answer.get('result') or {}
if 'error' in answer or result.get('isError'):
    sys.exit('notify_operator failed: ' + json.dumps(answer))
print('sent')

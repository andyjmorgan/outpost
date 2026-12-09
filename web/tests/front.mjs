// The public host as the Cloudflare tunnel builds it (AGENTS.md "Deploying the web client"), for the browser
// tests: one origin that sends the server's paths (the API and its sockets, the install script
// and the agent downloads) to the server and everything else to outpost-web.
import { connect } from 'node:net'
import { createServer, request } from 'node:http'

// The tunnel's rule, the same regex.
const SERVER = /^\/(api\/|install\.sh$|install\.ps1$|download\/)/

/** Listens on a free loopback port and resolves to it. The Host header is passed on unchanged,
 *  as the tunnel does, so the server's same-origin check sees the page's own origin. */
export function startFront({ server, web }) {
  const target = (url) => (SERVER.test(new URL(url, 'http://front').pathname) ? server : web)
  const front = createServer((req, res) => {
    const up = request({ host: '127.0.0.1', port: target(req.url), method: req.method, path: req.url, headers: req.headers }, (r) => {
      res.writeHead(r.statusCode, r.headers)
      r.pipe(res)
    })
    // The server is down (the tests stop it on purpose): a gateway error, as at the edge.
    up.on('error', () => {
      if (!res.headersSent) res.writeHead(502)
      res.end()
    })
    req.pipe(up)
  })
  // WebSockets: replay the upgrade request upstream, then join the two sockets. Either side
  // closing closes the other, so a browser sees the server go away.
  front.on('upgrade', (req, socket, head) => {
    const up = connect(target(req.url), '127.0.0.1', () => {
      let raw = `${req.method} ${req.url} HTTP/1.1\r\n`
      for (let i = 0; i < req.rawHeaders.length; i += 2) raw += `${req.rawHeaders[i]}: ${req.rawHeaders[i + 1]}\r\n`
      up.write(raw + '\r\n')
      if (head.length) up.write(head)
      up.pipe(socket)
      socket.pipe(up)
    })
    const close = () => {
      up.destroy()
      socket.destroy()
    }
    up.on('error', close)
    up.on('close', close)
    socket.on('error', close)
    socket.on('close', close)
  })
  return new Promise((resolve) => front.listen(0, '127.0.0.1', () => resolve(front.address().port)))
}

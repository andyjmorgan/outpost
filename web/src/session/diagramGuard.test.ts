import { describe, expect, it } from 'vitest'
import { cleanAttribute, keepsAddress, refusal, scrubCss, SECURE } from './diagramGuard'

const EVIL = 'https://evil.example'

describe('SECURE', () => {
  it('keeps Mermaid’s own list and adds the settings that become CSS', () => {
    for (const key of ['secure', 'securityLevel', 'startOnLoad', 'maxTextSize', 'suppressErrorRendering', 'maxEdges', 'themeCSS', 'fontFamily', 'altFontFamily']) expect(SECURE).toContain(key)
  })
})

describe('scrubCss', () => {
  it('drops an address in any spelling', () => {
    for (const css of [
      `g { background-image: url(${EVIL}/a.png) }`,
      `g { background-image: URL( "${EVIL}/a.png" ) }`,
      `g { background-image: u\\72l(${EVIL}/a.png) }`,
      `g { background-image: \\75 rl(${EVIL}/a.png) }`,
      `g { background-image: image-set("${EVIL}/a.png" 1x) }`,
      `g { background-image: -webkit-image-set("${EVIL}/a.png" 1x) }`,
      `g { background-image: image-set("#a" 1x, "${EVIL}/a.png" 2x) }`,
      `@import "${EVIL}/a.css"; g { fill: red }`,
      `@import url(${EVIL}/a.css); g { fill: red }`,
      `@im@import a;port url(${EVIL}/a.css); g { fill: red }`,
      `x; background-image: url(//evil.example/a.png)`,
      `fill: url(${EVIL}/a.svg#p)`,
      `fill: url( #ok ), url(${EVIL}/a.svg#p)`,
    ]) {
      const out = scrubCss(css)
      expect(out, css).not.toMatch(/evil\.example/)
      expect(out, css).not.toMatch(/url\s*\(\s*["']?\s*[^#\s"']/i)
      expect(out, css).not.toMatch(/image-set|@import|\\/i)
    }
  })
  it('keeps the rest of the declaration’s neighbours', () => {
    expect(scrubCss(`g { fill: red; background-image: url(${EVIL}/a.png); stroke: blue }`)).toBe('g { fill: red; background-image: none; stroke: blue }')
  })
  it('keeps a reference to a part of the same document', () => {
    for (const css of ['fill: url(#grad)', 'marker-end: url("#arrow")', "filter: url( '#shadow' )"]) expect(scrubCss(css)).toBe(css)
  })
  it('leaves ordinary CSS as it is', () => {
    const css = '#diagram-x .node rect { fill: #1f2937; stroke: rgb(1, 2, 3); font-family: inherit; transform: translate(4px, 5px) }'
    expect(scrubCss(css)).toBe(css)
  })
})

describe('keepsAddress', () => {
  it('lets a link lead only to a part of the same document', () => {
    expect(keepsAddress('a', '#node')).toBe(true)
    for (const v of [`${EVIL}/`, ' https://evil.example/', '//evil.example/', '/api/v1/x', 'javascript:alert(1)', 'data:text/html,x', 'ht\ntps://evil.example/', 'mailto:a@b.example']) expect(keepsAddress('a', v), v).toBe(false)
  })
  it('lets a picture come only from the diagram itself', () => {
    for (const tag of ['image', 'IMG', 'use', 'feImage']) {
      expect(keepsAddress(tag, 'data:image/png;base64,AAAA')).toBe(true)
      expect(keepsAddress(tag, '#symbol')).toBe(true)
      for (const v of [`${EVIL}/a.png`, '//evil.example/a.png', 'a.png', 'blob:https://evil.example/1', '\thttps://evil.example/a.png']) expect(keepsAddress(tag, v), v).toBe(false)
    }
  })
})

describe('cleanAttribute', () => {
  it('drops an address that leaves the page, under either name', () => {
    expect(cleanAttribute('a', 'xlink:href', `${EVIL}/`)).toBeNull()
    expect(cleanAttribute('a', 'href', `${EVIL}/`)).toBeNull()
    expect(cleanAttribute('image', 'HREF', `${EVIL}/a.png`)).toBeNull()
    expect(cleanAttribute('img', 'src', `${EVIL}/a.png`)).toBeNull()
    expect(cleanAttribute('img', 'srcset', `${EVIL}/a.png 2x`)).toBeNull()
    expect(cleanAttribute('a', 'href', '#x')).toBe('#x')
  })
  it('cleans a style and a paint that names an address', () => {
    expect(cleanAttribute('g', 'style', `fill: red; background-image: url(${EVIL}/a.png)`)).toBe('fill: red; background-image: none')
    expect(cleanAttribute('rect', 'fill', `url(${EVIL}/a.svg#p)`)).toBe('none')
    expect(cleanAttribute('rect', 'fill', `u\\72l(${EVIL}/a.svg#p)`)).toBe('none')
  })
  it('keeps what Mermaid draws with', () => {
    expect(cleanAttribute('path', 'marker-end', 'url(#arrow)')).toBe('url(#arrow)')
    expect(cleanAttribute('g', 'transform', 'translate(10, 20)')).toBe('translate(10, 20)')
    expect(cleanAttribute('rect', 'fill', '#fff')).toBe('#fff')
  })
})

describe('refusal', () => {
  it('refuses an image node however its key is written', () => {
    for (const block of [
      `A@{ img: "${EVIL}/c.png" }`,
      `A@{ "img": "${EVIL}/c.png" }`,
      `A@{ 'img': "${EVIL}/c.png" }`,
      `A@{ "\\x69mg": "${EVIL}/c.png" }`,
      `A@{ "\\u0069mg": "${EVIL}/c.png" }`,
      `A@{ "\\U00000069mg": "${EVIL}/c.png" }`,
      `A@{ "i\\x6dg": "${EVIL}/c.png" }`,
      `A@{ im%%{init: {}}%%g: "${EVIL}/c.png" }`,
      `A@{\n    shape: rect\n    img: "${EVIL}/c.png"\n  }`,
      `A@{ "im\\\n  g": "${EVIL}/c.png" }`,
      `A@{ label: "}", img: "${EVIL}/c.png" }`,
      `A@{ k: &k img, *k : "${EVIL}/c.png" }`,
      `A@{ [img]: "${EVIL}/c.png" }`,
      `A@{ img: "https\\x3a//evil.example/c.png" }`,
      `A@{ img: "//evil.example/c.png" }`,
      `A["a @{ b"] --> C@{ img: "${EVIL}/c.png" }`,
    ])
      expect(refusal(`flowchart TD\n  ${block}\n  A-->B`), block).toBe('Diagrams with images are not drawn.')
  })
  it('refuses an image tag in a label', () => {
    expect(refusal(`flowchart TD\n  A["<img src='${EVIL}/g.png'>"]-->B`)).toBe('Diagrams with images are not drawn.')
  })
  it('refuses a sequence diagram’s actor icon', () => {
    for (const line of [
      `properties A: {"icon": "${EVIL}/e.png"}`,
      `PROPERTIES A: {"icon": "${EVIL}/e.png"}`,
      `properties A: {"\\u0069con": "${EVIL}/e.png"}`,
      `properties A: {"ic<b></b>on": "${EVIL}/e.png"}`,
      `properties A: {"&#105;con": "${EVIL}/e.png"}`,
      `A->>B: hi; properties A: {"icon": "${EVIL}/e.png"}`,
      'details A: root',
    ])
      expect(refusal(`sequenceDiagram\n  participant A\n  participant B\n  ${line}\n  A->>B: hi`), line).toBe('Diagrams with images are not drawn.')
  })
  it('refuses a style that names an address', () => {
    for (const line of [
      `classDef c fill:url(${EVIL}/f.svg#p)`,
      `classDef c background-image:url("${EVIL}/f.png")`,
      `classDef c background-image:u\\72l(${EVIL}/f.png)`,
      `classDef c background-image:ur%%{init: {}}%%l(${EVIL}/f.png)`,
      `classDef c background-image:image-set("${EVIL}/f.png" 1x)`,
      `style A fill:url(//evil.example/f.svg#p)`,
    ])
      expect(refusal(`stateDiagram-v2\n  ${line}\n  [*] --> A`), line).toBe('Diagrams that load from elsewhere are not drawn.')
  })
  it('draws ordinary diagrams', () => {
    for (const source of [
      'flowchart TD\n  A[Start] --> B{Choice}\n  B -->|yes| C[Done]',
      'sequenceDiagram\n  participant A as Browser\n  A->>B: read the properties of the icon\n  Note over A,B: details follow',
      'sequenceDiagram\n  participant A\n  properties A: {"class": "internal"}\n  A->>A: hi',
      '%%{init: {"themeVariables": {"primaryColor": "#ff0000"}}}%%\nflowchart LR\n  A --> B',
      'flowchart TD\n  A@{ shape: rounded, label: "Line one\\nLine two" }\n  B@{ icon: "fa:user", label: "User" }\n  A --> B',
      'flowchart TD\n  A["GET https://api.example.com/v1/img"] --> B["img: logo"]\n  style A fill:#f9f,stroke:#333',
      'flowchart TD\n  A --> B\n  %% a comment about img and url\n  B --> C',
      'stateDiagram-v2\n  classDef hot fill:#f00,color:white\n  [*] --> A\n  class A hot',
    ])
      expect(refusal(source), source).toBeNull()
  })
})

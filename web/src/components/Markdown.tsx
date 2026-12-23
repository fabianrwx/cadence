import React from 'react'

/**
 * Lightweight, XSS-safe Markdown renderer built purely with React elements
 * (zero dangerouslySetInnerHTML, 100% strict-CSP safe). Supports headings,
 * fenced code blocks, bullet lists, inline code, bold, and highlighted
 * @agent-handle pills.
 */
export function MarkdownBody({ text }: { text: string }) {
  if (!text) return null
  const blocks = splitCodeBlocks(text)

  return (
    <div className="space-y-2 text-[var(--text-secondary)] leading-relaxed break-words">
      {blocks.map((block, bIdx) => {
        if (block.kind === 'code') {
          return (
            <pre
              key={bIdx}
              className="p-2.5 rounded bg-[var(--bg-subtle)] border border-[var(--border-subtle)] font-mono text-[11px] overflow-x-auto text-[var(--text-primary)]"
            >
              <code>{block.content}</code>
            </pre>
          )
        }
        return <TextBlock key={bIdx} text={block.content} />
      })}
    </div>
  )
}

function splitCodeBlocks(src: string): Array<{ kind: 'text' | 'code'; content: string }> {
  const parts: Array<{ kind: 'text' | 'code'; content: string }> = []
  const lines = src.split('\n')
  let inCode = false
  let buf: string[] = []

  const flush = (kind: 'text' | 'code') => {
    if (buf.length > 0) {
      parts.push({ kind, content: buf.join('\n') })
      buf = []
    }
  }

  for (const line of lines) {
    if (line.trim().startsWith('```')) {
      flush(inCode ? 'code' : 'text')
      inCode = !inCode
      continue
    }
    buf.push(line)
  }
  flush(inCode ? 'code' : 'text')
  return parts
}

function isTableRow(line: string): boolean {
  const t = line.trim()
  return t.startsWith('|') && t.endsWith('|') && t.indexOf('|', 1) > 0
}

function isTableSeparator(line: string): boolean {
  const cells = parseTableCells(line)
  return cells.length > 0 && cells.every((c) => /^:?-{2,}:?$/.test(c.trim()))
}

function parseTableCells(line: string): string[] {
  const t = line.trim().replace(/^\|/, '').replace(/\|$/, '')
  return t.split('|').map((c) => c.trim())
}

function TextBlock({ text }: { text: string }) {
  const lines = text.split('\n')
  const elements: React.ReactNode[] = []
  let listItems: string[] = []
  let tableRows: string[] = []

  const flushList = (key: string) => {
    if (listItems.length === 0) return
    elements.push(
      <ul key={key} className="list-disc pl-5 space-y-1">
        {listItems.map((item, idx) => (
          <li key={idx}>{renderInline(item)}</li>
        ))}
      </ul>,
    )
    listItems = []
  }

  const flushTable = (key: string) => {
    if (tableRows.length === 0) return
    if (tableRows.length >= 2 && isTableSeparator(tableRows[1])) {
      const headers = parseTableCells(tableRows[0])
      const bodyRows = tableRows.slice(2).map(parseTableCells)
      elements.push(
        <div key={key} className="overflow-x-auto my-1.5 rounded border border-[var(--border-subtle)]">
          <table className="w-full text-left border-collapse text-[11px]">
            <thead className="bg-[var(--bg-subtle)] text-[var(--text-primary)]">
              <tr>
                {headers.map((h, i) => (
                  <th key={i} className="px-2.5 py-1.5 font-bold border-b border-[var(--border-subtle)]">
                    {renderInline(h)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--border-subtle)]">
              {bodyRows.map((cells, rIdx) => (
                <tr key={rIdx} className="hover:bg-[var(--bg-subtle)]/40">
                  {headers.map((_, cIdx) => (
                    <td key={cIdx} className="px-2.5 py-1.5 align-top">
                      {renderInline(cells[cIdx] ?? '')}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>,
      )
    } else {
      tableRows.forEach((r, i) => elements.push(<p key={`${key}-${i}`}>{renderInline(r)}</p>))
    }
    tableRows = []
  }

  lines.forEach((raw, idx) => {
    const trimmed = raw.trim()
    if (!trimmed) {
      flushList(`ul-${idx}`)
      flushTable(`tbl-${idx}`)
      return
    }
    if (isTableRow(trimmed)) {
      flushList(`ul-${idx}`)
      tableRows.push(trimmed)
      return
    }
    flushTable(`tbl-${idx}`)
    if (trimmed.startsWith('- ') || trimmed.startsWith('* ')) {
      listItems.push(trimmed.slice(2))
      return
    }
    flushList(`ul-${idx}`)
    if (trimmed.startsWith('### ')) {
      elements.push(
        <h4 key={idx} className="text-xs font-bold uppercase tracking-wider text-[var(--text-primary)] pt-1">
          {renderInline(trimmed.slice(4))}
        </h4>,
      )
    } else if (trimmed.startsWith('## ')) {
      elements.push(
        <h3 key={idx} className="text-sm font-bold text-[var(--text-primary)] pt-1">
          {renderInline(trimmed.slice(3))}
        </h3>,
      )
    } else if (trimmed.startsWith('# ')) {
      elements.push(
        <h2 key={idx} className="text-base font-bold text-[var(--text-primary)] pt-1">
          {renderInline(trimmed.slice(2))}
        </h2>,
      )
    } else {
      elements.push(<p key={idx}>{renderInline(raw)}</p>)
    }
  })
  flushList('ul-end')
  flushTable('tbl-end')
  return <>{elements}</>
}

// Tokenize inline `code`, **bold**, *italic*, and @agent-handle mentions cleanly.
const INLINE_TOKEN_RE = /(`[^`]+`|\*\*[^*]+\*\*|\*[^*\n]+\*|(?:^|\s)@[A-Za-z0-9][A-Za-z0-9._-]{0,47})/g

function renderInline(line: string): React.ReactNode[] {
  const out: React.ReactNode[] = []
  let last = 0
  let match: RegExpExecArray | null
  INLINE_TOKEN_RE.lastIndex = 0

  while ((match = INLINE_TOKEN_RE.exec(line)) !== null) {
    if (match.index > last) {
      out.push(line.slice(last, match.index))
    }
    const tok = match[0]
    if (tok.startsWith('`') && tok.endsWith('`')) {
      out.push(
        <code
          key={match.index}
          className="px-1 py-0.5 rounded bg-[var(--bg-subtle)] font-mono text-[11px] text-[var(--text-primary)]"
        >
          {tok.slice(1, -1)}
        </code>,
      )
    } else if (tok.startsWith('**') && tok.endsWith('**')) {
      out.push(
        <strong key={match.index} className="font-bold text-[var(--text-primary)]">
          {tok.slice(2, -2)}
        </strong>,
      )
    } else if (tok.startsWith('*') && tok.endsWith('*')) {
      out.push(
        <em key={match.index} className="italic">
          {tok.slice(1, -1)}
        </em>,
      )
    } else {
      const leadingSpace = tok.startsWith(' ') ? ' ' : ''
      const mention = tok.trim()
      if (leadingSpace) out.push(leadingSpace)
      out.push(
        <span
          key={match.index}
          className="inline-flex items-center px-1.5 py-0.2 rounded bg-[var(--brand-soft)] text-[var(--brand)] font-semibold font-mono text-[11px]"
        >
          {mention}
        </span>,
      )
    }
    last = match.index + tok.length
  }
  if (last < line.length) {
    out.push(line.slice(last))
  }
  return out
}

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

function TextBlock({ text }: { text: string }) {
  const lines = text.split('\n')
  const elements: React.ReactNode[] = []
  let listItems: string[] = []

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

  lines.forEach((raw, idx) => {
    const trimmed = raw.trim()
    if (!trimmed) {
      flushList(`ul-${idx}`)
      return
    }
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
  return <>{elements}</>
}

// Tokenize inline `code`, **bold**, and @agent-handle mentions cleanly.
const INLINE_TOKEN_RE = /(`[^`]+`|\*\*[^*]+\*\*|(?:^|\s)@[A-Za-z0-9][A-Za-z0-9._-]{0,47})/g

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

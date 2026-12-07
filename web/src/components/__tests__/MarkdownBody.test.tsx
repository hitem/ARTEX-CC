import { describe, it, expect } from 'vitest'
import { render } from '@testing-library/react'
import { MarkdownBody } from '../chat/MarkdownBody'

const TEXT = 'Intro\n\n```bash\ncurl -s https://example.com/very/long/path\n```\n\n| URL | Result |\n|---|---|\n| /a | 200 |\n'

describe('MarkdownBody', () => {
  it('keeps code blocks and tables (and their scroll position) when the parent re-renders', () => {
    const { container, rerender } = render(<div><MarkdownBody text={TEXT} /></div>)
    const pre = container.querySelector('pre')
    const table = container.querySelector('table')
    expect(pre).toBeTruthy()
    expect(table).toBeTruthy()
    rerender(<div data-tick="1"><MarkdownBody text={TEXT} /></div>)
    rerender(<div data-tick="2"><MarkdownBody text={TEXT} className="x" /></div>)
    expect(container.querySelector('pre')).toBe(pre)
    expect(container.querySelector('table')).toBe(table)
  })
})

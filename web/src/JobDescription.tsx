import type { DescriptionBlock } from './jobs'

export function JobDescription({ blocks }: { blocks: DescriptionBlock[] }) {
  const sections = []
  for (let i = 0; i < blocks.length; i++) {
    const { kind, text } = blocks[i]
    if (kind === 'bullet') {
      const start = i
      while (blocks[i + 1]?.kind === 'bullet') i++
      sections.push(<ul key={start}>
        {blocks.slice(start, i + 1).map((item, j) => <li key={j}>{item.text}</li>)}
      </ul>)
    } else {
      const Tag = kind === 'heading' ? 'h3' : 'p'
      sections.push(<Tag key={i}>{text}</Tag>)
    }
  }
  return sections
}

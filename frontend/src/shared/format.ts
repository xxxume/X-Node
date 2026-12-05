export function fmtBytes(n: number | undefined | null): string {
  if (n === undefined || n === null || Number.isNaN(n)) return '-'
  if (n <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  let value = n
  let idx = 0
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024
    idx++
  }
  const fixed = value >= 100 || idx === 0 ? 0 : value >= 10 ? 1 : 2
  return `${value.toFixed(fixed)} ${units[idx]}`
}

export function fmtTime(unix?: number | null): string {
  if (!unix || unix <= 0) return '-'
  const d = new Date(unix * 1000)
  const pad = (v: number) => String(v).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export function fmtDate(unix?: number | null): string {
  if (!unix || unix <= 0) return '-'
  const d = new Date(unix * 1000)
  const pad = (v: number) => String(v).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

export function toUnix(dateStr?: string | null): number {
  if (!dateStr) return 0
  const t = new Date(dateStr).getTime()
  return Number.isNaN(t) ? 0 : Math.floor(t / 1000)
}

export function fromUnixToInput(unix?: number | null): string {
  if (!unix || unix <= 0) return ''
  const d = new Date(unix * 1000)
  const pad = (v: number) => String(v).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export function fmtPercent(used: number, total: number): number {
  if (!total || total <= 0) return 0
  return Math.min(100, Math.round((used / total) * 1000) / 10)
}

export function fmtPrice(cents: number): string {
  if (!cents) return '免费'
  return `¥${(cents / 100).toFixed(2)}`
}

export function fmtDuration(ms: number): string {
  if (!ms) return '-'
  if (ms < 1000) return `${ms} ms`
  return `${(ms / 1000).toFixed(2)} s`
}

export function maskTail(value?: string): string {
  if (!value) return '-'
  if (value.length <= 4) return '****'
  return `****${value.slice(-4)}`
}

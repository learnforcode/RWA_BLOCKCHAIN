const DECIMAL = /^(?:0|[1-9]\d*)(?:\.\d+)?$/

export function asDecimalString(value: unknown): string {
  if (typeof value === 'number') {
    if (!Number.isFinite(value)) {
      throw new Error('invalid decimal')
    }
    return String(value)
  }
  if (typeof value !== 'string') {
    throw new Error('invalid decimal')
  }
  const trimmed = value.trim()
  if (!DECIMAL.test(trimmed)) {
    throw new Error('invalid decimal')
  }
  return trimmed
}

export function isPositiveDecimal(value: string): boolean {
  try {
    const normalized = asDecimalString(value)
    return compareDecimal(normalized, '0') > 0
  } catch {
    return false
  }
}

export function compareDecimal(left: string, right: string): number {
  const a = splitDecimal(asDecimalString(left))
  const b = splitDecimal(asDecimalString(right))
  if (a.int.length !== b.int.length) {
    return a.int.length > b.int.length ? 1 : -1
  }
  if (a.int !== b.int) {
    return a.int > b.int ? 1 : -1
  }
  const width = Math.max(a.frac.length, b.frac.length)
  const af = a.frac.padEnd(width, '0')
  const bf = b.frac.padEnd(width, '0')
  if (af === bf) {
    return 0
  }
  return af > bf ? 1 : -1
}

export function subtractDecimal(left: string, right: string): string {
  const a = asDecimalString(left)
  const b = asDecimalString(right)
  if (compareDecimal(a, b) < 0) {
    throw new Error('negative remainder')
  }
  const scale = Math.max(fracLen(a), fracLen(b))
  const minuend = toScaled(a, scale)
  const subtrahend = toScaled(b, scale)
  const diff = minuend - subtrahend
  return fromScaled(diff, scale)
}

function splitDecimal(value: string): { int: string; frac: string } {
  const [int, frac = ''] = value.split('.')
  return { int, frac }
}

function fracLen(value: string): number {
  const dot = value.indexOf('.')
  return dot === -1 ? 0 : value.length - dot - 1
}

function toScaled(value: string, scale: number): bigint {
  const { int, frac } = splitDecimal(value)
  return BigInt(int + frac.padEnd(scale, '0'))
}

function fromScaled(value: bigint, scale: number): string {
  const raw = value.toString().padStart(scale + 1, '0')
  if (scale === 0) {
    return raw
  }
  const int = raw.slice(0, -scale).replace(/^0+(?=\d)/, '')
  const frac = raw.slice(-scale).replace(/0+$/, '')
  return frac ? `${int}.${frac}` : int
}

import { describe, expect, it } from 'vitest'
import { asDecimalString, isPositiveDecimal, subtractDecimal } from './decimal'

describe('decimal strings', () => {
  it('keeps quantity and price as decimal strings', () => {
    expect(asDecimalString('25.50')).toBe('25.50')
    expect(asDecimalString('10')).toBe('10')
    expect(isPositiveDecimal('0.01')).toBe(true)
    expect(isPositiveDecimal('0')).toBe(false)
    expect(isPositiveDecimal('1e-2')).toBe(false)
  })

  it('subtracts remaining quantity without binary floating point', () => {
    expect(subtractDecimal('10', '3.25')).toBe('6.75')
    expect(subtractDecimal('1.10', '1.10')).toBe('0')
  })
})

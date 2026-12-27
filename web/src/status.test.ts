import { describe, expect, it } from 'vitest'
import { deliveryView, orderCancelable } from './status'

describe('deliveryView', () => {
  it('does not treat a fill as delivered while settlement is confirming', () => {
    expect(deliveryView('SETTLING', 'CONFIRMING')).toBe('in_progress')
    expect(deliveryView('PENDING_SETTLEMENT', 'PERSISTED')).toBe('in_progress')
    expect(deliveryView('SETTLING', 'BROADCAST')).toBe('in_progress')
  })

  it('shows delivered only after FINALIZED and SETTLED', () => {
    expect(deliveryView('SETTLED', 'FINALIZED')).toBe('delivered')
    expect(deliveryView('SETTLING', 'FINALIZED')).toBe('in_progress')
    expect(deliveryView('SETTLED', 'CONFIRMING')).toBe('in_progress')
  })

  it('flags failed or reconcile settlements as needing action', () => {
    expect(deliveryView('SETTLEMENT_FAILED', 'FAILED')).toBe('needs_action')
    expect(deliveryView('RECONCILE_REQUIRED', 'RECONCILE')).toBe('needs_action')
  })
})

describe('orderCancelable', () => {
  it('allows canceling remaining quantity on open orders', () => {
    expect(orderCancelable('WORKING')).toBe(true)
    expect(orderCancelable('PARTIALLY_FILLED')).toBe(true)
    expect(orderCancelable('FILLED')).toBe(false)
    expect(orderCancelable('CANCELED')).toBe(false)
  })
})

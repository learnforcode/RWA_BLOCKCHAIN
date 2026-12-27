import type { DeliveryView, ExecutionDetail, OrderStatus } from './types'

const IN_PROGRESS_SETTLEMENT = new Set([
  'PERSISTED',
  'SIGNED',
  'BROADCAST',
  'CONFIRMING',
])

const IN_PROGRESS_EXECUTION = new Set(['PENDING_SETTLEMENT', 'SETTLING'])

const NEEDS_ACTION_SETTLEMENT = new Set(['FAILED', 'RECONCILE'])

const NEEDS_ACTION_EXECUTION = new Set(['SETTLEMENT_FAILED', 'RECONCILE_REQUIRED'])

export function orderCancelable(status: OrderStatus | string): boolean {
  return status === 'ACCEPTED' || status === 'WORKING' || status === 'PARTIALLY_FILLED'
}

export function deliveryView(
  executionStatus: string,
  settlementStatus: string | null | undefined,
): DeliveryView {
  if (settlementStatus === 'FINALIZED' && executionStatus === 'SETTLED') {
    return 'delivered'
  }
  if (
    (settlementStatus && NEEDS_ACTION_SETTLEMENT.has(settlementStatus)) ||
    NEEDS_ACTION_EXECUTION.has(executionStatus)
  ) {
    return 'needs_action'
  }
  if (
    (settlementStatus && IN_PROGRESS_SETTLEMENT.has(settlementStatus)) ||
    IN_PROGRESS_EXECUTION.has(executionStatus) ||
    settlementStatus === 'FINALIZED'
  ) {
    return 'in_progress'
  }
  return 'in_progress'
}

export function executionDelivery(execution: ExecutionDetail): DeliveryView {
  return deliveryView(execution.status, execution.settlement?.status)
}

export function orderHasOpenDelivery(executions: ExecutionDetail[]): boolean {
  return executions.some((execution) => executionDelivery(execution) !== 'delivered')
}

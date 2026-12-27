export type Side = 'BUY' | 'SELL'

export type OrderStatus =
  | 'ACCEPTED'
  | 'WORKING'
  | 'PARTIALLY_FILLED'
  | 'FILLED'
  | 'CANCELED'
  | 'REJECTED'

export type ExecutionStatus =
  | 'PENDING_SETTLEMENT'
  | 'SETTLING'
  | 'SETTLED'
  | 'SETTLEMENT_FAILED'
  | 'RECONCILE_REQUIRED'

export type SettlementStatus =
  | 'PERSISTED'
  | 'SIGNED'
  | 'BROADCAST'
  | 'CONFIRMING'
  | 'FINALIZED'
  | 'FAILED'
  | 'RECONCILE'

export type DeliveryView = 'in_progress' | 'delivered' | 'needs_action'

export interface Asset {
  id: string
  mint: string
  name: string
  decimals: number
  token_program: string
  tradable: boolean
}

export interface Order {
  id: string
  client_order_id: string
  account_id: string
  asset_id: string
  side: Side
  quantity: string
  filled_quantity: string
  price: string
  status: OrderStatus
  version: number
  created_at: string
  updated_at: string
  replay?: boolean
}

export interface Settlement {
  settlement_id: string
  execution_id: string
  status: SettlementStatus | string
  signature: string | null
  finalized_slot: number | null
  last_error: string | null
}

export interface ExecutionDetail {
  id: string
  quantity: string
  price: string
  buyer_account_id: string
  seller_account_id: string
  status: ExecutionStatus | string
  settlement: Settlement | null
}

export interface OrderDetail extends Order {
  executions: ExecutionDetail[]
}

export interface BookLevel {
  price: string
  quantity: string
}

export interface Book {
  asset_id: string
  bids: BookLevel[]
  asks: BookLevel[]
}

export interface Trade {
  match_id: string
  price: string
  quantity: string
  created_at: string
}

export interface TradeList {
  asset_id: string
  trades: Trade[]
}

export interface CreateOrderBody {
  client_order_id: string
  account_id: string
  asset_id: string
  side: Side
  quantity: string
  price: string
}

export interface ApiErrorBody {
  code: string
  message: string
}

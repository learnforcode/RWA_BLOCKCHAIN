import { asDecimalString } from './decimal'
import type {
  ApiErrorBody,
  Asset,
  Book,
  BookLevel,
  CreateOrderBody,
  ExecutionDetail,
  Order,
  OrderDetail,
  Settlement,
  Trade,
  TradeList,
} from './types'

export class ApiError extends Error {
  status: number
  code: string

  constructor(status: number, code: string, message: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

export async function listAssets(): Promise<Asset[]> {
  const body = await getJSON<{ assets: Asset[] }>('/v1/assets')
  return body.assets ?? []
}

export async function listOrders(accountId: string): Promise<Order[]> {
  const body = await getJSON<{ orders: unknown[] }>(
    `/v1/orders?account_id=${encodeURIComponent(accountId)}`,
  )
  return (body.orders ?? []).map(normalizeOrder)
}

export async function getOrder(id: string): Promise<OrderDetail> {
  const body = await getJSON<Record<string, unknown>>(`/v1/orders/${id}`)
  const order = normalizeOrder(body)
  const executions = Array.isArray(body.executions)
    ? body.executions.map(normalizeExecution)
    : []
  return { ...order, executions }
}

export async function createOrder(body: CreateOrderBody): Promise<Order> {
  const response = await fetch('/v1/orders', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  return normalizeOrder(await readJSON(response))
}

export async function cancelOrder(id: string): Promise<Order> {
  const response = await fetch(`/v1/orders/${id}/cancel`, { method: 'POST' })
  return normalizeOrder(await readJSON(response))
}

export async function getSettlement(id: string): Promise<Settlement> {
  return normalizeSettlement(await getJSON<Record<string, unknown>>(`/v1/settlements/${id}`))
}

export async function getBook(assetId: string): Promise<Book> {
  const body = await getJSON<Record<string, unknown>>(`/market/assets/${assetId}/book`)
  return {
    asset_id: String(body.asset_id ?? assetId),
    bids: normalizeLevels(body.bids),
    asks: normalizeLevels(body.asks),
  }
}

export async function getTrades(assetId: string): Promise<TradeList> {
  const body = await getJSON<Record<string, unknown>>(`/market/assets/${assetId}/trades`)
  const trades = Array.isArray(body.trades) ? body.trades.map(normalizeTrade) : []
  return { asset_id: String(body.asset_id ?? assetId), trades }
}

async function getJSON<T>(path: string): Promise<T> {
  const response = await fetch(path)
  return readJSON(response) as Promise<T>
}

async function readJSON(response: Response): Promise<unknown> {
  const text = await response.text()
  const body = text ? (JSON.parse(text) as unknown) : {}
  if (!response.ok) {
    const err = body as Partial<ApiErrorBody>
    throw new ApiError(
      response.status,
      err.code ?? 'REQUEST_FAILED',
      err.message ?? response.statusText,
    )
  }
  return body
}

function normalizeOrder(raw: unknown): Order {
  const row = raw as Record<string, unknown>
  return {
    id: String(row.id),
    client_order_id: String(row.client_order_id),
    account_id: String(row.account_id),
    asset_id: String(row.asset_id),
    side: row.side === 'SELL' ? 'SELL' : 'BUY',
    quantity: asDecimalString(row.quantity),
    filled_quantity: asDecimalString(row.filled_quantity),
    price: asDecimalString(row.price),
    status: String(row.status) as Order['status'],
    version: Number(row.version ?? 0),
    created_at: String(row.created_at ?? ''),
    updated_at: String(row.updated_at ?? ''),
    replay: Boolean(row.replay),
  }
}

function normalizeExecution(raw: unknown): ExecutionDetail {
  const row = raw as Record<string, unknown>
  return {
    id: String(row.id),
    quantity: asDecimalString(row.quantity),
    price: asDecimalString(row.price),
    buyer_account_id: String(row.buyer_account_id),
    seller_account_id: String(row.seller_account_id),
    status: String(row.status),
    settlement: row.settlement ? normalizeSettlement(row.settlement as Record<string, unknown>) : null,
  }
}

function normalizeSettlement(raw: Record<string, unknown>): Settlement {
  return {
    settlement_id: String(raw.settlement_id),
    execution_id: String(raw.execution_id),
    status: String(raw.status),
    signature: raw.signature == null ? null : String(raw.signature),
    finalized_slot: raw.finalized_slot == null ? null : Number(raw.finalized_slot),
    last_error: raw.last_error == null ? null : String(raw.last_error),
  }
}

function normalizeLevels(raw: unknown): BookLevel[] {
  if (!Array.isArray(raw)) {
    return []
  }
  return raw.map((level) => {
    const row = level as Record<string, unknown>
    return {
      price: asDecimalString(row.price),
      quantity: asDecimalString(row.quantity),
    }
  })
}

function normalizeTrade(raw: unknown): Trade {
  const row = raw as Record<string, unknown>
  return {
    match_id: String(row.match_id),
    price: asDecimalString(row.price),
    quantity: asDecimalString(row.quantity),
    created_at: String(row.created_at ?? ''),
  }
}

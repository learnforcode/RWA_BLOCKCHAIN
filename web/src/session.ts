const ACCOUNT_KEY = 'rwa.account_id'
const LANG_KEY = 'rwa.lang'
const PENDING_KEY = 'rwa.pending_order'

export type Lang = 'zh' | 'en'

export interface PendingOrder {
  client_order_id: string
  account_id: string
  asset_id: string
  side: string
  quantity: string
  price: string
}

export function readAccountId(): string {
  return localStorage.getItem(ACCOUNT_KEY) ?? ''
}

export function writeAccountId(accountId: string): void {
  localStorage.setItem(ACCOUNT_KEY, accountId)
}

export function clearAccountId(): void {
  localStorage.removeItem(ACCOUNT_KEY)
}

export function readLang(): Lang {
  return localStorage.getItem(LANG_KEY) === 'en' ? 'en' : 'zh'
}

export function writeLang(lang: Lang): void {
  localStorage.setItem(LANG_KEY, lang)
}

export function readPendingOrder(): PendingOrder | null {
  const raw = sessionStorage.getItem(PENDING_KEY)
  if (!raw) {
    return null
  }
  try {
    return JSON.parse(raw) as PendingOrder
  } catch {
    return null
  }
}

export function writePendingOrder(order: PendingOrder): void {
  sessionStorage.setItem(PENDING_KEY, JSON.stringify(order))
}

export function clearPendingOrder(): void {
  sessionStorage.removeItem(PENDING_KEY)
}

export function samePending(pending: PendingOrder, next: Omit<PendingOrder, 'client_order_id'>): boolean {
  return (
    pending.account_id === next.account_id &&
    pending.asset_id === next.asset_id &&
    pending.side === next.side &&
    pending.quantity === next.quantity &&
    pending.price === next.price
  )
}

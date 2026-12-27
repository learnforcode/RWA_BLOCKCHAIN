import { useEffect, useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { ApiError, createOrder, listAssets } from '../api'
import { isPositiveDecimal } from '../decimal'
import { t } from '../i18n'
import {
  clearPendingOrder,
  readPendingOrder,
  samePending,
  writePendingOrder,
  type Lang,
} from '../session'
import type { Asset, Order, Side } from '../types'

export function TradePage({ lang, accountId }: { lang: Lang; accountId: string }) {
  const [assets, setAssets] = useState<Asset[]>([])
  const [assetId, setAssetId] = useState('')
  const [side, setSide] = useState<Side>('BUY')
  const [quantity, setQuantity] = useState('')
  const [price, setPrice] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [created, setCreated] = useState<Order | null>(null)

  useEffect(() => {
    listAssets()
      .then((rows) => {
        setAssets(rows)
        setAssetId((current) => current || rows[0]?.id || '')
      })
      .catch((err: unknown) => {
        setError(err instanceof Error ? err.message : t(lang, 'loadFailed'))
      })
  }, [lang])

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (busy) {
      return
    }
    if (!assetId || !isPositiveDecimal(quantity) || !isPositiveDecimal(price)) {
      setError(t(lang, 'invalidAmount'))
      return
    }
    const draft = { account_id: accountId, asset_id: assetId, side, quantity, price }
    const pending = readPendingOrder()
    const clientOrderId =
      pending && samePending(pending, draft) ? pending.client_order_id : crypto.randomUUID()
    writePendingOrder({ ...draft, client_order_id: clientOrderId })
    setBusy(true)
    setError('')
    try {
      const order = await createOrder({
        client_order_id: clientOrderId,
        account_id: accountId,
        asset_id: assetId,
        side,
        quantity,
        price,
      })
      clearPendingOrder()
      setCreated(order)
    } catch (err: unknown) {
      if (err instanceof ApiError) {
        setError(`${err.code}: ${err.message}`)
      } else {
        setError(err instanceof Error ? err.message : t(lang, 'loadFailed'))
      }
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="trade-page">
      <form className="panel trade-form" onSubmit={submit}>
        <h2>{t(lang, 'trade')}</h2>
        <p className="muted">{t(lang, 'retryHint')}</p>
        <label>
          {t(lang, 'selectAsset')}
          <select value={assetId} onChange={(event) => setAssetId(event.target.value)}>
            {assets.map((asset) => (
              <option key={asset.id} value={asset.id}>
                {asset.name}
              </option>
            ))}
          </select>
        </label>
        <div className="side-toggle">
          <button
            type="button"
            className={side === 'BUY' ? 'buy active' : 'buy'}
            onClick={() => setSide('BUY')}
          >
            {t(lang, 'buy')}
          </button>
          <button
            type="button"
            className={side === 'SELL' ? 'sell active' : 'sell'}
            onClick={() => setSide('SELL')}
          >
            {t(lang, 'sell')}
          </button>
        </div>
        <label>
          {t(lang, 'quantity')}
          <input
            className="mono"
            inputMode="decimal"
            value={quantity}
            onChange={(event) => setQuantity(event.target.value)}
          />
        </label>
        <label>
          {t(lang, 'limitPrice')}
          <input
            className="mono"
            inputMode="decimal"
            value={price}
            onChange={(event) => setPrice(event.target.value)}
          />
        </label>
        {error ? <p className="error">{error}</p> : null}
        <button type="submit" disabled={busy || assets.length === 0}>
          {busy ? t(lang, 'submitting') : t(lang, 'submit')}
        </button>
      </form>
      {created ? (
        <div className="panel">
          <h2>{t(lang, 'orderAccepted')}</h2>
          <p>
            {t(lang, 'orderId')}: <span className="mono">{created.id}</span>
          </p>
          <p className="muted">{t(lang, created.status)}</p>
          <Link to={`/orders/${created.id}`}>{t(lang, 'viewOrder')}</Link>
        </div>
      ) : null}
    </section>
  )
}

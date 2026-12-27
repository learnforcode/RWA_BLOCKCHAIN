import { useCallback, useEffect, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { cancelOrder, listAssets, listOrders } from '../api'
import { subtractDecimal } from '../decimal'
import { label, t } from '../i18n'
import type { Lang } from '../session'
import { orderCancelable } from '../status'
import type { Asset, Order } from '../types'

export function OrdersPage({ lang, accountId }: { lang: Lang; accountId: string }) {
  const [orders, setOrders] = useState<Order[]>([])
  const [assets, setAssets] = useState<Record<string, Asset>>({})
  const [error, setError] = useState('')
  const [canceling, setCanceling] = useState('')
  const navigate = useNavigate()

  const refresh = useCallback(() => {
    Promise.all([listOrders(accountId), listAssets()])
      .then(([rows, assetRows]) => {
        setOrders(rows)
        setAssets(Object.fromEntries(assetRows.map((asset) => [asset.id, asset])))
        setError('')
      })
      .catch((err: unknown) => {
        setError(err instanceof Error ? err.message : t(lang, 'loadFailed'))
      })
  }, [accountId, lang])

  useEffect(() => {
    refresh()
    const id = window.setInterval(refresh, 2000)
    return () => window.clearInterval(id)
  }, [refresh])

  async function onCancel(id: string) {
    setCanceling(id)
    try {
      await cancelOrder(id)
      refresh()
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t(lang, 'loadFailed'))
    } finally {
      setCanceling('')
    }
  }

  return (
    <section className="panel">
      <h2>{t(lang, 'orders')}</h2>
      <p className="muted">{t(lang, 'filledNotDelivered')}</p>
      {error ? <p className="error">{error}</p> : null}
      {orders.length === 0 ? <p className="muted">{t(lang, 'noOrders')}</p> : null}
      {orders.length > 0 ? (
        <table>
          <thead>
            <tr>
              <th>{t(lang, 'selectAsset')}</th>
              <th>{t(lang, 'side')}</th>
              <th>{t(lang, 'price')}</th>
              <th>{t(lang, 'quantity')}</th>
              <th>{t(lang, 'filled')}</th>
              <th>{t(lang, 'remaining')}</th>
              <th>{t(lang, 'status')}</th>
              <th>{t(lang, 'viewDetail')}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {orders.map((order) => (
              <tr key={order.id} className="click-row" onClick={() => navigate(`/orders/${order.id}`)}>
                <td>{assets[order.asset_id]?.name ?? order.asset_id}</td>
                <td className={order.side === 'BUY' ? 'bid' : 'ask'}>
                  {order.side === 'BUY' ? t(lang, 'buy') : t(lang, 'sell')}
                </td>
                <td className="mono">{order.price}</td>
                <td className="mono">{order.quantity}</td>
                <td className="mono">{order.filled_quantity}</td>
                <td className="mono">{remainingOf(order)}</td>
                <td>{label(lang, order.status)}</td>
                <td>
                  <Link to={`/orders/${order.id}`}>{t(lang, 'viewDetail')}</Link>
                </td>
                <td>
                  {orderCancelable(order.status) ? (
                    <button
                      type="button"
                      className="ghost"
                      disabled={canceling === order.id}
                      onClick={(event) => {
                        event.stopPropagation()
                        void onCancel(order.id)
                      }}
                    >
                      {canceling === order.id ? t(lang, 'canceling') : t(lang, 'cancel')}
                    </button>
                  ) : null}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      ) : null}
    </section>
  )
}

function remainingOf(order: Order): string {
  try {
    return subtractDecimal(order.quantity, order.filled_quantity)
  } catch {
    return '—'
  }
}

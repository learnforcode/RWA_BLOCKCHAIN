import { useCallback, useEffect, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { getOrder } from '../api'
import { subtractDecimal } from '../decimal'
import { label, t } from '../i18n'
import type { Lang } from '../session'
import { executionDelivery } from '../status'
import type { OrderDetail } from '../types'

export function OrderDetailPage({ lang }: { lang: Lang }) {
  const { id = '' } = useParams()
  const [order, setOrder] = useState<OrderDetail | null>(null)
  const [error, setError] = useState('')

  const refresh = useCallback(() => {
    if (!id) {
      return
    }
    getOrder(id)
      .then((detail) => {
        setOrder(detail)
        setError('')
      })
      .catch((err: unknown) => {
        setError(err instanceof Error ? err.message : t(lang, 'loadFailed'))
      })
  }, [id, lang])

  useEffect(() => {
    refresh()
    const timer = window.setInterval(refresh, 2000)
    return () => window.clearInterval(timer)
  }, [refresh])

  if (error && !order) {
    return (
      <section className="panel">
        <p className="error">{error}</p>
        <Link to="/orders">{t(lang, 'back')}</Link>
      </section>
    )
  }

  if (!order) {
    return (
      <section className="panel">
        <p className="muted">{t(lang, 'detail')}</p>
      </section>
    )
  }

  return (
    <section className="detail">
      <div className="panel">
        <p>
          <Link to="/orders">{t(lang, 'back')}</Link>
        </p>
        <h2>{t(lang, 'detail')}</h2>
        <p className="muted">{t(lang, 'filledNotDelivered')}</p>
        {error ? <p className="error">{error}</p> : null}
        <dl className="kv">
          <div>
            <dt>{t(lang, 'orderId')}</dt>
            <dd className="mono">{order.id}</dd>
          </div>
          <div>
            <dt>{t(lang, 'status')}</dt>
            <dd>{label(lang, order.status)}</dd>
          </div>
          <div>
            <dt>{t(lang, 'side')}</dt>
            <dd>{order.side === 'BUY' ? t(lang, 'buy') : t(lang, 'sell')}</dd>
          </div>
          <div>
            <dt>{t(lang, 'price')}</dt>
            <dd className="mono">{order.price}</dd>
          </div>
          <div>
            <dt>{t(lang, 'quantity')}</dt>
            <dd className="mono">{order.quantity}</dd>
          </div>
          <div>
            <dt>{t(lang, 'filled')}</dt>
            <dd className="mono">{order.filled_quantity}</dd>
          </div>
          <div>
            <dt>{t(lang, 'remaining')}</dt>
            <dd className="mono">{remainingOf(order.quantity, order.filled_quantity)}</dd>
          </div>
        </dl>
      </div>
      <div className="panel">
        <h2>{t(lang, 'executions')}</h2>
        {order.executions.length === 0 ? <p className="muted">{t(lang, 'noTrades')}</p> : null}
        {order.executions.map((execution) => {
          const delivery = executionDelivery(execution)
          const settlement = execution.settlement
          return (
            <article key={execution.id} className="fill-card">
              <header>
                <span className="mono">{execution.quantity}</span>
                <span>@</span>
                <span className="mono">{execution.price}</span>
                <strong className={delivery}>{label(lang, delivery)}</strong>
              </header>
              <p>
                {t(lang, 'status')}: {label(lang, execution.status)}
              </p>
              {settlement ? (
                <dl className="kv">
                  <div>
                    <dt>{t(lang, 'settlement')}</dt>
                    <dd className="mono">{settlement.settlement_id}</dd>
                  </div>
                  <div>
                    <dt>{t(lang, 'status')}</dt>
                    <dd>{label(lang, settlement.status)}</dd>
                  </div>
                  <div>
                    <dt>{t(lang, 'signature')}</dt>
                    <dd className="mono">{settlement.signature ?? '—'}</dd>
                  </div>
                  <div>
                    <dt>{t(lang, 'finalized')}</dt>
                    <dd>
                      {settlement.status === 'FINALIZED' ? t(lang, 'yes') : t(lang, 'no')}
                      {settlement.finalized_slot != null ? ` · ${settlement.finalized_slot}` : ''}
                    </dd>
                  </div>
                  {settlement.last_error ? (
                    <div>
                      <dt>{t(lang, 'lastError')}</dt>
                      <dd>{settlement.last_error}</dd>
                    </div>
                  ) : null}
                </dl>
              ) : null}
            </article>
          )
        })}
      </div>
    </section>
  )
}

function remainingOf(quantity: string, filled: string): string {
  try {
    return subtractDecimal(quantity, filled)
  } catch {
    return '—'
  }
}

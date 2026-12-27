import { useCallback, useEffect, useState } from 'react'
import { getBook, getTrades, listAssets } from '../api'
import { t } from '../i18n'
import type { Lang } from '../session'
import type { Asset, Book, Trade } from '../types'

export function MarketPage({ lang }: { lang: Lang }) {
  const [assets, setAssets] = useState<Asset[]>([])
  const [assetId, setAssetId] = useState('')
  const [book, setBook] = useState<Book | null>(null)
  const [trades, setTrades] = useState<Trade[]>([])
  const [error, setError] = useState('')

  useEffect(() => {
    let cancelled = false
    listAssets()
      .then((rows) => {
        if (cancelled) {
          return
        }
        setAssets(rows)
        setAssetId((current) => current || rows[0]?.id || '')
        setError('')
      })
      .catch((err: unknown) => {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : t(lang, 'loadFailed'))
        }
      })
    return () => {
      cancelled = true
    }
  }, [lang])

  const refreshMarket = useCallback(() => {
    if (!assetId) {
      return
    }
    Promise.all([getBook(assetId), getTrades(assetId)])
      .then(([nextBook, nextTrades]) => {
        setBook(nextBook)
        setTrades(nextTrades.trades)
        setError('')
      })
      .catch((err: unknown) => {
        setError(err instanceof Error ? err.message : t(lang, 'loadFailed'))
      })
  }, [assetId, lang])

  useEffect(() => {
    refreshMarket()
    if (!assetId) {
      return
    }
    const id = window.setInterval(refreshMarket, 1000)
    return () => window.clearInterval(id)
  }, [assetId, refreshMarket])

  return (
    <section className="market">
      {error ? <p className="banner error">{error}</p> : null}
      <aside className="panel">
        <h2>{t(lang, 'assets')}</h2>
        {assets.length === 0 ? <p className="muted">{t(lang, 'noAssets')}</p> : null}
        <ul className="asset-list">
          {assets.map((asset) => (
            <li key={asset.id}>
              <button
                type="button"
                className={asset.id === assetId ? 'asset active' : 'asset'}
                onClick={() => setAssetId(asset.id)}
              >
                <strong>{asset.name}</strong>
                <span className="mono muted">{asset.mint}</span>
              </button>
            </li>
          ))}
        </ul>
      </aside>
      <div className="panel">
        <h2>{t(lang, 'book')}</h2>
        {!assetId ? <p className="muted">{t(lang, 'selectAsset')}</p> : null}
        <div className="book-grid">
          <BookSide title={t(lang, 'bids')} levels={book?.bids ?? []} side="bid" empty={t(lang, 'noBook')} lang={lang} />
          <BookSide title={t(lang, 'asks')} levels={book?.asks ?? []} side="ask" empty={t(lang, 'noBook')} lang={lang} />
        </div>
      </div>
      <div className="panel">
        <h2>{t(lang, 'recentTrades')}</h2>
        {trades.length === 0 ? <p className="muted">{t(lang, 'noTrades')}</p> : null}
        {trades.length > 0 ? (
          <table>
            <thead>
              <tr>
                <th>{t(lang, 'price')}</th>
                <th>{t(lang, 'quantity')}</th>
                <th>{t(lang, 'time')}</th>
              </tr>
            </thead>
            <tbody>
              {trades.map((trade) => (
                <tr key={trade.match_id}>
                  <td className="mono">{trade.price}</td>
                  <td className="mono">{trade.quantity}</td>
                  <td className="mono">{formatTime(trade.created_at)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : null}
      </div>
    </section>
  )
}

function BookSide({
  title,
  levels,
  side,
  empty,
  lang,
}: {
  title: string
  levels: { price: string; quantity: string }[]
  side: 'bid' | 'ask'
  empty: string
  lang: Lang
}) {
  return (
    <div>
      <h3 className={side}>{title}</h3>
      {levels.length === 0 ? <p className="muted">{empty}</p> : null}
      {levels.length > 0 ? (
        <table>
          <thead>
            <tr>
              <th>{t(lang, 'price')}</th>
              <th>{t(lang, 'quantity')}</th>
            </tr>
          </thead>
          <tbody>
            {levels.map((level) => (
              <tr key={`${side}-${level.price}`}>
                <td className={`mono ${side}`}>{level.price}</td>
                <td className="mono">{level.quantity}</td>
              </tr>
            ))}
          </tbody>
        </table>
      ) : null}
    </div>
  )
}

function formatTime(value: string): string {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString()
}

import type { ReactNode } from 'react'
import { NavLink } from 'react-router-dom'
import type { useSession } from '../hooks'
import { t } from '../i18n'

type Session = ReturnType<typeof useSession>

export function Layout({
  session,
  children,
}: {
  session: Session
  children: ReactNode
}) {
  const { lang } = session
  return (
    <div className="shell">
      <header className="topbar">
        <div className="brand">{t(lang, 'appName')}</div>
        <nav>
          <NavLink to="/" end>
            {t(lang, 'market')}
          </NavLink>
          <NavLink to="/trade">{t(lang, 'trade')}</NavLink>
          <NavLink to="/orders">{t(lang, 'orders')}</NavLink>
        </nav>
        <div className="topbar-actions">
          <span className="account mono">{session.accountId}</span>
          <button
            type="button"
            className="ghost"
            onClick={() => session.setLang(lang === 'zh' ? 'en' : 'zh')}
          >
            {t(lang, 'language')}
          </button>
          <button type="button" className="ghost" onClick={session.logout}>
            {t(lang, 'logout')}
          </button>
        </div>
      </header>
      <main>{children}</main>
    </div>
  )
}

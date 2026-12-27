import { useState, type FormEvent } from 'react'
import { t } from '../i18n'
import type { Lang } from '../session'

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i

export function LoginPage({
  lang,
  onLang,
  onLogin,
}: {
  lang: Lang
  onLang: (lang: Lang) => void
  onLogin: (accountId: string) => void
}) {
  const [accountId, setAccountId] = useState('')
  const [error, setError] = useState('')

  function submit(event: FormEvent) {
    event.preventDefault()
    const value = accountId.trim()
    if (!UUID.test(value)) {
      setError(t(lang, 'invalidAccount'))
      return
    }
    onLogin(value)
  }

  return (
    <div className="login-shell">
      <form className="login-card" onSubmit={submit}>
        <div className="login-head">
          <h1>{t(lang, 'appName')}</h1>
          <button type="button" className="ghost" onClick={() => onLang(lang === 'zh' ? 'en' : 'zh')}>
            {t(lang, 'language')}
          </button>
        </div>
        <p className="muted">{t(lang, 'accountHint')}</p>
        <label>
          {t(lang, 'accountId')}
          <input
            className="mono"
            value={accountId}
            onChange={(event) => setAccountId(event.target.value)}
            autoComplete="off"
            spellCheck={false}
          />
        </label>
        {error ? <p className="error">{error}</p> : null}
        <button type="submit">{t(lang, 'enter')}</button>
      </form>
    </div>
  )
}

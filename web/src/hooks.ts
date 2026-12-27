import { useEffect, useState } from 'react'
import {
  clearAccountId,
  readAccountId,
  readLang,
  writeAccountId,
  writeLang,
  type Lang,
} from './session'

export function useSession() {
  const [accountId, setAccountState] = useState(readAccountId)
  const [lang, setLangState] = useState<Lang>(readLang)

  useEffect(() => {
    document.documentElement.lang = lang === 'zh' ? 'zh-CN' : 'en'
    document.title = lang === 'zh' ? 'RWA 交易' : 'RWA Trading'
  }, [lang])

  return {
    accountId,
    lang,
    setAccountId(next: string) {
      writeAccountId(next)
      setAccountState(next)
    },
    logout() {
      clearAccountId()
      setAccountState('')
    },
    setLang(next: Lang) {
      writeLang(next)
      setLangState(next)
    },
  }
}

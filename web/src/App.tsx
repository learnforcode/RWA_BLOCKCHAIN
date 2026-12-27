import { Navigate, Route, Routes } from 'react-router-dom'
import { Layout } from './components/Layout'
import { useSession } from './hooks'
import { LoginPage } from './pages/LoginPage'
import { MarketPage } from './pages/MarketPage'
import { OrderDetailPage } from './pages/OrderDetailPage'
import { OrdersPage } from './pages/OrdersPage'
import { TradePage } from './pages/TradePage'

export default function App() {
  const session = useSession()

  if (!session.accountId) {
    return (
      <LoginPage
        lang={session.lang}
        onLang={session.setLang}
        onLogin={session.setAccountId}
      />
    )
  }

  return (
    <Layout session={session}>
      <Routes>
        <Route path="/" element={<MarketPage lang={session.lang} />} />
        <Route
          path="/trade"
          element={<TradePage lang={session.lang} accountId={session.accountId} />}
        />
        <Route
          path="/orders"
          element={<OrdersPage lang={session.lang} accountId={session.accountId} />}
        />
        <Route path="/orders/:id" element={<OrderDetailPage lang={session.lang} />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
    </Layout>
  )
}

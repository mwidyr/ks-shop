import { lazy, Suspense } from 'react'
import { Navigate, Route, Routes } from 'react-router-dom'
import AppShell from './components/AppShell'
import { useAuth } from './context/AuthContext'
import { useAccess } from './context/AccessContext'

// Route-level code splitting: each page is only transformed/downloaded when actually
// navigated to, instead of the whole ~45-page tree loading up front on every visit.
const Login = lazy(() => import('./pages/Login'))
const ForgotPassword = lazy(() => import('./pages/ForgotPassword'))
const ResetPassword = lazy(() => import('./pages/ResetPassword'))
const AcceptInvite = lazy(() => import('./pages/AcceptInvite'))
const Orders = lazy(() => import('./pages/Orders'))
const OrderCreate = lazy(() => import('./pages/OrderCreate'))
const MergeOrders = lazy(() => import('./pages/MergeOrders'))
const OrderDetail = lazy(() => import('./pages/OrderDetail'))
const OrderPrint = lazy(() => import('./pages/OrderPrint'))
const Products = lazy(() => import('./pages/Products'))
const ProductForm = lazy(() => import('./pages/ProductForm'))
const Settings = lazy(() => import('./pages/Settings'))
const Customers = lazy(() => import('./pages/Customers'))
const Inventory = lazy(() => import('./pages/Inventory'))
const Profit = lazy(() => import('./pages/Profit'))
const Categories = lazy(() => import('./pages/Categories'))
const ColorManagement = lazy(() => import('./pages/ColorManagement'))
const Chat = lazy(() => import('./pages/Chat'))
const Reviews = lazy(() => import('./pages/Reviews'))
const Warehouses = lazy(() => import('./pages/Warehouses'))
const Suppliers = lazy(() => import('./pages/Suppliers'))
const SupplierDetail = lazy(() => import('./pages/SupplierDetail'))
const Purchases = lazy(() => import('./pages/Purchases'))
const PurchaseDetail = lazy(() => import('./pages/PurchaseDetail'))
const PurchaseHistory = lazy(() => import('./pages/PurchaseHistory'))
const ReplenishmentPlanning = lazy(() => import('./pages/ReplenishmentPlanning'))
const PurchaseRequisitions = lazy(() => import('./pages/PurchaseRequisitions'))
const Mapping1688 = lazy(() => import('./pages/Mapping1688'))
const Receiving = lazy(() => import('./pages/Receiving'))
const ReceivingDetail = lazy(() => import('./pages/ReceivingDetail'))
const PurchaseRequisitionDetail = lazy(() => import('./pages/PurchaseRequisitionDetail'))
const Shipping = lazy(() => import('./pages/Shipping'))
const ShippingWorkbench = lazy(() => import('./pages/ShippingWorkbench'))
const ShippingProvider = lazy(() => import('./pages/ShippingProvider'))
const ShippingBatch = lazy(() => import('./pages/ShippingBatch'))
const PanelSiaran = lazy(() => import('./pages/PanelSiaran'))
const LiveSessionHistory = lazy(() => import('./pages/LiveSessionHistory'))
const LiveSessionNew = lazy(() => import('./pages/LiveSessionNew'))
const LiveSessionDetail = lazy(() => import('./pages/LiveSessionDetail'))
const PickupPublic = lazy(() => import('./pages/PickupPublic'))
const LiveDataUpload = lazy(() => import('./pages/LiveDataUpload'))
const Returns = lazy(() => import('./pages/Returns'))
const Refunds = lazy(() => import('./pages/Refunds'))
const Promotions = lazy(() => import('./pages/Promotions'))
const Campaigns = lazy(() => import('./pages/Campaigns'))
const Advertising = lazy(() => import('./pages/Advertising'))
const SalesAnalyticsDetail = lazy(() => import('./pages/SalesAnalyticsDetail'))
const ProductAnalytics = lazy(() => import('./pages/ProductAnalytics'))
const ProductTrendAnalysis = lazy(() => import('./pages/ProductTrendAnalysis'))
const ProductPerformance = lazy(() => import('./pages/ProductPerformance'))
const ProductColorPair = lazy(() => import('./pages/ProductColorPair'))
const HostCategoryLeaderboard = lazy(() => import('./pages/HostCategoryLeaderboard'))
const PerformanceDashboard = lazy(() => import('./pages/PerformanceDashboard'))
const HostPerformanceAnalytics = lazy(() => import('./pages/HostPerformanceAnalytics'))
const Heatmap = lazy(() => import('./pages/Heatmap'))
const PerformanceComparison = lazy(() => import('./pages/PerformanceComparison'))
const Transactions = lazy(() => import('./pages/Transactions'))
const Payouts = lazy(() => import('./pages/Payouts'))
const Fees = lazy(() => import('./pages/Fees'))
const Reports = lazy(() => import('./pages/Reports'))
const StoreProfile = lazy(() => import('./pages/StoreProfile'))
const WebsiteAnalytics = lazy(() => import('./pages/WebsiteAnalytics'))
const WebsiteHome = lazy(() => import('./pages/WebsiteHome'))
const WebsiteCategories = lazy(() => import('./pages/WebsiteCategories'))
const WebsiteHosts = lazy(() => import('./pages/WebsiteHosts'))
const WebsiteLive = lazy(() => import('./pages/WebsiteLive'))
const WebsiteContent = lazy(() => import('./pages/WebsiteContent'))
const ThemeCenter = lazy(() => import('./pages/ThemeCenter'))
const SeoSettings = lazy(() => import('./pages/SeoSettings'))
const WebsiteRequests = lazy(() => import('./pages/WebsiteRequests'))
const Members = lazy(() => import('./pages/Members'))
const StoreDesign = lazy(() => import('./pages/StoreDesign'))
const RolesMatrix = lazy(() => import('./pages/RolesMatrix'))
const Notifications = lazy(() => import('./pages/Notifications'))
const Integrations = lazy(() => import('./pages/Integrations'))
const AuditLog = lazy(() => import('./pages/AuditLog'))
const HostManagement = lazy(() => import('./pages/HostManagement'))
const Affiliates = lazy(() => import('./pages/Affiliates'))
const ShippingSettings = lazy(() => import('./pages/ShippingSettings'))
const TelegramSettings = lazy(() => import('./pages/TelegramSettings'))
const TikTokAccounts = lazy(() => import('./pages/TikTokAccounts'))
const TikTokAccountDetail = lazy(() => import('./pages/TikTokAccountDetail'))
const CekViews = lazy(() => import('./pages/CekViews'))
const CekViewsSettings = lazy(() => import('./pages/CekViewsSettings'))
const EmployeeList = lazy(() => import('./pages/EmployeeList'))
const ShiftSchedule = lazy(() => import('./pages/ShiftSchedule'))
const Payroll = lazy(() => import('./pages/Payroll'))
const BonusRanking = lazy(() => import('./pages/BonusRanking'))
const OpeningInventory = lazy(() => import('./pages/OpeningInventory'))

// `lock`: the page is an editor, so a view-only role gets it with every field and button disabled
// (components/EditLock.jsx). Pages that mix filters with actions are not locked as a whole; they hide
// their own edit controls with useCanEdit() instead.
function ProtectedRoute({ children, lock }) {
  const { user } = useAuth()
  if (!user) return <Navigate to="/login" replace />
  return <AppShell lock={lock}>{children}</AppShell>
}

function RequireAuth({ children }) {
  const { user } = useAuth()
  if (!user) return <Navigate to="/login" replace />
  return children
}

// Landing page after login / for "/" and the old "/dashboard": the Performance Dashboard replaces
// the former Dashboard, so roles that may view it go there; everyone else (e.g. CS, warehouse)
// lands on the first sidebar page their role can open.
const HOME_CANDIDATES = [
  ['performance_dashboard', '/analytics/performance-dashboard'], ['orders', '/orders'], ['shipping_workbench', '/shipping-workbench'],
  ['returns', '/returns'], ['inventory', '/inventory'], ['panel_siaran', '/panel-siaran'], ['products', '/products'],
  ['customers', '/customers'], ['suppliers', '/suppliers'], ['purchases', '/purchases'], ['reports', '/finance/reports'],
  ['host_performance_analytics', '/analytics/host-performance'], // a Host account lands on its own performance data
]

function HomeRedirect() {
  // the access map is already loaded once per login by AccessProvider (no second /my-access call)
  const { loaded, isSuperUser, access } = useAccess()
  if (!loaded) return <PageLoading />
  const ok = (key) => isSuperUser || !!access?.[key]
  const hit = HOME_CANDIDATES.find(([key]) => ok(key))
  const target = hit ? hit[1] : (ok('settings') ? '/settings' : '/analytics/performance-dashboard')
  return <Navigate to={target} replace />
}

function PageLoading() {
  return (
    <div className="min-h-screen flex items-center justify-center text-gray-400 text-sm">
      Loading...
    </div>
  )
}

export default function App() {
  const { user } = useAuth()

  return (
    <Suspense fallback={<PageLoading />}>
      <Routes>
        <Route path="/login" element={user ? <Navigate to="/dashboard" replace /> : <Login />} />
        <Route path="/forgot-password" element={<ForgotPassword />} />
        <Route path="/reset-password" element={<ResetPassword />} />
        <Route path="/accept-invite" element={<AcceptInvite />} />
        <Route path="/" element={<Navigate to={user ? '/dashboard' : '/login'} replace />} />
        <Route path="/pickup/:token" element={<PickupPublic />} />
        <Route path="/live-data-upload" element={<LiveDataUpload />} />

        <Route path="/dashboard" element={<RequireAuth><HomeRedirect /></RequireAuth>} />

        {/* Sales */}
        <Route path="/panel-siaran" element={<ProtectedRoute><PanelSiaran /></ProtectedRoute>} />
        <Route path="/panel-siaran/history" element={<ProtectedRoute><LiveSessionHistory /></ProtectedRoute>} />
        <Route path="/panel-siaran/new" element={<ProtectedRoute lock><LiveSessionNew /></ProtectedRoute>} />
        <Route path="/panel-siaran/:id" element={<ProtectedRoute lock><LiveSessionDetail /></ProtectedRoute>} />
        <Route path="/orders" element={<ProtectedRoute><Orders /></ProtectedRoute>} />
        <Route path="/orders/new" element={<ProtectedRoute lock><OrderCreate /></ProtectedRoute>} />
        <Route path="/orders/merge" element={<ProtectedRoute lock><MergeOrders /></ProtectedRoute>} />
        <Route path="/orders/:id" element={<ProtectedRoute lock><OrderDetail /></ProtectedRoute>} />
        <Route path="/customers" element={<ProtectedRoute><Customers /></ProtectedRoute>} />
        <Route path="/chat" element={<ProtectedRoute><Chat /></ProtectedRoute>} />
        <Route path="/reviews" element={<ProtectedRoute><Reviews /></ProtectedRoute>} />

        {/* Order print views: no sidebar chrome, still requires login */}
        <Route path="/orders/:id/print/:type" element={<RequireAuth><OrderPrint /></RequireAuth>} />
        <Route path="/orders/print/:type" element={<RequireAuth><OrderPrint /></RequireAuth>} />

        {/* Catalog */}
        <Route path="/products" element={<ProtectedRoute><Products /></ProtectedRoute>} />
        <Route path="/products/new" element={<ProtectedRoute lock><ProductForm /></ProtectedRoute>} />
        <Route path="/products/:id/edit" element={<ProtectedRoute lock><ProductForm /></ProtectedRoute>} />
        <Route path="/categories" element={<ProtectedRoute lock><Categories /></ProtectedRoute>} />
        <Route path="/colors" element={<ProtectedRoute lock><ColorManagement /></ProtectedRoute>} />
        <Route path="/inventory" element={<ProtectedRoute><Inventory /></ProtectedRoute>} />
        <Route path="/warehouses" element={<ProtectedRoute><Warehouses /></ProtectedRoute>} />
        <Route path="/suppliers" element={<ProtectedRoute><Suppliers /></ProtectedRoute>} />
        <Route path="/suppliers/:id" element={<ProtectedRoute lock><SupplierDetail /></ProtectedRoute>} />
        <Route path="/purchases" element={<ProtectedRoute><Purchases /></ProtectedRoute>} />
        <Route path="/purchases/history" element={<ProtectedRoute><PurchaseHistory /></ProtectedRoute>} />
        <Route path="/purchases/:id" element={<ProtectedRoute lock><PurchaseDetail /></ProtectedRoute>} />
        <Route path="/replenishment-planning" element={<ProtectedRoute><ReplenishmentPlanning /></ProtectedRoute>} />
        <Route path="/purchase-requisitions" element={<ProtectedRoute><PurchaseRequisitions /></ProtectedRoute>} />
        <Route path="/mapping-1688" element={<ProtectedRoute><Mapping1688 /></ProtectedRoute>} />
        <Route path="/receiving" element={<ProtectedRoute><Receiving /></ProtectedRoute>} />
        <Route path="/receiving/:id" element={<ProtectedRoute><ReceivingDetail /></ProtectedRoute>} />
        <Route path="/purchase-requisitions/:id" element={<ProtectedRoute lock><PurchaseRequisitionDetail /></ProtectedRoute>} />

        {/* Fulfillment */}
        <Route path="/shipping" element={<ProtectedRoute><Shipping /></ProtectedRoute>} />
        <Route path="/shipping-workbench" element={<ProtectedRoute><ShippingWorkbench /></ProtectedRoute>} />
        <Route path="/shipping-workbench/:slug" element={<ProtectedRoute><ShippingProvider /></ProtectedRoute>} />
        <Route path="/shipping-workbench/:slug/batches/:id" element={<ProtectedRoute lock><ShippingBatch /></ProtectedRoute>} />
        <Route path="/returns" element={<ProtectedRoute><Returns /></ProtectedRoute>} />
        <Route path="/refunds" element={<ProtectedRoute><Refunds /></ProtectedRoute>} />

        {/* Marketing */}
        <Route path="/promotions" element={<ProtectedRoute lock><Promotions /></ProtectedRoute>} />
        <Route path="/campaigns" element={<ProtectedRoute><Campaigns /></ProtectedRoute>} />
        <Route path="/advertising" element={<ProtectedRoute><Advertising /></ProtectedRoute>} />

        {/* Analytics */}
        <Route path="/analytics/sales" element={<ProtectedRoute><SalesAnalyticsDetail /></ProtectedRoute>} />
        <Route path="/analytics/products" element={<ProtectedRoute><ProductAnalytics /></ProtectedRoute>} />
        <Route path="/analytics/product-trend" element={<ProtectedRoute><ProductTrendAnalysis /></ProtectedRoute>} />
        <Route path="/analytics/product-performance" element={<ProtectedRoute><ProductPerformance /></ProtectedRoute>} />
        <Route path="/analytics/product-color-pair" element={<ProtectedRoute><ProductColorPair /></ProtectedRoute>} />
        <Route path="/analytics/host-category-leaderboard" element={<ProtectedRoute><HostCategoryLeaderboard /></ProtectedRoute>} />
        <Route path="/analytics/performance-dashboard" element={<ProtectedRoute><PerformanceDashboard /></ProtectedRoute>} />
        <Route path="/analytics/host-performance" element={<ProtectedRoute><HostPerformanceAnalytics /></ProtectedRoute>} />
        <Route path="/analytics/heatmap" element={<ProtectedRoute><Heatmap /></ProtectedRoute>} />
        <Route path="/analytics/performance-comparison" element={<ProtectedRoute><PerformanceComparison /></ProtectedRoute>} />
        <Route path="/profit" element={<ProtectedRoute><Profit /></ProtectedRoute>} />

        {/* Finance */}
        <Route path="/finance/transactions" element={<ProtectedRoute><Transactions /></ProtectedRoute>} />
        <Route path="/finance/payouts" element={<ProtectedRoute><Payouts /></ProtectedRoute>} />
        <Route path="/finance/fees" element={<ProtectedRoute><Fees /></ProtectedRoute>} />
        <Route path="/finance/reports" element={<ProtectedRoute><Reports /></ProtectedRoute>} />

        {/* Store */}
        <Route path="/store/profile" element={<ProtectedRoute lock><StoreProfile /></ProtectedRoute>} />
        <Route path="/analytics/website" element={<ProtectedRoute lock><WebsiteAnalytics /></ProtectedRoute>} />
        <Route path="/website/home" element={<ProtectedRoute lock><WebsiteHome /></ProtectedRoute>} />
        <Route path="/website/categories-layout" element={<ProtectedRoute lock><WebsiteCategories /></ProtectedRoute>} />
        <Route path="/website/hosts" element={<ProtectedRoute lock><WebsiteHosts /></ProtectedRoute>} />
        <Route path="/website/live" element={<ProtectedRoute lock><WebsiteLive /></ProtectedRoute>} />
        <Route path="/website/content" element={<ProtectedRoute lock><WebsiteContent /></ProtectedRoute>} />
        <Route path="/website/seo" element={<ProtectedRoute lock><SeoSettings /></ProtectedRoute>} />
        <Route path="/website/theme" element={<ProtectedRoute lock><ThemeCenter /></ProtectedRoute>} />
        <Route path="/website/members" element={<ProtectedRoute lock><Members /></ProtectedRoute>} />
        <Route path="/website/requests" element={<ProtectedRoute lock><WebsiteRequests /></ProtectedRoute>} />
        <Route path="/store/design" element={<ProtectedRoute><StoreDesign /></ProtectedRoute>} />
        <Route path="/store/team" element={<ProtectedRoute lock><RolesMatrix /></ProtectedRoute>} />

        {/* System */}
        <Route path="/system/notifications" element={<ProtectedRoute><Notifications /></ProtectedRoute>} />
        <Route path="/system/integrations" element={<ProtectedRoute><Integrations /></ProtectedRoute>} />
        <Route path="/system/roles" element={<ProtectedRoute lock><RolesMatrix /></ProtectedRoute>} />
        <Route path="/system/audit-logs" element={<ProtectedRoute><AuditLog /></ProtectedRoute>} />
        <Route path="/settings/telegram" element={<ProtectedRoute><TelegramSettings /></ProtectedRoute>} />
        <Route path="/opening-inventory" element={<ProtectedRoute><OpeningInventory /></ProtectedRoute>} />

        <Route path="/tiktok/accounts" element={<ProtectedRoute lock><TikTokAccounts /></ProtectedRoute>} />
        <Route path="/tiktok/accounts/:id" element={<ProtectedRoute lock><TikTokAccountDetail /></ProtectedRoute>} />
        <Route path="/tiktok/cek-views" element={<ProtectedRoute lock><CekViews /></ProtectedRoute>} />
        <Route path="/tiktok/cek-views/settings" element={<ProtectedRoute lock><CekViewsSettings /></ProtectedRoute>} />

        <Route path="/employee/list" element={<ProtectedRoute lock><EmployeeList /></ProtectedRoute>} />
        <Route path="/employee/shift-schedule" element={<ProtectedRoute lock><ShiftSchedule /></ProtectedRoute>} />
        <Route path="/employee/payroll" element={<ProtectedRoute lock><Payroll /></ProtectedRoute>} />
        <Route path="/employee/bonus-ranking" element={<ProtectedRoute lock><BonusRanking /></ProtectedRoute>} />

        <Route path="/hosts" element={<ProtectedRoute lock><HostManagement /></ProtectedRoute>} />
        <Route path="/affiliates" element={<ProtectedRoute lock><Affiliates /></ProtectedRoute>} />
        <Route path="/settings/shipping" element={<ProtectedRoute lock><ShippingSettings /></ProtectedRoute>} />
        <Route path="/settings" element={<ProtectedRoute lock><Settings /></ProtectedRoute>} />
      </Routes>
    </Suspense>
  )
}

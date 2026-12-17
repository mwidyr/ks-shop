package main

import (
	"context"
	"embed"
	"log"
	"net/http"
	"os"
	"sort"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/jackc/pgx/v5/pgxpool"

	"ordermgmt/internal/config"
	"ordermgmt/internal/db"
	"ordermgmt/internal/handlers"
	appmw "ordermgmt/internal/middleware"
	"ordermgmt/internal/telegram"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

const uploadDir = "uploads"

func main() {
	cfg := config.Load()

	pool, err := db.Connect(cfg.DatabaseURL)
	if err != nil {
		log.Fatal("failed to connect to database: ", err)
	}
	defer pool.Close()

	runMigrations(pool)

	if err := os.MkdirAll(uploadDir, 0755); err != nil {
		log.Fatal("failed to create upload dir: ", err)
	}

	r := chi.NewRouter()
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{"*"},
		AllowedMethods:   []string{"GET", "POST", "PATCH", "PUT", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-Lang"},
		AllowCredentials: false,
	}))
	// Responses are compressed (the product, customer and purchase lists are large JSON). Images and
	// other binary files are already compressed and are left alone.
	r.Use(middleware.Compress(5, "application/json", "text/plain", "text/csv", "text/html", "text/css", "application/javascript"))
	r.Use(appmw.RequestTiming(os.Getenv("REQUEST_LOG") == "1", 300*time.Millisecond))

	// Aggregate screens (dashboards, analytics, reports, replenishment) re-scan orders and items on every
	// request; their answers are kept for 30 seconds per user and URL, and dropped when an order or customer
	// changes (invalidateOrderCaches).
	reportCache := appmw.CacheResponses(30*time.Second, "report")

	authH := &handlers.AuthHandler{DB: pool, JWTSecret: cfg.JWTSecret, Cfg: cfg}
	productH := &handlers.ProductHandler{DB: pool}
	orderH := &handlers.OrderHandler{DB: pool}
	// Telegram celebration bot: one bot, token + chat ids managed on the Telegram Settings page
	// (Super Admin only). The token is encrypted at rest with TELEGRAM_ENCRYPTION_KEY, else JWT_SECRET.
	telegramSecret := os.Getenv("TELEGRAM_ENCRYPTION_KEY")
	if telegramSecret == "" {
		telegramSecret = cfg.JWTSecret
	}
	telegramStore := &telegram.Store{DB: pool, Secret: telegramSecret}
	telegramNotifier := telegram.NewNotifier(pool, telegramStore)
	orderH.OnOrderCreated = telegramNotifier.Kick
	go telegramNotifier.Run(context.Background(), time.Minute)
	telegramH := &handlers.TelegramHandler{DB: pool, Store: telegramStore}
	// CEK VIEWS: the voice reminder checks its schedule every 20 seconds (Asia/Jakarta)
	voiceReminder := &telegram.VoiceReminder{DB: pool, Store: telegramStore}
	go voiceReminder.Run(context.Background(), 20*time.Second)
	cekViewsH := &handlers.CekViewsHandler{DB: pool, Store: telegramStore, Voice: voiceReminder}
	tiktokH := &handlers.TikTokHandler{DB: pool}
	employeeH := &handlers.EmployeeHandler{DB: pool}
	telegramNotifier.DailyBonus = employeeH.DailyBonusEstimate
	orderMergeH := &handlers.OrderMergeHandler{DB: pool}
	promotionH := &handlers.PromotionHandler{DB: pool}
	shippingExportH := &handlers.ShippingExportHandler{DB: pool}
	shippingWBH := &handlers.ShippingWorkbenchHandler{DB: pool}
	cvsStoreH := &handlers.CvsStoreHandler{
		DB:         pool,
		MerchantID: cfg.ECPayLogisticsMerchantID,
		HashKey:    cfg.ECPayLogisticsHashKey,
		HashIV:     cfg.ECPayLogisticsHashIV,
		BaseURL:    cfg.ECPayLogisticsBaseURL,

		ScraperManaged: cfg.CvsSyncToken != "",
	}
	cvsSyncH := &handlers.CvsSyncHandler{DB: pool, Token: cfg.CvsSyncToken}
	if cfg.ECPayLogisticsEnv == "production" && cfg.ECPayLogisticsMerchantID == "" {
		log.Printf("ECPay logistics: ECPAY_LOGISTICS_ENV=production but no MerchantID/HashKey/HashIV set - CVS store-code validation is disabled until real credentials are provided")
	} else {
		log.Printf("ECPay logistics: env=%s base_url=%s merchant_id=%s", cfg.ECPayLogisticsEnv, cfg.ECPayLogisticsBaseURL, cfg.ECPayLogisticsMerchantID)
	}
	go runCvsStoreScheduler(cvsStoreH)
	rolePermH := &handlers.RolePermissionHandler{DB: pool}
	customerH := &handlers.CustomerHandler{DB: pool}
	dashboardH := &handlers.DashboardHandler{DB: pool}
	activityLogH := &handlers.ActivityLogHandler{DB: pool}
	supplierH := &handlers.SupplierHandler{DB: pool}
	purchaseH := &handlers.PurchaseHandler{DB: pool}
	purchaseRequisitionH := &handlers.PurchaseRequisitionHandler{DB: pool}
	receivingH := &handlers.ReceivingHandler{DB: pool}
	sourceH := &handlers.SupplierSourceHandler{DB: pool}
	mapping1688H := &handlers.Mapping1688Handler{DB: pool}
	openingInventoryH := &handlers.OpeningInventoryHandler{DB: pool}
	replenishmentH := &handlers.ReplenishmentHandler{DB: pool}
	hostH := &handlers.HostHandler{DB: pool}
	hostLocationH := &handlers.HostLocationHandler{DB: pool}
	returnH := &handlers.ReturnHandler{DB: pool}
	returnRecordH := &handlers.ReturnRecordHandler{DB: pool}
	returnRecordH.Notify = func(text string) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cfg := telegramStore.LoadConfig(ctx)
		token := telegramStore.Token(ctx)
		if !cfg.SendEnabled || cfg.GlobalChatID == "" || token == "" {
			log.Printf("return management notification (Telegram not sending): %s", text)
			return
		}
		if err := telegram.Send(ctx, token, cfg.GlobalChatID, text); err != nil {
			log.Printf("return management notification: %v", err)
		}
	}
	perfDashboardH := &handlers.PerformanceDashboardHandler{DB: pool}
	hostAnalyticsH := &handlers.HostAnalyticsHandler{DB: pool}
	perfComparisonH := &handlers.PerformanceComparisonHandler{DB: pool}
	heatmapH := &handlers.HeatmapHandler{DB: pool}
	pickupChainH := &handlers.PickupChainHandler{DB: pool}
	languageH := &handlers.LanguageHandler{DB: pool}
	storeH := &handlers.StorefrontHandler{DB: pool, JWTSecret: cfg.JWTSecret}
	memberAdminH := &handlers.MemberAdminHandler{DB: pool}
	memberH := &handlers.MemberHandler{DB: pool, Cfg: cfg, JWTSecret: cfg.JWTSecret}
	siteH := &handlers.SiteHandler{DB: pool}
	themeH := &handlers.ThemeHandler{DB: pool}
	siteAdminH := &handlers.SiteAdminHandler{DB: pool}
	webAnalyticsH := handlers.NewWebsiteAnalyticsHandler(pool)
	uploadH := &handlers.UploadHandler{
		UploadDir:           uploadDir,
		CloudinaryCloudName: cfg.CloudinaryCloudName,
		CloudinaryAPIKey:    cfg.CloudinaryAPIKey,
		CloudinaryAPISecret: cfg.CloudinaryAPISecret,
	}
	imageH := &handlers.ProductImageHandler{DB: pool}
	feesH := &handlers.FeeSettingsHandler{DB: pool}
	shippingSettingsH := &handlers.ShippingSettingsHandler{DB: pool}
	storeSettingsH := &handlers.StoreSettingsHandler{DB: pool}
	pickupLinkH := &handlers.PickupLinkHandler{DB: pool}
	categoryH := &handlers.CategoryHandler{DB: pool}
	colorH := &handlers.ColorHandler{DB: pool}
	reportsH := &handlers.ReportsHandler{DB: pool}
	userH := &handlers.UserHandler{DB: pool, Cfg: cfg}
	liveSessionH := &handlers.LiveSessionHandler{DB: pool}
	liveSessionScreenshotH := &handlers.LiveSessionScreenshotHandler{DB: pool}
	affiliateH := &handlers.AffiliateHandler{DB: pool}
	liveDataH := &handlers.LiveDataHandler{
		DB:                   pool,
		OpenAIAPIKey:         cfg.OpenAIAPIKey,
		OpenAIVisionModel:    cfg.OpenAIVisionModel,
		LiveDataAccessSecret: cfg.LiveDataAccessSecret,
	}

	// Any authenticated staff role may reach this outer gate; the real per-section
	// restriction happens per-route below via view()/edit() (backed by role_tab_access -
	// see internal/middleware/tabaccess.go). super_user always passes the tab check itself.
	// "host" is let in here but confined to its own performance data by HostScope below.
	allStaffRoles := []string{"sales", "spv", "management", "cs", "warehouse", "super_user", "host"}

	view := func(tab string) func(http.Handler) http.Handler { return appmw.RequireTabView(pool, tab) }
	viewAny := func(tabs ...string) func(http.Handler) http.Handler { return appmw.RequireAnyTabView(pool, tabs...) }
	edit := func(tab string) func(http.Handler) http.Handler { return appmw.RequireTabEdit(pool, tab) }

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":"ok"}`))
	})

	r.Handle("/uploads/*", http.StripPrefix("/uploads/", http.FileServer(http.Dir(uploadDir))))

	r.Route("/api", func(r chi.Router) {
		// Public
		r.Get("/store-settings", storeSettingsH.Get)
		r.Post("/auth/login", authH.Login)
		r.Post("/auth/otp/request", authH.RequestLoginOTP)
		r.Post("/auth/otp/verify", authH.VerifyLoginOTP)
		r.Post("/auth/forgot-password", authH.ForgotPassword)
		r.Post("/auth/reset-password", authH.ResetPassword)
		r.Post("/auth/accept-invite", authH.AcceptInvite)
		r.Get("/auth/tokens/{token}", authH.ValidateToken)
		r.Get("/public/pickup/{token}", pickupLinkH.PublicGet)

		// LIVE Data Upload (public, no-login wizard - replaces the client's old Google Form).
		// locations/hosts/upload reuse the same handlers the authenticated dashboard uses (they
		// do nothing permission-sensitive internally); verify-code is the only ungated entry
		// point, recognize/submit require the session token it issues (see live_data_recognition.go).
		r.Post("/public/live-data/verify-code", liveDataH.VerifyCode)
		r.Get("/public/live-data/locations", hostLocationH.List)
		r.Get("/public/live-data/hosts", hostH.List)
		r.Post("/public/live-data/upload", uploadH.UploadImage)
		r.Post("/public/live-data/recognize", liveDataH.Recognize)
		r.Post("/public/live-data/submit", liveDataH.Submit)

		// Customer website (ralulu.com): public catalog + guest checkout, see storefront.go.
		r.Get("/public/store/settings", storeH.Settings)
		r.Get("/public/store/categories", storeH.Categories)
		r.Get("/public/store/products", storeH.Products)
		r.Get("/public/store/products/{id}", storeH.Product)
		r.Get("/public/store/promotions", storeH.Promotions)
		r.Post("/public/store/quote", storeH.Quote)
		r.Post("/public/store/orders", storeH.CreateOrder)
		r.Get("/public/store/orders/track", storeH.Track)
		r.Post("/public/store/newsletter", storeH.Subscribe)
		// Website rebuild (ralulu design): home modules, hosts, live, style content, search, store search.
		r.Get("/public/store/home", siteH.Home)
		r.Get("/public/store/category-layout", siteH.CategoryLayout)
		r.Get("/public/store/category-tree", siteH.CategoryTree)
		r.Get("/public/store/hosts", siteH.Hosts)
		r.Get("/public/store/hosts/{slug}", siteH.Host)
		r.Get("/public/store/live", siteH.Live)
		r.Get("/public/store/cards", siteH.Cards)
		r.Get("/public/store/seo", siteH.SEO)
		r.Get("/public/store/seo-body", siteH.SEOBody)
		// Website accounts: email OTP, WhatsApp OTP (the member sends the code), inbound WhatsApp webhook.
		r.Post("/public/member/email/request", memberH.EmailRequest)
		r.Post("/public/member/email/verify", memberH.EmailVerify)
		r.Post("/public/member/login", memberH.Login)
		r.Post("/public/member/wa/start", memberH.WAStart)
		r.Get("/public/member/wa/status/{id}", memberH.WAStatus)
		r.Post("/internal/cvs-sync", cvsSyncH.Import) // bearer token (CVS_SYNC_TOKEN), called by the store-sync scraper
		r.Get("/webhooks/whatsapp", memberH.WebhookVerify)
		r.Post("/webhooks/whatsapp", memberH.Webhook)
		r.Route("/member", func(r chi.Router) {
			r.Use(memberH.MemberAuth)
			r.Get("/me", memberH.Me)
			r.Patch("/profile", memberH.UpdateProfile)
			r.Post("/password", memberH.ChangePassword)
			r.Get("/favorites", memberH.Favorites)
			r.Put("/favorites/{id}", memberH.SetFavorite)
			r.Get("/coupons", memberH.Coupons)
			r.Post("/coupons/claim", memberH.ClaimCoupon)
			r.Get("/orders", memberH.Orders)
			r.Get("/ledger", memberH.Ledger)
			r.Post("/sync", memberH.Sync)
		})
		r.Get("/public/store/products/{id}/reviews", siteH.ProductReviews)
		r.Post("/public/store/reviews", siteH.SubmitReview)
		r.Post("/public/store/upload", siteH.LimitedUpload(uploadH.UploadImage))
		r.Get("/public/store/sitemap.xml", siteH.Sitemap)
		r.Get("/public/store/robots.txt", siteH.Robots)
		r.Get("/public/store/content", siteH.ContentList)
		r.Get("/public/store/content/{slug}", siteH.ContentGet)
		r.Get("/public/store/search", siteH.Search)
		r.Get("/public/store/cvs/search", siteH.CvsSearch)
		r.Post("/public/store/coupons/claim", siteH.ClaimCoupon)
		r.Post("/public/store/restock-requests", siteH.RestockRequest)
		r.Post("/public/store/returns", siteH.ReturnRequest)
		r.Get("/public/store/whatsapp/order", siteH.WhatsAppOrder)
		r.Get("/theme/published", themeH.Published)
		r.Get("/theme/published.css", themeH.PublishedCSS)
		r.Get("/theme/preview/{token}", themeH.Preview)

		r.Group(func(r chi.Router) {
			r.Use(appmw.JWTAuth(cfg.JWTSecret))
			r.Use(appmw.RequireRole(allStaffRoles...))
			r.Use(appmw.HostScope(pool))

			r.Post("/auth/verify-password", authH.VerifyPassword)

			// Website management (home modules, WhatsApp / CS settings, public host profiles, style content).
			r.With(view("website_analytics")).Get("/analytics/website", webAnalyticsH.Report)
			r.With(view("website_home")).Get("/admin/home-modules", siteAdminH.HomeModules)
			r.With(edit("website_home")).Put("/admin/home-modules", siteAdminH.SaveHomeModules)
			r.With(view("website_home")).Get("/admin/home-banners", siteAdminH.HomeBanners)
			r.With(edit("website_home")).Put("/admin/home-banners", siteAdminH.SaveHomeBanners)
			r.With(view("website_home")).Get("/admin/announcement-bar", siteAdminH.AnnouncementBar)
			r.With(edit("website_home")).Put("/admin/announcement-bar/draft", siteAdminH.SaveAnnouncementBarDraft)
			r.With(appmw.RequireRole("super_user")).Post("/admin/announcement-bar/publish", siteAdminH.PublishAnnouncementBar)
			r.With(appmw.RequireRole("super_user")).Post("/admin/announcement-bar/rollback", siteAdminH.RollbackAnnouncementBar)
			r.With(view("website_categories")).Get("/admin/category-layout", siteAdminH.CategoryLayout)
			r.With(edit("website_categories")).Put("/admin/category-layout", siteAdminH.SaveCategoryLayout)
			r.With(edit("website_categories")).Patch("/admin/categories/{id}/cover", siteAdminH.SetCategoryCover)
			r.With(view("website_seo")).Get("/admin/seo-settings", siteAdminH.GetSEO)
			r.With(edit("website_seo")).Put("/admin/seo-settings", siteAdminH.SaveSEO)
			r.With(view("store_profile")).Get("/admin/site-settings", siteAdminH.GetSettings)
			r.With(edit("store_profile")).Patch("/admin/site-settings", siteAdminH.SaveSettings)
			r.With(view("store_profile")).Get("/admin/store-tutorial", siteAdminH.GetTutorial)
			r.With(edit("store_profile")).Put("/admin/store-tutorial", siteAdminH.SaveTutorial)
			r.With(view("website_hosts")).Get("/admin/site-hosts", siteAdminH.Hosts)
			r.With(view("website_hosts")).Get("/admin/site-hosts/{id}", siteAdminH.Host)
			r.With(edit("website_hosts")).Put("/admin/site-hosts/{id}", siteAdminH.SaveHost)
			// Global LIVE Settings: shift hours, location working days, each host's LIVE link, End LIVE.
			r.With(view("website_live")).Get("/admin/live/settings", siteAdminH.LiveSettings)
			r.With(edit("website_live")).Put("/admin/live/shifts/{shift}", siteAdminH.SaveLiveShift)
			r.With(edit("website_live")).Put("/admin/live/locations/{id}", siteAdminH.SaveLiveLocation)
			r.With(edit("website_live")).Put("/admin/live/hosts/{id}/url", siteAdminH.SaveLiveURL)
			r.With(edit("website_live")).Post("/admin/live/hosts/{id}/start", siteAdminH.StartLive)
			r.With(view("website_content")).Get("/admin/content", siteAdminH.ContentList)
			r.With(view("website_content")).Get("/admin/content/slug-check", siteAdminH.ContentSlugCheck)
			r.With(view("website_content")).Get("/admin/content/tags", siteAdminH.ContentTags)
			r.With(view("website_content")).Get("/admin/content-types", siteAdminH.ContentTypes)
			r.With(edit("website_content")).Post("/admin/content-types", siteAdminH.ContentTypeCreate)
			r.With(edit("website_content")).Put("/admin/content-types/{id}", siteAdminH.ContentTypeUpdate)
			r.With(edit("website_content")).Delete("/admin/content-types/{id}", siteAdminH.ContentTypeDelete)
			r.With(view("website_content")).Get("/admin/content-templates", siteAdminH.ContentTemplates)
			r.With(view("website_content")).Get("/admin/content-templates/{id}", siteAdminH.ContentTemplateGet)
			r.With(edit("website_content")).Post("/admin/content-templates", siteAdminH.ContentTemplateCreate)
			r.With(edit("website_content")).Put("/admin/content-templates/{id}", siteAdminH.ContentTemplateUpdate)
			r.With(edit("website_content")).Delete("/admin/content-templates/{id}", siteAdminH.ContentTemplateDelete)
			r.With(view("website_content")).Get("/admin/content/{id}", siteAdminH.ContentGet)
			r.With(edit("website_content")).Post("/admin/content", siteAdminH.ContentCreate)
			r.With(edit("website_content")).Put("/admin/content/{id}", siteAdminH.ContentUpdate)
			r.With(edit("website_content")).Delete("/admin/content/{id}", siteAdminH.ContentDelete)
			r.With(edit("website_content")).Delete("/admin/content/{id}/draft", siteAdminH.ContentDraftDiscard)
			r.With(view("products")).Get("/admin/product-site/{id}", siteAdminH.ProductSite)
			r.With(edit("products")).Put("/admin/product-site/{id}", siteAdminH.SaveProductSite)
			r.With(view("orders")).Get("/admin/restock-requests", siteAdminH.RestockRequests)
			r.With(edit("orders")).Post("/admin/restock-requests/{id}/notified", siteAdminH.MarkRestockNotified)
			r.With(view("orders")).Get("/admin/product-reviews", siteAdminH.AdminReviews)
			r.With(edit("orders")).Patch("/admin/product-reviews/{id}", siteAdminH.SetReviewStatus)
			r.With(view("orders")).Get("/admin/web-returns", siteAdminH.WebReturns)
			r.With(edit("orders")).Patch("/admin/web-returns/{id}", siteAdminH.SetWebReturnStatus)

			r.With(view("members")).Get("/admin/members", memberAdminH.List)
			r.With(view("members")).Get("/admin/members/{id}", memberAdminH.Detail)
			r.With(edit("members")).Post("/admin/members/{id}/adjust", memberAdminH.Adjust)
			r.With(edit("members")).Patch("/admin/members/{id}", memberAdminH.SetActive)
			r.With(view("members")).Get("/admin/reward-settings", memberAdminH.GetRewards)
			r.With(edit("members")).Put("/admin/reward-settings", memberAdminH.SaveRewards)

			// Theme & Appearance (Brand Admin): drafts, validation, atomic publish, versions.
			r.With(view("theme")).Get("/admin/theme/draft", themeH.GetDraft)
			r.With(edit("theme")).Put("/admin/theme/draft", themeH.PutDraft)
			r.With(view("theme")).Post("/admin/theme/validate", themeH.Validate)
			r.With(edit("theme")).Post("/admin/theme/preview-link", themeH.PreviewLink)
			r.With(edit("theme")).Post("/admin/theme/publish", themeH.Publish)
			r.With(view("theme")).Get("/admin/theme/versions", themeH.Versions)
			r.With(edit("theme")).Post("/admin/theme/versions/{id}/restore", themeH.Restore)
			r.With(view("theme")).Get("/admin/theme/presets", themeH.Presets)
			r.With(view("theme")).Get("/admin/theme/logo", siteAdminH.GetLogo)
			r.With(edit("theme")).Put("/admin/theme/logo", siteAdminH.SaveLogo)

			r.With(view("products")).Get("/products", productH.List)
			r.With(view("products")).Get("/products/{id}", productH.Detail)
			r.With(view("inventory")).Get("/inventory", productH.Inventory)
			r.With(edit("inventory")).Patch("/variants/{variantId}/stock", productH.UpdateVariantStock)
			r.With(edit("inventory")).Post("/inventory/3pl-import/preview", productH.TPLPreview)
			r.With(edit("inventory")).Post("/inventory/3pl-import/apply", productH.TPLApply)
			r.With(view("inventory")).Get("/inventory/history", productH.StockHistory)
			r.With(view("inventory")).Get("/inventory/value", productH.InventoryValue)
			r.With(edit("products")).Post("/products", productH.Create)
			r.With(edit("products")).Patch("/products/{id}", productH.Update)
			r.With(edit("products")).Patch("/products/{id}/active", productH.SetActive)
			r.With(edit("products")).Post("/products/{id}/variants", productH.CreateVariant)
			r.With(edit("products")).Patch("/products/{id}/variants/{variantId}", productH.UpdateVariant)
			r.With(edit("products")).Delete("/products/{id}/variants/{variantId}", productH.DeleteVariant)
			r.With(edit("products")).Delete("/products/{id}", productH.Delete)
			r.With(view("products")).Get("/products/{id}/purchase-rules", productH.GetPurchaseRules)
			r.With(edit("products")).Patch("/products/{id}/purchase-rules", productH.UpdatePurchaseRules)
			r.With(appmw.RequireRole("super_user")).Get("/products/sku-report", productH.SKUReport)
			r.With(view("products")).Get("/products/{id}/variant-suppliers", productH.ListVariantSuppliers)
			r.With(edit("products")).Put("/products/{id}/variant-suppliers", productH.SaveVariantSuppliers)
			r.With(view("products")).Get("/products/{id}/cost-history", productH.CostHistory)
			r.With(edit("products")).Post("/products/{id}/images", imageH.AddImage)
			r.With(edit("products")).Delete("/products/{id}/images/{imageId}", imageH.DeleteImage)
			r.With(edit("products")).Post("/uploads/image", uploadH.UploadImage)

			r.With(view("categories")).Get("/categories", categoryH.List)
			r.With(edit("categories")).Post("/categories", categoryH.Create)
			r.With(edit("categories")).Patch("/categories/{id}", categoryH.Update)
			r.With(edit("categories")).Post("/categories/{id}/merge", categoryH.Merge)
			r.With(edit("categories")).Delete("/categories/{id}", categoryH.Delete)

			r.With(view("colors")).Get("/colors", colorH.List)
			r.With(edit("colors")).Post("/colors", colorH.Create)
			r.With(edit("colors")).Patch("/colors/{id}", colorH.Update)
			r.With(edit("colors")).Post("/colors/{id}/merge", colorH.Merge)
			r.With(edit("colors")).Delete("/colors/{id}", colorH.Delete)

			r.With(view("orders")).Get("/pickup-stores/validate", cvsStoreH.ValidateStoreCode)
			r.With(view("orders")).Get("/orders/status-counts", orderH.StatusCounts)
			r.With(view("orders")).Get("/orders", orderH.List)
			r.With(view("orders")).Get("/orders/{id}", orderH.Detail)
			r.With(edit("orders")).Post("/orders", orderH.Create)
			r.With(edit("orders")).Patch("/orders/{id}/status", orderH.UpdateStatus)
			r.With(edit("orders")).Patch("/orders/{id}/notes", orderH.UpdateNotes)
			r.With(edit("orders")).Patch("/orders/{id}/keep-date", orderH.UpdateKeepDate)
			r.With(edit("orders")).Patch("/orders/{id}/pickup", orderH.UpdatePickup)
			r.With(edit("orders")).Put("/orders/{id}/promotions", orderH.UpdatePromotions)
			r.With(edit("orders")).Put("/orders/{id}", orderH.Edit)
			r.With(edit("orders")).Post("/orders/{id}/attachments", orderH.AddAttachment)
			r.With(edit("orders")).Delete("/orders/{id}/attachments/{attachmentId}", orderH.DeleteAttachment)
			r.With(edit("orders")).Post("/orders/{id}/split", orderH.Split)
			r.With(edit("shipping_workbench")).Post("/orders/{id}/return-received", orderH.ReturnReceived)
			r.With(view("promotions")).Get("/promotions", promotionH.List)
			r.With(edit("promotions")).Post("/promotions", promotionH.Create)
			r.With(edit("promotions")).Patch("/promotions/{id}", promotionH.Update)
			r.With(edit("promotions")).Delete("/promotions/{id}", promotionH.Delete)
			r.With(edit("orders")).Post("/promotions/validate", promotionH.Validate)
			r.With(view("promotions")).Get("/promotions/usage", promotionH.Usage)
			r.With(edit("orders")).Get("/promotions/available", promotionH.Available)
			r.With(viewAny("promotions", "orders")).Get("/promotion-purposes", promotionH.Purposes)
			r.With(edit("promotions")).Post("/promotion-purposes", promotionH.CreatePurpose)
			r.With(edit("promotions")).Put("/promotion-purposes/order", promotionH.ReorderPurposes)
			r.With(edit("promotions")).Patch("/promotion-purposes/{id}", promotionH.UpdatePurpose)
			r.With(viewAny("orders", "shipping_workbench")).Get("/orders/insufficient-stock", shippingWBH.InsufficientStock)
			r.With(view("orders")).Get("/orders/merge-suggestions", orderMergeH.Suggestions)
			r.With(view("orders")).Get("/orders/related-orders", orderMergeH.Related)
			r.With(edit("orders")).Post("/orders/merge-groups", orderMergeH.CreateGroup)
			r.With(edit("orders")).Delete("/orders/merge-groups/{id}", orderMergeH.DeleteGroup)
			r.With(view("orders")).Get("/orders/merge-groups/{id}", orderMergeH.GetGroup)
			r.With(edit("orders")).Put("/orders/merge-groups/{id}", orderMergeH.UpdateGroup)

			r.With(view("shipping_workbench")).Get("/shipping-workbench/eligible", shippingWBH.Eligible)
			r.With(view("shipping_workbench")).Get("/shipping-workbench/templates", shippingWBH.Templates)
			r.With(view("shipping_workbench")).Get("/shipping-workbench/templates/{provider}/file", shippingWBH.TemplateFile)
			r.With(edit("shipping_workbench")).Post("/shipping-workbench/templates/{provider}", shippingWBH.UploadTemplate)
			r.With(edit("shipping_workbench")).Post("/shipping-workbench/templates/{provider}/activate/{id}", shippingWBH.ActivateTemplate)
			r.With(edit("shipping_workbench")).Post("/shipping-workbench/batches", shippingWBH.CreateBatch)
			r.With(view("shipping_workbench")).Get("/shipping-workbench/batches", shippingWBH.ListBatches)
			r.With(view("shipping_workbench")).Get("/shipping-workbench/batches/{id}", shippingWBH.GetBatch)
			r.With(view("shipping_workbench")).Get("/shipping-workbench/batches/{id}/export-rows", shippingWBH.ExportRows)
			r.With(edit("shipping_workbench")).Post("/shipping-workbench/batches/{id}/exports", shippingWBH.RecordExport)
			r.With(edit("shipping_workbench")).Post("/shipping-workbench/batches/{id}/orders/{orderId}/confirm-failed", shippingWBH.ConfirmFailed)
			r.With(edit("shipping_workbench")).Post("/shipping-workbench/batches/{id}/orders/{orderId}/remove", shippingWBH.RemoveFromBatch)
			r.With(edit("shipping_workbench")).Post("/shipping-workbench/batches/{id}/remove-orders", shippingWBH.RemoveOrdersFromBatch)
			r.With(edit("shipping_workbench")).Post("/shipping-workbench/batches/{id}/expired/remove-all", shippingWBH.RemoveExpiredFromBatch)
			r.With(edit("shipping_workbench")).Post("/shipping-workbench/batches/{id}/confirm-all-failed", shippingWBH.ConfirmAllNotCreated)
			r.With(edit("shipping_workbench")).Post("/shipping-workbench/batches/{id}/bulk-complete", shippingWBH.BulkCompleteOrders)
			r.With(edit("shipping_workbench")).Post("/shipping-workbench/imports", shippingWBH.Import)
			r.With(edit("shipping_workbench")).Post("/shipping-workbench/issues/{id}/resolve", shippingWBH.ResolveIssue)
			r.With(view("shipping_workbench")).Get("/shipping-workbench/search", shippingWBH.Search)
			r.With(view("shipping_workbench")).Get("/shipping-workbench/overview", shippingWBH.Overview)
			r.With(view("shipping_workbench")).Get("/shipping-workbench/issues", shippingWBH.Issues)
			r.With(view("shipping_workbench")).Get("/shipping-workbench/expired", shippingWBH.Expired)
			r.With(view("shipping_workbench")).Get("/shipping-workbench/settings", shippingWBH.GetSettings)
			r.With(appmw.RequireRole("super_user")).Put("/shipping-workbench/settings", shippingWBH.UpdateSettings)
			r.With(edit("shipping")).Patch("/orders/{id}/tracking-number", shippingExportH.UpdateTrackingNumber)
			r.With(view("shipping")).Get("/pickup-links", pickupLinkH.List)
			r.With(edit("shipping")).Post("/pickup-links", pickupLinkH.Create)
			r.With(edit("shipping")).Patch("/pickup-links/{id}", pickupLinkH.Update)

			r.With(view("audit_logs")).Get("/activity-log", activityLogH.List)
			r.With(view("audit_logs")).Get("/cvs-sync/status", cvsSyncH.Status)

			r.With(view("dashboard"), reportCache).Get("/dashboard/summary", dashboardH.Summary)
			r.With(view("dashboard"), reportCache).Get("/dashboard/graph", dashboardH.Graph)
			r.With(view("dashboard"), reportCache).Get("/dashboard/host-ranking", dashboardH.HostRanking)
			r.With(view("dashboard"), reportCache).Get("/dashboard/top-products", dashboardH.TopProducts)
			r.With(view("profit"), reportCache).Get("/dashboard/profit", dashboardH.Profit)
			r.With(view("dashboard"), reportCache).Get("/dashboard/alerts", dashboardH.Alerts)

			r.With(viewAny("hosts", "orders")).Get("/hosts", hostH.List)
			r.With(edit("hosts")).Post("/hosts", hostH.Create)
			r.With(edit("hosts")).Patch("/hosts/{id}", hostH.Update)
			r.With(edit("hosts")).Delete("/hosts/{id}", hostH.Delete)

			// Location Tags (item 021) - managed from within the Host Management page,
			// so reuse the same "hosts" tab permission rather than a new tab.
			// TikTok Account Management + CEK VIEWS
			r.With(view("tiktok_accounts")).Get("/tiktok/structure", tiktokH.Structure)
			r.With(view("tiktok_accounts")).Get("/tiktok/accounts", tiktokH.List)
			r.With(view("tiktok_accounts")).Get("/tiktok/accounts/{id}", tiktokH.Detail)
			r.With(edit("tiktok_accounts")).Post("/tiktok/accounts", tiktokH.Create)
			r.With(edit("tiktok_accounts")).Put("/tiktok/accounts/{id}", tiktokH.Update)
			r.With(edit("tiktok_accounts")).Post("/tiktok/accounts/{id}/notes", tiktokH.AddNote)
			r.With(edit("tiktok_accounts")).Delete("/tiktok/accounts/{id}/notes/{noteId}", tiktokH.DeleteNote)
			r.With(edit("tiktok_accounts")).Post("/tiktok/devices", tiktokH.CreateDevice)
			r.With(edit("tiktok_accounts")).Put("/tiktok/devices/{id}", tiktokH.UpdateDevice)
			r.With(view("cek_views")).Get("/cek-views/portal/overview", cekViewsH.PortalOverview)
			r.With(view("cek_views")).Get("/cek-views/portal/hosts", cekViewsH.PortalHosts)
			r.With(edit("cek_views")).Post("/cek-views/submit", cekViewsH.Submit)
			r.With(view("cek_views_settings")).Get("/cek-views/assignments", cekViewsH.Assignments)
			r.With(edit("cek_views_settings")).Put("/cek-views/assignments", cekViewsH.SaveAssignments)
			r.With(view("cek_views_settings")).Get("/cek-views/voice", cekViewsH.GetVoice)
			r.With(edit("cek_views_settings")).Put("/cek-views/voice", cekViewsH.SaveVoice)
			r.With(edit("cek_views_settings")).Post("/cek-views/voice/file", cekViewsH.UploadVoice)
			r.With(view("cek_views_settings")).Get("/cek-views/voice/file", cekViewsH.VoiceFile)
			r.With(edit("cek_views_settings")).Post("/cek-views/voice/test", cekViewsH.TestVoice)
			r.With(view("cek_views_settings")).Get("/cek-views/telegram", cekViewsH.GetTelegram)
			r.With(edit("cek_views_settings")).Put("/cek-views/telegram", cekViewsH.SaveTelegram)
			r.With(edit("cek_views_settings")).Post("/cek-views/telegram/status", cekViewsH.TelegramStatus)
			r.With(edit("cek_views_settings")).Post("/cek-views/telegram/test", cekViewsH.TelegramTest)

			// EMPLOYEE: Employee List, Shift Schedule, Payroll, Bonus Ranking
			r.With(view("employee_list")).Get("/employee/meta", employeeH.Meta)
			r.With(view("employee_list")).Get("/employee/employees", employeeH.List)
			r.With(view("employee_list")).Get("/employee/employees/export", employeeH.Export)
			r.With(view("employee_list")).Get("/employee/employees/{id}", employeeH.Detail)
			r.With(edit("employee_list")).Post("/employee/employees", employeeH.Create)
			r.With(edit("employee_list")).Post("/employee/employees/import", employeeH.Import)
			r.With(edit("employee_list")).Put("/employee/employees/{id}", employeeH.Update)
			r.With(edit("employee_list")).Post("/employee/positions", employeeH.CreatePosition)
			r.With(edit("employee_list")).Put("/employee/positions/{id}", employeeH.RenamePosition)
			r.With(edit("employee_list")).Delete("/employee/positions/{id}", employeeH.DeletePosition)
			r.With(view("shift_schedule")).Get("/employee/schedule", employeeH.Schedule)
			r.With(view("shift_schedule")).Get("/employee/schedule-settings", employeeH.ScheduleSettings)
			r.With(edit("shift_schedule")).Put("/employee/schedule", employeeH.SaveSchedule)
			r.With(edit("shift_schedule")).Post("/employee/locations", employeeH.CreateLocation)
			r.With(edit("shift_schedule")).Put("/employee/locations/{id}", employeeH.UpdateLocation)
			r.With(edit("shift_schedule")).Post("/employee/attendance-statuses", employeeH.CreateStatus)
			r.With(edit("shift_schedule")).Put("/employee/attendance-statuses/{id}", employeeH.UpdateStatus)
			r.With(edit("shift_schedule")).Delete("/employee/attendance-statuses/{id}", employeeH.DeleteStatus)
			r.With(view("payroll")).Get("/payroll", employeeH.Payroll)
			r.With(view("payroll")).Get("/payroll/settings", employeeH.PayrollSettings)
			r.With(edit("payroll")).Put("/payroll/extra", employeeH.SaveExtra)
			r.With(edit("payroll")).Put("/payroll/paid", employeeH.SetPaid)
			r.With(edit("payroll")).Put("/payroll/transfer-fee", employeeH.SaveTransferFee)
			r.With(edit("payroll")).Put("/payroll/settings/salary", employeeH.SaveSalary)
			r.With(edit("payroll")).Put("/payroll/settings/bonus", employeeH.SaveBonusSettings)
			r.With(view("bonus_ranking")).Get("/bonus-ranking", employeeH.BonusRanking)

			r.With(view("hosts")).Get("/host-locations", hostLocationH.List)
			r.With(edit("hosts")).Post("/host-locations", hostLocationH.Create)
			r.With(edit("hosts")).Put("/host-locations/order", hostLocationH.Reorder)
			r.With(edit("hosts")).Patch("/host-locations/{id}", hostLocationH.Update)
			r.With(edit("hosts")).Delete("/host-locations/{id}", hostLocationH.Delete)

			// Affiliates (Sales Channel Attribution, items 040-045) - same minimal reference-list
			// pattern as Location Tags above, own tab_key (migration 069).
			r.With(viewAny("affiliates", "orders")).Get("/affiliates", affiliateH.List)
			r.With(edit("affiliates")).Post("/affiliates", affiliateH.Create)
			r.With(edit("affiliates")).Patch("/affiliates/{id}", affiliateH.Update)
			r.With(edit("affiliates")).Delete("/affiliates/{id}", affiliateH.Delete)

			r.Get("/pickup-chains", pickupChainH.List) // default fee (target_fee) is read by every role
			r.With(edit("shipping_settings")).Post("/pickup-chains", pickupChainH.Create)
			r.With(edit("shipping_settings")).Patch("/pickup-chains/{id}", pickupChainH.Update)
			r.With(edit("shipping_settings")).Delete("/pickup-chains/{id}", pickupChainH.Delete)

			// Languages for the per-language product names (reference data: any staff can read it,
			// the Settings tab edits it).
			r.Get("/languages", languageH.List)
			r.With(edit("settings")).Post("/languages", languageH.Create)
			r.With(edit("settings")).Patch("/languages/{code}", languageH.Update)
			// Read-only for every signed-in role: the order form seeds its default shipping fee from
			// this, and a role without the Shipping Settings tab used to get 403 and see 0. Only
			// editing (PATCH below) needs the shipping_settings permission.
			r.Get("/settings/shipping", shippingSettingsH.Get)
			r.With(edit("shipping_settings")).Patch("/settings/shipping", shippingSettingsH.Update)
			r.With(edit("store_profile")).Patch("/store-settings", storeSettingsH.Update)
			r.With(view("store_profile")).Get("/store-settings/website-launch", storeSettingsH.GetWebsiteLaunch)
			r.With(edit("store_profile")).Patch("/store-settings/website-launch", storeSettingsH.UpdateWebsiteLaunch)

			r.With(view("suppliers")).Get("/suppliers", supplierH.List)
			r.With(view("suppliers")).Get("/suppliers/{id}", supplierH.Detail)
			r.With(edit("suppliers")).Post("/suppliers", supplierH.Create)
			r.With(edit("suppliers")).Patch("/suppliers/{id}", supplierH.Update)
			r.With(edit("suppliers")).Delete("/suppliers/{id}", supplierH.Delete)
			r.With(edit("suppliers")).Post("/suppliers/{id}/contacts", supplierH.CreateContact)
			r.With(edit("suppliers")).Delete("/suppliers/{id}/contacts/{contactId}", supplierH.DeleteContact)
			r.With(edit("suppliers")).Post("/suppliers/{id}/notes", supplierH.CreateNote)
			r.With(edit("suppliers")).Post("/suppliers/{id}/price-references", supplierH.CreatePriceReference)
			r.With(edit("suppliers")).Delete("/suppliers/{id}/price-references/{priceRefId}", supplierH.DeletePriceReference)

			r.With(view("purchases")).Get("/purchases/history", purchaseH.History)
			r.With(view("purchases")).Get("/purchases", purchaseH.List)
			r.With(view("purchases")).Get("/purchases/{id}", purchaseH.Detail)
			r.With(edit("purchases")).Post("/purchases", purchaseH.Create)
			r.With(edit("purchases")).Patch("/purchases/{id}", purchaseH.Update)
			r.With(edit("purchases")).Patch("/purchases/{id}/status", purchaseH.UpdateStatus)
			r.With(edit("purchases")).Delete("/purchases/{id}", purchaseH.Delete)

			// Receiving Workbench: the 3PL receives per TW tracking number. The 3PL role has this tab only (no purchases,
			// no purchase_requisitions), so cost never reaches it. Tracking numbers are edited by hand from the PO page.
			// Supplier Sources (Supplier Profile dropdown; the requisition's "New" popup reads them too)
			r.With(view("suppliers")).Get("/supplier-sources", sourceH.List)
			r.With(view("purchase_requisitions")).Get("/purchase-requisitions/sources", sourceH.List)
			r.With(edit("suppliers")).Post("/supplier-sources", sourceH.Create)
			r.With(edit("suppliers")).Delete("/supplier-sources/{id}", sourceH.Delete)

			// 1688 bulk ordering: SKU mapping page, shared shipping information, requisition export / import
			r.With(view("mapping_1688")).Get("/mapping-1688/shipping", mapping1688H.GetShipping)
			r.With(edit("mapping_1688")).Put("/mapping-1688/shipping", mapping1688H.SaveShipping)
			r.With(view("mapping_1688")).Get("/mapping-1688/products", mapping1688H.Products)
			r.With(view("mapping_1688")).Get("/mapping-1688/products/{id}/skus", mapping1688H.SKUs)
			r.With(edit("mapping_1688")).Put("/mapping-1688/products/{id}/skus", mapping1688H.SaveSKUs)
			r.With(view("purchase_requisitions")).Get("/purchase-requisitions/shipping-1688", mapping1688H.GetShipping)
			r.With(edit("purchase_requisitions")).Put("/purchase-requisitions/shipping-1688", mapping1688H.SaveShipping)
			r.With(view("purchase_requisitions")).Get("/purchase-requisitions/{id}/export-1688", mapping1688H.ExportData)
			r.With(edit("purchase_requisitions")).Post("/purchase-requisitions/{id}/import-1688", mapping1688H.ImportResults)

			r.With(view("receiving")).Get("/receiving", receivingH.List)
			r.With(view("receiving")).Get("/receiving/{id}", receivingH.Detail)
			r.With(view("receiving")).Get("/receiving/{id}/export", receivingH.ExportRows)
			r.With(edit("receiving")).Post("/receiving/{id}/exported", receivingH.MarkExported)
			r.With(edit("receiving")).Post("/receiving/{id}/purchases/{purchaseId}/save", receivingH.SaveReceiving)
			r.With(edit("receiving")).Post("/receiving/{id}/purchases/{purchaseId}/confirm", receivingH.ConfirmReceiving)
			r.With(edit("receiving"), appmw.RequireRole("super_user")).Post("/receiving/{id}/purchases/{purchaseId}/reopen", receivingH.ReopenReceiving)
			r.With(edit("receiving")).Post("/receiving/import/cn", receivingH.ImportCN)
			r.With(edit("receiving")).Post("/receiving/import/tw", receivingH.ImportTW)
			r.With(edit("purchases")).Post("/purchases/{id}/supplier-reshipment", receivingH.SupplierReshipment)
			r.With(edit("purchases")).Post("/purchases/{id}/close-order", receivingH.CloseOrder)
			r.With(view("purchases")).Get("/receiving/purchases/{id}/tracking", receivingH.PurchaseTracking)
			r.With(edit("purchases")).Post("/receiving/purchases/{id}/cn", receivingH.AddCN)
			r.With(edit("purchases")).Delete("/receiving/purchases/{id}/cn/{pkgId}", receivingH.RemoveCN)
			r.With(edit("purchases")).Patch("/receiving/packages/{id}/cn", receivingH.RenameCN)
			r.With(edit("purchases")).Patch("/receiving/packages/{id}/tw", receivingH.SetTW)
			// the same tracking editing from the Purchase Requisition page (its own tab permission)
			r.With(view("purchase_requisitions")).Get("/purchase-requisitions/purchases/{id}/tracking", receivingH.PurchaseTracking)
			r.With(edit("purchase_requisitions")).Post("/purchase-requisitions/purchases/{id}/cn", receivingH.AddCN)
			r.With(edit("purchase_requisitions")).Delete("/purchase-requisitions/purchases/{id}/cn/{pkgId}", receivingH.RemoveCN)
			r.With(edit("purchase_requisitions")).Patch("/purchase-requisitions/packages/{id}/cn", receivingH.RenameCN)
			r.With(edit("purchase_requisitions")).Patch("/purchase-requisitions/packages/{id}/tw", receivingH.SetTW)

			r.With(view("replenishment_planning"), reportCache).Get("/replenishment", replenishmentH.List)
			r.With(view("replenishment_planning")).Get("/replenishment/settings", replenishmentH.GetSettings)
			r.With(edit("replenishment_planning")).Put("/replenishment/settings", replenishmentH.UpdateSettings)

			// Purchase Requisition (Purchase Requisition & Procurement Workflow PDF) - reuses the
			// 'purchases' tab_key, same domain/permission scope as Purchase Orders.
			r.With(view("purchase_requisitions")).Get("/purchase-requisitions", purchaseRequisitionH.List)
			r.With(view("purchase_requisitions")).Get("/purchase-requisitions/{id}", purchaseRequisitionH.Detail)
			r.With(edit("purchase_requisitions")).Post("/purchase-requisitions", purchaseRequisitionH.Create)
			r.With(edit("purchase_requisitions")).Patch("/purchase-requisitions/{id}", purchaseRequisitionH.UpdateRequisition)
			r.With(edit("purchase_requisitions")).Delete("/purchase-requisitions/{id}", purchaseRequisitionH.Delete)
			r.With(edit("purchase_requisitions")).Post("/purchase-requisitions/{id}/items", purchaseRequisitionH.AddItem)
			r.With(edit("purchase_requisitions")).Delete("/purchase-requisitions/items/{itemId}", purchaseRequisitionH.RemoveItem)
			r.With(edit("purchase_requisitions")).Patch("/purchase-requisitions/items/{itemId}/planned-qty", purchaseRequisitionH.UpdateItemQty)
			r.With(edit("purchase_requisitions")).Patch("/purchase-requisitions/items/{itemId}/supplier", purchaseRequisitionH.ChangeItemSupplier)
			r.With(edit("purchase_requisitions")).Patch("/purchase-requisitions/supplier-groups/{supplierGroupId}", purchaseRequisitionH.UpdateSupplierGroup)
			r.With(edit("purchase_requisitions")).Post("/purchase-requisitions/{id}/confirm-order", purchaseRequisitionH.ConfirmOrder)
			r.With(edit("purchase_requisitions")).Post("/purchase-requisitions/supplier-groups/{supplierGroupId}/notes", purchaseRequisitionH.AddGroupNote)
			r.With(edit("purchase_requisitions")).Patch("/purchase-requisitions/notes/{noteId}", purchaseRequisitionH.UpdateGroupNote)
			r.With(edit("purchase_requisitions")).Delete("/purchase-requisitions/notes/{noteId}", purchaseRequisitionH.DeleteGroupNote)

			r.With(view("customers")).Get("/customers", customerH.Search)
			r.With(edit("customers")).Post("/customers", customerH.Create)
			r.With(view("customers")).Get("/customers/stats", customerH.Stats)
			r.With(view("customers")).Get("/customers/{id}/detail", customerH.Detail)
			r.With(edit("customers")).Patch("/customers/{id}/labels", customerH.SetLabel)
			r.With(edit("customers")).Post("/customers/{id}/notes", customerH.AddNote)
			r.With(edit("customers")).Patch("/customers/notes/{noteId}", customerH.UpdateNote)
			r.With(edit("customers")).Delete("/customers/notes/{noteId}", customerH.DeleteNote)
			r.With(edit("customers")).Delete("/customers/{id}", customerH.Delete)

			r.With(view("fees")).Get("/settings/fees", feesH.Get)
			r.With(edit("fees")).Patch("/settings/fees", feesH.Update)

			r.With(view("reports"), reportCache).Get("/reports/products", reportsH.Products)
			r.With(view("reports"), reportCache).Get("/reports/orders", reportsH.Orders)
			r.With(view("product_analytics"), reportCache).Get("/reports/product-analysis", reportsH.ProductAnalysis)
			r.With(view("product_trend"), reportCache).Get("/reports/product-trend", reportsH.ProductTrend)
			r.With(view("product_performance"), reportCache).Get("/reports/product-performance", reportsH.ProductPerformance)
			r.With(view("product_color_pair"), reportCache).Get("/reports/product-color-pair", reportsH.ProductColorPair)
			r.With(viewAny("product_performance", "product_color_pair", "product_analytics", "product_trend")).Get("/reports/product-options", reportsH.ProductOptions)
			r.With(view("host_category_leaderboard"), reportCache).Get("/reports/host-category-leaderboard", reportsH.HostCategoryLeaderboard)

			r.With(view("panel_siaran")).Get("/live-sessions", liveSessionH.List)
			r.With(edit("panel_siaran")).Post("/live-sessions", liveSessionH.Create)
			r.With(view("panel_siaran")).Get("/live-sessions/upload-history", liveSessionH.UploadHistory)
			r.With(view("panel_siaran")).Get("/live-sessions/{id}", liveSessionH.Detail)
			r.With(edit("panel_siaran")).Patch("/live-sessions/{id}", liveSessionH.Update)
			r.With(edit("panel_siaran")).Patch("/live-sessions/{id}/go-live", liveSessionH.GoLive)
			r.With(edit("panel_siaran")).Patch("/live-sessions/{id}/end", liveSessionH.End)
			r.With(edit("panel_siaran")).Post("/live-sessions/{id}/products", liveSessionH.AddProduct)
			r.With(edit("panel_siaran")).Delete("/live-sessions/{id}/products/{productId}", liveSessionH.RemoveProduct)
			r.With(edit("panel_siaran")).Patch("/live-sessions/{id}/live-data", liveSessionH.SubmitLiveData)
			r.With(view("panel_siaran")).Get("/live-sessions/{id}/screenshots", liveSessionScreenshotH.List)
			r.With(view("panel_siaran")).Get("/live-data-upload/current-code", liveDataH.CurrentCode)
			r.With(edit("panel_siaran")).Post("/live-sessions/{id}/screenshots", liveSessionScreenshotH.Create)
			r.With(edit("panel_siaran")).Delete("/live-sessions/{id}/screenshots/{screenshotId}", liveSessionScreenshotH.Delete)

			r.With(view("returns")).Get("/returns", returnH.List)
			r.With(edit("returns")).Post("/returns", returnH.Create)
			r.With(edit("returns")).Patch("/returns/{id}/approve", returnH.Approve)
			r.With(edit("returns")).Patch("/returns/{id}/reject", returnH.Reject)

			// Return Management: 3PL return Excel import, Pending Exceptions and Return History.
			r.With(view("returns")).Get("/return-records/summary", returnRecordH.Summary)
			r.With(view("returns")).Get("/return-records", returnRecordH.List)
			r.With(view("returns")).Get("/return-records/{id}", returnRecordH.Get)
			r.With(edit("returns")).Post("/return-records/import", returnRecordH.Import)
			r.With(edit("returns")).Patch("/return-records/{id}/order", returnRecordH.ChooseOrder)
			r.With(edit("returns")).Post("/return-records/{id}/resolve", returnRecordH.Resolve)

			r.With(view("performance_dashboard"), reportCache).Get("/performance-dashboard/summary", perfDashboardH.Summary)
			r.With(view("performance_dashboard"), reportCache).Get("/performance-dashboard/host-ranking", perfDashboardH.HostRanking)
			r.With(view("performance_dashboard"), reportCache).Get("/performance-dashboard/performance-data", perfDashboardH.PerformanceData)

			r.With(view("host_performance_analytics"), reportCache).Get("/host-analytics/lifetime", hostAnalyticsH.Lifetime)
			r.With(view("host_performance_analytics"), reportCache).Get("/host-analytics/summary", hostAnalyticsH.Summary)
			r.With(view("host_performance_analytics"), reportCache).Get("/host-analytics/period-summary", hostAnalyticsH.PeriodSummary)
			r.With(view("host_performance_analytics"), reportCache).Get("/host-analytics/sales-distribution", hostAnalyticsH.SalesDistribution)
			r.With(view("performance_comparison"), reportCache).Get("/performance-comparison/location-shift", perfComparisonH.LocationShift)
			r.With(view("performance_comparison"), reportCache).Get("/performance-comparison/custom", perfComparisonH.Custom)
			// Host Summary on the Performance Comparison page: the same per-host LIVE-day / daily-QTY distribution as the
			// Host Analytics heatmap, under this page's own permission
			r.With(view("performance_comparison"), reportCache).Get("/performance-comparison/host-summary", hostAnalyticsH.SalesDistribution)
			r.With(view("host_performance_analytics"), reportCache).Get("/host-analytics/historical-best", hostAnalyticsH.HistoricalBest)
			r.With(view("host_performance_analytics"), reportCache).Get("/host-analytics/performance-data", hostAnalyticsH.PerformanceData)

			// FIFO go-live, Initial Inventory Setup (#132): Super Admin only.
			r.Route("/opening-inventory", func(r chi.Router) {
				r.Use(appmw.RequireRole("super_user"))
				r.Get("/imports", openingInventoryH.List)
				r.Get("/imports/{id}", openingInventoryH.Detail)
				r.Post("/imports", openingInventoryH.Create)
				r.Post("/imports/{id}/approve", openingInventoryH.Approve)
				r.Post("/imports/{id}/reject", openingInventoryH.Reject)
			})

			// Telegram Settings: Super Admin only (no tab permission, nobody else can be granted it).
			r.Route("/telegram", func(r chi.Router) {
				r.Use(appmw.RequireRole("super_user"))
				r.Get("/settings", telegramH.Get)
				r.Put("/settings", telegramH.Save)
				r.Post("/status", telegramH.Status)
				r.Post("/test-message", telegramH.TestMessage)
				r.Post("/test-notification", telegramH.TestNotification)
			})

			r.With(view("heatmap"), reportCache).Get("/heatmap/summary", heatmapH.Summary)
			r.With(view("heatmap"), reportCache).Get("/heatmap/grid", heatmapH.Grid)
			r.With(view("heatmap"), reportCache).Get("/heatmap/cell-detail", heatmapH.CellDetail)

			// Staff & permission management: no configurable role is seeded with edit access to
			// the "roles" tab (see 036_role_tab_access.sql), so only super_user's bypass reaches
			// the write endpoints - matches the previous superUserOnly-only behavior exactly.
			r.With(view("roles")).Get("/users", userH.List)
			r.With(edit("roles")).Post("/users", userH.Create)
			r.With(edit("roles")).Patch("/users/{id}", userH.Update)
			r.With(edit("roles")).Post("/users/{id}/resend-invite", userH.ResendInvite)
			r.With(edit("roles")).Post("/users/{id}/set-password", userH.SetPassword)
			r.With(edit("roles")).Delete("/users/{id}", userH.Delete)
			r.Get("/my-access", rolePermH.MyAccess)
			r.With(view("roles")).Get("/tabs", rolePermH.Tabs)
			r.With(view("roles")).Get("/role-tab-access", rolePermH.Matrix)
			r.With(edit("roles")).Put("/role-tab-access", rolePermH.UpdateMatrix)
		})
	})

	log.Println("server listening on port", cfg.Port)
	if err := http.ListenAndServe(":"+cfg.Port, r); err != nil {
		log.Fatal(err)
	}
}

// runCvsStoreScheduler keeps the cvs_stores cache warm: refreshes immediately on startup (so a
// fresh deploy has real data right away instead of an empty table waiting for the first user to
// type a store code), then once every 24h after that - matching ValidateStoreCode's own 24h
// staleness window, which stays in place as a lazy fallback.
func runCvsStoreScheduler(h *handlers.CvsStoreHandler) {
	if h.ScraperManaged {
		log.Printf("CVS store cache scheduler: store sync scraper owns cvs_stores (CVS_SYNC_TOKEN set), ECPay refresh disabled")
		return
	}
	if !h.Configured() {
		log.Printf("CVS store cache scheduler: ECPay not configured, skipping automatic refresh")
		return
	}
	refresh := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if err := h.RefreshAll(ctx); err != nil {
			log.Printf("CVS store cache refresh failed: %v", err)
		} else {
			log.Printf("CVS store cache refreshed")
		}
	}
	refresh()
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for range ticker.C {
		refresh()
	}
}

// runMigrations executes embedded .sql files in filename order, tracked via schema_migrations table.
func runMigrations(pool *pgxpool.Pool) {
	ctx := context.Background()

	_, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`)
	if err != nil {
		log.Fatal("failed to create schema_migrations table: ", err)
	}

	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		log.Fatal("failed to read migrations dir: ", err)
	}

	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)

	for _, name := range names {
		var exists bool
		pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name=$1)`, name).Scan(&exists)
		if exists {
			continue
		}

		content, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			log.Fatal("failed to read migration file ", name, ": ", err)
		}

		log.Println("applying migration:", name)
		if _, err := pool.Exec(ctx, string(content)); err != nil {
			log.Fatal("migration failed (", name, "): ", err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO schema_migrations (name) VALUES ($1)`, name); err != nil {
			log.Fatal("failed to record migration: ", err)
		}
	}
	log.Println("migrations up to date")
}

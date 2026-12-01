package handler

import (
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/lifei6671/plaindoc/apps/server/internal/config"
	"github.com/lifei6671/plaindoc/apps/server/internal/server/view"
	"github.com/lifei6671/plaindoc/apps/server/internal/service"
)

type homeHandler struct {
	authService       *service.AuthService
	homeService       *service.HomeService
	homeSearchService *service.HomeSearchService
	searchConfig      *service.SearchConfigService
	collaboration     *service.WorkspaceCollaborationService
	webOrigin         string
}

const exploreAllCategoryRouteToken = "all"
const seoTitleSuffix = config.ProductName + " - 一个适合中小团队文档在线管理系统"

type homeViewerIdentity struct {
	UserID        string
	Name          string
	Email         string
	AvatarURL     string
	Authenticated bool
}

// NewHomeHandler 创建首页/分类页 SSR 处理器。
func NewHomeHandler(
	authService *service.AuthService,
	homeService *service.HomeService,
	homeSearchService *service.HomeSearchService,
	searchConfigService *service.SearchConfigService,
	collaboration *service.WorkspaceCollaborationService,
	webOrigin string,
) *homeHandler {
	return &homeHandler{
		authService:       authService,
		homeService:       homeService,
		homeSearchService: homeSearchService,
		searchConfig:      searchConfigService,
		collaboration:     collaboration,
		webOrigin:         normalizeWebOrigin(webOrigin),
	}
}

// Home 渲染首页（左侧分类 + 可见空间列表）。
func (h *homeHandler) Home(c *gin.Context) {
	h.renderPage(c, false)
}

// APIDocs serves the official API reference without requiring an authenticated session.
func (h *homeHandler) APIDocs(c *gin.Context) {
	body, err := view.RenderAPIDocsPage(h.webOrigin + "/admin/profile")
	if err != nil {
		setRequestErrmsg(c, err, "渲染 API 文档失败")
		c.String(http.StatusInternalServerError, "暂时无法加载 API 文档")
		return
	}
	c.Header("Cache-Control", "public, max-age=300")
	c.Data(http.StatusOK, "text/html; charset=utf-8", body)
}

// CreateSpace handles the homepage dialog's form submission.
func (h *homeHandler) CreateSpace(c *gin.Context) {
	viewer := h.resolveOptionalViewerIdentity(c)
	if !viewer.Authenticated {
		c.Redirect(http.StatusSeeOther, h.webOrigin+"/login")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	name, valid := normalizeWorkspaceSpaceName(c.PostForm("name"))
	if !valid {
		c.Redirect(http.StatusSeeOther, "/?spaceCreationError=name")
		return
	}

	space, documentID, err := h.collaboration.CreateSpace(c.Request.Context(), viewer.UserID, name)
	if err != nil {
		setRequestErrmsg(c, err, "创建空间失败")
		c.Redirect(http.StatusSeeOther, "/?spaceCreationError=server")
		return
	}
	c.Redirect(http.StatusSeeOther, "/r/"+url.PathEscape(space.SpaceID)+"/"+url.PathEscape(documentID))
}

func spaceCreationError(code string) string {
	switch code {
	case "name":
		return "请输入 1 至 64 个字符的空间名称。"
	case "server":
		return "空间创建失败，请重试。"
	default:
		return ""
	}
}

// Explore 渲染分类页（顶部分类导航 + 分类空间列表）。
func (h *homeHandler) Explore(c *gin.Context) {
	h.renderPage(c, true)
}

// Search 渲染首页全文检索落地页。
func (h *homeHandler) Search(c *gin.Context) {
	if h == nil || h.homeService == nil {
		renderHomeFallback(c)
		return
	}

	viewerIdentity := h.resolveOptionalViewerIdentity(c)
	searchEnabled := h.searchConfig.IsEnabled(c.Request.Context())

	categoryRecord, err := h.homeService.GetPage(c.Request.Context(), service.HomepageQueryInput{
		ViewerUserID: viewerIdentity.UserID,
		Page:         1,
		PageSize:     1,
	})
	if err != nil {
		slog.Error("获取首页数据失败", "errmsg", err)
		renderHomeFallback(c)
		return
	}

	keyword := strings.TrimSpace(c.Query("q"))
	page := parsePositiveInt(c.Query("page"), 1)
	pageSize := parsePositiveInt(c.Query("pageSize"), 20)
	if page-1 > math.MaxInt/pageSize {
		page = 1
	}
	searchResult := service.HomeSearchPageRecord{
		Keyword:  keyword,
		Page:     page,
		PageSize: pageSize,
	}
	if searchEnabled && h.homeSearchService != nil && keyword != "" {
		result, searchErr := h.homeSearchService.Search(c.Request.Context(), service.HomeSearchInput{
			ViewerUserID: viewerIdentity.UserID,
			Keyword:      keyword,
			Page:         page,
			PageSize:     pageSize,
		})
		if searchErr != nil {
			slog.Error("全文检索失败", "errmsg", searchErr)
			renderHomeFallback(c)
			return
		}
		searchResult = result
	}

	c.Header("Cache-Control", "private, no-store, max-age=0")
	appendVaryHeader(c, "Authorization")
	appendVaryHeader(c, "Cookie")

	var searchPageCount int64
	var previousPageURL, nextPageURL string
	if searchResult.Total > 0 {
		searchPageCount = (searchResult.Total-1)/int64(searchResult.PageSize) + 1
		currentPage := int64(searchResult.Page)
		if currentPage > searchPageCount {
			c.Redirect(http.StatusFound, buildSearchPageURL(keyword, searchPageCount, searchResult.PageSize))
			return
		}
		if currentPage > 1 {
			previousPageURL = buildSearchPageURL(keyword, currentPage-1, searchResult.PageSize)
		}
		if currentPage < searchPageCount {
			nextPageURL = buildSearchPageURL(keyword, currentPage+1, searchResult.PageSize)
		}
	}

	htmlBytes, err := view.RenderHomePage(view.HomePageViewData{
		Title:                "全文检索",
		Description:          "按关键词检索你可访问的文档内容。",
		CanonicalURL:         "/search",
		SiteName:             categoryRecord.SiteName,
		SiteDescription:      categoryRecord.SiteDescription,
		FilingNumber:         categoryRecord.FilingNumber,
		FilingLink:           categoryRecord.FilingLink,
		IsSearch:             true,
		IsAuthenticated:      viewerIdentity.Authenticated,
		CanAccessAdmin:       categoryRecord.CanAccessAdmin,
		WorkspaceURL:         h.webOrigin + "/editor",
		CurrentUserName:      viewerIdentity.Name,
		CurrentUserAvatar:    buildUserAvatarText(viewerIdentity.Name, viewerIdentity.Email),
		CurrentUserAvatarURL: strings.TrimSpace(viewerIdentity.AvatarURL),
		LoginURL:             buildWebAuthEntryURL(c, h.webOrigin, "/login"),
		RegisterURL:          buildWebAuthEntryURL(c, h.webOrigin, "/register"),
		AdminURL:             "/admin",
		LogoutURL:            "/logout",
		Categories:           buildHomeCategoryItems(categoryRecord, false, false, true),
		SearchEnabled:        searchEnabled,
		SearchActionURL:      "/search",
		SearchKeyword:        keyword,
		SearchTotal:          searchResult.Total,
		SearchPage:           searchResult.Page,
		SearchPageCount:      searchPageCount,
		SearchPreviousURL:    previousPageURL,
		SearchNextURL:        nextPageURL,
		SearchResults:        mapSearchResultHits(searchResult.Items),
	})
	if err != nil {
		slog.Error("渲染首页失败", "errmsg", err)
		renderHomeFallback(c)
		return
	}

	c.Data(http.StatusOK, "text/html; charset=utf-8", htmlBytes)
}

func buildSearchPageURL(keyword string, page int64, pageSize int) string {
	query := url.Values{
		"q":        {keyword},
		"page":     {strconv.FormatInt(page, 10)},
		"pageSize": {strconv.Itoa(pageSize)},
	}
	return "/search?" + query.Encode()
}

// Logout 处理首页导航发起的退出登录。
func (h *homeHandler) Logout(c *gin.Context) {
	if h != nil && h.authService != nil {
		if rawToken, ok := optionalAccessTokenFromRequest(c); ok {
			_ = h.authService.Logout(c.Request.Context(), rawToken)
		}
	}

	clearSessionCookies(c)
	c.Redirect(http.StatusSeeOther, "/")
}

func (h *homeHandler) renderPage(c *gin.Context, explore bool) {
	if h == nil || h.homeService == nil {
		renderHomeFallback(c)
		return
	}

	page := parsePositiveInt(c.Query("page"), 1)
	pageSize := parsePositiveInt(c.Query("pageSize"), 20)
	categoryID := ""
	rawCategoryID := ""
	isExploreAll := false
	if explore {
		rawCategoryID = strings.TrimSpace(c.Param("categoryId"))
		categoryID, isExploreAll = normalizeExploreCategoryID(rawCategoryID)
	}

	viewerIdentity := h.resolveOptionalViewerIdentity(c)
	searchEnabled := h.searchConfig.IsEnabled(c.Request.Context())
	record, err := h.homeService.GetPage(c.Request.Context(), service.HomepageQueryInput{
		ViewerUserID: viewerIdentity.UserID,
		CategoryID:   categoryID,
		Page:         page,
		PageSize:     pageSize,
	})
	if err != nil {
		renderHomeFallback(c)
		return
	}

	c.Header("Cache-Control", strings.TrimSpace(record.CacheControl))
	appendVaryHeader(c, "Authorization")
	appendVaryHeader(c, "Cookie")

	canonicalURL := "/"
	title := "空间探索"
	description := "探索你当前可见的空间，按发布时间倒序浏览。"
	if explore {
		canonicalURL = "/explore/" + rawCategoryID
		title = "分类探索"
		description = "按分类浏览你当前可见的空间。"
		if isExploreAll {
			title = "全部空间 - 空间探索"
			description = "浏览你可见的全部空间。"
		} else if strings.TrimSpace(record.ActiveCategory) != "" {
			title = record.ActiveCategory + " - 空间探索"
		}
	}

	categoryItems := buildHomeCategoryItems(record, explore, isExploreAll, false)
	spaceItems := mapHomepageSpaces(record.Spaces, viewerIdentity.UserID, h.webOrigin+"/editor")
	loginURL := buildWebAuthEntryURL(c, h.webOrigin, "/login")
	registerURL := buildWebAuthEntryURL(c, h.webOrigin, "/register")
	activeCategoryName := strings.TrimSpace(record.ActiveCategory)
	if isExploreAll {
		activeCategoryName = "全部"
	}

	htmlBytes, err := view.RenderHomePage(view.HomePageViewData{
		Title:                title,
		Description:          description,
		CanonicalURL:         view.NormalizeCanonicalPath(canonicalURL),
		SiteName:             record.SiteName,
		SiteDescription:      record.SiteDescription,
		FilingNumber:         record.FilingNumber,
		FilingLink:           record.FilingLink,
		IsExplore:            explore,
		IsAuthenticated:      viewerIdentity.Authenticated,
		CanAccessAdmin:       record.CanAccessAdmin,
		WorkspaceURL:         h.webOrigin + "/editor",
		SpaceCreationError:   spaceCreationError(c.Query("spaceCreationError")),
		CurrentUserName:      viewerIdentity.Name,
		CurrentUserAvatar:    buildUserAvatarText(viewerIdentity.Name, viewerIdentity.Email),
		CurrentUserAvatarURL: strings.TrimSpace(viewerIdentity.AvatarURL),
		LoginURL:             loginURL,
		RegisterURL:          registerURL,
		AdminURL:             "/admin",
		LogoutURL:            "/logout",
		ActiveCategoryID:     strings.TrimSpace(record.ActiveCategoryID),
		ActiveCategoryName:   activeCategoryName,
		Categories:           categoryItems,
		Spaces:               spaceItems,
		Page:                 record.Pagination.Page,
		PageSize:             record.Pagination.PageSize,
		Total:                record.Pagination.Total,
		SearchEnabled:        searchEnabled,
		SearchActionURL:      "/search",
	})
	if err != nil {
		renderHomeFallback(c)
		return
	}

	c.Data(http.StatusOK, "text/html; charset=utf-8", htmlBytes)
}

func (h *homeHandler) resolveOptionalViewerIdentity(c *gin.Context) homeViewerIdentity {
	if h == nil || h.authService == nil {
		return homeViewerIdentity{}
	}

	rawToken, ok := optionalAccessTokenFromRequest(c)
	if !ok {
		return homeViewerIdentity{}
	}

	session, err := h.authService.Me(c.Request.Context(), rawToken)
	if err != nil {
		return homeViewerIdentity{}
	}

	name := strings.TrimSpace(session.User.Name)
	email := strings.TrimSpace(session.User.Email)
	if name == "" {
		name = email
	}
	if name == "" {
		name = "用户"
	}
	return homeViewerIdentity{
		UserID:        strings.TrimSpace(session.User.ID),
		Name:          name,
		Email:         email,
		AvatarURL:     strings.TrimSpace(session.User.AvatarURL),
		Authenticated: strings.TrimSpace(session.User.ID) != "",
	}
}

func buildHomeCategoryItems(
	record service.HomepagePageRecord,
	explore bool,
	isExploreAll bool,
	forceNoActive bool,
) []view.HomeCategoryViewData {
	categoryItems := make([]view.HomeCategoryViewData, 0, len(record.Categories)+1)
	allCategoryURL := "/"
	if explore {
		allCategoryURL = "/explore/" + exploreAllCategoryRouteToken
	}
	allCategoryActive := ((!explore) || isExploreAll) && !forceNoActive
	categoryItems = append(categoryItems, view.HomeCategoryViewData{
		CategoryID: "",
		Name:       "全部",
		IsDefault:  false,
		IsActive:   allCategoryActive,
		URL:        allCategoryURL,
	})
	for _, item := range record.Categories {
		normalizedCategoryID := strings.TrimSpace(item.CategoryID)
		categoryItems = append(categoryItems, view.HomeCategoryViewData{
			CategoryID: normalizedCategoryID,
			Name:       strings.TrimSpace(item.Name),
			IsDefault:  item.IsDefault,
			IsActive: !forceNoActive &&
				explore &&
				normalizedCategoryID == strings.TrimSpace(record.ActiveCategoryID),
			URL: "/explore/" + normalizedCategoryID,
		})
	}
	return categoryItems
}

func mapHomepageSpaces(items []service.HomepageSpaceRecord, actorID, workspaceURL string) []view.HomeSpaceViewData {
	spaceItems := make([]view.HomeSpaceViewData, 0, len(items))
	for _, item := range items {
		manageURL := ""
		if actorID != "" && actorID == item.OwnerUserID {
			manageURL = workspaceURL + "?space=" + url.QueryEscape(item.SpaceID) + "&manage=dialog"
		}
		spaceItems = append(spaceItems, view.HomeSpaceViewData{
			ManageURL:   manageURL,
			SpaceID:     strings.TrimSpace(item.SpaceID),
			Name:        strings.TrimSpace(item.Name),
			Description: strings.TrimSpace(item.Description),
			CoverURL:    strings.TrimSpace(item.CoverURL),
			OwnerName:   strings.TrimSpace(item.OwnerName),
			OwnerAvatar: strings.TrimSpace(item.OwnerAvatar),
			UpdatedAt:   item.UpdatedAt,
		})
	}
	return spaceItems
}

func mapSearchResultHits(items []service.HomeSearchHitRecord) []view.HomeSearchHitViewData {
	hits := make([]view.HomeSearchHitViewData, 0, len(items))
	for _, item := range items {
		spaceID := strings.TrimSpace(item.SpaceID)
		documentID := strings.TrimSpace(item.DocumentID)
		documentRouteKey := strings.TrimSpace(item.DocumentRouteKey)
		if documentRouteKey == "" {
			documentRouteKey = documentID
		}
		hits = append(hits, view.HomeSearchHitViewData{
			SpaceID:    spaceID,
			SpaceName:  strings.TrimSpace(item.SpaceName),
			DocumentID: documentID,
			Title:      strings.TrimSpace(item.Title),
			Snippet:    strings.TrimSpace(item.Snippet),
			UpdatedAt:  item.UpdatedAt,
			URL:        "/r/" + spaceID + "/" + documentRouteKey,
		})
	}
	return hits
}

func parsePositiveInt(raw string, fallback int) int {
	value := strings.TrimSpace(raw)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed <= 0 {
		return fallback
	}
	return parsed
}

func appendVaryHeader(c *gin.Context, token string) {
	existing := strings.TrimSpace(c.Writer.Header().Get("Vary"))
	if existing == "" {
		c.Header("Vary", token)
		return
	}

	parts := strings.Split(existing, ",")
	for _, item := range parts {
		if strings.EqualFold(strings.TrimSpace(item), token) {
			return
		}
	}

	c.Header("Vary", existing+", "+token)
}

func optionalAccessTokenFromRequest(c *gin.Context) (string, bool) {
	rawToken, ok := bearerTokenFromRequest(c)
	if ok {
		return rawToken, true
	}

	tokenFromCookie, err := c.Cookie("accessToken")
	if err != nil {
		return "", false
	}
	trimmed := strings.TrimSpace(tokenFromCookie)
	if trimmed == "" {
		return "", false
	}
	return trimmed, true
}

func buildUserAvatarText(name string, email string) string {
	display := strings.TrimSpace(name)
	if display == "" {
		display = strings.TrimSpace(email)
	}
	if display == "" {
		return "U"
	}

	r, _ := utf8.DecodeRuneInString(display)
	if r == utf8.RuneError {
		return "U"
	}
	return strings.ToUpper(string(r))
}

func normalizeWebOrigin(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

func normalizeExploreCategoryID(raw string) (string, bool) {
	normalized := strings.TrimSpace(raw)
	if strings.EqualFold(normalized, exploreAllCategoryRouteToken) {
		return "", true
	}
	return normalized, false
}

func buildWebAuthEntryURL(c *gin.Context, origin, path string) string {
	entry := origin + path
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return entry
	}

	var target string
	if origin == "" {
		u := c.Request.URL
		// A return path must stay on the origin serving the login form.
		if !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") || strings.Contains(u.Path, "\\") {
			return entry
		}
		target = u.RequestURI()
	} else {
		target = buildRequestAbsoluteURL(c)
	}
	if target == "" {
		return entry
	}
	return entry + "?redirect=" + url.QueryEscape(target)
}

func buildRequestAbsoluteURL(c *gin.Context) string {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return ""
	}

	scheme := firstForwardedValue(c.GetHeader("X-Forwarded-Proto"))
	if scheme == "" {
		if c.Request.TLS != nil {
			scheme = "https"
		} else {
			scheme = "http"
		}
	}

	host := firstForwardedValue(c.GetHeader("X-Forwarded-Host"))
	if host == "" {
		host = strings.TrimSpace(c.Request.Host)
	}
	if host == "" {
		return ""
	}

	requestURI := c.Request.URL.RequestURI()
	if strings.TrimSpace(requestURI) == "" {
		requestURI = "/"
	}
	return scheme + "://" + host + requestURI
}

func firstForwardedValue(raw string) string {
	for _, item := range strings.Split(raw, ",") {
		value := strings.TrimSpace(item)
		if value != "" {
			return value
		}
	}
	return ""
}

func renderHomeFallback(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store, max-age=0")
	appendVaryHeader(c, "Authorization")
	appendVaryHeader(c, "Cookie")
	pageTitle := "空间探索"
	seoTitle := pageTitle + " - " + seoTitleSuffix
	c.Data(
		http.StatusOK,
		"text/html; charset=utf-8",
		[]byte("<!doctype html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\"><title>"+seoTitle+"</title><link rel=\"preload\" href=\"/assets/google-sans-code-latin-400-normal.woff2\" as=\"font\" type=\"font/woff2\" crossorigin><link rel=\"stylesheet\" href=\"/assets/font-google-sans-code.css?v=20260224\"><style>body{margin:0;padding:24px;font-family:\"Google Sans Code\",\"PingFang SC\",\"Microsoft YaHei\",\"Helvetica Neue\",Arial,sans-serif;background:#f8fafc;color:#1f2937}main{max-width:720px;margin:40px auto;background:#fff;border:1px solid #dbe2ea;border-radius:12px;padding:18px 20px}</style></head><body><main><h1>空间探索</h1><p>页面正在初始化，请稍后刷新。</p></main></body></html>"),
	)
}

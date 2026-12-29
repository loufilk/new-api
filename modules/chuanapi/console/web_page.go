package console

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

// publicCatalogTimeout bounds the catalog read behind a page view: a slow
// database must not keep the page itself from opening.
const publicCatalogTimeout = 2 * time.Second

// public_guides.json is written by the web test public-guides.test.ts.
//
//go:embed public_guides.json
var publicGuidesJSON []byte

type publicGuide struct {
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Description string `json:"description"`
	HTML        string `json:"html"`
}

var publicGuides = sync.OnceValue(func() []publicGuide {
	var guides []publicGuide
	if err := common.Unmarshal(publicGuidesJSON, &guides); err != nil {
		common.SysError("failed to read the public guides: " + err.Error())
	}
	return guides
})

// webPage is one public address as search engines should see it.
type webPage struct {
	Path        string // Canonical path, already escaped.
	Title       string
	Description string
	Body        string // Trusted HTML for readers that do not run scripts.
}

// movedPages are old addresses that still have links pointing at them.
var movedPages = map[string]string{
	"/terms":    "/user-agreement",
	"/refund":   "/user-agreement",
	"/privacy":  "/privacy-policy",
	"/status":   "/health",
	"/docs":     "/help",
	"/docs/api": "/help/api",
}

// consoleSections are the first path segments the web application answers, plus
// the ones it redirects itself (lib/legacy-route.ts). Any other address gets a
// 404 status. TestConsoleSectionsCoverEveryWebRoute compares it to the routes.
var consoleSections = []string{
	"401", "403", "404", "500", "503",
	"about", "account-pool", "affiliate", "agent-pay", "agent-platform", "agent-redemption",
	"canvas-link", "changelog", "channel-status", "channels", "chat", "chat2link", "console",
	"dashboard", "enterprise", "errors", "forbidden", "forgot-password", "groups", "health",
	"help", "image", "intelligence", "invoice", "invoice-management", "keys", "login",
	"model-management", "model-monitor", "oauth", "otp", "partner",
	"partner-application-management", "partner-applications", "partner-apply", "playground",
	"pricing", "privacy", "privacy-policy", "profile", "rankings", "redemption-codes", "refund",
	"register", "request-processing", "reset", "security", "setup", "sign-in", "sign-up",
	"status", "subscriptions", "support", "system-info", "system-settings", "task-plugins",
	"terms", "usage", "usage-logs", "user", "user-agreement", "users", "wallet",
}

var (
	errPageMissing = errors.New("no page at this address")
	errPagePrivate = errors.New("page is not for search engines")
)

// fixedPages lists the public pages whose text does not depend on live data.
// Sitemap is false for pages that can be empty for visitors.
var fixedPages = []struct {
	Path, Title, Description, NavModule string
	Sitemap                             bool
}{
	{Path: "/", Title: "一个接口，接入主流大模型", Description: "用一个 API 密钥调用 Claude、GPT、Gemini、DeepSeek 等大模型，兼容 OpenAI 与 Anthropic 接口，可接入 Claude Code、Codex 等工具，价格公开可查。", Sitemap: true},
	{Path: "/pricing", Title: "大模型 API 价格表：Claude、GPT、Gemini、DeepSeek", Description: "查看 Claude、GPT、Gemini、DeepSeek 等大模型的 API 价格，输入、输出和缓存分开计价，每个价格档位公开可查。", NavModule: "pricing", Sitemap: true},
	{Path: "/help", Title: "接入文档：Claude Code、Codex、Cherry Studio 配置教程", Description: "Claude Code、Codex CLI、Cherry Studio、CC Switch 等工具的 API 接入教程，以及 OpenAI、Anthropic SDK 用法和常见报错排查。", Sitemap: true},
	{Path: "/help/api", Title: "API 参考：OpenAI 与 Anthropic 兼容接口", Description: "对话、Responses、Messages、图片、语音、向量等接口的地址、请求参数和代码示例。", Sitemap: true},
	{Path: "/help/integrations", Title: "客户端接入向导", Description: "选好模型和客户端，生成可以直接复制的 API 配置。", Sitemap: true},
	{Path: "/usage", Title: "查询 API 密钥余额", Description: "输入 API 密钥，查看它的剩余额度和用量，不用登录。", Sitemap: true},
	{Path: "/changelog", Title: "更新日志", Description: "查看最近上线的模型、功能和修复。", Sitemap: true},
	{Path: "/user-agreement", Title: "用户协议", Description: "使用本站 API 服务前请阅读的用户协议。", Sitemap: true},
	{Path: "/privacy-policy", Title: "隐私政策", Description: "说明本站收集哪些信息，以及如何使用和保护这些信息。", Sitemap: true},
	{Path: "/health", Title: "服务状态", Description: "查看各条线路最近的可用情况。"},
	{Path: "/rankings", Title: "模型调用排行榜", Description: "查看各个大模型的调用量排名和变化。", NavModule: "rankings"},
}

// ServeWebPage answers one browser address. Public pages carry their own title,
// description, canonical address and text; everything else gets the plain shell
// and is kept out of search results.
func ServeWebPage(c *gin.Context, shell []byte) {
	requestPath := c.Request.URL.Path
	if requestPath != "/" {
		requestPath = strings.TrimRight(requestPath, "/")
	}
	target, moved := movedPages[requestPath]
	if !moved && strings.HasPrefix(requestPath, "/docs/") {
		target, moved = "/help", true
	}
	if moved {
		if query := c.Request.URL.Query().Encode(); query != "" {
			target += "?" + query
		}
		c.Redirect(http.StatusMovedPermanently, target)
		return
	}

	origin := siteOrigin(c)
	page, err := findWebPage(c.Request.Context(), requestPath, origin)
	switch {
	case errors.Is(err, errPageMissing):
		c.Header("X-Robots-Tag", "noindex")
		c.Data(http.StatusNotFound, "text/html; charset=utf-8", shell)
	case errors.Is(err, errPagePrivate):
		c.Header("X-Robots-Tag", "noindex")
		c.Data(http.StatusOK, "text/html; charset=utf-8", shell)
	case err != nil:
		// The catalog could not be read. The page still works in a browser, and
		// a passing failure must not remove it from search results.
		c.Data(http.StatusOK, "text/html; charset=utf-8", shell)
	default:
		c.Data(http.StatusOK, "text/html; charset=utf-8", renderWebPage(shell, page, origin))
	}
}

// siteOrigin is the one address search engines should use, whichever domain the
// request came in on.
func siteOrigin(c *gin.Context) string {
	return llmsPublicBaseURL(system_setting.ServerAddress, llmsRequestBaseURL(c))
}

func findWebPage(ctx context.Context, requestPath, origin string) (webPage, error) {
	for _, fixed := range fixedPages {
		if fixed.Path != requestPath {
			continue
		}
		if fixed.NavModule != "" && !middleware.HeaderNavModulePublic(fixed.NavModule) {
			return webPage{}, errPagePrivate
		}
		page := webPage{Path: fixed.Path, Title: fixed.Title, Description: fixed.Description}
		switch fixed.Path {
		case "/help":
			page.Body = guideIndexHTML()
		case "/pricing":
			// The list is extra: without it the page is still described.
			if models, err := publicModels(ctx); err == nil {
				page.Body = modelIndexHTML(models)
			}
		}
		return page, nil
	}

	if slug, ok := strings.CutPrefix(requestPath, "/help/guides/"); ok {
		for _, guide := range publicGuides() {
			if guide.Slug == slug {
				body := strings.NewReplacer(
					"{{BASE_URL}}", html.EscapeString(origin),
					"{{WS_BASE_URL}}", html.EscapeString("ws"+strings.TrimPrefix(origin, "http")),
				).Replace(guide.HTML)
				return webPage{Path: requestPath, Title: guide.Title, Description: guide.Description, Body: body}, nil
			}
		}
	}
	if strings.HasPrefix(requestPath, "/help/") {
		return webPage{}, errPageMissing
	}

	if name, ok := strings.CutPrefix(requestPath, "/pricing/"); ok {
		if !middleware.HeaderNavModulePublic("pricing") {
			return webPage{}, errPagePrivate
		}
		models, err := publicModels(ctx)
		if err != nil {
			return webPage{}, err
		}
		index := slices.IndexFunc(models, func(item publicCatalogModel) bool { return item.ModelName == name })
		if index < 0 {
			// The name may belong to a customer's private group: keep it out of
			// the title, and keep the page working for that customer.
			return webPage{}, errPagePrivate
		}
		return modelPage(models[index]), nil
	}

	section, _, _ := strings.Cut(strings.TrimPrefix(requestPath, "/"), "/")
	if slices.Contains(consoleSections, section) {
		return webPage{}, errPagePrivate
	}
	return webPage{}, errPageMissing
}

func publicModels(ctx context.Context) ([]publicCatalogModel, error) {
	ctx, cancel := context.WithTimeout(ctx, publicCatalogTimeout)
	defer cancel()
	catalog, err := readPublicCatalog(ctx)
	if err != nil {
		return nil, err
	}
	models := slices.Clone(catalog.Models)
	slices.SortFunc(models, func(a, b publicCatalogModel) int {
		return strings.Compare(strings.ToLower(a.ModelName), strings.ToLower(b.ModelName))
	})
	return models, nil
}

func modelPagePath(name string) string { return "/pricing/" + url.PathEscape(name) }

func modelPage(item publicCatalogModel) webPage {
	var body strings.Builder
	if price := modelPriceText(item); price != "" {
		fmt.Fprintf(&body, "<p>%s</p>", html.EscapeString(price))
	}
	tiers := make([]float64, 0, len(item.EnableGroup))
	for _, group := range item.EnableGroup {
		if tier, err := strconv.ParseFloat(strings.TrimPrefix(group, "rate-"), 64); err == nil {
			tiers = append(tiers, tier)
		}
	}
	slices.Sort(tiers)
	if len(tiers) > 0 {
		body.WriteString("<h2>价格档位</h2><ul>")
		for _, tier := range tiers {
			fmt.Fprintf(&body, "<li>×%s</li>", formatPrice(tier))
		}
		body.WriteString("</ul>")
	}
	body.WriteString(`<p><a href="/help/api">接口参考</a> <a href="/help">接入教程</a></p>`)
	return webPage{
		Path:        modelPagePath(item.ModelName),
		Title:       item.ModelName + " API 价格与接入",
		Description: "查看 " + item.ModelName + " 的 API 价格、价格档位、计费方式和接口信息。用一个 API 密钥即可调用，按实际用量计费。",
		Body:        body.String(),
	}
}

// modelPriceText repeats the starting price of the model page. Prices that
// depend on the request have no single number and are left out.
func modelPriceText(item publicCatalogModel) string {
	quote := item.DisplayPrice
	if quote == nil || quote.Kind != "token" {
		return ""
	}
	input, hasInput := quote.Base["input"]
	output, hasOutput := quote.Base["output"]
	if !hasInput || !hasOutput {
		return ""
	}
	return fmt.Sprintf("最低 ×%s：输入 $%s / 百万 tokens，输出 $%s / 百万 tokens",
		formatPrice(quote.LowestRatio), formatPrice(input*quote.LowestRatio), formatPrice(output*quote.LowestRatio))
}

func formatPrice(value float64) string {
	text := strconv.FormatFloat(value, 'f', 4, 64)
	return strings.TrimRight(strings.TrimRight(text, "0"), ".")
}

func modelIndexHTML(models []publicCatalogModel) string {
	if len(models) == 0 {
		return ""
	}
	var body strings.Builder
	fmt.Fprintf(&body, "<p>共 %d 个模型</p><ul>", len(models))
	for _, item := range models {
		fmt.Fprintf(&body, `<li><a href="%s">%s</a>`, html.EscapeString(modelPagePath(item.ModelName)), html.EscapeString(item.ModelName))
		if price := modelPriceText(item); price != "" {
			body.WriteString(" " + html.EscapeString(price))
		}
		body.WriteString("</li>")
	}
	body.WriteString("</ul>")
	return body.String()
}

func guideIndexHTML() string {
	var body strings.Builder
	body.WriteString("<ul>")
	for _, guide := range publicGuides() {
		fmt.Fprintf(&body, `<li><a href="/help/guides/%s">%s</a>：%s</li>`,
			html.EscapeString(guide.Slug), html.EscapeString(guide.Title), html.EscapeString(guide.Description))
	}
	body.WriteString("</ul>")
	return body.String()
}

var (
	shellLanguage    = regexp.MustCompile(`<html lang="[^"]*"`)
	shellTitle       = regexp.MustCompile(`(?s)<title>.*?</title>`)
	shellMetaTitle   = regexp.MustCompile(`<meta\s+name="title"[^>]*>`)
	shellDescription = regexp.MustCompile(`<meta\s+name="description"[^>]*>`)
	shellBody        = regexp.MustCompile(`<body[^>]*>`)
)

// renderWebPage writes one page's details into the shell. The web application
// reads og:title and the language back (lib/page-title.ts, i18n/config.ts).
func renderWebPage(shell []byte, page webPage, origin string) []byte {
	title := html.EscapeString(page.Title + " · " + common.SystemName)
	description := html.EscapeString(page.Description)
	replace := func(source []byte, pattern *regexp.Regexp, text string) []byte {
		at := pattern.FindIndex(source)
		if at == nil {
			return source
		}
		return slices.Concat(source[:at[0]], []byte(text), source[at[1]:])
	}

	out := replace(shell, shellLanguage, `<html lang="zh-CN"`)
	out = replace(out, shellTitle, "<title>"+title+"</title>")
	out = replace(out, shellMetaTitle, `<meta name="title" content="`+title+`" />`)
	out = replace(out, shellDescription, `<meta name="description" content="`+description+`" />`)

	var head strings.Builder
	if origin != "" {
		address := html.EscapeString(origin + page.Path)
		fmt.Fprintf(&head, "<link rel=\"canonical\" href=\"%s\" />\n", address)
		fmt.Fprintf(&head, "<meta property=\"og:url\" content=\"%s\" />\n", address)
	}
	head.WriteString("<meta property=\"og:type\" content=\"website\" />\n")
	fmt.Fprintf(&head, "<meta property=\"og:site_name\" content=\"%s\" />\n", html.EscapeString(common.SystemName))
	fmt.Fprintf(&head, "<meta property=\"og:title\" content=\"%s\" />\n", title)
	fmt.Fprintf(&head, "<meta property=\"og:description\" content=\"%s\" />\n", description)
	out = bytes.Replace(out, []byte("</head>"), []byte(head.String()+"</head>"), 1)

	at := shellBody.FindIndex(out)
	if at == nil {
		return out
	}
	text := `<noscript><style>#app-bootstrap{display:none}</style><main><h1>` + html.EscapeString(page.Title) + `</h1><p>` + description + `</p>` + page.Body +
		`<nav><a href="/">首页</a> <a href="/pricing">模型价格</a> <a href="/help">接入文档</a> <a href="/help/api">API 参考</a></nav></main></noscript>`
	return slices.Concat(out[:at[1]], []byte(text), out[at[1]:])
}

// GetRobots allows every page: the console answers with noindex by itself, and
// search engines must reach the API to draw the public pages.
func GetRobots(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	text := "User-agent: *\nAllow: /\n"
	if origin := siteOrigin(c); origin != "" {
		text += "\nSitemap: " + origin + "/sitemap.xml\n"
	}
	c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(text))
}

// GetSitemap lists the public pages, guides and models under the site address.
func GetSitemap(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	origin := siteOrigin(c)
	if origin == "" {
		c.String(http.StatusServiceUnavailable, "The site address is not configured")
		return
	}
	paths := make([]string, 0, 256)
	for _, page := range fixedPages {
		if page.Sitemap && (page.NavModule == "" || middleware.HeaderNavModulePublic(page.NavModule)) {
			paths = append(paths, page.Path)
		}
	}
	for _, guide := range publicGuides() {
		paths = append(paths, "/help/guides/"+guide.Slug)
	}
	if middleware.HeaderNavModulePublic("pricing") {
		models, err := publicModels(c.Request.Context())
		if err != nil {
			// A list without the models would look as if they were gone.
			c.String(http.StatusServiceUnavailable, "The sitemap is temporarily unavailable")
			return
		}
		for _, item := range models {
			paths = append(paths, modelPagePath(item.ModelName))
		}
	}

	var out bytes.Buffer
	out.WriteString(xml.Header + `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + "\n")
	for _, path := range paths {
		out.WriteString("  <url><loc>")
		_ = xml.EscapeText(&out, []byte(origin+path)) // A bytes.Buffer never fails.
		out.WriteString("</loc></url>\n")
	}
	out.WriteString("</urlset>\n")
	c.Data(http.StatusOK, "application/xml; charset=utf-8", out.Bytes())
}

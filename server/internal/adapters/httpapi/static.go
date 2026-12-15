package httpapi

import (
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func init() {
	_ = mime.AddExtensionType(".mjs", "text/javascript; charset=utf-8")
	_ = mime.AddExtensionType(".woff2", "font/woff2")
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

// uiContentSecurityPolicy restricts the main UI and guest gateway pages to
// self-hosted assets and disallows framing. The four style-src SHA-256 hashes
// match the frozen <style> blocks injected at load time by the vendored 3D
// graph library (empty element on insertion, tooltip, nav info, graph cursors).
const uiContentSecurityPolicy = "default-src 'self'; script-src 'self'; connect-src 'self'; img-src 'self' data: https:; " +
	"style-src 'self' " +
	"'sha256-47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU=' " +
	"'sha256-9xjtvxMT1ApHlgn9ohbh2FNfvK5Tqtzy94BjfXBeMSY=' " +
	"'sha256-yfc2FhpkFR0EAy3T+zDsaAFGXSP9B3ELNvaJKDzNhkk=' " +
	"'sha256-0/4q5IwejFb2zgHlQwwtwmGHS8ZbXE1kmz/TkRFlZ7M='; " +
	"font-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

// formerScreens maps legacy or localized screen roots to their canonical SPA root.
var formerScreens = map[string]string{
	"pourtoi":        "",
	"pour-toi":       "",
	"for-you":        "",
	"reseau":         "network",
	"consommation":   "usage",
	"fils":           "threads",
	"enrolements":    "machines",
	"enrollments":    "machines",
	"machine-tokens": "machines",
	"postes":         "machines",
	"depots":         "projects",
	"repositories":   "projects",
	"personnes":      "people",
	"teams":          "people",
	"equipes":        "people",
	"connexions":     "logins",
}

func isReservedPath(path string) bool {
	for _, prefix := range []string{
		"/api", "/v2", "/static", "/docs", "/redoc", "/openapi.json",
		"/sw.js", "/favicon.ico", "/guest", "/gateway", "/passerelle", "/healthz", "/readyz", "/metrics",
	} {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

func (rt *Router) registerStaticRoutes() {
	dir := strings.TrimSpace(rt.deps.StaticDir)
	if dir == "" {
		return
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return
	}

	absDir, err := filepath.Abs(dir)
	if err != nil {
		return
	}
	indexPath := filepath.Join(absDir, "index.html")
	fileServer := http.StripPrefix("/static/", http.FileServer(http.Dir(absDir)))

	staticHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if strings.HasPrefix(r.URL.Path, "/static/vendor/") || strings.HasPrefix(r.URL.Path, "/static/fonts/") {
			w.Header().Set("Cache-Control", "public, max-age=604800")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if strings.HasSuffix(r.URL.Path, ".mjs") {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		fileServer.ServeHTTP(w, r)
	})

	indexHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := os.Stat(indexPath); err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", uiContentSecurityPolicy)
		http.ServeFile(w, r, indexPath)
	})

	// In Go's net/http ServeMux, a GET pattern matches both GET and HEAD.
	rt.mux.Handle("GET /static/", staticHandler)

	// Guest gateway page (canonical /guest, /guest/ and legacy /passerelle, /passerelle/).
	guestIndexPath := filepath.Join(absDir, "passerelle", "index.html")
	if _, err := os.Stat(guestIndexPath); err == nil {
		guestHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("Content-Security-Policy", uiContentSecurityPolicy)
			w.Header().Set("X-Robots-Tag", "noindex, nofollow")
			http.ServeFile(w, r, guestIndexPath)
		})
		rt.mux.Handle("GET /guest", guestHandler)
		rt.mux.Handle("GET /guest/{$}", guestHandler)
		rt.mux.Handle("GET /passerelle", guestHandler)
		rt.mux.Handle("GET /passerelle/{$}", guestHandler)
	}

	// PWA icons live in staticDir/pwa/icons/ and are referenced under /static/icons/.
	pwaDir := filepath.Join(absDir, "pwa")
	pwaIconsDir := filepath.Join(pwaDir, "icons")
	if iconsInfo, err := os.Stat(pwaIconsDir); err == nil && iconsInfo.IsDir() {
		iconsServer := http.StripPrefix("/static/icons/", http.FileServer(http.Dir(pwaIconsDir)))
		iconsHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "public, max-age=604800")
			iconsServer.ServeHTTP(w, r)
		})
		rt.mux.Handle("GET /static/icons/", iconsHandler)
		faviconPath := filepath.Join(pwaIconsDir, "favicon-32.png")
		if _, err := os.Stat(faviconPath); err == nil {
			faviconHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "image/png")
				w.Header().Set("Cache-Control", "public, max-age=604800")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				http.ServeFile(w, r, faviconPath)
			})
			rt.mux.Handle("GET /favicon.ico", faviconHandler)
		}
	}
	if pwaInfo, err := os.Stat(pwaDir); err == nil && pwaInfo.IsDir() {
		manifestPath := filepath.Join(pwaDir, "manifest.webmanifest")
		if _, err := os.Stat(manifestPath); err == nil {
			manifestHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/manifest+json")
				w.Header().Set("Cache-Control", "public, max-age=3600")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				http.ServeFile(w, r, manifestPath)
			})
			rt.mux.Handle("GET /static/manifest.webmanifest", manifestHandler)
		}
		swRemovalPath := filepath.Join(pwaDir, "sw-removal.js")
		if _, err := os.Stat(swRemovalPath); err == nil {
			swRemovalHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
				w.Header().Set("Cache-Control", "no-cache")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				http.ServeFile(w, r, swRemovalPath)
			})
			rt.mux.Handle("GET /api/v3/ui/sw.js", swRemovalHandler)
		}
	}

	// The bundled 3D network vendor script lives at vendor/agora-3d.vendor.js.
	vendor3DPath := filepath.Join(absDir, "vendor", "agora-3d.vendor.js")
	if _, err := os.Stat(vendor3DPath); err == nil {
		vendor3DHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "public, max-age=604800")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			http.ServeFile(w, r, vendor3DPath)
		})
		rt.mux.Handle("GET /static/vendor/agora-3d.js", vendor3DHandler)
	}

	// Temporary 307 redirects for former screen paths.
	for oldHead, canonical := range formerScreens {
		head := oldHead
		targetRoot := canonical
		redirectHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rest := strings.TrimPrefix(r.PathValue("rest"), "/")
			parts := make([]string, 0, 4)
			if targetRoot != "" {
				parts = append(parts, targetRoot)
			}
			if rest != "" {
				for _, seg := range strings.Split(rest, "/") {
					if seg != "" {
						parts = append(parts, seg)
					}
				}
			}
			if head == "fils" && len(parts) == 3 && parts[2] == "fichiers" {
				parts[2] = "files"
			}
			dest := "/" + strings.Join(parts, "/")
			if r.URL.RawQuery != "" {
				dest += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, dest, http.StatusTemporaryRedirect)
		})
		rt.mux.Handle("GET /"+head, redirectHandler)
		rt.mux.Handle("GET /"+head+"/{rest...}", redirectHandler)
	}

	// Serve index.html on all web UI SPA entry points without shadowing /api/v3/*.
	spaRoots := []string{
		"ui",
		"threads",
		"projects",
		"documents",
		"decks",
		"network",
		"usage",
		"consumption",
		"sessions",
		"subscriptions",
		"machines",
		"people",
		"logins",
		"activity",
		"settings",
		"admin",
		"admin-token",
		"document",
		"go",
	}
	rt.mux.Handle("GET /{$}", indexHandler)
	for _, root := range spaRoots {
		rt.mux.Handle("GET /"+root, indexHandler)
		rt.mux.Handle("GET /"+root+"/{path...}", indexHandler)
	}

	// Optional PWA service worker when present in staticDir/pwa/sw.js.
	swPath := filepath.Join(absDir, "pwa", "sw.js")
	if _, err := os.Stat(swPath); err == nil {
		swHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			http.ServeFile(w, r, swPath)
		})
		rt.mux.Handle("GET /sw.js", swHandler)
	}
}

// listStaticModules returns the sorted /static/js/*.js paths currently present
// under StaticDir so the service worker precaches the live module set across
// deployments that add, rename, or remove ES modules.
func (rt *Router) listStaticModules() []string {
	dir := strings.TrimSpace(rt.deps.StaticDir)
	if dir == "" {
		return []string{}
	}
	entries, err := os.ReadDir(filepath.Join(dir, "js"))
	if err != nil {
		return []string{}
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".js") {
			out = append(out, "/static/js/"+e.Name())
		}
	}
	sort.Strings(out)
	return out
}

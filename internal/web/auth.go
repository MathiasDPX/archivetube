package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/oauth2"

	"github.com/MathiasDPX/archivetube/internal/config"
)

const sessionCookieName = "archivetube_session"

// store valid session tokens in memory
var (
	sessions   = map[string]struct{}{}
	sessionsMu sync.RWMutex
)

func newSessionToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func addSession(token string) {
	sessionsMu.Lock()
	sessions[token] = struct{}{}
	sessionsMu.Unlock()
}

func validSession(token string) bool {
	sessionsMu.RLock()
	_, ok := sessions[token]
	sessionsMu.RUnlock()
	return ok
}

func isLoggedIn(r *http.Request) bool {
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return false
	}
	return validSession(c.Value)
}

func isBot(r *http.Request) (bool, string) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return false, ""
	}
	token := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	if token == "" {
		return false, ""
	}
	return true, token
}

func (h *handlers) getRealIp(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)

	if err != nil {
		return r.RemoteAddr
	}

	if h.config.Server.RealIPHeader == "" {
		return host
	}

	realip := r.Header.Get(h.config.Server.RealIPHeader)

	if realip == "" {
		return host
	}

	return realip
}

func (h *handlers) authEnabled() bool {
	switch h.config.Auth.Mode {
	case "password":
		return h.config.Auth.PasswordHash != ""
	case "oidc":
		return true
	case "none":
		return false
	default:
		return h.config.Auth.PasswordHash != ""
	}
}

// middleware that redirects to /login if not authenticated
func (h *handlers) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.authEnabled() {
			next(w, r)
			return
		}
		if !isLoggedIn(r) {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		next(w, r)
	}
}

// watchProtected reports whether video watching/downloading currently
// requires authentication. It is only effective when an auth backend is
// configured (password or oidc); with auth mode "none" there is nobody to
// log in as, so the wall stays open.
func (h *handlers) watchProtected() bool {
	return h.config.Auth.RequireAuthForWatch && h.authEnabled()
}

// validAPIToken reports whether the request carries a known API key in the
// Authorization header, regardless of its permissions. Any configured key
// counts as authenticated for watching/downloading.
func (h *handlers) validAPIToken(r *http.Request) bool {
	bot, token := isBot(r)
	if !bot {
		return false
	}
	for _, c := range h.config.API {
		if c.Key != "" && c.Key == token {
			return true
		}
	}
	return false
}

// publicMediaPath reports whether a /data/ path is safe to serve publicly
// when the watch authwall is enabled. Image files (thumbnails, avatars,
// banners, posters) stay public so browsing, search and embeds keep
// working; everything else (video, audio, subtitles, info.json) is
// considered watch content and requires authentication.
func publicMediaPath(p string) bool {
	lower := strings.ToLower(p)
	for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp", ".gif", ".avif", ".svg", ".ico", ".bmp"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

// watchLocked reports whether the watch page must render its player in
// locked state for this request: the authwall is enabled and the visitor
// is not logged in. The page itself stays public (metadata, thumbnails,
// creator infos) so browsing and embeds keep working; only playback and
// downloading require authentication.
func (h *handlers) watchLocked(r *http.Request) bool {
	return h.watchProtected() && !isLoggedIn(r)
}

// requireAuthForWatchAPI guards the download endpoint: 401 unless the
// caller has a session cookie or a valid API key when the authwall is
// enabled. Stays open when the wall is disabled (historical behavior).
func (h *handlers) requireAuthForWatchAPI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.watchProtected() {
			next(w, r)
			return
		}
		if isLoggedIn(r) || h.validAPIToken(r) {
			next(w, r)
			return
		}
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
	}
}

// requireAuthForMedia guards /data/ file serving: image files stay public,
// other files require a session cookie or a valid API key when the
// authwall is enabled.
func (h *handlers) requireAuthForMedia(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.watchProtected() {
			next.ServeHTTP(w, r)
			return
		}
		if publicMediaPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if isLoggedIn(r) || h.validAPIToken(r) {
			next.ServeHTTP(w, r)
			return
		}
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
	})
}

// middleware for unauthenticated API requests
func (h *handlers) requireAuthAPI(next http.HandlerFunc, requiredPermission config.ApiPermission) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.authEnabled() {
			next(w, r)
			return
		}

		if isLoggedIn(r) {
			next(w, r)
			return
		}

		bot, token := isBot(r)
		if bot {
			var client *config.APIClientConfig
			for _, c := range h.config.API {
				if c.Key != "" && c.Key == token {
					client = c
					break
				}
			}
			if client == nil {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
			if !client.HasPermission(requiredPermission) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			next(w, r)
			return
		}

		http.Error(w, "Unauthorized", http.StatusUnauthorized)
	}
}

// --- Password auth handlers ---

func (h *handlers) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if h.config.Auth.Mode == "oidc" {
		h.handleOIDCLogin(w, r)
		return
	}

	if h.config.Auth.PasswordHash == "" || h.config.Auth.Mode == "none" || isLoggedIn(r) {
		http.Redirect(w, r, "/archive", http.StatusSeeOther)
		return
	}
	h.renderWithRequest(w, r, "login.tmpl", LoginData{})
}

type LoginData struct {
	Error string
}

func (h *handlers) handleLoginSubmit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.serverError(w, err)
		return
	}

	password := r.FormValue("password")
	if err := bcrypt.CompareHashAndPassword([]byte(h.config.Auth.PasswordHash), []byte(password)); err != nil {
		log.Printf("WARN: failed login attempt from %s", h.getRealIp(r))
		h.renderWithRequest(w, r, "login.tmpl", LoginData{Error: "Invalid password."})
		return
	}

	token, err := newSessionToken()
	if err != nil {
		h.serverError(w, err)
		return
	}
	addSession(token)

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})

	http.Redirect(w, r, "/archive", http.StatusSeeOther)
}

// --- OIDC auth ---

type oidcAuth struct {
	provider     *oidc.Provider
	verifier     *oidc.IDTokenVerifier
	oauth2Config oauth2.Config
}

func newOIDCAuth(cfg *config.AuthConfig) *oidcAuth {
	provider, err := oidc.NewProvider(context.Background(), cfg.OIDCIssuer)
	if err != nil {
		log.Fatalf("oidc: failed to create provider: %v", err)
	}

	oauth2Config := oauth2.Config{
		ClientID:     cfg.OIDCClientID,
		ClientSecret: cfg.OIDCClientSecret,
		RedirectURL:  cfg.OIDCRedirectURL,
		Endpoint:     provider.Endpoint(),
		Scopes:       []string{oidc.ScopeOpenID, "profile", "email"},
	}

	verifier := provider.Verifier(&oidc.Config{
		ClientID: cfg.OIDCClientID,
	})

	return &oidcAuth{
		provider:     provider,
		verifier:     verifier,
		oauth2Config: oauth2Config,
	}
}

func (h *handlers) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	if isLoggedIn(r) {
		http.Redirect(w, r, "/archive", http.StatusSeeOther)
		return
	}

	state, err := newSessionToken()
	if err != nil {
		h.serverError(w, err)
		return
	}
	nonce, err := newSessionToken()
	if err != nil {
		h.serverError(w, err)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "oidc_state",
		Value:    state,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   300,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     "oidc_nonce",
		Value:    nonce,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   300,
	})

	http.Redirect(w, r, h.oidc.oauth2Config.AuthCodeURL(state, oidc.Nonce(nonce)), http.StatusFound)
}

func (h *handlers) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	stateCookie, err := r.Cookie("oidc_state")
	if err != nil || r.URL.Query().Get("state") != stateCookie.Value {
		http.Error(w, "state mismatch", http.StatusBadRequest)
		return
	}

	oauth2Token, err := h.oidc.oauth2Config.Exchange(ctx, r.URL.Query().Get("code"))
	if err != nil {
		log.Printf("oidc: token exchange failed: %v", err)
		http.Error(w, "token exchange failed", http.StatusInternalServerError)
		return
	}

	rawIDToken, ok := oauth2Token.Extra("id_token").(string)
	if !ok {
		http.Error(w, "no id_token in response", http.StatusInternalServerError)
		return
	}

	idToken, err := h.oidc.verifier.Verify(ctx, rawIDToken)
	if err != nil {
		log.Printf("oidc: id_token verification failed: %v", err)
		http.Error(w, "id_token verification failed", http.StatusInternalServerError)
		return
	}

	nonceCookie, err := r.Cookie("oidc_nonce")
	if err != nil || idToken.Nonce != nonceCookie.Value {
		http.Error(w, "nonce mismatch", http.StatusBadRequest)
		return
	}

	// Clear OIDC cookies
	for _, name := range []string{"oidc_state", "oidc_nonce"} {
		http.SetCookie(w, &http.Cookie{
			Name:     name,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
		})
	}

	// Create a session
	token, err := newSessionToken()
	if err != nil {
		h.serverError(w, err)
		return
	}
	addSession(token)

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})

	http.Redirect(w, r, "/archive", http.StatusSeeOther)
}

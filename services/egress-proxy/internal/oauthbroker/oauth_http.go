package oauthbroker

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/oauthpage"
)

const (
	pkceStateTTL             = 10 * time.Minute
	pkceRandomBytes          = 32
	stateCookiePrefix        = "oauth_state_"
	popupCookiePrefix        = "oauth_popup_"
	oauthStatusPath          = "/oauth/status"
	oauthPathPrefix          = "/oauth/"
	oauthAssetsPrefix        = "/oauth/assets/"
	oauthActionStart         = "start"
	errUnknownOAuth2Provider = "unknown oauth2 provider"
)

func oauthAssetsDir(broker *Broker) string {
	getenv := os.Getenv
	if broker != nil && broker.getenv != nil {
		getenv = broker.getenv
	}
	if dir := strings.TrimSpace(getenv("OAUTH_ASSETS_DIR")); dir != "" {
		return dir
	}
	return oauthpage.DefaultAssetsDir
}

// OAuthHandler serves the LAN-only OAuth2 browser routes:
// GET /oauth/status, GET/HEAD /oauth/assets/{oauth.css,oauth.js},
// GET/POST /oauth/{provider}/start, GET/POST /oauth/{provider}/{account}/start,
// and GET /oauth/{provider}/callback.
func OAuthHandler(broker *Broker) http.Handler {
	assetHandler := http.StripPrefix(oauthAssetsPrefix, oauthpage.AssetHandler(oauthAssetsDir(broker)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, oauthAssetsPrefix) {
			assetHandler.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == oauthStatusPath {
			if r.Method != http.MethodGet {
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			handleOAuthStatus(w, r, broker)
			return
		}

		provider, account, action, ok := parseOAuthPath(r.URL.Path)
		if !ok {
			writeJSONError(w, http.StatusNotFound, "not found")
			return
		}

		switch action {
		case oauthActionStart:
			switch r.Method {
			case http.MethodGet:
				handleOAuthStartConfirm(w, r, broker, provider, account)
			case http.MethodPost:
				handleOAuthStartPost(w, r, broker, provider, account)
			default:
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		case "callback":
			if r.Method != http.MethodGet {
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			handleOAuthCallback(w, r, broker, provider)
		default:
			writeJSONError(w, http.StatusNotFound, "not found")
		}
	})
}

func parseOAuthPath(p string) (provider, account, action string, ok bool) {
	if !strings.HasPrefix(p, oauthPathPrefix) {
		return "", "", "", false
	}
	rest := strings.TrimPrefix(p, oauthPathPrefix)
	parts := strings.Split(rest, "/")
	switch len(parts) {
	case 2:
		if parts[0] == "" || parts[1] == "" {
			return "", "", "", false
		}
		if parts[1] == oauthActionStart {
			return parts[0], DefaultAccount, oauthActionStart, true
		}
		return parts[0], "", parts[1], true
	case 3:
		if parts[0] == "" || parts[1] == "" || parts[2] != oauthActionStart {
			return "", "", "", false
		}
		return parts[0], parts[1], oauthActionStart, true
	default:
		return "", "", "", false
	}
}

func handleOAuthStatus(w http.ResponseWriter, r *http.Request, broker *Broker) {
	statuses, err := broker.Status(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to load oauth status")
		return
	}
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{"providers": statuses})
}

func oauthCallbackPath(provider string) string {
	return "/oauth/" + url.PathEscape(provider) + "/callback"
}

func setOAuthCookie(w http.ResponseWriter, name, value, provider string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     oauthCallbackPath(provider),
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}

func oauthStartPath(provider, account string) string {
	if account != "" && account != DefaultAccount {
		return "/oauth/" + url.PathEscape(provider) + "/" + url.PathEscape(account) + "/start"
	}
	return "/oauth/" + url.PathEscape(provider) + "/start"
}

func handleOAuthStartConfirm(w http.ResponseWriter, r *http.Request, broker *Broker, provider, account string) {
	_, pc, acc, err := broker.lookupProviderAccount(provider, account)
	if err != nil || pc.AuthType != AuthTypeOAuth2 {
		writeOAuthError(w, r, http.StatusNotFound, provider, account, errUnknownOAuth2Provider, "")
		return
	}
	if broker.store == nil {
		writeOAuthError(w, r, http.StatusServiceUnavailable, provider, acc, "oauth store unavailable", "")
		return
	}
	displayAcc := ""
	if acc != DefaultAccount {
		displayAcc = acc
	}
	if r.URL.Query().Get("popup") == "1" {
		setOAuthCookie(w, popupCookiePrefix+provider, "1", provider, int(pkceStateTTL.Seconds()))
	} else {
		setOAuthCookie(w, popupCookiePrefix+provider, "", provider, -1)
	}
	oauthpage.WriteStart(w, http.StatusOK, oauthpage.StartData{
		Provider:   provider,
		Account:    displayAcc,
		ActionPath: oauthStartPath(provider, acc),
		Scopes:     pc.EffectiveScopes(acc),
	})
}

func handleOAuthStartPost(w http.ResponseWriter, r *http.Request, broker *Broker, provider, account string) {
	cfg, pc, acc, err := broker.lookupProviderAccount(provider, account)
	if err != nil || pc.AuthType != AuthTypeOAuth2 {
		writeOAuthError(w, r, http.StatusNotFound, provider, account, errUnknownOAuth2Provider, "")
		return
	}
	if broker.store == nil {
		writeOAuthError(w, r, http.StatusServiceUnavailable, provider, acc, "oauth store unavailable", "")
		return
	}
	startPath := oauthStartPath(provider, acc)
	if !isSameOrigin(r, cfg.CallbackBaseURL) {
		writeOAuthError(w, r, http.StatusForbidden, provider, acc, "cross-origin oauth start rejected", startPath)
		return
	}

	clientID := pc.ResolveClientID(broker.getenv)
	if clientID == "" {
		writeOAuthError(w, r, http.StatusServiceUnavailable, provider, acc, "provider client_id not configured", "")
		return
	}

	state, err := randomBase64URL(pkceRandomBytes)
	if err != nil {
		writeOAuthError(w, r, http.StatusInternalServerError, provider, acc, "failed to generate state", startPath)
		return
	}
	verifier, err := randomBase64URL(pkceRandomBytes)
	if err != nil {
		writeOAuthError(w, r, http.StatusInternalServerError, provider, acc, "failed to generate pkce verifier", startPath)
		return
	}

	expiresAt := broker.now().Add(pkceStateTTL)
	if err = broker.store.CreatePKCEState(r.Context(), provider, acc, state, verifier, expiresAt, MaxPendingPKCEStates); err != nil {
		if errors.Is(err, ErrTooManyPKCEStates) {
			writeOAuthError(w, r, http.StatusTooManyRequests, provider, acc, "too many pending authorization flows", startPath)
			return
		}
		writeOAuthError(w, r, http.StatusInternalServerError, provider, acc, "failed to store pkce state", startPath)
		return
	}

	setOAuthCookie(w, stateCookiePrefix+provider, state, provider, int(pkceStateTTL.Seconds()))

	challenge := pkceChallengeS256(verifier)
	redirectURI := strings.TrimRight(cfg.CallbackBaseURL, "/") + oauthCallbackPath(provider)

	authURL, err := url.Parse(pc.AuthURL)
	if err != nil {
		writeOAuthError(w, r, http.StatusInternalServerError, provider, acc, "invalid provider auth_url", "")
		return
	}
	q := authURL.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	if scopes := pc.EffectiveScopes(acc); len(scopes) > 0 {
		q.Set("scope", strings.Join(scopes, " "))
	}
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	authURL.RawQuery = q.Encode()

	http.Redirect(w, r, authURL.String(), http.StatusFound)
}

func handleOAuthCallback(w http.ResponseWriter, r *http.Request, broker *Broker, provider string) {
	popupCookie, popupErr := r.Cookie(popupCookiePrefix + provider)
	isPopup := popupErr == nil && popupCookie.Value == "1"
	setOAuthCookie(w, popupCookiePrefix+provider, "", provider, -1)

	_, pc, err := broker.lookupProvider(provider)
	if err != nil || pc.AuthType != AuthTypeOAuth2 {
		writeOAuthError(w, r, http.StatusNotFound, provider, "", errUnknownOAuth2Provider, "")
		return
	}
	if broker.store == nil {
		writeOAuthError(w, r, http.StatusServiceUnavailable, provider, "", "oauth store unavailable", "")
		return
	}

	// Only offer a default-account retry link before PKCE state is consumed
	// when the provider has no named accounts; otherwise the target account is
	// unknown until ConsumePKCEState succeeds.
	tryAgainURL := ""
	if len(pc.Accounts) == 0 {
		tryAgainURL = oauthStartPath(provider, DefaultAccount)
	}

	if errCode := strings.TrimSpace(r.URL.Query().Get("error")); errCode != "" {
		oauthpage.WriteError(w, http.StatusBadRequest, oauthpage.ErrorData{
			Provider:    provider,
			Message:     sanitizeErrorText(errCode),
			TryAgainURL: tryAgainURL,
		})
		return
	}

	state := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	if state == "" || code == "" {
		oauthpage.WriteError(w, http.StatusBadRequest, oauthpage.ErrorData{
			Provider:    provider,
			Message:     "Missing state or authorization code.",
			TryAgainURL: tryAgainURL,
		})
		return
	}

	cookie, err := r.Cookie(stateCookiePrefix + provider)
	if err != nil || !constantTimeEqual(cookie.Value, state) {
		writeOAuthError(w, r, http.StatusForbidden, provider, "", "invalid state cookie", tryAgainURL)
		return
	}

	// Clear the state-binding cookie immediately after verification.
	setOAuthCookie(w, stateCookiePrefix+provider, "", provider, -1)

	account, verifier, err := broker.store.ConsumePKCEState(r.Context(), provider, state)
	if err != nil {
		if errors.Is(err, ErrInvalidPKCEState) {
			oauthpage.WriteError(w, http.StatusBadRequest, oauthpage.ErrorData{
				Provider:    provider,
				Message:     "Authorization state expired or already used.",
				TryAgainURL: tryAgainURL,
			})
			return
		}
		oauthpage.WriteError(w, http.StatusInternalServerError, oauthpage.ErrorData{
			Provider:    provider,
			Message:     "Failed to verify authorization state.",
			TryAgainURL: tryAgainURL,
		})
		return
	}

	accountTryAgainURL := oauthStartPath(provider, account)
	displayAcc := ""
	if account != DefaultAccount {
		displayAcc = account
	}

	if _, err := broker.ExchangeAuthCode(r.Context(), provider, account, code, verifier); err != nil {
		oauthpage.WriteError(w, http.StatusBadGateway, oauthpage.ErrorData{
			Provider:    provider,
			Account:     displayAcc,
			Message:     "Token exchange failed.",
			TryAgainURL: accountTryAgainURL,
		})
		return
	}

	successData := oauthpage.SuccessData{
		Provider:  provider,
		Account:   displayAcc,
		Message:   oauthpage.FormatProviderLabel(provider) + " is ready to use in Aerial.",
		PopupMode: isPopup,
	}
	if !isPopup {
		successData.ReturnURL = "discord://"
		successData.ReturnLabel = "Back to Discord"
	}
	oauthpage.WriteSuccess(w, http.StatusOK, successData)
}

func writeOAuthError(w http.ResponseWriter, r *http.Request, status int, provider, account, msg, tryAgainURL string) {
	if oauthpage.WantsHTML(r) {
		displayAcc := ""
		if account != DefaultAccount {
			displayAcc = account
		}
		oauthpage.WriteError(w, status, oauthpage.ErrorData{
			Provider:    provider,
			Account:     displayAcc,
			Message:     msg,
			TryAgainURL: tryAgainURL,
		})
		return
	}
	writeJSONError(w, status, msg)
}

func isSameOrigin(r *http.Request, callbackBaseURL string) bool {
	sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if sfs == "" && origin == "" {
		return false
	}
	if sfs != "" && sfs != "same-origin" {
		return false
	}
	if origin == "" {
		return true
	}
	return originMatchesExpected(origin, callbackBaseURL, r.Host)
}

func originMatchesExpected(origin, callbackBaseURL, reqHost string) bool {
	originURL, err := url.Parse(origin)
	if err != nil || originURL.Host == "" {
		return false
	}
	if expected, err := url.Parse(callbackBaseURL); err == nil && expected.Host != "" {
		if strings.EqualFold(originURL.Scheme, expected.Scheme) && strings.EqualFold(originURL.Host, expected.Host) {
			return true
		}
	}
	return reqHost != "" && strings.EqualFold(originURL.Host, reqHost)
}

func constantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func randomBase64URL(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func pkceChallengeS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

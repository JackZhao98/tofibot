package extensions

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

var ErrNoToken = errors.New("OAuth token is unavailable")
var ErrOAuthAuthorizationRequired = errors.New("OAuth authorization is required")
var ErrAuthorizationRequired = ErrOAuthAuthorizationRequired

// Token preserves the existing private token-file format across SDK upgrades.
type Token struct {
	AccessToken  string    `json:"access_token"`
	TokenType    string    `json:"token_type"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	ExpiresIn    int64     `json:"expires_in,omitempty"`
	Scope        string    `json:"scope,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitzero"`
}

func (t *Token) IsExpired() bool { return !t.ExpiresAt.IsZero() && time.Now().After(t.ExpiresAt) }

type TokenStore interface {
	GetToken(context.Context) (*Token, error)
	SaveToken(context.Context, *Token) error
}
type memoryTokenStore struct {
	mu    sync.Mutex
	token *Token
}

func NewMemoryTokenStore() TokenStore { return &memoryTokenStore{} }
func (s *memoryTokenStore) GetToken(ctx context.Context) (*Token, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token == nil {
		return nil, ErrNoToken
	}
	copy := *s.token
	return &copy, nil
}
func (s *memoryTokenStore) SaveToken(ctx context.Context, token *Token) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	copy := *token
	s.token = &copy
	return nil
}

type OAuthFlowConfig struct {
	ClientID, ClientSecret, RedirectURI, AuthServerMetadataURL string
	// LoopbackOnly: the provider accepts only http://127.0.0.1 redirects, so
	// registration and the authorization request refuse any other one.
	LoopbackOnly bool
	Scopes       []string
	TokenStore   TokenStore
	PKCEEnabled  bool
}
type AuthServerMetadata = oauthex.AuthServerMeta

// OAuthHandler delegates OAuth URL/code/refresh mechanics to oauth2 and dynamic
// client registration to the official SDK. Manager owns state and persistence.
type OAuthHandler struct {
	cfg                    OAuthFlowConfig
	baseURL, expectedState string
	metadata               *AuthServerMetadata
	issParamSupported      bool
	// entra records that the authorization server is Microsoft Entra ID, which
	// rejects the RFC 8707 resource parameter next to v2.0 scopes
	// (AADSTS9010010: the resource does not match the requested scopes). The
	// scope itself names the resource (api://workiq.svc.cloud.microsoft/...),
	// so the parameter is omitted for Entra and kept for everyone else.
	entra bool
}

func NewOAuthHandler(cfg OAuthFlowConfig) *OAuthHandler { return &OAuthHandler{cfg: cfg} }
func (h *OAuthHandler) SetBaseURL(u string)             { h.baseURL = u }
func (h *OAuthHandler) SetExpectedState(s string)       { h.expectedState = s }
func (h *OAuthHandler) GetClientID() string             { return h.cfg.ClientID }
func (h *OAuthHandler) GetClientSecret() string         { return h.cfg.ClientSecret }
func (h *OAuthHandler) GetServerMetadata(ctx context.Context) (*AuthServerMetadata, error) {
	if h.metadata != nil {
		return h.metadata, nil
	}
	metadataURL := h.cfg.AuthServerMetadataURL
	if metadataURL == "" {
		_, resolved, err := discoverOAuthMetadata(ctx, h.baseURL)
		if err != nil {
			return nil, err
		}
		metadataURL = resolved
	}
	metadataURL = upgradeSameHostHTTP(metadataURL, h.baseURL)
	var md AuthServerMetadata
	var raw json.RawMessage
	status, err := fetchOAuthJSON(ctx, metadataURL, &raw)
	if err != nil {
		return nil, err
	}
	if status/100 != 2 {
		return nil, fmt.Errorf("OAuth metadata: HTTP %d", status)
	}
	if err := json.Unmarshal(raw, &md); err != nil {
		return nil, err
	}
	// RFC 9207: the server says whether every authorization response carries its issuer.
	var extra struct {
		IssParameterSupported bool `json:"authorization_response_iss_parameter_supported"`
	}
	_ = json.Unmarshal(raw, &extra)
	if md.AuthorizationEndpoint == "" || md.TokenEndpoint == "" {
		return nil, errors.New("OAuth metadata missing endpoints")
	}
	md.AuthorizationEndpoint = upgradeSameHostHTTP(md.AuthorizationEndpoint, h.baseURL)
	md.TokenEndpoint = upgradeSameHostHTTP(md.TokenEndpoint, h.baseURL)
	md.RegistrationEndpoint = upgradeSameHostHTTP(md.RegistrationEndpoint, h.baseURL)
	md.RevocationEndpoint = upgradeSameHostHTTP(md.RevocationEndpoint, h.baseURL)
	for _, endpoint := range []string{metadataURL, md.AuthorizationEndpoint, md.TokenEndpoint, md.RegistrationEndpoint, md.RevocationEndpoint} {
		if endpoint != "" {
			if err := ValidateRedirectURI(endpoint); err != nil {
				return nil, fmt.Errorf("OAuth metadata endpoint: %w", err)
			}
		}
	}
	if len(md.CodeChallengeMethodsSupported) > 0 && !contains(md.CodeChallengeMethodsSupported, "S256") {
		return nil, errors.New("OAuth metadata does not support S256 PKCE")
	}
	h.metadata = &md
	h.issParamSupported = extra.IssParameterSupported
	h.entra = isEntraEndpoint(md.AuthorizationEndpoint) || isEntraEndpoint(md.TokenEndpoint)
	return &md, nil
}

// IssuerCheck returns the issuer an authorization response must carry in its
// `iss` parameter (RFC 9207), when the server advertises that it sends one.
func (h *OAuthHandler) IssuerCheck() (issuer string, required bool) {
	if h.metadata == nil || !h.issParamSupported || h.metadata.Issuer == "" {
		return "", false
	}
	return h.metadata.Issuer, true
}
func (h *OAuthHandler) RegisterClient(ctx context.Context, name string) error {
	if h.cfg.LoopbackOnly {
		if err := ValidateLoopbackRedirect(h.cfg.RedirectURI); err != nil {
			return err
		}
	}
	md, err := h.GetServerMetadata(ctx)
	if err != nil {
		return err
	}
	registration, err := oauthex.RegisterClient(ctx, md.RegistrationEndpoint, &oauthex.ClientRegistrationMetadata{
		RedirectURIs: []string{h.cfg.RedirectURI}, TokenEndpointAuthMethod: "none", GrantTypes: []string{"authorization_code", "refresh_token"}, ResponseTypes: []string{"code"}, ClientName: name, Scope: strings.Join(h.cfg.Scopes, " "),
	}, oauthHTTPClient)
	if err != nil {
		return err
	}
	h.cfg.ClientID = registration.ClientID
	h.cfg.ClientSecret = registration.ClientSecret
	return nil
}
func (h *OAuthHandler) config(ctx context.Context) (*oauth2.Config, error) {
	if h.cfg.LoopbackOnly {
		if err := ValidateLoopbackRedirect(h.cfg.RedirectURI); err != nil {
			return nil, err
		}
	}
	md, err := h.GetServerMetadata(ctx)
	if err != nil {
		return nil, err
	}
	// A public client (no secret, registered with token_endpoint_auth_method
	// "none") must name itself with client_id in the body. Basic auth with an
	// empty password is rejected by servers that list only client_secret_basic
	// (Frappe/ERPNext answers 401).
	style := oauth2.AuthStyleInParams
	if h.cfg.ClientSecret != "" && contains(md.TokenEndpointAuthMethodsSupported, "client_secret_basic") && !contains(md.TokenEndpointAuthMethodsSupported, "client_secret_post") {
		style = oauth2.AuthStyleInHeader
	}
	return &oauth2.Config{ClientID: h.cfg.ClientID, ClientSecret: h.cfg.ClientSecret, RedirectURL: h.cfg.RedirectURI, Scopes: h.cfg.Scopes, Endpoint: oauth2.Endpoint{AuthURL: md.AuthorizationEndpoint, TokenURL: md.TokenEndpoint, AuthStyle: style}}, nil
}

// isEntraEndpoint reports whether an OAuth endpoint is Microsoft Entra ID's
// (the public cloud and the sovereign clouds), by exact host.
func isEntraEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "login.microsoftonline.com", "login.microsoftonline.us", "login.partner.microsoftonline.cn", "login.microsoftonline.de", "sts.windows.net":
		return true
	}
	return false
}

// resourceOption is the RFC 8707 resource binding for the MCP endpoint, or
// nothing when the authorization server is Entra ID (see the entra field).
// Callers must have resolved metadata through config first.
func (h *OAuthHandler) resourceOption() []oauth2.AuthCodeOption {
	if h.entra || h.baseURL == "" {
		return nil
	}
	return []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("resource", h.baseURL)}
}

func (h *OAuthHandler) GetAuthorizationURL(ctx context.Context, state, challenge string) (string, error) {
	cfg, err := h.config(ctx)
	if err != nil {
		return "", err
	}
	opts := append([]oauth2.AuthCodeOption{oauth2.SetAuthURLParam("code_challenge", challenge), oauth2.SetAuthURLParam("code_challenge_method", "S256")}, h.resourceOption()...)
	return cfg.AuthCodeURL(state, opts...), nil
}
func (h *OAuthHandler) ProcessAuthorizationResponse(ctx context.Context, code, state, verifier string) error {
	if subtle.ConstantTimeCompare([]byte(state), []byte(h.expectedState)) != 1 {
		return errors.New("OAuth state mismatch")
	}
	cfg, err := h.config(ctx)
	if err != nil {
		return err
	}
	opts := append([]oauth2.AuthCodeOption{oauth2.VerifierOption(verifier)}, h.resourceOption()...)
	token, err := cfg.Exchange(ctx, code, opts...)
	if err != nil {
		return err
	}
	return h.save(ctx, token, "")
}
func (h *OAuthHandler) save(ctx context.Context, token *oauth2.Token, oldRefresh string) error {
	refresh := token.RefreshToken
	if refresh == "" {
		refresh = oldRefresh
	}
	t := &Token{AccessToken: token.AccessToken, TokenType: token.TokenType, RefreshToken: refresh, ExpiresAt: token.Expiry, ExpiresIn: token.ExpiresIn}
	if scope, ok := token.Extra("scope").(string); ok {
		t.Scope = scope
	}
	return h.cfg.TokenStore.SaveToken(ctx, t)
}
func (h *OAuthHandler) RefreshToken(ctx context.Context, refresh string) (*Token, error) {
	cfg, err := h.config(ctx)
	if err != nil {
		return nil, err
	}
	// Preserve RFC 8707 resource binding during the RFC 6749 refresh grant.
	opts := append([]oauth2.AuthCodeOption{oauth2.SetAuthURLParam("grant_type", "refresh_token"), oauth2.SetAuthURLParam("refresh_token", refresh)}, h.resourceOption()...)
	token, err := cfg.Exchange(ctx, "", opts...)
	if err != nil {
		return nil, err
	}
	if err := h.save(ctx, token, refresh); err != nil {
		return nil, err
	}
	if token.RefreshToken == "" {
		token.RefreshToken = refresh
	}
	return &Token{AccessToken: token.AccessToken, TokenType: token.TokenType, RefreshToken: token.RefreshToken, ExpiresAt: token.Expiry, ExpiresIn: token.ExpiresIn}, nil
}
func ValidateRedirectURI(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return errors.New("invalid OAuth redirect URI")
	}
	if u.Scheme == "https" {
		return nil
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme == "http" && (strings.EqualFold(u.Hostname(), "localhost") || ip != nil && ip.IsLoopback()) {
		return nil
	}
	return errors.New("OAuth redirect URI must use HTTPS or HTTP localhost")
}
func generateOAuthState() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

type storedMCPOAuth struct{ store TokenStore }

var _ auth.OAuthHandler = storedMCPOAuth{}

func (h storedMCPOAuth) TokenSource(ctx context.Context) (oauth2.TokenSource, error) {
	t, err := h.store.GetToken(ctx)
	if errors.Is(err, ErrNoToken) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if t.IsExpired() || t.AccessToken == "" {
		return nil, ErrOAuthAuthorizationRequired
	}
	return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: t.AccessToken, TokenType: t.TokenType, RefreshToken: t.RefreshToken, Expiry: t.ExpiresAt}), nil
}
func (storedMCPOAuth) Authorize(_ context.Context, _ *http.Request, res *http.Response) error {
	if res.Body != nil {
		_ = res.Body.Close()
	}
	return ErrOAuthAuthorizationRequired
}

func (h *OAuthHandler) GetAuthorizationHeader(ctx context.Context) (string, error) {
	token, err := h.cfg.TokenStore.GetToken(ctx)
	if err != nil {
		return "", err
	}
	if token.IsExpired() {
		return "", ErrOAuthAuthorizationRequired
	}
	kind := token.TokenType
	if kind == "" {
		kind = "Bearer"
	}
	return kind + " " + token.AccessToken, nil
}

// upgradeSameHostHTTP turns an http:// URL on the same host as an https:// MCP endpoint into https://. A server behind a TLS proxy
// often does not know its public scheme and advertises http:// in its OAuth metadata (Frappe/ERPNext without host_name set): the
// browser then signs in over a plain-text URL, and the desktop app refuses it outright (owner 2026-12-16, erp.oakferrygoods.com).
// Only an upgrade on the very host the person already reaches over TLS; any other host or scheme is left as advertised.
func upgradeSameHostHTTP(raw, base string) string {
	if raw == "" || base == "" {
		return raw
	}
	u, err := url.Parse(raw)
	b, berr := url.Parse(base)
	if err != nil || berr != nil || u.Scheme != "http" || b.Scheme != "https" || !strings.EqualFold(u.Hostname(), b.Hostname()) || (u.Port() != "" && u.Port() != "80") {
		return raw
	}
	u.Scheme, u.Host = "https", b.Host
	return u.String()
}

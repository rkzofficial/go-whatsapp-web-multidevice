package oauth

import (
	"errors"
	"time"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/tenancy"
)

var (
	ErrInvalidGrant      = errors.New("invalid grant")
	ErrInvalidTarget     = errors.New("invalid target")
	ErrInvalidToken      = errors.New("invalid token")
	ErrRefreshReuse      = errors.New("refresh token reuse detected")
	ErrRegistrationLimit = errors.New("dynamic client registration limit reached")
)

type CredentialValidator func(username, password string) bool

// Accounts resolves changeable login names to revocable, stable grant subjects.
// It is used only by the shared dashboard. Slots are local to a workspace.
type Accounts interface {
	Authenticate(login, password string) (string, bool)
	ActiveSubject(subject string) bool
	Slots(subject string) []string
}

type Config struct {
	Accounts Accounts
	// Tenants constrains OAuth only. A nil directory preserves single-owner behavior.
	// The application must also isolate REST, dashboard, files and workers before enabling shared access.
	Tenants     *tenancy.Directory
	IssuerURL   string
	ResourceURL string
	StorageURI  string
	// Usernames enables startup reconciliation and bounds which subjects may use grants.
	// Leave nil for a custom credential validator that does not expose an account roster.
	Usernames []string
	// DeviceIDs lists the devices offered after sign-in on the consent step.
	// Nil offers none, so a grant can only allow every device.
	DeviceIDs func() []string
}

type Client struct {
	ID                      string
	Name                    string
	RedirectURIs            []string
	ApplicationType         string
	TokenEndpointAuthMethod string
	CreatedAt               time.Time
}

type AuthorizationGrant struct {
	ClientID      string
	Subject       string
	RedirectURI   string
	CodeChallenge string
	Resource      string
	Scope         string
}

type CodeExchange struct {
	ClientID     string
	Code         string
	RedirectURI  string
	CodeVerifier string
	Resource     string
}

type RefreshExchange struct {
	ClientID     string
	RefreshToken string
	Resource     string
}

type TokenPair struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    int64
	Scope        string
}

type Principal struct {
	Subject  string
	ClientID string
	Scope    string
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token,omitempty"`
	Scope        string `json:"scope,omitempty"`
}

package app

// AccountGateway is deliberately opt-in until the complete isolation release
// (including host provisioning and UI) passes acceptance. No public route can
// select a filesystem path, workspace instance or computer socket.
import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

type Account struct {
	ID                 string `json:"id"`
	Username           string `json:"username"`
	Email              string `json:"email"`
	Role               string `json:"role"`
	Disabled           bool   `json:"disabled"`
	MustChangePassword bool   `json:"must_change_password"`
	Legacy             bool   `json:"-"`
	// Deleting accounts are always disabled; the step/error pair tells the
	// admin where a stopped deletion will resume. Both are codes, not upstream text.
	Deleting    bool   `json:"deleting"`
	DeleteStep  string `json:"delete_step,omitempty"`
	DeleteError string `json:"delete_error,omitempty"`
}

// accountListItem is a row of GET /api/admin/accounts: the account and its group.
type accountListItem struct {
	Account
	Group *accountGroupRef `json:"group"`
}

type accountGroupRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type AccountGateway struct {
	root                *Server
	config              Config
	auth                *ownerAuth
	mu                  sync.Mutex
	workspaces          map[string]*Server
	active              map[string]map[*accountActiveRequest]context.CancelFunc
	closed              bool
	runtimeFactory      func(Config) (*Server, error)
	legacyComputerPhase string
	// computerOff is set by the host while it has detached the computers: no
	// reservation, ensure or reclaim goes to the Worker, and new workspaces start detached.
	computerOff   atomic.Bool
	deleteRunning map[string]bool
	runnerKey     runnerMasterKey
	runnerEpochs  runnerEpochCache
	// deleteHook lets tests fail a deletion step; nil in production.
	deleteHook func(step string) error
	downloads  downloadLimiter
	sweepStop  chan struct{}
	// Storage accounting (S3): cached host disk figures per computer.
	storageMu   sync.Mutex
	diskCache   map[string]accountDiskCapacity
	diskCacheAt time.Time
	// Organization resources: the vault under <data>/org (never a workspace's or
	// the root's own secrets directory), opened on first use. orgWriteMu
	// serializes resource writes.
	orgVault   *secretVault
	fileCache  fileStoreCache
	orgInitMu  sync.Mutex
	orgWriteMu sync.Mutex
	// orgWebEndpoints redirects an organization web-key probe; tests only.
	orgWebEndpoints map[string]string
	// policyApply tracks the detaches that follow a policy change.
	policyApply sync.WaitGroup
	// orgE2B is the organization's E2B template build (org_e2b.go): one at a time.
	orgE2B    orgE2BGate
	orgBuilds sync.WaitGroup
	// Remote backups (org_backup.go): one job at a time; restoring fences an account.
	fileJob fileJobGate
	// fileStepMu is held for one file move step and waited on by a starting backup.
	fileStepMu   sync.Mutex
	backupMu     sync.Mutex
	backupBusy   atomic.Bool
	backupCancel context.CancelFunc
	backupWG     sync.WaitGroup
	restoring    map[string]bool
}

func NewAccountGateway(c Config) (*AccountGateway, error) {
	if c.DataDir == "" {
		return nil, errors.New("account gateway requires explicit data directory")
	}
	if c.AccountDBMaxBytes == 0 {
		c.AccountDBMaxBytes = 1 << 30
	}
	controlConfig := c
	controlConfig.AccountControlPlane = true
	controlConfig.OwnerAuth = true
	root, err := NewServer(controlConfig)
	if err != nil {
		return nil, err
	}
	g := &AccountGateway{root: root, config: c, workspaces: map[string]*Server{}, active: map[string]map[*accountActiveRequest]context.CancelFunc{}}
	g.auth = root.ownerAuth
	if g.auth == nil {
		root.Close()
		return nil, errors.New("account gateway requires owner authentication")
	}
	tx, err := root.store.db.Begin()
	if err != nil {
		root.Close()
		return nil, err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`CREATE TABLE IF NOT EXISTS accounts(id TEXT PRIMARY KEY,username TEXT NOT NULL COLLATE NOCASE UNIQUE,email TEXT NOT NULL COLLATE NOCASE UNIQUE,role TEXT NOT NULL CHECK(role IN ('admin','user')),salt BLOB NOT NULL,password_hash BLOB NOT NULL,disabled INTEGER NOT NULL DEFAULT 0,must_change_password INTEGER NOT NULL DEFAULT 0,legacy INTEGER NOT NULL DEFAULT 0,created_at INTEGER NOT NULL);
 CREATE UNIQUE INDEX IF NOT EXISTS accounts_legacy ON accounts(legacy) WHERE legacy=1;
 CREATE TABLE IF NOT EXISTS account_sessions(token_hash BLOB PRIMARY KEY,account_id TEXT NOT NULL REFERENCES accounts(id),expires_at INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS account_migration(id INTEGER PRIMARY KEY CHECK(id=1),legacy_sessions_imported INTEGER NOT NULL DEFAULT 0);
 INSERT OR IGNORE INTO account_migration(id,legacy_sessions_imported) VALUES(1,0);
 CREATE TABLE IF NOT EXISTS account_bootstrap(id INTEGER PRIMARY KEY CHECK(id=1),consumed INTEGER NOT NULL DEFAULT 0);
 INSERT OR IGNORE INTO account_bootstrap(id,consumed) VALUES(1,0);
 INSERT OR IGNORE INTO accounts(id,username,email,role,salt,password_hash,legacy,created_at) SELECT 'legacy-owner',username,email,'admin',salt,password_hash,1,created_at FROM workspace_owner WHERE id=1;
 UPDATE account_bootstrap SET consumed=1 WHERE EXISTS(SELECT 1 FROM accounts) OR EXISTS(SELECT 1 FROM owner_auth_settings WHERE id=1 AND bootstrap_hash IS NULL);
 UPDATE owner_auth_settings SET bootstrap_hash=NULL WHERE id=1 AND (SELECT consumed FROM account_bootstrap WHERE id=1)=1;
 INSERT OR IGNORE INTO account_sessions(token_hash,account_id,expires_at) SELECT token_hash,'legacy-owner',expires_at FROM owner_sessions WHERE EXISTS(SELECT 1 FROM accounts WHERE id='legacy-owner') AND (SELECT legacy_sessions_imported FROM account_migration WHERE id=1)=0;
 UPDATE account_migration SET legacy_sessions_imported=1 WHERE id=1;`)
	if err != nil {
		root.Close()
		return nil, err
	}
	if _, err = tx.Exec(accountStorageDDL); err != nil {
		root.Close()
		return nil, err
	}
	if err = migrateOrgGroups(tx, g.providedComputerSource()); err != nil {
		root.Close()
		return nil, err
	}
	if err = ensureOrgUsageColumns(tx); err != nil {
		root.Close()
		return nil, err
	}
	if err = ensureAccountDeleteColumns(tx); err != nil {
		root.Close()
		return nil, err
	}
	if _, err = tx.Exec(backupStateDDL); err != nil {
		root.Close()
		return nil, err
	}
	if _, err = tx.Exec(fileMoveDDL); err != nil {
		root.Close()
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		root.Close()
		return nil, err
	}
	if err = g.validateLegacyComputer(context.Background()); err != nil {
		root.Close()
		return nil, err
	}
	if c.AccountMaintenance {
		return g, nil
	}
	// Background work belongs to enabled workspace runtimes, independent of login.
	rows, err := root.store.db.Query(`SELECT id,legacy FROM accounts WHERE disabled=0 AND must_change_password=0`)
	if err != nil {
		root.Close()
		return nil, err
	}
	var accounts []Account
	for rows.Next() {
		var a Account
		if err = rows.Scan(&a.ID, &a.Legacy); err != nil {
			break
		}
		accounts = append(accounts, a)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		root.Close()
		return nil, err
	}
	for _, a := range accounts {
		if _, err = g.workspace(a); err != nil {
			g.Close()
			return nil, err
		}
	}
	g.startExportSweeper()
	g.startBackupScheduler()
	g.startFileMove()
	return g, nil
}
func (g *AccountGateway) Close() error {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return nil
	}
	g.closed = true
	defer g.stopBackupScheduler()
	if g.sweepStop != nil {
		close(g.sweepStop)
		g.sweepStop = nil
	}
	for id := range g.active {
		g.cancelAccount(id)
	}
	workspaces := g.workspaces
	g.workspaces = map[string]*Server{}
	g.mu.Unlock()
	g.shutdownFileJobs()
	g.stopOrgE2BBuilds()
	g.policyApply.Wait()
	for _, s := range workspaces {
		s.Close()
	}
	return g.root.Close()
}
func (g *AccountGateway) Listen() string { return g.root.Listen() }

func (g *AccountGateway) Handler() http.Handler { return http.HandlerFunc(g.handle) }
func (g *AccountGateway) session(r *http.Request) (Account, bool) {
	a, _, ok := g.sessionToken(r)
	return a, ok
}

// sessionToken is the account and the token hash of the first valid session cookie the request carries.
func (g *AccountGateway) sessionToken(r *http.Request) (Account, []byte, bool) {
	var a Account
	if !g.auth.transportOK(r) {
		return a, nil, false
	}
	for _, token := range sessionTokens(r, g.cookieSecure(r)) {
		hash := sha256.Sum256([]byte(token))
		err := g.root.store.db.QueryRow(`SELECT a.id,a.username,a.email,a.role,a.disabled,a.must_change_password,a.legacy FROM account_sessions s JOIN accounts a ON a.id=s.account_id WHERE s.token_hash=? AND s.expires_at>? AND a.disabled=0`, hash[:], time.Now().Unix()).Scan(&a.ID, &a.Username, &a.Email, &a.Role, &a.Disabled, &a.MustChangePassword, &a.Legacy)
		if err == nil {
			return a, hash[:], true
		}
	}
	return Account{}, nil, false
}

// cookieSecure: the request came over TLS, or TLS ends at a proxy in front of the configured https origin.
func (g *AccountGateway) cookieSecure(r *http.Request) bool {
	return r.TLS != nil || strings.HasPrefix(strings.ToLower(g.root.publicOrigin), "https://")
}
func (g *AccountGateway) issue(w http.ResponseWriter, r *http.Request, id string) error {
	token := ownerRandom(32)
	hash := sha256.Sum256([]byte(token))
	expires := time.Now().Add(ownerSessionLifetime)
	_, err := g.root.store.db.Exec(`INSERT INTO account_sessions(token_hash,account_id,expires_at) VALUES(?,?,?)`, hash[:], id, expires.Unix())
	if err != nil {
		return err
	}
	r.Header.Del("Cookie")
	setSessionCookie(w, r, g.cookieSecure(r), token, expires)
	return nil
}

var (
	errInvalidAccountBootstrap = errors.New("setup secret is invalid or already consumed")
	// errAccountCapacity means the Worker refused the account's reservation
	// (disk, computer slots, or Worker not ready); setup stays open.
	errAccountCapacity    = errors.New("worker could not reserve the account")
	errAccountSetupClosed = errors.New("setup unavailable")
)

// Runs before owner-auth initialization reads the bootstrap file, so a
// multi-account database with accounts never regenerates setup authority.
func accountBootstrapState(s *Store) (closed bool, err error) {
	var accounts, bootstrap bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='accounts'), EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='account_bootstrap')`).Scan(&accounts, &bootstrap); err != nil {
		return false, err
	}
	var count, consumed int
	if accounts {
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM accounts`).Scan(&count); err != nil {
			return false, err
		}
	}
	if bootstrap {
		if err := s.db.QueryRow(`SELECT consumed FROM account_bootstrap WHERE id=1`).Scan(&consumed); err != nil {
			return false, err
		}
		if consumed != 0 && consumed != 1 {
			return false, errors.New("invalid account bootstrap state")
		}
	} else if accounts && count == 0 {
		return false, errors.New("missing account bootstrap state")
	}
	return count != 0 || consumed == 1, nil
}

func (g *AccountGateway) create(ctx context.Context, username, email, password string, first bool, bootstrapSecret string) (Account, error) {
	secretHash := sha256.Sum256([]byte(bootstrapSecret))
	if first {
		// Closed setup answers setup_unavailable; open setup checks the secret
		// before any hashing or Worker reservation.
		var consumed int
		var accounts bool
		err := g.root.store.db.QueryRowContext(ctx, `SELECT (SELECT consumed FROM account_bootstrap WHERE id=1), EXISTS(SELECT 1 FROM accounts)`).Scan(&consumed, &accounts)
		if err == nil && (consumed != 0 || accounts) {
			return Account{}, errAccountSetupClosed
		}
		var saved []byte
		if err == nil {
			err = g.root.store.db.QueryRowContext(ctx, `SELECT bootstrap_hash FROM owner_auth_settings WHERE id=1`).Scan(&saved)
		}
		if bootstrapSecret == "" || err != nil || subtle.ConstantTimeCompare(saved, secretHash[:]) != 1 {
			return Account{}, errInvalidAccountBootstrap
		}
	}
	if strings.TrimSpace(username) == "" && strings.TrimSpace(email) == "" {
		return Account{}, errors.New("username or email is required")
	}
	a := Account{ID: uuid.NewString(), Username: strings.TrimSpace(username), Email: strings.TrimSpace(email), Role: "user", MustChangePassword: !first}
	// An omitted email is a supported username-only invited account. Keep the
	// unique database identity populated without inventing a deliverable address.
	if a.Email == "" {
		a.Email = a.ID + "@account.invalid"
	}
	if a.Username == "" {
		a.Username = "user-" + a.ID
	}
	if e := checkAccountFields(a.Username, a.Email, password); e != nil {
		return Account{}, e
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return Account{}, err
	}
	hash, err := g.auth.hash(ctx, password, salt)
	if err != nil {
		return Account{}, err
	}
	tx, err := g.root.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Account{}, err
	}
	defer tx.Rollback()
	if first {
		a.Role = "admin"
		result, e := tx.ExecContext(ctx, `UPDATE owner_auth_settings SET bootstrap_hash=NULL WHERE id=1 AND bootstrap_hash=? AND (SELECT consumed FROM account_bootstrap WHERE id=1)=0 AND NOT EXISTS(SELECT 1 FROM accounts)`, secretHash[:])
		if e != nil {
			return Account{}, e
		}
		n, _ := result.RowsAffected()
		if n != 1 {
			return Account{}, errInvalidAccountBootstrap
		}
		result, e = tx.ExecContext(ctx, `UPDATE account_bootstrap SET consumed=1 WHERE id=1 AND consumed=0 AND NOT EXISTS(SELECT 1 FROM accounts)`)
		if e != nil {
			return Account{}, e
		}
		n, _ = result.RowsAffected()
		if n != 1 {
			return Account{}, errors.New("setup unavailable")
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO accounts(id,username,email,role,salt,password_hash,must_change_password,legacy,created_at) VALUES(?,?,?,?,?,?,?,?,?)`, a.ID, a.Username, a.Email, a.Role, salt, hash, a.MustChangePassword, a.Legacy, time.Now().Unix())
	if err != nil {
		return Account{}, err
	}
	if !a.Legacy {
		if _, err = g.computerRequest(ctx, "reserve", a.ID); err != nil {
			return Account{}, fmt.Errorf("%w: %v", errAccountCapacity, err)
		}
		// Keep an uncertain reservation after a commit error; orphan reconciliation
		// must prove no account/data exists before releasing its promise.
	}
	if err = tx.Commit(); err != nil {
		return a, err
	}
	if first {
		// Only the durable transaction authorizes setup; stale files cannot replay it.
		_ = removeOwnerBootstrap(g.auth.bootstrapPath)
	}
	return a, nil
}
func (g *AccountGateway) workspace(a Account) (*Server, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return nil, errors.New("account gateway closed")
	}
	if g.restoring[a.ID] {
		return nil, errAccountRestoring
	}
	var disabled bool
	if err := g.root.store.db.QueryRow(`SELECT disabled FROM accounts WHERE id=?`, a.ID).Scan(&disabled); err != nil || disabled {
		return nil, errors.New("account unavailable")
	}
	if s := g.workspaces[a.ID]; s != nil {
		return s, nil
	}
	if _, err := uuid.Parse(a.ID); err != nil && !a.Legacy {
		return nil, errors.New("invalid stored account identity")
	}
	// New runtimes start without owner credentials, engine, inherited MCP paths,
	// transcription key or the legacy personal computer. Provisioning is pending.
	c := Config{MaxPersonalComputers: g.config.MaxPersonalComputers, PersonalComputers: g.config.PersonalComputers, AccountDBMaxBytes: g.config.AccountDBMaxBytes, DataDir: filepath.Join(g.config.DataDir, "accounts", a.ID), UIDir: g.config.UIDir, Listen: g.root.listen, PublicOrigin: g.root.publicOrigin, Provider: "openai_codex", IsolatedWorkspace: true, Environment: g.root.instance.Environment, OwnerAllowLoopbackHTTP: g.config.OwnerAllowLoopbackHTTP}
	if a.Legacy {
		c = g.config
		c.AccountRuntime = true
		c.AccountControlPlane = false
	}
	if a.Legacy && g.legacyComputerPhase != "" {
		// Historical account IDs, store, credentials and sessions stay intact.
		// Both adoption and rollback use the current disk's account Guest Runner.
		c.IsolatedWorkspace = true
		c.LocalRunnerURL, c.LocalRunnerTokenFile = "", ""
	}
	if g.config.AccountMaintenance {
		c.AccountControlPlane = true // Metadata reads cannot start background jobs.
	}
	if (!a.Legacy || g.legacyComputerPhase == "worker") && g.config.AccountProvisionerSocket != "" {
		if !filepath.IsAbs(g.config.AccountComputerSocketRoot) {
			return nil, errors.New("absolute account socket root required")
		}
		c.ComputerSocket = filepath.Join(g.config.AccountComputerSocketRoot, g.computerIdentity(a), "control.sock")
		// The policy decides whether this account holds a VM at all: none, own and
		// provided/e2b start detached and are refused at ensure.
		pol, perr := g.policyFor(context.Background(), a.ID)
		c.ComputerStartDetached = g.computerOff.Load() || perr != nil || !computerAllowsVM(pol[capComputer])
		c.ComputerEnsure = func(ctx context.Context) error {
			if g.config.AccountMaintenance {
				return errors.New("account computer startup is fenced during maintenance")
			}
			if p, err := g.policyFor(ctx, a.ID); err != nil || !computerAllowsVM(p[capComputer]) {
				return errors.New(codeCapabilityOff + ": the policy gives this account no VM")
			}
			var disabled, change bool
			if err := g.root.store.db.QueryRowContext(ctx, `SELECT disabled,must_change_password FROM accounts WHERE id=?`, a.ID).Scan(&disabled, &change); err != nil || disabled || change {
				return errors.New("account computer unavailable")
			}
			_, err := g.computerRequest(ctx, "ensure", g.computerIdentity(a))
			return err
		}
	}
	g.configureAccountRunner(&c, a.ID)
	c.BrowserInstanceID = g.root.instance.ID
	c.BrowserSessionValid = func(r *http.Request) bool {
		current, ok := g.session(r)
		return ok && current.ID == a.ID && !current.MustChangePassword
	}
	c.AccountID = a.ID
	c.AccountIsAdmin = func() bool { return g.accountIsAdmin(a.ID) }
	g.wireStorage(&c, a)
	g.wirePolicy(&c, a)
	g.wireFileStore(&c, a)
	createRuntime := g.runtimeFactory
	if createRuntime == nil {
		createRuntime = NewServer
	}
	s, err := createRuntime(c)
	if err != nil {
		return nil, err
	}
	g.workspaces[a.ID] = s
	return s, nil
}
func (g *AccountGateway) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/exports/") {
		w.Header().Set("Cache-Control", "no-store")
	}
	if strings.HasPrefix(r.URL.Path, "/exports/") {
		g.serveDeletedExport(w, r)
		return
	}
	if account, token, ok := shareToken(r.URL.Path); ok {
		// A public share link names its account; the token alone authorizes the read (share.go).
		var a Account
		if account == "" || g.root.store.db.QueryRow(`SELECT id,username,email,role,disabled,must_change_password,legacy FROM accounts WHERE id=? AND disabled=0`, account).Scan(&a.ID, &a.Username, &a.Email, &a.Role, &a.Disabled, &a.MustChangePassword, &a.Legacy) != nil {
			http.NotFound(w, r)
			return
		}
		workspace, err := g.workspace(a)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		workspace.serveShare(w, r, token)
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		g.root.handle(w, r)
		return
	}
	if (strings.HasPrefix(r.URL.Path, hostControlRoute) || strings.HasPrefix(r.URL.Path, hostBackupRoute)) && g.serveHost(w, r) {
		return
	}
	if g.config.AccountMaintenance && r.Method != http.MethodGet && r.Method != http.MethodHead && r.URL.Path != "/api/auth/login" && r.URL.Path != "/api/auth/logout" {
		writeErr(w, 503, "maintenance", "workspace writes are fenced during ownership verification")
		return
	}
	if r.Method != http.MethodGet && (!g.root.originOK(r) || r.Header.Get("Sec-Fetch-Site") == "cross-site") {
		writeErr(w, 403, "csrf", "origin rejected")
		return
	}
	if r.URL.Path == "/api/server-info" && r.Method == http.MethodGet {
		workspace := g.root
		if account, valid := g.session(r); valid && !account.MustChangePassword {
			var err error
			workspace, err = g.workspace(account)
			if err != nil {
				writeErr(w, 503, "workspace_unavailable", "workspace unavailable")
				return
			}
		}
		auth := map[string]any{"mode": "accounts"}
		// The desktop client signs in over plain HTTP only to a server that allows it on the LAN.
		if g.auth != nil && g.auth.allowLAN {
			auth["lan_http"] = true
		}
		writeJSON(w, 200, map[string]any{"service": "tofi", "protocol_version": 1, "instance_id": workspace.instance.ID, "environment": workspace.instance.Environment, "hosting": g.root.hosting, "auth": auth, "desktop": desktopServerInfo(), "bot_browser": botBrowserServerInfo(), "bot_browser_features": botBrowserFeatures(), "notifications": notificationsServerInfo(), "local_folders": localFoldersServerInfo()})
		return
	}
	if workspace, served := g.deviceWorkspace(r); served {
		if workspace == nil {
			writeErr(w, 401, "unauthorized", "invalid device token")
			return
		}
		workspace.route(w, r)
		return
	}
	a, ok := g.session(r)
	if r.URL.Path == "/api/auth/session" && r.Method == http.MethodGet {
		var consumed int
		g.root.store.db.QueryRow(`SELECT consumed FROM account_bootstrap WHERE id=1`).Scan(&consumed)
		value := map[string]any{"enabled": true, "setup_required": consumed == 0, "authenticated": ok, "password_transport_allowed": g.auth.transportOK(r), "multi_account": true}
		if ok {
			value["owner"] = a
		}
		writeJSON(w, 200, value)
		return
	}
	if (r.URL.Path == "/api/auth/setup" || r.URL.Path == "/api/auth/setup/verify" || r.URL.Path == "/api/auth/login") && r.Method == http.MethodPost {
		if !g.auth.transportOK(r) {
			writeErr(w, 403, "transport", "secure password transport required")
			return
		}
		var loginAccount string
		limit := func(account string) bool {
			if g.auth.allowAttempt(r, account) {
				return true
			}
			writeErr(w, 429, "rate_limited", "try later")
			return false
		}
		// A closed setup is a cheap read; it must never spend the attempt budget.
		if r.URL.Path != "/api/auth/login" {
			var consumed int
			var accounts bool
			if g.root.store.db.QueryRow(`SELECT (SELECT consumed FROM account_bootstrap WHERE id=1), EXISTS(SELECT 1 FROM accounts)`).Scan(&consumed, &accounts) == nil && (consumed != 0 || accounts) {
				writeErr(w, 409, "setup_unavailable", "setup unavailable")
				return
			}
		}
		if r.URL.Path == "/api/auth/setup/verify" {
			var in struct {
				BootstrapSecret string `json:"bootstrap_secret"`
			}
			if decodeStrict(r, 8<<10, &in) != nil {
				writeErr(w, 400, "invalid_request", "invalid setup request")
				return
			}
			if !limit("") {
				return
			}
			var saved []byte
			err := g.root.store.db.QueryRow(`SELECT bootstrap_hash FROM owner_auth_settings WHERE id=1`).Scan(&saved)
			if !verifyBootstrapSecret(saved, err, in.BootstrapSecret) {
				writeErr(w, 401, "invalid_bootstrap", "setup secret is invalid or already consumed")
				return
			}
			writeJSON(w, 200, map[string]bool{"valid": true})
			return
		}
		if r.URL.Path == "/api/auth/setup" {
			var in struct {
				Username, Email, Password string
				BootstrapSecret           string `json:"bootstrap_secret"`
			}
			if decodeStrict(r, 8<<10, &in) != nil {
				writeErr(w, 400, "invalid_request", "invalid account")
				return
			}
			if !limit("") {
				return
			}
			created, err := g.create(r.Context(), in.Username, in.Email, in.Password, true, in.BootstrapSecret)
			if err != nil {
				if errors.Is(err, errInvalidAccountBootstrap) {
					writeErr(w, 401, "invalid_bootstrap", "setup secret is invalid or already consumed")
					return
				}
				var fe *accountFieldError
				if errors.As(err, &fe) {
					// Validation failures are not guesses at the secret.
					g.auth.refundAttempt(r, "")
					writeFieldErr(w, 400, fe)
					return
				}
				if errors.Is(err, errAccountCapacity) {
					log.Printf("[accounts] setup could not reserve the owner account: %v", err)
					g.auth.refundAttempt(r, "")
					writeErr(w, 503, "account_capacity", "the server could not reserve space for the account")
					return
				}
				writeErr(w, 409, "setup_unavailable", "setup unavailable or invalid fields")
				return
			}
			a = created
		} else {
			var in struct{ Identifier, Password string }
			if decodeStrict(r, 8<<10, &in) != nil || len(in.Password) > 1024 || len(in.Identifier) > 254 {
				writeErr(w, 400, "invalid_request", "invalid login")
				return
			}
			loginAccount = strings.TrimSpace(in.Identifier)
			if loginAccount == "" {
				loginAccount = "-"
			}
			if !limit(loginAccount) {
				return
			}
			var salt, saved []byte
			err := g.root.store.db.QueryRow(`SELECT id,salt,password_hash FROM accounts WHERE disabled=0 AND (username=? COLLATE NOCASE OR email=? COLLATE NOCASE)`, strings.TrimSpace(in.Identifier), strings.TrimSpace(in.Identifier)).Scan(&a.ID, &salt, &saved)
			if err != nil {
				writeErr(w, 401, "invalid_credentials", "invalid identifier or password")
				return
			}
			hash, err := g.auth.hash(r.Context(), in.Password, salt)
			if err != nil || subtle.ConstantTimeCompare(hash, saved) != 1 {
				writeErr(w, 401, "invalid_credentials", "invalid identifier or password")
				return
			}
		}
		if loginAccount != "" {
			g.auth.refundAttempt(r, loginAccount)
			g.auth.rememberSource(r, loginAccount)
		}
		if err := g.issue(w, r, a.ID); err != nil {
			writeErr(w, 500, "storage", "cannot create session")
			return
		}
		writeJSON(w, 200, g.sessionState(r))
		return
	}
	if !ok {
		writeErr(w, 401, "auth_required", "sign-in required")
		return
	}
	r, a, cleanup, valid := g.register(r)
	if !valid {
		writeErr(w, 401, "auth_required", "sign-in required")
		return
	}
	defer cleanup()
	if g.adminQuota(w, r, a) || g.adminResources(w, r, a) {
		return
	}
	if g.adminSpend(w, r, a) {
		return
	}
	if g.adminStorage(w, r, a) {
		return
	}
	if g.adminOrg(w, r, a) {
		return
	}
	if g.adminComputer(w, r, a) {
		return
	}
	if g.adminBackups(w, r, a) {
		return
	}
	if g.adminFileMove(w, r, a) {
		return
	}
	if g.manageAccount(w, r, a) {
		return
	}
	if a.MustChangePassword {
		writeErr(w, 403, "password_change_required", "change your initial password before using the workspace")
		return
	}
	if r.URL.Path == "/api/admin/capacity" {
		g.adminCapacity(w, r, a)
		return
	}
	if g.adminExports(w, r, a) {
		return
	}
	if r.URL.Path == "/api/admin/accounts" {
		if a.Role != "admin" {
			writeErr(w, 403, "forbidden", "admin required")
			return
		}
		switch r.Method {
		case http.MethodPost:
			var in struct{ Username, Email, Password string }
			if decodeStrict(r, 8<<10, &in) != nil {
				writeErr(w, 400, "invalid_request", "invalid account")
				return
			}
			if g.backupBusy.Load() {
				writeErr(w, 409, "backup_in_progress", "a backup is running; try again in a few minutes")
				return
			}
			created, err := g.create(r.Context(), in.Username, in.Email, in.Password, false, "")
			if err != nil {
				var fe *accountFieldError
				if errors.As(err, &fe) {
					writeFieldErr(w, 400, fe)
					return
				}
				writeErr(w, 400, "invalid_account", "invalid or duplicate account")
				return
			}
			writeJSON(w, 201, created)
			return
		case http.MethodGet:
			// Each account carries its group, so the list needs no policy call per account.
			rows, err := g.root.store.db.Query(`SELECT a.id,a.username,a.email,a.role,a.disabled,a.must_change_password,a.deleting,a.delete_step,a.delete_error,g.id,g.name FROM accounts a LEFT JOIN org_group_members m ON m.account_id=a.id LEFT JOIN org_groups g ON g.id=COALESCE(m.group_id,?) ORDER BY a.created_at,a.id`, groupSelfServe)
			if err != nil {
				writeErr(w, 500, "storage", "cannot list accounts")
				return
			}
			defer rows.Close()
			items := []accountListItem{}
			for rows.Next() {
				var item accountListItem
				var gid, gname sql.NullString
				if rows.Scan(&item.ID, &item.Username, &item.Email, &item.Role, &item.Disabled, &item.MustChangePassword, &item.Deleting, &item.DeleteStep, &item.DeleteError, &gid, &gname) != nil {
					writeErr(w, 500, "storage", "cannot list accounts")
					return
				}
				if gid.Valid {
					item.Group = &accountGroupRef{ID: gid.String, Name: gname.String}
				}
				items = append(items, item)
			}
			writeJSON(w, 200, items)
			return
		}
		writeErr(w, 405, "method_not_allowed", "unsupported method")
		return
	}
	// Central account management is never dispatched into a workspace. Codex
	// credentials belong to the selected workspace and remain available there.
	codexPath := r.URL.Path == "/api/auth/codex" || r.URL.Path == "/api/auth/codex/connect" || r.URL.Path == "/api/auth/codex/verify" || strings.HasPrefix(r.URL.Path, "/api/auth/codex/connect/")
	if (strings.HasPrefix(r.URL.Path, "/api/auth/") && !codexPath) || strings.HasPrefix(r.URL.Path, "/api/admin/") {
		writeErr(w, 403, "unavailable", "account management surface not available")
		return
	}
	if r.URL.Path == "/api/system/update" || strings.HasPrefix(r.URL.Path, "/api/system/update/") {
		if a.Role != "admin" {
			writeErr(w, 403, "forbidden", "admin required")
			return
		}
		g.root.serveSystemUpdate(w, r, strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/api/system/update"), "/"))
		return
	}
	// The size of a computer is set by an admin (/api/admin/accounts/{id}/resources). A member may read it
	// and restart to apply what the admin saved, but never write vCPUs, memory or disk.
	if strings.HasPrefix(r.URL.Path, "/api/computer/resources") && r.Method != http.MethodGet && !(r.Method == http.MethodPost && r.URL.Path == "/api/computer/resources/apply") {
		writeErr(w, 403, "quota_management_required", "Bot computer size is set by an admin")
		return
	}
	workspace, err := g.workspace(a)
	if err != nil {
		writeErr(w, 503, "workspace_unavailable", "workspace unavailable")
		return
	}
	workspace.route(w, r.WithContext(context.WithValue(r.Context(), portableAccountAuthKey{}, true)))
}

// deviceWorkspace routes the device routes of a personal computer (claim, poll,
// result, heartbeat) to the workspace whose tag its code or token carries. Those
// requests have no session by design: the one-time code or the device token is
// the credential, and the workspace checks it. served is false for every other
// request; a nil workspace with served true means the tag names no usable account.
func (g *AccountGateway) deviceWorkspace(r *http.Request) (*Server, bool) {
	if !strings.HasPrefix(r.URL.Path, "/api/computers/") || !ownerIndependentRoute(r) {
		return nil, false
	}
	var secret string
	if r.URL.Path == "/api/computers/pair" {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 32<<10+1))
		if err != nil || len(raw) > 32<<10 {
			return nil, true
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var in struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(raw, &in)
		secret = in.Code
	} else {
		secret = bearerToken(r)
	}
	tag := deviceTagOf(secret)
	if tag == "" {
		return nil, true
	}
	var a Account
	err := g.root.store.db.QueryRow(`SELECT id,username,email,role,disabled,must_change_password,legacy FROM accounts WHERE id=? AND disabled=0`, tag).Scan(&a.ID, &a.Username, &a.Email, &a.Role, &a.Disabled, &a.MustChangePassword, &a.Legacy)
	if err != nil {
		return nil, true
	}
	workspace, err := g.workspace(a)
	if err != nil {
		return nil, true
	}
	return workspace, true
}

// accountIsAdmin reads the account's current role on every call, so a demoted
// or disabled admin loses admin-only allowances at the next check.
func (g *AccountGateway) accountIsAdmin(id string) bool {
	var role string
	var disabled bool
	if err := g.root.store.db.QueryRow(`SELECT role,disabled FROM accounts WHERE id=?`, id).Scan(&role, &disabled); err != nil {
		return false
	}
	return role == "admin" && !disabled
}

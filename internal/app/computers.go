package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net/http"
	"path"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/JackZhao98/tofibot/internal/computer"
	"github.com/JackZhao98/tofibot/internal/computer/e2b"
	"github.com/JackZhao98/tofibot/internal/tooloutcome"
	"github.com/google/uuid"
)

const (
	computerPairTTL = 5 * time.Minute
	// computerOnlineWindow is how recent a poll or heartbeat must be for a device
	// to count as online. The desktop long-polls with wait=25 and beats every 10 s.
	computerOnlineWindow = 60 * time.Second
	computerJobTTL       = 60 * time.Second
	computerWaitTimeout  = 45 * time.Second
	maxComputerResult    = 1 << 20
	maxPendingPairings   = 8
	maxOutstandingJobs   = 32
)

var computerActions = map[string]bool{
	"assistant.codex": true, "assistant.claude": true,
	"browser.open": true, "browser.navigate": true, "browser.read": true, "browser.snapshot": true, "browser.click": true, "browser.type": true, "browser.key": true, "browser.scroll": true, "browser.back": true, "browser.close": true,
	"files.list": true, "files.read": true, "files.write": true,
	"screen.capture": true, "desktop.click": true, "desktop.type": true, "desktop.key": true,
	"sandbox.exec": true,
	// Folders the person granted to a Bot on a Mac (mac_folders.go). folders.read
	// also serves folders.list and folders.write also serves folders.edit.
	"folders.list": true, "folders.read": true, "folders.write": true, "folders.edit": true, "folders.exec": true,
	// The desktop vocabulary shared with the Bot computer. screen.capture is the
	// older name of desktop.capture and stays accepted both ways.
	"desktop.capture": true, "desktop.double_click": true, "desktop.triple_click": true,
	"desktop.move": true, "desktop.drag": true, "desktop.scroll": true,
}

// impliedByClick lists the actions a Mac that grants desktop.click also serves
// (the desktop app gates them on the same Accessibility grant).
// desktop.inspect is the server's own pre-review look at the Mac (front app,
// window, element under a point); it is not part of a Bot's vocabulary.
var impliedByClick = []string{"desktop.double_click", "desktop.triple_click", "desktop.move", "desktop.drag", "desktop.scroll", "desktop.inspect"}

// grantedAction reports whether a device that declared caps serves action.
func grantedAction(caps []string, action string) bool {
	for _, c := range caps {
		if c == action {
			return true
		}
		if (c == "screen.capture" && action == "desktop.capture") || (c == "desktop.capture" && action == "screen.capture") {
			return true
		}
		if (c == "folders.read" && action == "folders.list") || (c == "folders.write" && action == "folders.edit") {
			return true
		}
		if c == "desktop.click" {
			for _, a := range impliedByClick {
				if a == action {
					return true
				}
			}
		}
	}
	return false
}

// deviceActionName is the name a job carries for this device: the one it
// declared, so a client that only knows screen.capture still gets that.
func deviceActionName(caps []string, action string) string {
	var other string
	switch action {
	case "desktop.capture":
		other = "screen.capture"
	case "screen.capture":
		other = "desktop.capture"
	default:
		return action
	}
	for _, c := range caps {
		if c == action {
			return action
		}
	}
	for _, c := range caps {
		if c == other {
			return other
		}
	}
	return action
}

// servedActions lists every action name a device with caps serves.
func servedActions(caps []string) []string {
	var out []string
	for name := range computerActions {
		if grantedAction(caps, name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

type Computer struct {
	Features     []environmentFeature `json:"features"`
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Platform     string               `json:"platform"`
	Kind         string               `json:"kind"`
	Online       bool                 `json:"online"`
	Capabilities []string             `json:"capabilities"`
	LastSeen     string               `json:"last_seen,omitempty"`
	Region       string               `json:"region,omitempty"`
	// Status is the stored attachment state: attached, lost or detached.
	Status string `json:"status,omitempty"`
	// Default marks the computer a Bot uses when the person names none (the VM).
	Default bool `json:"default,omitempty"`
	// InUse is true while another Bot holds the computer's lock.
	InUse bool `json:"in_use,omitempty"`
}

type ComputerJob struct {
	ID        string          `json:"id"`
	DeviceID  string          `json:"device_id"`
	BotID     string          `json:"bot_id,omitempty"`
	RunID     string          `json:"run_id,omitempty"`
	Action    string          `json:"action"`
	Args      json.RawMessage `json:"args"`
	ExpiresAt string          `json:"expires_at"`
	Status    string          `json:"status,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     string          `json:"error,omitempty"`
}

// ComputerJobStatus is the device-facing cancellation snapshot. Do not expose
// action arguments, results or other devices' jobs through this endpoint.
type ComputerJobStatus struct {
	ID        string `json:"id"`
	DeviceID  string `json:"device_id"`
	Status    string `json:"status"`
	ExpiresAt string `json:"expires_at"`
	LeaseMS   int64  `json:"lease_ms"`
}

func migrateComputers(db *sql.DB) error {
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS computer_pairings(
 code_hash BLOB PRIMARY KEY, created_at TEXT NOT NULL, expires_at TEXT NOT NULL, used_at TEXT
);
CREATE INDEX IF NOT EXISTS computer_pairings_created ON computer_pairings(created_at);
CREATE TABLE IF NOT EXISTS computers(
 id TEXT PRIMARY KEY, name TEXT NOT NULL, platform TEXT NOT NULL,
 kind TEXT NOT NULL DEFAULT 'personal', token_hash BLOB NOT NULL,
 capabilities TEXT NOT NULL, last_seen TEXT NOT NULL, created_at TEXT NOT NULL, revoked_at TEXT
);
CREATE TABLE IF NOT EXISTS computer_jobs(
 id TEXT PRIMARY KEY, device_id TEXT NOT NULL, bot_id TEXT NOT NULL DEFAULT '', run_id TEXT NOT NULL DEFAULT '',
 action TEXT NOT NULL, args TEXT NOT NULL, status TEXT NOT NULL,
 result TEXT, error TEXT, created_at TEXT NOT NULL, expires_at TEXT NOT NULL,
 claimed_at TEXT, completed_at TEXT
);
CREATE INDEX IF NOT EXISTS computer_jobs_device_status ON computer_jobs(device_id,status,created_at);
CREATE INDEX IF NOT EXISTS computer_jobs_run ON computer_jobs(run_id,status);
`)
	if err != nil {
		return err
	}
	if err = ensureColumn(db, "computer_pairings", "pairing_id", `ALTER TABLE computer_pairings ADD COLUMN pairing_id TEXT`); err != nil {
		return err
	}
	if err = ensureColumn(db, "computer_pairings", "device_id", `ALTER TABLE computer_pairings ADD COLUMN device_id TEXT`); err != nil {
		return err
	}
	if _, err = db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS computer_pairings_id ON computer_pairings(pairing_id) WHERE pairing_id IS NOT NULL`); err != nil {
		return err
	}
	return migrateComputerRows(db)
}

// recoverComputerJobs is called after OpenStore has changed uncertain running
// parent runs to interrupted. Claimed device actions are never reissued.
func recoverComputerJobs(db *sql.DB) error {
	t := now()
	if _, err := db.Exec(`UPDATE computer_jobs SET status='interrupted',error='service restarted after claim',completed_at=? WHERE status='running'`, t); err != nil {
		return err
	}
	_, err := db.Exec(`UPDATE computer_jobs SET status='cancelled',error='parent run is no longer active',completed_at=?
 WHERE status='pending' AND run_id<>'' AND NOT EXISTS(SELECT 1 FROM runs WHERE runs.id=computer_jobs.run_id AND runs.status='running')`, t)
	return err
}

func randomSecret(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func secretHash(v string) []byte {
	h := sha256.Sum256([]byte(v))
	return h[:]
}

func decodeStrict(r *http.Request, max int64, v any) error {
	d := json.NewDecoder(io.LimitReader(r.Body, max+1))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if err := d.Decode(&struct{}{}); err != io.EOF {
		return errors.New("request must contain one JSON value")
	}
	return nil
}

func (s *Store) createComputerPairing() (string, string, error) {
	_, code, expires, err := s.createComputerPairingWithID()
	return code, expires, err
}

func (s *Store) createComputerPairingWithID() (string, string, string, error) {
	code, err := randomSecret(18)
	if err != nil {
		return "", "", "", err
	}
	code = s.taggedSecret(code)
	pairingID := uuid.NewString()
	t := time.Now().UTC()
	tx, err := s.db.Begin()
	if err != nil {
		return "", "", "", err
	}
	defer tx.Rollback()
	// Retain a short issuance history so consuming a code cannot bypass the
	// per-minute bound. Old hashes contain no usable pairing secret.
	if _, err = tx.Exec(`DELETE FROM computer_pairings WHERE created_at<?`, t.Add(-24*time.Hour).Format(time.RFC3339Nano)); err != nil {
		return "", "", "", err
	}
	var pending, recent int
	if err = tx.QueryRow(`SELECT COUNT(*) FROM computer_pairings WHERE used_at IS NULL AND expires_at>?`, t.Format(time.RFC3339Nano)).Scan(&pending); err != nil {
		return "", "", "", err
	}
	if err = tx.QueryRow(`SELECT COUNT(*) FROM computer_pairings WHERE created_at>?`, t.Add(-time.Minute).Format(time.RFC3339Nano)).Scan(&recent); err != nil {
		return "", "", "", err
	}
	if pending >= maxPendingPairings || recent >= maxPendingPairings {
		return "", "", "", errors.New("too many pending pairing requests")
	}
	expires := t.Add(computerPairTTL).Format(time.RFC3339Nano)
	if _, err = tx.Exec(`INSERT INTO computer_pairings(code_hash,created_at,expires_at,pairing_id) VALUES(?,?,?,?)`, secretHash(code), t.Format(time.RFC3339Nano), expires, pairingID); err != nil {
		return "", "", "", err
	}
	return pairingID, code, expires, tx.Commit()
}

type ComputerPairingStatus struct {
	Status   string `json:"status"`
	DeviceID string `json:"device_id,omitempty"`
	Name     string `json:"device_name,omitempty"`
}

func (s *Store) computerPairingStatus(id string) (ComputerPairingStatus, error) {
	var expires, used string
	var device, name sql.NullString
	err := s.db.QueryRow(`SELECT p.expires_at,COALESCE(p.used_at,''),p.device_id,c.name FROM computer_pairings p LEFT JOIN computers c ON c.id=p.device_id AND c.revoked_at IS NULL WHERE p.pairing_id=?`, id).Scan(&expires, &used, &device, &name)
	if err != nil {
		return ComputerPairingStatus{}, err
	}
	if used != "" {
		if device.Valid && name.Valid {
			return ComputerPairingStatus{Status: "paired", DeviceID: device.String, Name: name.String}, nil
		}
		return ComputerPairingStatus{Status: "expired"}, nil
	}
	if expires <= now() {
		return ComputerPairingStatus{Status: "expired"}, nil
	}
	return ComputerPairingStatus{Status: "pending"}, nil
}

func normalizeCapabilities(in []string) ([]string, error) {
	if len(in) > len(computerActions) {
		return nil, errors.New("too many capabilities")
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, capability := range in {
		if !computerActions[capability] {
			return nil, fmt.Errorf("unsupported capability %q", capability)
		}
		if !seen[capability] {
			seen[capability] = true
			out = append(out, capability)
		}
	}
	return out, nil
}

func (s *Store) pairComputer(code, name, platform string, capabilities []string) (string, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 120 || (platform != "darwin" && platform != "linux" && platform != "windows") {
		return "", "", errors.New("valid name and a platform of darwin, linux or windows are required")
	}
	caps, err := normalizeCapabilities(capabilities)
	if err != nil {
		return "", "", err
	}
	if len(caps) == 0 {
		return "", "", errors.New("capabilities must contain one or more supported actions")
	}
	if len(code) < 20 || len(code) > 128 {
		return "", "", errors.New("invalid or expired pairing code")
	}
	token, err := randomSecret(32)
	if err != nil {
		return "", "", err
	}
	token = s.taggedSecret(token)
	id, t := uuid.NewString(), now()
	tx, err := s.db.Begin()
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback()
	limit := s.maxPersonalComputers
	if limit <= 0 {
		limit = DefaultMaxPersonalComputers
	}
	var have int
	if err = tx.QueryRow(`SELECT COUNT(*) FROM computers WHERE kind='personal' AND revoked_at IS NULL`).Scan(&have); err != nil {
		return "", "", err
	}
	if have >= limit {
		return "", "", errTooManyComputers
	}
	res, err := tx.Exec(`UPDATE computer_pairings SET used_at=?,device_id=? WHERE code_hash=? AND used_at IS NULL AND expires_at>?`, t, id, secretHash(code), t)
	if err != nil {
		return "", "", err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return "", "", errors.New("invalid or expired pairing code")
	}
	capJSON, _ := json.Marshal(caps)
	if _, err = tx.Exec(`INSERT INTO computers(id,name,platform,kind,token_hash,capabilities,last_seen,created_at) VALUES(?,?,?,?,?,?,?,?)`, id, name, platform, computer.RowKindPersonal, secretHash(token), string(capJSON), t, t); err != nil {
		return "", "", err
	}
	return id, token, tx.Commit()
}

func (s *Store) listComputers(instanceID string) ([]Computer, error) {
	out := []Computer{{ID: "host:" + instanceID, Name: "Service host", Platform: runtime.GOOS, Kind: "host", Online: true, Capabilities: []string{"host.info"}}}
	rows, err := s.db.Query(`SELECT id,name,platform,kind,region,status,capabilities,last_seen FROM computers WHERE kind<>'vm' AND revoked_at IS NULL ORDER BY created_at,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cutoff := time.Now().UTC().Add(-computerOnlineWindow)
	for rows.Next() {
		var c Computer
		var raw string
		var region sql.NullString
		if err = rows.Scan(&c.ID, &c.Name, &c.Platform, &c.Kind, &region, &c.Status, &raw, &c.LastSeen); err != nil {
			return nil, err
		}
		if region.Valid {
			c.Region = region.String
		}
		_ = json.Unmarshal([]byte(raw), &c.Capabilities)
		last, parseErr := time.Parse(time.RFC3339Nano, c.LastSeen)
		c.Online = parseErr == nil && last.After(cutoff) && c.Status == computerRowAttached
		out = append(out, c)
	}
	return out, rows.Err()
}

// computerRecentlySeen reports a last_seen stamp inside computerOnlineWindow.
func computerRecentlySeen(lastSeen string) bool {
	last, err := time.Parse(time.RFC3339Nano, lastSeen)
	return err == nil && last.After(time.Now().UTC().Add(-computerOnlineWindow))
}

// onlineFirst orders online computers before offline ones, keeping order otherwise.
func onlineFirst(items []Computer) {
	sort.SliceStable(items, func(i, j int) bool { return items[i].Online && !items[j].Online })
}

func bearerToken(r *http.Request) string {
	v := r.Header.Get("Authorization")
	if !strings.HasPrefix(v, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(v, "Bearer "))
}

func authenticateDevice(q interface{ QueryRow(string, ...any) *sql.Row }, id, token string) error {
	if token == "" {
		return errors.New("unauthorized")
	}
	var stored []byte
	var revoked sql.NullString
	if err := q.QueryRow(`SELECT token_hash,revoked_at FROM computers WHERE id=?`, id).Scan(&stored, &revoked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("unauthorized")
		}
		return err
	}
	given := secretHash(token)
	if revoked.Valid || len(stored) != len(given) || subtle.ConstantTimeCompare(stored, given) != 1 {
		return errors.New("unauthorized")
	}
	return nil
}

func (s *Store) revokeComputer(id string) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	t := now()
	res, err := tx.Exec(`UPDATE computers SET revoked_at=? WHERE id=? AND kind<>'vm' AND revoked_at IS NULL`, t, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return false, nil
	}
	if _, err = tx.Exec(`UPDATE computer_jobs SET status='cancelled',error='computer revoked',completed_at=? WHERE device_id=? AND status IN ('pending','running')`, t, id); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *Store) updateComputerCapabilities(id, token string, capabilities []string) ([]string, error) {
	caps, err := normalizeCapabilities(capabilities)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authenticateDevice(tx, id, token); err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(caps)
	if _, err = tx.Exec(`UPDATE computers SET capabilities=?,last_seen=? WHERE id=? AND revoked_at IS NULL`, string(raw), now(), id); err != nil {
		return nil, err
	}
	query := `UPDATE computer_jobs SET status='cancelled',error='computer capability no longer granted',completed_at=? WHERE device_id=? AND status IN ('pending','running')`
	args := []any{now(), id}
	if served := servedActions(caps); len(served) > 0 {
		query += ` AND action NOT IN (` + strings.TrimRight(strings.Repeat("?,", len(served)), ",") + `)`
		for _, name := range served {
			args = append(args, name)
		}
	}
	if _, err = tx.Exec(query, args...); err != nil {
		return nil, err
	}
	return caps, tx.Commit()
}

func validateComputerArgs(action string, raw json.RawMessage) error {
	if strings.HasPrefix(action, "browser.") {
		return validateBrowserArgs(action, raw)
	}
	if strings.HasPrefix(action, "folders.") {
		return validateFolderArgs(action, raw)
	}
	if len(raw) == 0 || len(raw) > maxComputerResult || !json.Valid(raw) {
		return errors.New("args must be a JSON object no larger than 1 MiB")
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return errors.New("args must be a JSON object")
	}
	strict := func(v any) error {
		d := json.NewDecoder(strings.NewReader(string(raw)))
		d.DisallowUnknownFields()
		return d.Decode(v)
	}
	validPath := func(p string, optional bool) error {
		clean := path.Clean(p)
		if (!optional && p == "") || len(p) > 4096 || strings.IndexByte(p, 0) >= 0 || path.IsAbs(p) || clean == ".." || strings.HasPrefix(clean, "../") {
			return errors.New("invalid path")
		}
		return nil
	}
	switch action {
	case "files.list":
		var v struct {
			Path string `json:"path"`
		}
		if err := strict(&v); err != nil {
			return errors.New("files.list args require only optional path")
		}
		return validPath(v.Path, true)
	case "files.read":
		var v struct {
			Path string `json:"path"`
		}
		if err := strict(&v); err != nil {
			return errors.New("files.read args require path")
		}
		return validPath(v.Path, false)
	case "files.write":
		var v struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := strict(&v); err != nil || len(v.Content) > 256<<10 {
			return errors.New("files.write args require bounded path and content")
		}
		return validPath(v.Path, false)
	case "screen.capture", "desktop.capture":
		var v struct {
			Display *int   `json:"display"`
			Detail  string `json:"detail"`
			Effect  string `json:"effect"`
		}
		if err := strict(&v); err != nil || (v.Display != nil && (*v.Display < 0 || *v.Display > 15)) || len(v.Detail) > 32 || len(v.Effect) > 32 {
			return errors.New(action + " takes only optional display and detail")
		}
		return nil
	case "desktop.click", "desktop.double_click", "desktop.triple_click":
		var v struct {
			X      *float64 `json:"x"`
			Y      *float64 `json:"y"`
			Button any      `json:"button"`
			Clicks *int     `json:"clicks"`
			pointShot
		}
		if err := strict(&v); err != nil || !boundedPoint(v.X, v.Y) || !validButton(v.Button) || (v.Clicks != nil && (*v.Clicks < 1 || *v.Clicks > 3)) || !v.pointShot.valid() {
			return errors.New(action + " requires bounded x, y, and optional button (left, right, middle), clicks and screenshot size")
		}
		return nil
	case "desktop.move":
		var v struct {
			X *float64 `json:"x"`
			Y *float64 `json:"y"`
			pointShot
		}
		if err := strict(&v); err != nil || !boundedPoint(v.X, v.Y) || !v.pointShot.valid() {
			return errors.New("desktop.move requires bounded x and y")
		}
		return nil
	case "desktop.drag":
		type end struct {
			X *float64 `json:"x"`
			Y *float64 `json:"y"`
		}
		var v struct {
			From   *end `json:"from"`
			To     *end `json:"to"`
			Button any  `json:"button"`
			pointShot
		}
		if err := strict(&v); err != nil || v.From == nil || v.To == nil || !boundedPoint(v.From.X, v.From.Y) || !boundedPoint(v.To.X, v.To.Y) || !validButton(v.Button) || !v.pointShot.valid() {
			return errors.New("desktop.drag requires bounded from {x,y} and to {x,y}")
		}
		return nil
	case "desktop.scroll":
		var v struct {
			X         *float64 `json:"x"`
			Y         *float64 `json:"y"`
			Direction string   `json:"direction"`
			Amount    *int     `json:"amount"`
			pointShot
		}
		if err := strict(&v); err != nil || (v.Direction != "up" && v.Direction != "down" && v.Direction != "left" && v.Direction != "right") ||
			(v.Amount != nil && (*v.Amount < 1 || *v.Amount > 20)) || (v.X == nil) != (v.Y == nil) || (v.X != nil && !boundedPoint(v.X, v.Y)) || !v.pointShot.valid() {
			return errors.New("desktop.scroll requires direction (up, down, left, right), optional amount 1-20 and x, y together")
		}
		return nil
	case "desktop.inspect":
		var v struct {
			X *float64 `json:"x"`
			Y *float64 `json:"y"`
			pointShot
		}
		if err := strict(&v); err != nil || (v.X == nil) != (v.Y == nil) || (v.X != nil && !boundedPoint(v.X, v.Y)) || !v.pointShot.valid() {
			return errors.New("desktop.inspect takes an optional x and y together")
		}
		return nil
	case "desktop.type":
		var v struct {
			Text   *string `json:"text"`
			Effect string  `json:"effect"`
		}
		if err := strict(&v); err != nil || v.Text == nil || len(*v.Text) > 65536 || len(v.Effect) > 32 {
			return errors.New("desktop.type requires bounded text")
		}
		return nil
	case "desktop.key":
		var v struct {
			Key       string   `json:"key"`
			Modifiers []string `json:"modifiers"`
			Effect    string   `json:"effect"`
		}
		if err := strict(&v); err != nil || v.Key == "" || len(v.Key) > 64 || len(v.Modifiers) > 8 || len(v.Effect) > 32 {
			return errors.New("desktop.key requires key and optional modifiers")
		}
		// The desktop app reads the same names, in any letter case.
		for _, m := range v.Modifiers {
			if _, ok := macModifierNames[strings.ToLower(m)]; !ok {
				return errors.New("unsupported key modifier; use cmd, ctrl, alt or shift")
			}
		}
		return nil
	case "assistant.codex", "assistant.claude":
		if _, ok := assistantPrompt(raw); !ok {
			return errors.New("local assistant takes only a prompt up to 4096 bytes")
		}
		return nil
	case "sandbox.exec":
		var v struct {
			Command string `json:"command"`
		}
		if err := strict(&v); err != nil || strings.TrimSpace(v.Command) == "" || len(v.Command) > 16<<10 || strings.IndexByte(v.Command, 0) >= 0 {
			return errors.New("sandbox.exec args require only a non-empty command up to 16 KiB")
		}
		return nil
	default:
		return errors.New("unsupported action")
	}
}

// pointShot is the optional size of the screenshot a coordinate was read from.
type pointShot struct {
	ScreenshotWidth  *int   `json:"screenshot_width"`
	ScreenshotHeight *int   `json:"screenshot_height"`
	Effect           string `json:"effect"`
}

func (p pointShot) valid() bool {
	if (p.ScreenshotWidth == nil) != (p.ScreenshotHeight == nil) || len(p.Effect) > 32 {
		return false
	}
	for _, n := range []*int{p.ScreenshotWidth, p.ScreenshotHeight} {
		if n != nil && (*n < 1 || *n > 8192) {
			return false
		}
	}
	return true
}

func boundedPoint(x, y *float64) bool {
	return x != nil && y != nil && *x >= 0 && *y >= 0 && *x <= 100000 && *y <= 100000
}

// validButton accepts the names left, right, middle and the xdotool numbers 1-3.
func validButton(b any) bool {
	switch v := b.(type) {
	case nil:
		return true
	case string:
		return v == "" || v == "left" || v == "right" || v == "middle"
	case float64:
		return v == 1 || v == 2 || v == 3
	}
	return false
}

func validateHostInfoArgs(raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	var empty struct{}
	if err := d.Decode(&empty); err != nil {
		return errors.New("host.info takes no args")
	}
	return nil
}

func (s *Store) queueComputerJob(r Run, deviceID, action string, args json.RawMessage) (ComputerJob, error) {
	if isLocalAssistant(action) && (r.BotID == "" || r.ID == "") {
		return ComputerJob{}, tooloutcome.InvalidArguments("local assistants require an approved run")
	}
	if browserActions[action] && r.BotID == "" {
		return ComputerJob{}, browserError("app_not_allowed", "not_executed")
	}
	if err := validateComputerArgs(action, args); err != nil {
		return ComputerJob{}, tooloutcome.InvalidArguments(err.Error())
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ComputerJob{}, err
	}
	defer tx.Rollback()
	if r.ID != "" {
		var status, botID string
		if err = tx.QueryRow(`SELECT status,bot_id FROM runs WHERE id=?`, r.ID).Scan(&status, &botID); err != nil || status != "running" || botID != r.BotID {
			return ComputerJob{}, tooloutcome.New(tooloutcome.Denied, "run_inactive", "not_executed", "parent run is not active", "explain_blocker").Err()
		}
	}
	var capsRaw, lastSeen string
	if err = tx.QueryRow(`SELECT capabilities,last_seen FROM computers WHERE id=? AND revoked_at IS NULL`, deviceID).Scan(&capsRaw, &lastSeen); err != nil {
		return ComputerJob{}, tooloutcome.InvalidArguments("computer not found")
	}
	last, _ := time.Parse(time.RFC3339Nano, lastSeen)
	if !last.After(time.Now().UTC().Add(-computerOnlineWindow)) {
		return ComputerJob{}, tooloutcome.New(tooloutcome.Permanent, "computer_offline", "not_executed", "computer is offline", "explain_blocker").Err()
	}
	var caps []string
	_ = json.Unmarshal([]byte(capsRaw), &caps)
	if !grantedAction(caps, action) {
		return ComputerJob{}, capabilityNotGrantedOutcome(action).Err()
	}
	action = deviceActionName(caps, action)
	var outstanding int
	if err = tx.QueryRow(`SELECT COUNT(*) FROM computer_jobs WHERE device_id=? AND status IN ('pending','running')`, deviceID).Scan(&outstanding); err != nil {
		return ComputerJob{}, err
	}
	if outstanding >= maxOutstandingJobs {
		return ComputerJob{}, tooloutcome.New(tooloutcome.Permanent, "computer_queue_full", "not_executed", "computer has too many outstanding jobs", "explain_blocker").Err()
	}
	if strings.HasPrefix(action, "folders.") {
		if err = folderQueueRoom(tx, deviceID, r.BotID, action); err != nil {
			return ComputerJob{}, err
		}
	}
	t := time.Now().UTC()
	ttl := computerJobTTL
	if browserActions[action] {
		ttl = 30 * time.Second
	}
	if action == "folders.exec" {
		// A command may run for its whole timeout after the claim: the expiry covers both.
		ttl = computerJobTTL + folderExecTimeout(args)
	}
	j := ComputerJob{ID: uuid.NewString(), DeviceID: deviceID, BotID: r.BotID, RunID: r.ID, Action: action, Args: append(json.RawMessage(nil), args...), ExpiresAt: t.Add(ttl).Format(time.RFC3339Nano), Status: "pending"}
	if _, err = tx.Exec(`INSERT INTO computer_jobs(id,device_id,bot_id,run_id,action,args,status,created_at,expires_at) VALUES(?,?,?,?,?,?,?,?,?)`, j.ID, j.DeviceID, j.BotID, j.RunID, j.Action, string(j.Args), j.Status, t.Format(time.RFC3339Nano), j.ExpiresAt); err != nil {
		return ComputerJob{}, err
	}
	return j, tx.Commit()
}

func (s *Store) claimComputerJob(deviceID, token string) (*ComputerJob, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authenticateDevice(tx, deviceID, token); err != nil {
		return nil, err
	}
	t := now()
	if _, err = tx.Exec(`UPDATE computers SET last_seen=? WHERE id=?`, t, deviceID); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(`UPDATE computer_jobs SET status='expired',error='job expired',completed_at=? WHERE device_id=? AND status='pending' AND expires_at<=?`, t, deviceID, t); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(`UPDATE computer_jobs SET status='cancelled',error='parent run is no longer active',completed_at=? WHERE device_id=? AND status='pending' AND run_id<>'' AND NOT EXISTS(SELECT 1 FROM runs WHERE runs.id=computer_jobs.run_id AND runs.status='running')`, t, deviceID); err != nil {
		return nil, err
	}
	var j ComputerJob
	var args string
	err = tx.QueryRow(`SELECT id,device_id,bot_id,run_id,action,args,expires_at,status FROM computer_jobs WHERE device_id=? AND status='pending' ORDER BY created_at,id LIMIT 1`, deviceID).Scan(&j.ID, &j.DeviceID, &j.BotID, &j.RunID, &j.Action, &args, &j.ExpiresAt, &j.Status)
	if err == sql.ErrNoRows {
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	j.Args = json.RawMessage(args)
	res, err := tx.Exec(`UPDATE computer_jobs SET status='running',claimed_at=? WHERE id=? AND status='pending'`, t, j.ID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, errors.New("job was already claimed")
	}
	j.Status = "running"
	return &j, tx.Commit()
}

func validateComputerResult(action string, raw json.RawMessage) error {
	if len(raw) == 0 {
		raw = json.RawMessage("null")
	}
	if len(raw) > maxComputerResult || !json.Valid(raw) {
		return errors.New("result must be valid JSON no larger than 1 MiB")
	}
	if action != "screen.capture" && action != "desktop.capture" {
		return nil
	}
	var v struct {
		ImageURL string `json:"image_url"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return errors.New("screen capture result requires image_url")
	}
	prefix := ""
	for _, p := range []string{"data:image/png;base64,", "data:image/jpeg;base64,"} {
		if strings.HasPrefix(v.ImageURL, p) {
			prefix = p
			break
		}
	}
	if prefix == "" {
		return errors.New("screen capture must be a PNG or JPEG data URL")
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(v.ImageURL, prefix))
	if err != nil || len(decoded) == 0 || len(decoded) > 768<<10 {
		return errors.New("invalid or oversized screen capture")
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(decoded))
	if err != nil || (format != "png" && format != "jpeg") || config.Width < 1 || config.Height < 1 || config.Width > 8192 || config.Height > 8192 {
		return errors.New("invalid or oversized screen capture dimensions")
	}
	return nil
}

func (s *Store) completeComputerJob(deviceID, token, jobID string, result json.RawMessage, resultErr string) error {
	if len(resultErr) > 4096 {
		return errors.New("error is too long")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = authenticateDevice(tx, deviceID, token); err != nil {
		return err
	}
	var action, runID, status, expires, jobArgs string
	if err = tx.QueryRow(`SELECT action,run_id,status,expires_at,args FROM computer_jobs WHERE id=? AND device_id=?`, jobID, deviceID).Scan(&action, &runID, &status, &expires, &jobArgs); err != nil {
		return errors.New("job not found")
	}
	if status != "running" {
		if status == "cancelled" || status == "expired" {
			log.Printf("[computer] late result for job %s on %s refused: job was %s", jobID, deviceID, status)
		}
		return errors.New("job is not active")
	}
	t := now()
	if expires <= t {
		if _, err = tx.Exec(`UPDATE computer_jobs SET status='expired',error='job expired',completed_at=? WHERE id=? AND status='running'`, t, jobID); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		return errors.New("job expired")
	}
	if runID != "" {
		var runStatus string
		if err = tx.QueryRow(`SELECT status FROM runs WHERE id=?`, runID).Scan(&runStatus); err != nil || runStatus != "running" {
			if _, updateErr := tx.Exec(`UPDATE computer_jobs SET status='cancelled',error='parent run is no longer active',completed_at=? WHERE id=? AND status='running'`, t, jobID); updateErr != nil {
				return updateErr
			}
			if commitErr := tx.Commit(); commitErr != nil {
				return commitErr
			}
			return errors.New("parent run is no longer active")
		}
	}
	if browserActions[action] {
		if err = validateBrowserResult(action, []byte(jobArgs), result, resultErr); err != nil {
			return err
		}
	}
	if resultErr != "" {
		if len(result) == 0 {
			result = json.RawMessage("null")
		}
		if len(result) > maxComputerResult || !json.Valid(result) {
			return errors.New("result must be valid JSON no larger than 1 MiB")
		}
	} else {
		if err = validateComputerResult(action, result); err != nil {
			return err
		}
	}
	finalStatus := "completed"
	if resultErr != "" {
		finalStatus = "failed"
	}
	res, err := tx.Exec(`UPDATE computer_jobs SET status=?,result=?,error=?,completed_at=? WHERE id=? AND device_id=? AND status='running'`, finalStatus, string(result), nullString(resultErr), t, jobID, deviceID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("job is not active")
	}
	return tx.Commit()
}

func (s *Store) computerJob(id, deviceID string) (ComputerJob, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return ComputerJob{}, err
	}
	defer tx.Rollback()
	j, err := computerJobInTx(tx, id, deviceID, time.Now().UTC())
	if err != nil {
		return ComputerJob{}, err
	}
	return j, tx.Commit()
}

// Owner and device reads apply the same expiry/parent-run rules within the
// caller's transaction; the device caller authenticates before reaching here.
func computerJobInTx(tx *sql.Tx, id, deviceID string, at time.Time) (ComputerJob, error) {
	var j ComputerJob
	var args string
	var result, jobErr sql.NullString
	err := tx.QueryRow(`SELECT id,device_id,bot_id,run_id,action,args,expires_at,status,result,error FROM computer_jobs WHERE id=? AND device_id=?`, id, deviceID).Scan(&j.ID, &j.DeviceID, &j.BotID, &j.RunID, &j.Action, &args, &j.ExpiresAt, &j.Status, &result, &jobErr)
	if err != nil {
		return j, err
	}
	j.Args = json.RawMessage(args)
	if result.Valid {
		j.Result = json.RawMessage(result.String)
	}
	j.Error = jobErr.String
	if j.Status != "pending" && j.Status != "running" {
		return j, nil
	}
	expires, err := time.Parse(time.RFC3339Nano, j.ExpiresAt)
	if err != nil {
		return j, fmt.Errorf("invalid computer job expiry: %w", err)
	}
	if !expires.After(at) {
		j.Status, j.Error = "expired", "job expired"
	} else if j.RunID != "" {
		var status string
		err = tx.QueryRow(`SELECT status FROM runs WHERE id=?`, j.RunID).Scan(&status)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return j, err
		}
		if status != "running" {
			j.Status, j.Error = "cancelled", "parent run is no longer active"
		}
	}
	if j.Status == "expired" || j.Status == "cancelled" {
		_, err = tx.Exec(`UPDATE computer_jobs SET status=?,error=?,completed_at=? WHERE id=? AND device_id=? AND status IN ('pending','running')`, j.Status, j.Error, at.Format(time.RFC3339Nano), id, deviceID)
	}
	return j, err
}

func (s *Store) deviceJobStatus(deviceID, token, jobID string) (ComputerJobStatus, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return ComputerJobStatus{}, err
	}
	defer tx.Rollback()
	if err = authenticateDevice(tx, deviceID, token); err != nil {
		return ComputerJobStatus{}, err
	}
	j, err := computerJobInTx(tx, jobID, deviceID, time.Now().UTC())
	if err != nil {
		return ComputerJobStatus{}, err
	}
	state := ComputerJobStatus{ID: j.ID, DeviceID: j.DeviceID, Status: j.Status, ExpiresAt: j.ExpiresAt}
	switch state.Status {
	case "running":
		expires, err := time.Parse(time.RFC3339Nano, j.ExpiresAt)
		if err != nil {
			return ComputerJobStatus{}, err
		}
		state.LeaseMS = min(time.Until(expires).Milliseconds(), jobLeaseCap(j.Action))
		if state.LeaseMS <= 0 {
			state.Status, state.LeaseMS = "expired", 0
			if _, err = tx.Exec(`UPDATE computer_jobs SET status='expired',error='job expired',completed_at=? WHERE id=? AND device_id=? AND status='running'`, now(), jobID, deviceID); err != nil {
				return ComputerJobStatus{}, err
			}
		}
	case "pending", "completed", "failed", "cancelled", "expired", "interrupted":
	default:
		return ComputerJobStatus{}, errors.New("invalid computer job status")
	}
	return state, tx.Commit()
}

func (s *Server) routeComputers(w http.ResponseWriter, r *http.Request, path string) bool {
	if path != "computers" && !strings.HasPrefix(path, "computers/") {
		return false
	}
	rel := strings.TrimPrefix(path, "computers")
	if rel == "" && r.Method == http.MethodGet {
		items, err := s.listComputers(r.Context())
		if err != nil {
			writeErr(w, 500, "storage", err.Error())
			return true
		}
		writeJSON(w, 200, map[string]any{"computers": items})
		return true
	}
	// The pairing routes belong to the personal computer client, which does not
	// exist yet: they answer 404 when TOFI_PERSONAL_COMPUTERS=0.
	if !s.personalComputers && (rel == "/pair" || rel == "/pairings" || strings.HasPrefix(rel, "/pairings/")) {
		writeErr(w, http.StatusNotFound, "not_found", "not found")
		return true
	}
	if rel == "/pairings" && r.Method == http.MethodPost {
		pairingID, code, expires, err := s.store.createComputerPairingWithID()
		if err != nil {
			writeErr(w, 429, "pairing_limit", err.Error())
			return true
		}
		writeJSON(w, 201, map[string]any{"pairing_id": pairingID, "code": code, "expires_at": expires})
		return true
	}
	if strings.HasPrefix(rel, "/pairings/") && r.Method == http.MethodGet {
		id := strings.TrimPrefix(rel, "/pairings/")
		if _, err := uuid.Parse(id); err != nil {
			writeErr(w, 404, "not_found", "pairing not found")
			return true
		}
		status, err := s.store.computerPairingStatus(id)
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, 404, "not_found", "pairing not found")
			return true
		}
		if err != nil {
			writeErr(w, 500, "storage", err.Error())
			return true
		}
		writeJSON(w, 200, status)
		return true
	}
	if rel == "/pair" && r.Method == http.MethodPost {
		var v struct {
			Code         string   `json:"code"`
			Name         string   `json:"name"`
			Platform     string   `json:"platform"`
			Capabilities []string `json:"capabilities"`
		}
		if err := decodeStrict(r, 32<<10, &v); err != nil {
			writeErr(w, 400, "invalid_request", "invalid pairing request")
			return true
		}
		id, token, err := s.store.pairComputer(v.Code, v.Name, v.Platform, v.Capabilities)
		if err != nil {
			writeErr(w, 400, "invalid_pairing", err.Error())
			return true
		}
		s.ensurePersonalSlot(id)
		writeJSON(w, 201, map[string]any{"id": id, "token": token})
		return true
	}
	parts := strings.Split(strings.TrimPrefix(rel, "/"), "/")
	if len(parts) == 2 && s.isVMRoute(parts[0]) && parts[1] == "info" && r.Method == http.MethodGet {
		if s.computer() == nil {
			writeErr(w, http.StatusNotFound, "not_configured", "computer VM is not configured")
			return true
		}
		info, err := s.microVMInfo(r.Context())
		if err != nil {
			writeErr(w, http.StatusServiceUnavailable, "computer_unavailable", err.Error())
			return true
		}
		writeJSON(w, http.StatusOK, struct {
			computer.Info
			Health *ComputerHealth `json:"health,omitempty"`
			// DesktopStarting is true while a desktop.start is in flight on a running computer.
			DesktopStarting bool `json:"desktop_starting,omitempty"`
			// CanSleep is true when the computer has a power button (POST .../sleep).
			CanSleep bool `json:"can_sleep,omitempty"`
		}{info, s.watchdog().view(), s.desktopStarting.Load() > 0, canSleep(s.computer())})
		return true
	}
	if len(parts) == 2 && s.isVMRoute(parts[0]) && parts[1] == "sleep" && r.Method == http.MethodPost {
		cur := s.computer()
		if cur == nil {
			writeErr(w, http.StatusNotFound, "not_configured", "computer VM is not configured")
			return true
		}
		// The person's power button: turn the computer off now. Off is E2B's
		// pause: the files stay, billing stops, and the next Bot call or the
		// person's power button turns it on again (wake). Never while a call is
		// in flight or a run or the person holds the desktop: a pause in the
		// middle of a step would fail that step.
		sleeper, ok := cur.(computerSleeper)
		if !ok || !canSleep(cur) {
			writeErr(w, http.StatusConflict, "computer_sleep_unsupported", "This computer cannot be turned off from here.")
			return true
		}
		info, err := s.microVMInfo(r.Context())
		if err != nil {
			writeErr(w, http.StatusServiceUnavailable, "computer_unavailable", err.Error())
			return true
		}
		if info.State == computer.StateHibernated || info.State == computer.StateHibernating {
			writeJSON(w, http.StatusOK, map[string]any{"accepted": false, "state": info.State})
			return true
		}
		if info.State != "ready" {
			writeErr(w, http.StatusConflict, "computer_not_ready", "The Bot computer can be turned off once it is ready.")
			return true
		}
		if s.computerInUse(cur.ID()) {
			writeErr(w, http.StatusConflict, "computer_busy", "The Bot computer is in use. It turns off by itself once it has been idle.")
			return true
		}
		if err := sleeper.Pause(r.Context()); err != nil {
			writeErr(w, http.StatusBadGateway, "computer_sleep_failed", err.Error())
			return true
		}
		s.microVMInfoCache.reset()
		s.touchWorkspace()
		writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true, "state": computer.StateHibernated})
		return true
	}
	if len(parts) == 2 && s.isVMRoute(parts[0]) && parts[1] == "wake" && r.Method == http.MethodPost {
		if s.computer() == nil {
			writeErr(w, http.StatusNotFound, "not_configured", "computer VM is not configured")
			return true
		}
		// The person opened the computer window: resume a hibernated computer
		// through the same manager path a Bot tool call uses. Idempotent; any
		// other state (ready, resuming, starting, hibernating, ...) is a no-op.
		// A computer still hibernating reports its state, and the window asks
		// again once it has settled to hibernated.
		info, err := s.microVMInfo(r.Context())
		if err != nil {
			writeErr(w, http.StatusServiceUnavailable, "computer_unavailable", err.Error())
			return true
		}
		if info.State != computer.StateHibernated {
			writeJSON(w, http.StatusOK, map[string]any{"accepted": false, "state": info.State})
			return true
		}
		if err := s.computer().Retry(r.Context()); err != nil {
			// Lost a race with another wake: the computer is no longer hibernated.
			if now, infoErr := s.microVMInfo(r.Context()); infoErr == nil && now.State != computer.StateHibernated {
				writeJSON(w, http.StatusOK, map[string]any{"accepted": false, "state": now.State})
				return true
			}
			writeErr(w, http.StatusBadGateway, "computer_wake_failed", err.Error())
			return true
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true, "state": computer.StateResuming})
		return true
	}
	if len(parts) == 2 && s.isVMRoute(parts[0]) && parts[1] == "upgrade" && r.Method == http.MethodPost {
		// Replace an outdated E2B computer with one made from the current image. The
		// files on the old one are removed, so this runs only on the person's own
		// request (the same consent as Retry after sandbox_gone), never by itself.
		// The E2B computer is upgraded whether it is the Bot computer or set aside beside the VM (the page offers
		// Upgrade on both); a set-aside one runs nothing, so it is never busy.
		var cur computer.Provider = s.computer()
		attached := cur != nil && cur.Kind() == envKindE2B
		if !attached {
			if p := s.e2bCurrent(); p != nil {
				cur = p
			}
		}
		up, ok := cur.(computerUpgrader)
		if cur == nil || !ok || cur.Kind() != envKindE2B {
			writeErr(w, http.StatusNotFound, "not_configured", "this computer has no newer image to upgrade to")
			return true
		}
		if v := s.policy()[capComputer]; !computerUsesOrgE2B(v) && !computerAllowsOwnE2B(v) {
			refusePolicy(w, v.Mode != policyModeProvided)
			return true
		}
		if attached && s.computerInUse(cur.ID()) {
			writeErr(w, http.StatusConflict, "computer_busy", "The Bot computer is in use. Upgrade once it is idle.")
			return true
		}
		if err := up.Upgrade(r.Context()); err != nil {
			status, code := http.StatusBadGateway, "computer_upgrade_failed"
			if e2bErrorCode(err) == e2b.CodeNotOutdated {
				status, code = http.StatusConflict, e2b.CodeNotOutdated
			}
			writeErr(w, status, code, err.Error())
			return true
		}
		s.microVMInfoCache.reset()
		s.touchWorkspace()
		writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true})
		return true
	}
	if len(parts) == 2 && s.isVMRoute(parts[0]) && parts[1] == "retry" && r.Method == http.MethodPost {
		if s.computer() == nil {
			writeErr(w, http.StatusNotFound, "not_configured", "computer VM is not configured")
			return true
		}
		// A computer the watchdog gave up on is running but unresponsive; the
		// person's Retry restarts it and resets the automatic restart cap.
		if handled, err := s.watchdog().manualRecover(r.Context()); handled {
			if err != nil {
				writeErr(w, http.StatusBadGateway, "computer_retry_failed", err.Error())
			} else {
				writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true})
			}
			return true
		}
		if err := s.computer().Retry(r.Context()); err != nil {
			writeErr(w, http.StatusBadGateway, "computer_retry_failed", err.Error())
		} else {
			writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true})
		}
		return true
	}
	if len(parts) == 1 && parts[0] != "" && r.Method == http.MethodDelete {
		ok, err := s.store.revokeComputer(parts[0])
		if err != nil {
			writeErr(w, 500, "storage", err.Error())
		} else if !ok {
			writeErr(w, 404, "not_found", "computer not found")
		} else {
			s.UnregisterComputer(parts[0])
			writeJSON(w, 200, map[string]bool{"revoked": true})
		}
		return true
	}
	if len(parts) == 2 && parts[1] == "heartbeat" && r.Method == http.MethodPost {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 4<<10))
		hb, err := decodeHeartbeat(raw)
		if err != nil {
			writeErr(w, 400, "invalid_request", "invalid heartbeat")
			return true
		}
		if err = s.store.heartbeatComputer(parts[0], bearerToken(r), hb.ProtocolVersion); err != nil {
			s.writeDeviceAuthErr(w, parts[0], err)
			return true
		}
		s.deviceSeen(parts[0])
		writeJSON(w, 200, map[string]any{"ok": true})
		return true
	}
	if len(parts) == 2 && parts[1] == "folders" && r.Method == http.MethodPut {
		s.routeComputerFolders(w, r, parts[0])
		return true
	}
	if len(parts) == 2 && parts[1] == "capabilities" && r.Method == http.MethodPatch {
		var v struct {
			Capabilities []string `json:"capabilities"`
		}
		if err := decodeStrict(r, 16<<10, &v); err != nil {
			writeErr(w, 400, "invalid_request", "invalid capabilities")
			return true
		}
		caps, err := s.store.updateComputerCapabilities(parts[0], bearerToken(r), v.Capabilities)
		if err != nil {
			if err.Error() == "unauthorized" {
				writeErr(w, 401, "unauthorized", "invalid device token")
			} else {
				writeErr(w, 400, "capabilities_rejected", err.Error())
			}
			return true
		}
		writeJSON(w, 200, map[string]any{"capabilities": caps})
		return true
	}
	if len(parts) == 2 && parts[1] == "jobs" && r.Method == http.MethodGet {
		job, err := s.waitForJob(r.Context(), parts[0], bearerToken(r), parseWait(r.URL.Query().Get("wait")))
		if err != nil {
			if err.Error() == "unauthorized" {
				s.writeDeviceAuthErr(w, parts[0], err)
			} else {
				writeErr(w, 500, "storage", err.Error())
			}
			return true
		}
		s.deviceSeen(parts[0])
		writeJSON(w, 200, map[string]any{"job": s.withBotName(job)})
		return true
	}
	if len(parts) == 4 && parts[0] != "" && parts[1] == "jobs" && parts[2] != "" && parts[3] == "status" && r.Method == http.MethodGet {
		w.Header().Set("Cache-Control", "no-store")
		state, err := s.store.deviceJobStatus(parts[0], bearerToken(r), parts[2])
		if err != nil {
			switch {
			case err.Error() == "unauthorized":
				writeErr(w, http.StatusUnauthorized, "unauthorized", "invalid device token")
			case errors.Is(err, sql.ErrNoRows):
				writeErr(w, http.StatusNotFound, "not_found", "computer job not found")
			default:
				writeErr(w, http.StatusInternalServerError, "storage", "cannot read computer job status")
			}
			return true
		}
		writeJSON(w, http.StatusOK, state)
		return true
	}
	if len(parts) == 4 && parts[1] == "jobs" && parts[3] == "result" && r.Method == http.MethodPost {
		var v struct {
			Result json.RawMessage `json:"result"`
			Error  string          `json:"error,omitempty"`
		}
		if err := decodeStrict(r, maxComputerResult+8192, &v); err != nil {
			writeErr(w, 400, "invalid_request", "invalid result")
			return true
		}
		if len(v.Result) == 0 {
			v.Result = json.RawMessage("null")
		}
		err := s.store.completeComputerJob(parts[0], bearerToken(r), parts[2], v.Result, v.Error)
		if err != nil {
			code := 409
			if err.Error() == "unauthorized" {
				code = 401
			}
			writeErr(w, code, "job_rejected", err.Error())
			return true
		}
		s.deviceSeen(parts[0])
		writeJSON(w, 200, map[string]bool{"accepted": true})
		return true
	}
	if len(parts) == 2 && parts[1] == "actions" && r.Method == http.MethodPost {
		var v struct {
			Action string          `json:"action"`
			Args   json.RawMessage `json:"args"`
			BotID  string          `json:"bot_id"`
			RunID  string          `json:"run_id"`
		}
		if err := decodeStrict(r, maxComputerResult+8192, &v); err != nil {
			writeErr(w, 400, "invalid_request", "invalid action")
			return true
		}
		if s.isVMRoute(parts[0]) {
			if s.computer() == nil {
				writeErr(w, http.StatusNotFound, "not_configured", "computer VM is not configured")
				return true
			}
			if strings.TrimSpace(v.BotID) == "" {
				writeErr(w, http.StatusBadRequest, "invalid_request", "bot_id is required")
				return true
			}
			if _, err := s.store.GetBot(v.BotID); err != nil {
				writeErr(w, http.StatusNotFound, "bot_not_found", "bot not found")
				return true
			}
			if strings.HasPrefix(v.Action, "terminal.") {
				if v.RunID != "" {
					writeErr(w, 400, "invalid_request", "terminal clients cannot supply run_id")
				} else {
					s.handleTerminalAction(w, r, v.BotID, v.Action, v.Args)
				}
				return true
			}
			if strings.HasPrefix(v.Action, "desktop.control.") {
				if v.RunID != "" {
					writeErr(w, 400, "invalid_request", "control sessions do not accept run_id")
				} else {
					s.handleComputerControl(w, r, v.BotID, v.Action, v.Args)
				}
				return true
			}
			if isGraphicAction(v.Action) && v.RunID != "" {
				writeErr(w, 400, "invalid_request", "Graphical clients cannot supply run_id")
				return true
			}
			var active int
			if err := s.store.db.QueryRow(`SELECT COUNT(*) FROM runs WHERE bot_id=? AND status IN ('queued','running')`, v.BotID).Scan(&active); err != nil {
				writeErr(w, http.StatusInternalServerError, "storage", err.Error())
				return true
			}
			readOnly := isReadOnlyMicroVMAction(v.Action)
			if active > 0 && !readOnly && !isGraphicAction(v.Action) {
				writeErr(w, http.StatusConflict, "computer_busy", "The Bot is working. The Bot computer cannot be taken over right now.")
				return true
			}
			if v.RunID != "" {
				var status, runBot string
				if err := s.store.db.QueryRow(`SELECT status,bot_id FROM runs WHERE id=?`, v.RunID).Scan(&status, &runBot); err != nil || runBot != v.BotID || status != "running" {
					writeErr(w, http.StatusConflict, "stale_run", "run is no longer active")
					return true
				}
			}
			runID := v.RunID
			if runID == "" {
				// The guest protocol requires a run_id. Human actions use a
				// request correlation id rather than pretending to be a durable run.
				runID = "human-" + uuid.NewString()
			}
			lease := s.terminalLease(v.BotID)
			if isGraphicAction(v.Action) {
				lease = s.computerLease(v.BotID)
			}
			// A passive view capture is a read-only grab of the screen: it does not
			// take the lease, claim ownership, mark an observation or count as
			// human input, so it must not wait behind a Bot's own step.
			if v.Action != "desktop.capture" {
				if !lease.TryLock() {
					log.Printf("[desktop] action denied bot=%s action=%s reason=computer-lease-busy", v.BotID, v.Action)
					writeErr(w, http.StatusConflict, "computer_busy", "The Bot computer is in use. Try again shortly.")
					return true
				}
				defer lease.Unlock()
			}
			// Read-only inspection can share the Bot owner held by an active
			// model run. Mutations must claim ownership for the whole run so a
			// second DM/group sequence cannot interleave desktop operations.
			if !readOnly && isGraphicAction(v.Action) {
				if !s.claimComputerOwner(v.BotID, runID) {
					log.Printf("[desktop] action denied bot=%s action=%s run=%s reason=owner-conflict", v.BotID, v.Action, runID)
					writeErr(w, http.StatusConflict, "computer_busy", "The Bot computer is in use by another Bot run.")
					return true
				}
				defer s.releaseComputerOwner(v.BotID, runID)
			}
			// Recheck after taking the lease so a queued run cannot begin between
			// the first check and this human action.
			if activeNow := s.botHasActiveRun(v.BotID); activeNow && !readOnly && !isGraphicAction(v.Action) {
				writeErr(w, http.StatusConflict, "computer_busy", "The Bot is working. The Bot computer cannot be taken over right now.")
				return true
			}
			source := "human"
			if readOnly {
				source = "viewer"
			}
			result, err := s.microVMActionFromSource(r.Context(), Run{BotID: v.BotID, ID: runID}, v.Action, v.Args, source)
			if o, ok := tooloutcome.FromError(err); ok && (o.Code == "computer_restarting" || o.Code == "computer_unresponsive") {
				// The watchdog refused the call before it reached the guest:
				// keep its typed reason instead of a generic gateway failure.
				writeErr(w, http.StatusServiceUnavailable, o.Code, o.Message)
			} else if err != nil && isDesktopNotRunningError(err) {
				// A stopped desktop is a state the viewer acts on (start it, or say a Bot works
				// without one), not a gateway fault: give it a typed code instead of a 502.
				writeErr(w, http.StatusUnprocessableEntity, "desktop_not_running", err.Error())
			} else if err != nil {
				writeErr(w, http.StatusBadGateway, "computer_action_failed", err.Error())
			} else {
				var decoded any
				if json.Unmarshal([]byte(result), &decoded) != nil {
					decoded = result
				}
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": decoded})
			}
			return true
		}
		if strings.HasPrefix(parts[0], "host:") && v.Action == "host.info" {
			if parts[0] != "host:"+s.instance.ID {
				writeErr(w, 404, "not_found", "computer not found")
				return true
			}
			if err := validateHostInfoArgs(v.Args); err != nil {
				writeErr(w, 400, "action_rejected", err.Error())
				return true
			}
			t := time.Now().UTC()
			j := ComputerJob{ID: uuid.NewString(), DeviceID: parts[0], Action: v.Action, Args: v.Args, Status: "completed", Result: json.RawMessage(fmt.Sprintf(`{"os":%q,"arch":%q}`, runtime.GOOS, runtime.GOARCH)), ExpiresAt: t.Add(computerJobTTL).Format(time.RFC3339Nano)}
			if len(j.Args) == 0 {
				j.Args = json.RawMessage(`{}`)
			}
			_, err := s.store.db.Exec(`INSERT INTO computer_jobs(id,device_id,action,args,status,result,created_at,expires_at,completed_at) VALUES(?,?,?,?,?,?,?,?,?)`, j.ID, j.DeviceID, j.Action, string(j.Args), j.Status, string(j.Result), t.Format(time.RFC3339Nano), j.ExpiresAt, t.Format(time.RFC3339Nano))
			if err != nil {
				writeErr(w, 500, "storage", err.Error())
				return true
			}
			writeJSON(w, 201, j)
			return true
		}
		if strings.HasPrefix(v.Action, "browser.") {
			writeErr(w, 400, "browser_action_unsupported", "Use the approved Bot browser tool")
			return true
		}
		// The owner may name one of their Bots, as the model path does: the Mac
		// decides per Bot whether to run the job. Without a Bot the Mac refuses it.
		var attributed Run
		if strings.TrimSpace(v.BotID) != "" {
			if _, err := s.store.GetBot(v.BotID); err != nil {
				writeErr(w, http.StatusNotFound, "bot_not_found", "bot not found")
				return true
			}
			attributed.BotID = v.BotID
		}
		j, err := s.store.queueComputerJob(attributed, parts[0], v.Action, v.Args)
		if err != nil {
			writeErr(w, 400, "action_rejected", err.Error())
			return true
		}
		s.store.wakeDevice(parts[0])
		writeJSON(w, 201, j)
		return true
	}
	if len(parts) == 3 && parts[1] == "actions" && r.Method == http.MethodGet {
		j, err := s.store.computerJob(parts[2], parts[0])
		if err != nil {
			writeErr(w, 404, "not_found", "job not found")
		} else {
			writeJSON(w, 200, j)
		}
		return true
	}
	writeErr(w, 405, "method", "method not allowed")
	return true
}

// hasPairedComputer reports a non-revoked paired device. Without one, the
// service host and VM are reachable only through their dedicated tools.
func (s *Store) hasPairedComputer() bool {
	var ok bool
	_ = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM computers WHERE kind='personal' AND revoked_at IS NULL)`).Scan(&ok)
	return ok
}

func (s *Server) computerTools(r Run) []Tool {
	list := Tool{Name: "list_computers", Description: "List the service host and the Bot computers (the Bot computer and any other computer the person connected) with kind, current online status and explicitly granted capabilities. Each computer has features with a status. Reuse prior conversation facts for explanatory answers; call this when current availability or grants matter for an operation, not automatically on every turn.", Parameters: objectSchema(map[string]any{}, nil), Execute: func(ctx context.Context, _ json.RawMessage) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		items, err := s.listComputers(ctx)
		if err != nil {
			return "", err
		}
		onlineFirst(items)
		b, _ := json.Marshal(map[string]any{"computers": items, "note": "A computer with online=false is offline and cannot run actions; pick an online one."})
		return string(b), nil
	}}
	action := Tool{Name: "computer_action", Timeout: computerToolTimeout, Description: "Run one explicitly granted action on a Bot computer from list_computers; pick the one the person named, otherwise the Bot workspace. A Bot computer is used by one Bot at a time; a busy or detached one answers with an error, and work that does not need it goes on. Use only capabilities currently advertised by that computer; an action name does not grant access or enable an unavailable runtime, and callers cannot override local grants or execution policy. Desktop input on a paired Mac needs args.effect, and sandbox.exec changes files with no rollback: the args field lists the rules. host.info on the service host reads its OS and architecture.", Parameters: objectSchema(map[string]any{"computer_id": map[string]any{"type": "string"}, "action": map[string]any{"type": "string"}, "args": map[string]any{"type": "object", "description": "Action arguments. For assistant.codex or assistant.claude supply only prompt (up to 4096 bytes); requires human consent and may use paid quota. Text advice only, no files. Desktop input on a paired Mac (click, double_click, triple_click, drag, scroll, type, key; not move or capture): add effect, either none or what it changes (submit, send, purchase, delete, and so on). No effect counts as consequential: anything but none is reviewed and may need the person's approval, as on the Bot computer. A system permission or privacy prompt on a Mac is the person's to answer: tell them and leave it. Names and fields are those of computer_desktop; drag takes from and to. When a paired Mac advertises sandbox.exec, pass only command: it runs for at most 30 seconds in the locally authorized directory and directly changes its files, with no automatic rollback. It does not grant network, SSH keys, Keychain or arbitrary host toolchains. A stopped managed process group does not prove every detached descendant stopped. Inspect exitCode, stderr and cancellation before claiming success; do not retry uncertain writes automatically."}}, []string{"computer_id", "action", "args"}), Identity: func(raw json.RawMessage) tooloutcome.Identity {
		var in struct {
			ComputerID string          `json:"computer_id"`
			Action     string          `json:"action"`
			Args       json.RawMessage `json:"args"`
		}
		_ = json.Unmarshal(raw, &in)
		return computerRecoveryIdentity(r.BotID, in.ComputerID, in.Action, in.Args)
	}, ResolveIdentity: func(ctx context.Context, raw json.RawMessage) (tooloutcome.Identity, error) {
		var in struct {
			ComputerID string          `json:"computer_id"`
			Action     string          `json:"action"`
			Args       json.RawMessage `json:"args"`
		}
		if json.Unmarshal(raw, &in) != nil {
			return tooloutcome.Identity{}, tooloutcome.InvalidArguments("Invalid computer action arguments.")
		}
		return s.resolveComputerRecovery(ctx, r, in.ComputerID, in.Action, in.Args)
	}, Execute: func(ctx context.Context, raw json.RawMessage) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		var v struct {
			ComputerID string          `json:"computer_id"`
			Action     string          `json:"action"`
			Args       json.RawMessage `json:"args"`
		}
		d := json.NewDecoder(strings.NewReader(string(raw)))
		d.DisallowUnknownFields()
		if err := d.Decode(&v); err != nil {
			return "", tooloutcome.InvalidArguments("invalid computer action")
		}
		if v.ComputerID == "host:"+s.instance.ID {
			if v.Action != "host.info" {
				return "", tooloutcome.InvalidArguments("service host only supports host.info")
			}
			if err := validateHostInfoArgs(v.Args); err != nil {
				return "", tooloutcome.InvalidArguments(err.Error())
			}
			return fmt.Sprintf(`{"os":%q,"arch":%q}`, runtime.GOOS, runtime.GOARCH), nil
		}
		if slot := s.ensurePersonalSlot(v.ComputerID); slot != nil {
			// Only a person's own computer can be offline; the Bot computer is not asked about (no extra round trip to it).
			if slot.rowKind == computer.RowKindPersonal {
				if err := s.personalOfflineError(ctx, v.ComputerID); err != nil {
					return "", err
				}
			}
			return s.computerActionOn(ctx, r, v.ComputerID, v.Action, v.Args)
		}
		if isLocalAssistant(v.Action) {
			return "", tooloutcome.InvalidArguments("local assistant device is not attached")
		}
		j, err := s.store.queueComputerJob(r, v.ComputerID, v.Action, v.Args)
		if err != nil {
			return "", err
		}
		waitCtx, cancel := context.WithTimeout(ctx, computerWaitTimeout)
		defer cancel()
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-waitCtx.Done():
				t := now()
				if _, updateErr := s.store.db.Exec(`UPDATE computer_jobs SET status='cancelled',error=?,completed_at=? WHERE id=? AND status IN ('pending','running')`, waitCtx.Err().Error(), t, j.ID); updateErr != nil {
					return "", fmt.Errorf("%w (could not persist cancellation: %v)", waitCtx.Err(), updateErr)
				}
				return "", waitCtx.Err()
			case <-ticker.C:
				current, e := s.store.computerJob(j.ID, j.DeviceID)
				if e != nil {
					return "", e
				}
				switch current.Status {
				case "completed":
					return string(current.Result), nil
				case "failed", "cancelled", "expired", "interrupted":
					if current.Error == "" {
						current.Error = current.Status
					}
					return "", errors.New(current.Error)
				}
			}
		}
	}}
	return []Tool{list, action}
}

// isDesktopNotRunningError reports the guest's "no desktop session" refusal. The guest speaks plain text over
// HTTP, so this is the one place its wording is matched; everything above this file sees the typed code.
func isDesktopNotRunningError(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "desktop is not running")
}

// personalOfflineError refuses an action aimed at a personal computer that has
// not polled lately, and names the online computers the Bot can use instead.
func (s *Server) personalOfflineError(ctx context.Context, id string) error {
	items, err := s.listComputers(ctx)
	if err != nil {
		return nil
	}
	var alt []string
	for _, c := range items {
		if c.ID == id {
			if c.Online || c.Kind != computer.RowKindPersonal {
				return nil
			}
			continue
		}
		if c.Online && c.Kind != "host" {
			alt = append(alt, fmt.Sprintf("%s (%s, id=%s)", c.Name, c.Kind, c.ID))
		}
	}
	msg := "That computer is offline: it has not contacted the service in the last minute."
	if len(alt) > 0 {
		msg += " Online computers: " + strings.Join(alt, "; ") + "."
	} else {
		msg += " No other computer is online."
	}
	return tooloutcome.New(tooloutcome.Permanent, "computer_offline", "not_executed", msg, "explain_blocker").Err()
}

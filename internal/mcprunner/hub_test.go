package mcprunner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
)

const (
	accountA = "11111111-1111-4111-8111-111111111111"
	accountB = "22222222-2222-4222-8222-222222222222"
)

var testMaster = bytes.Repeat([]byte{7}, 32)

// fixtureInstall is a package install that needs no network: fakeNPM serves it.
// It carries one secret so tests can check secret-file handling per account.
func fixtureInstall(id string) map[string]any {
	return map[string]any{"id": id, "kind": "npm", "package": "@example/fixture-server", "version": "1.2.3", "binary": "fixture-server", "env": map[string]string{"FIXTURE_TOKEN": "fixture-token-" + id}}
}

func fixtureInstallRequest(id string) InstallRequest {
	return InstallRequest{ID: id, Kind: "npm", Package: "@example/fixture-server", Version: "1.2.3", Binary: "fixture-server"}
}

// pluginSpec is the installed spec of one plugin, for tests that inspect it.
func (r *Runner) pluginSpec(id string) (Spec, error) {
	p, err := r.get(id)
	if err != nil {
		return Spec{}, err
	}
	return p.spec, nil
}

// runPluginShell runs a command the way a plugin child runs: the spec's
// environment (secrets read from their files, never through links) and
// confinement. Root isolation tests point spec.Command at /bin/sh.
func runPluginShell(ctx context.Context, spec Spec, input []byte, args ...string) ([]byte, error) {
	env := []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8", "TMPDIR=" + spec.tmpDir()}
	for key, value := range spec.Env {
		env = append(env, key+"="+value)
	}
	for key, path := range spec.SecretEnv {
		data, err := spec.readInPlugin(path)
		if err != nil {
			return nil, err
		}
		env = append(env, key+"="+strings.TrimSpace(string(data)))
	}
	command, launchArgs, cred := confine(spec.Cred, spec.Limits, spec.Sandbox, spec.Command, args)
	cmd := exec.CommandContext(ctx, command, launchArgs...)
	cmd.Dir = spec.WorkDir
	cmd.Env = env
	if cred != nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: cred}
	}
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	return cmd.Output()
}

func newTestHub(t *testing.T, mutate func(*HubConfig)) (*Hub, string) {
	t.Helper()
	fakeNPMBinary(t, sri('A'), "fixture-server")
	root := t.TempDir()
	cfg := HubConfig{Root: root, Master: testMaster, MinFreeBytes: MinFreeDisabled}
	if mutate != nil {
		mutate(&cfg)
	}
	if cfg.IsolateUIDs && os.Geteuid() == 0 {
		shareTestBinary(t)
		// t.TempDir makes root-only 0700 directories; production roots are
		// traversable, so open the test paths the account uids must cross.
		traversableForAccounts(t, root)
	}
	hub, err := NewHub(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hub.Close)
	return hub, root
}

func call(hub *Hub, method, path, token string, body any) *httptest.ResponseRecorder {
	var reader *bytes.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	hub.ServeHTTP(w, req)
	return w
}

func tokenOf(id string) string { return AccountToken(testMaster, id) }

func TestAccountTokensAreScopedAndDeterministic(t *testing.T) {
	if AccountToken(testMaster, accountA) != AccountToken(testMaster, accountA) {
		t.Fatal("token is not deterministic")
	}
	if AccountToken(testMaster, accountA) == AccountToken(testMaster, accountB) {
		t.Fatal("two accounts share a token")
	}
	if AccountToken(testMaster, accountA) == AccountToken(bytes.Repeat([]byte{8}, 32), accountA) {
		t.Fatal("token does not depend on the master key")
	}
	if strings.Contains(AccountToken(testMaster, accountA), accountA) {
		t.Fatal("token carries the account id")
	}
}

func TestHubRefusesAnotherAccountsTokenWithoutTouchingItsState(t *testing.T) {
	hub, root := newTestHub(t, nil)
	for _, path := range []string{"/a/" + accountB + "/v1/plugins", "/a/" + accountB + "/mcp/plug", "/a/" + accountB + "/v1/plugins/fixture/tools", "/a/" + accountB + "/v1/import"} {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
			if w := call(hub, method, path, tokenOf(accountA), map[string]any{}); w.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s with account A's token: %d", method, path, w.Code)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(root, "accounts", accountB)); !os.IsNotExist(err) {
		t.Fatalf("a refused request created the other account's state: %v", err)
	}
	if w := call(hub, http.MethodGet, "/a/"+accountA+"/v1/plugins", tokenOf(accountA), nil); w.Code != http.StatusOK {
		t.Fatalf("own token refused: %d %s", w.Code, w.Body.String())
	}
}

func TestHubRefusesMissingAndForgedTokens(t *testing.T) {
	hub, _ := newTestHub(t, nil)
	path := "/a/" + accountA + "/v1/plugins"
	for name, token := range map[string]string{
		"none":      "",
		"garbage":   "garbage",
		"prefix":    tokenOf(accountA)[:20],
		"extended":  tokenOf(accountA) + "00",
		"wrong key": AccountToken(bytes.Repeat([]byte{9}, 32), accountA),
	} {
		if w := call(hub, http.MethodGet, path, token, nil); w.Code != http.StatusUnauthorized {
			t.Fatalf("%s: %d", name, w.Code)
		}
	}
	// A bare "Authorization: <token>" without the scheme is not accepted either.
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", tokenOf(accountA))
	w := httptest.NewRecorder()
	hub.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("scheme-less token: %d", w.Code)
	}
}

func TestHubRefusesPathTricks(t *testing.T) {
	hub, root := newTestHub(t, nil)
	for _, path := range []string{
		"/a/../etc/v1/plugins",
		"/a/" + accountA + "/../" + accountB + "/v1/plugins",
		"/a/" + accountA + "%2f..%2f" + accountB + "/v1/plugins",
		"/a/ACCOUNT-A/v1/plugins",
		"/a//v1/plugins",
		"/a/-x/v1/plugins",
		"/v1/plugins",
		"/a/" + accountA + "//" + accountB + "/v1/plugins",
	} {
		req := httptest.NewRequest(http.MethodGet, "http://runner"+path, nil)
		req.Header.Set("Authorization", "Bearer "+tokenOf(accountA))
		w := httptest.NewRecorder()
		hub.ServeHTTP(w, req)
		if w.Code == http.StatusOK {
			t.Fatalf("%q was served", path)
		}
	}
	entries, _ := os.ReadDir(filepath.Join(root, "accounts"))
	for _, e := range entries {
		if e.Name() != accountA {
			t.Fatalf("path trick created %q", e.Name())
		}
	}
}

func TestHubKeepsPluginsAndStateSeparatePerAccount(t *testing.T) {
	hub, root := newTestHub(t, nil)
	install := fixtureInstall("fixture")
	install["env"] = map[string]string{"FIXTURE_TOKEN": "token-a"}
	if w := call(hub, http.MethodPost, "/a/"+accountA+"/v1/plugins", tokenOf(accountA), install); w.Code != http.StatusCreated {
		t.Fatalf("install A: %d %s", w.Code, w.Body.String())
	}
	w := call(hub, http.MethodGet, "/a/"+accountB+"/v1/plugins", tokenOf(accountB), nil)
	if w.Code != 200 || strings.Contains(w.Body.String(), "fixture") {
		t.Fatalf("B sees A's plugin: %d %s", w.Code, w.Body.String())
	}
	install["env"] = map[string]string{"FIXTURE_TOKEN": "token-b"}
	if w := call(hub, http.MethodPost, "/a/"+accountB+"/v1/plugins", tokenOf(accountB), install); w.Code != http.StatusCreated {
		t.Fatalf("B installs its own: %d %s", w.Code, w.Body.String())
	}
	keyA, _ := os.ReadFile(filepath.Join(root, "accounts", accountA, "state", "plugins", "fixture", "secrets", "FIXTURE_TOKEN"))
	keyB, _ := os.ReadFile(filepath.Join(root, "accounts", accountB, "state", "plugins", "fixture", "secrets", "FIXTURE_TOKEN"))
	if len(keyA) == 0 || len(keyB) == 0 || bytes.Equal(keyA, keyB) {
		t.Fatal("accounts share a plugin secret")
	}
	if w := call(hub, http.MethodDelete, "/a/"+accountB+"/v1/plugins/fixture", tokenOf(accountB), nil); w.Code != 200 {
		t.Fatalf("remove B: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, "accounts", accountA, "state", "plugins", "fixture")); err != nil {
		t.Fatalf("removing B's plugin touched A: %v", err)
	}
	// The manifest is outside the directory plugin code can write.
	if _, err := os.Stat(filepath.Join(root, "accounts", accountA, "manifest.json")); err != nil {
		t.Fatalf("manifest not beside the state directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "accounts", accountA, "state", "manifest.json")); !os.IsNotExist(err) {
		t.Fatal("manifest is inside the plugin-writable state directory")
	}
	// Every child gets a private TMPDIR, not the shared /tmp.
	if p, _ := hub.tenant(accountA); p.runner.opts.Tmp != filepath.Join(root, "accounts", accountA, "tmp") {
		t.Fatalf("tmp = %q", p.runner.opts.Tmp)
	}
}

func TestHubPurgeRemovesOnlyThatAccount(t *testing.T) {
	hub, root := newTestHub(t, nil)
	for _, id := range []string{accountA, accountB} {
		if w := call(hub, http.MethodPost, "/a/"+id+"/v1/plugins", tokenOf(id), fixtureInstall("fixture")); w.Code != http.StatusCreated {
			t.Fatalf("install %s: %d", id, w.Code)
		}
	}
	if w := call(hub, http.MethodDelete, "/a/"+accountA, tokenOf(accountB), nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("B purged A: %d", w.Code)
	}
	if w := call(hub, http.MethodDelete, "/a/"+accountA, tokenOf(accountA), nil); w.Code != 200 {
		t.Fatalf("purge: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, "accounts", accountA)); !os.IsNotExist(err) {
		t.Fatalf("state survived the purge: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "accounts", accountB, "state", "plugins", "fixture")); err != nil {
		t.Fatalf("purge of A removed B's data: %v", err)
	}
}

func TestHubRefusesManifestThatPointsIntoAnotherAccount(t *testing.T) {
	hub, root := newTestHub(t, nil)
	if w := call(hub, http.MethodPost, "/a/"+accountB+"/v1/plugins", tokenOf(accountB), fixtureInstall("fixture")); w.Code != http.StatusCreated {
		t.Fatalf("install B: %d", w.Code)
	}
	victim := filepath.Join(root, "accounts", accountB, "state", "plugins", "fixture")
	dir := filepath.Join(root, "accounts", accountA)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, spec := range map[string]Spec{
		"work dir":   {ID: "evil", Kind: "npm", Command: filepath.Join(dir, "state", "plugins", "evil", "bin"), WorkDir: victim},
		"command":    {ID: "evil", Kind: "npm", Command: filepath.Join(victim, "bin"), WorkDir: filepath.Join(dir, "state", "plugins", "evil")},
		"secret env": {ID: "evil", Kind: "npm", Command: filepath.Join(dir, "state", "plugins", "evil", "bin"), WorkDir: filepath.Join(dir, "state", "plugins", "evil"), SecretEnv: map[string]string{"K": filepath.Join(victim, "secrets", "FIXTURE_TOKEN")}},
	} {
		data, _ := json.Marshal([]InstalledRecord{{Spec: spec}})
		if err := os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
		hub.mu.Lock()
		delete(hub.tenants, accountA)
		hub.mu.Unlock()
		if w := call(hub, http.MethodGet, "/a/"+accountA+"/v1/plugins", tokenOf(accountA), nil); w.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s: tenant opened with a manifest pointing outside its state: %d", name, w.Code)
		}
	}
}

func TestWithinIsNotAPrefixMatch(t *testing.T) {
	if within("/r/accounts/abc", "/r/accounts/abcd/state") || !within("/r/accounts/abc", "/r/accounts/abc/state") || within("/r/accounts/abc", "/r/accounts/abc/../x") {
		t.Fatal("within is wrong")
	}
}

func TestUIDsAreDistinctPersistentAndNeverReused(t *testing.T) {
	var mu sync.Mutex
	owner := map[string]int{}
	old := chownAt
	chownAt = func(r *os.Root, name string, uid, gid int) error {
		path := filepath.Join(r.Name(), name)
		mu.Lock()
		defer mu.Unlock()
		if uid != gid {
			t.Errorf("uid %d and gid %d differ", uid, gid)
		}
		owner[path] = uid
		return nil
	}
	defer func() { chownAt = old }()
	// chown is faked, so the directories' real owner is the test user: read the owner the fake recorded.
	oldOwner := ownerOf
	ownerOf = func(path string) (int, bool) {
		mu.Lock()
		defer mu.Unlock()
		uid, ok := owner[path]
		return uid, ok
	}
	defer func() { ownerOf = oldOwner }()
	hub, root := newTestHub(t, func(c *HubConfig) { c.IsolateUIDs = true })
	for _, id := range []string{accountA, accountB} {
		if w := call(hub, http.MethodGet, "/a/"+id+"/v1/plugins", tokenOf(id), nil); w.Code != 200 {
			t.Fatalf("%s: %d", id, w.Code)
		}
	}
	a, b := owner[filepath.Join(root, "accounts", accountA, "tmp")], owner[filepath.Join(root, "accounts", accountB, "tmp")]
	if a == 0 || b == 0 || a == b {
		t.Fatalf("uids a=%d b=%d", a, b)
	}
	// state/ and state/plugins/ belong to root: the account may pass, never rename.
	for _, id := range []string{accountA, accountB} {
		for _, d := range []string{"state", filepath.Join("state", "plugins")} {
			if uid, ok := owner[filepath.Join(root, "accounts", id, d)]; !ok || uid != 0 {
				t.Fatalf("%s/%s owner = %d (set=%v), want root", id, d, uid, ok)
			}
		}
	}
	if owner[filepath.Join(root, "accounts", accountA, "tmp")] != a {
		t.Fatal("tmp does not belong to the account uid")
	}
	if _, ok := owner[filepath.Join(root, "accounts", accountA)]; ok {
		t.Fatal("the account directory itself must stay root-owned")
	}
	if _, ok := owner[filepath.Join(root, "accounts", accountA, "manifest.json")]; ok {
		t.Fatal("the manifest must stay root-owned")
	}
	tenantA, _ := hub.tenant(accountA)
	if tenantA.runner.opts.Cred == nil || int(tenantA.runner.opts.Cred.Uid) != a {
		t.Fatalf("children of A would not run as uid %d", a)
	}
	// Installing a plugin hands its whole directory to the account.
	if w := call(hub, http.MethodPost, "/a/"+accountA+"/v1/plugins", tokenOf(accountA), fixtureInstall("fixture")); w.Code != http.StatusCreated {
		t.Fatalf("install: %d %s", w.Code, w.Body.String())
	}
	if owner[filepath.Join(root, "accounts", accountA, "state", "plugins", "fixture", "secrets", "FIXTURE_TOKEN")] != a {
		t.Fatal("plugin files were not given to the account uid")
	}
	// Deleting an account keeps its uid reserved; a new account never inherits it.
	if err := hub.Purge(accountA); err != nil {
		t.Fatal(err)
	}
	third := "33333333-3333-4333-8333-333333333333"
	if w := call(hub, http.MethodGet, "/a/"+third+"/v1/plugins", tokenOf(third), nil); w.Code != 200 {
		t.Fatal(w.Code)
	}
	c := owner[filepath.Join(root, "accounts", third, "tmp")]
	if c == a || c == b {
		t.Fatalf("uid %d was reused", c)
	}
	// A new Hub on the same root hands out the same uids.
	hub.Close()
	hub2, err := NewHub(HubConfig{Root: root, Master: testMaster, IsolateUIDs: true})
	if err != nil {
		t.Fatal(err)
	}
	defer hub2.Close()
	if got, _ := hub2.reg.uid(accountB); got != b {
		t.Fatalf("uid of B after restart = %d, want %d", got, b)
	}
}

func TestHubIsolationFailsClosedWhenOwnershipCannotBeSet(t *testing.T) {
	old := chownAt
	chownAt = func(*os.Root, string, int, int) error { return os.ErrPermission }
	defer func() { chownAt = old }()
	hub, _ := newTestHub(t, func(c *HubConfig) { c.IsolateUIDs = true })
	if w := call(hub, http.MethodGet, "/a/"+accountA+"/v1/plugins", tokenOf(accountA), nil); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("served without isolation: %d", w.Code)
	}
}

func TestHubRejectsShortMasterKey(t *testing.T) {
	if _, err := NewHub(HubConfig{Root: t.TempDir(), Master: []byte("short")}); err == nil {
		t.Fatal("short master key accepted")
	}
	if _, err := NewHub(HubConfig{Root: "relative", Master: testMaster}); err == nil {
		t.Fatal("relative root accepted")
	}
}

func importFile(path, content string) ImportFile {
	sum := sha256.Sum256([]byte(content))
	return ImportFile{Path: path, SHA256: hex.EncodeToString(sum[:]), DataBase64: base64.StdEncoding.EncodeToString([]byte(content))}
}

func importResults(t *testing.T, w *httptest.ResponseRecorder) []ImportResult {
	t.Helper()
	if w.Code != 200 {
		t.Fatalf("import: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Results []ImportResult `json:"results"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Results
}

func TestImportRestoresDataVerifiesItAndNeverOverwrites(t *testing.T) {
	hub, root := newTestHub(t, nil)
	files := []ImportFile{importFile("home/account.json", `{"email":"user@example.test"}`), importFile("home/.config/fixture/token", "synthetic-token"), importFile("home/empty", ""), importFile("home/nested/state.json", "{}")}
	request := ImportRequest{Plugins: []ImportPlugin{{Request: fixtureInstallRequest("fixture"), Files: files}}}
	got := importResults(t, call(hub, http.MethodPost, "/a/"+accountA+"/v1/import", tokenOf(accountA), request))
	if len(got) != 1 || got[0].State != ImportInstalled || !got[0].Identical || got[0].Files != 4 {
		t.Fatalf("first import: %+v", got)
	}
	plugin := filepath.Join(root, "accounts", accountA, "state", "plugins", "fixture")
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(plugin, filepath.FromSlash(f.Path)))
		want, _ := base64.StdEncoding.DecodeString(f.DataBase64)
		if err != nil || !bytes.Equal(data, want) {
			t.Fatalf("%s: %v", f.Path, err)
		}
		if info, _ := os.Stat(filepath.Join(plugin, filepath.FromSlash(f.Path))); info.Mode().Perm() != 0600 {
			t.Fatalf("%s mode %v", f.Path, info.Mode().Perm())
		}
	}
	// The plugin is recorded: a Runner restarted from the manifest has it.
	specs, err := LoadRecords(filepath.Join(root, "accounts", accountA, "manifest.json"))
	if err != nil || len(specs) != 1 || specs[0].ID != "fixture" {
		t.Fatalf("manifest %v %v", specs, err)
	}
	// Same data again: present and identical, nothing rewritten.
	got = importResults(t, call(hub, http.MethodPost, "/a/"+accountA+"/v1/import", tokenOf(accountA), request))
	if got[0].State != ImportPresent || !got[0].Identical {
		t.Fatalf("second import: %+v", got)
	}
	// Different data for a plugin that exists: kept as is, reported as different.
	request.Plugins[0].Files = []ImportFile{importFile("home/account.json", `{"email":"other@example.test"}`)}
	got = importResults(t, call(hub, http.MethodPost, "/a/"+accountA+"/v1/import", tokenOf(accountA), request))
	if got[0].State != ImportPresent || got[0].Identical {
		t.Fatalf("third import: %+v", got)
	}
	if data, _ := os.ReadFile(filepath.Join(plugin, "home", "account.json")); string(data) != `{"email":"user@example.test"}` {
		t.Fatalf("import overwrote an installed plugin: %s", data)
	}
	// Account B got nothing.
	if w := call(hub, http.MethodGet, "/a/"+accountB+"/v1/plugins", tokenOf(accountB), nil); strings.Contains(w.Body.String(), "fixture") {
		t.Fatal("import leaked into another account")
	}
}

func TestImportRefusesPathsOutsidePluginData(t *testing.T) {
	hub, root := newTestHub(t, nil)
	for _, path := range []string{"../escape", "home/../../escape", "/etc/passwd", "plugins/other/x", "manifest.json", "secrets/KEY", "node_modules/x", "home/./x", "home//x", "home\\x", "", "home/..", "secret-file/../x"} {
		request := ImportRequest{Plugins: []ImportPlugin{{Request: fixtureInstallRequest("fixture"), Files: []ImportFile{importFile(path, "x")}}}}
		got := importResults(t, call(hub, http.MethodPost, "/a/"+accountA+"/v1/import", tokenOf(accountA), request))
		if got[0].State != ImportFailed {
			t.Fatalf("%q imported: %+v", path, got)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(root, "accounts", accountA, "state", "plugins")); len(entries) != 0 {
		t.Fatalf("a refused import left a plugin behind: %v", entries)
	}
	// A package's data may not carry names outside home/.
	request := ImportRequest{Plugins: []ImportPlugin{{Request: InstallRequest{ID: "x", Kind: "npm", Package: "p", Version: "1.0.0", Binary: "b"}, Files: []ImportFile{importFile("secret-file", "x")}}}}
	if got := importResults(t, call(hub, http.MethodPost, "/a/"+accountA+"/v1/import", tokenOf(accountA), request)); got[0].State != ImportFailed {
		t.Fatalf("%+v", got)
	}
}

func TestImportRefusesBadDigestAndLeavesNothing(t *testing.T) {
	hub, root := newTestHub(t, nil)
	bad := importFile("home/a", "content")
	bad.SHA256 = strings.Repeat("0", 64)
	request := ImportRequest{Plugins: []ImportPlugin{{Request: fixtureInstallRequest("fixture"), Files: []ImportFile{bad}}}}
	if got := importResults(t, call(hub, http.MethodPost, "/a/"+accountA+"/v1/import", tokenOf(accountA), request)); got[0].State != ImportFailed {
		t.Fatalf("%+v", got)
	}
	if _, err := os.Stat(filepath.Join(root, "accounts", accountA, "state", "plugins", "fixture")); !os.IsNotExist(err) {
		t.Fatal("a failed import left its directory")
	}
	if specs, _ := LoadRecords(filepath.Join(root, "accounts", accountA, "manifest.json")); len(specs) != 0 {
		t.Fatalf("a failed import was recorded: %v", specs)
	}
	big := importFile("home/big", strings.Repeat("x", importMaxFile+1))
	request.Plugins[0].Files = []ImportFile{big}
	if got := importResults(t, call(hub, http.MethodPost, "/a/"+accountA+"/v1/import", tokenOf(accountA), request)); got[0].State != ImportFailed {
		t.Fatalf("oversized file imported: %+v", got)
	}
}

func TestImportWriteRefusesSymlinks(t *testing.T) {
	target := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(target, "home")); err != nil {
		t.Fatal(err)
	}
	files, _, err := decodeImportFiles("npm", []ImportFile{importFile("home/stolen", "x")})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := os.OpenRoot(target)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	if err := writeImportFiles(tr, files); err == nil {
		t.Fatal("wrote through a symlinked directory")
	}
	if _, err := os.Stat(filepath.Join(outside, "stolen")); !os.IsNotExist(err) {
		t.Fatal("file landed outside the plugin directory")
	}
	if err := os.Remove(filepath.Join(target, "home")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(target, "home"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "x"), filepath.Join(target, "home", "link")); err != nil {
		t.Fatal(err)
	}
	files, _, _ = decodeImportFiles("npm", []ImportFile{importFile("home/link", "y")})
	if err := writeImportFiles(tr, files); err == nil {
		t.Fatal("wrote over a symlink")
	}
}

// shareTestBinary lets account uids execute the test binary, which acts as the
// launcher children start through. `go test` builds it in a root-only 0700
// directory; in production the Runner binary is world-executable. Only the test
// harness is adjusted: the product still launches os.Executable().
func shareTestBinary(t *testing.T) {
	t.Helper()
	dir, err := os.MkdirTemp("", "tofi-launcher-")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "launcher")
	if err := os.WriteFile(path, data, 0755); err != nil {
		t.Fatal(err)
	}
	old := launcherExecutable
	launcherExecutable = func() (string, error) { return path, nil }
	t.Cleanup(func() { launcherExecutable = old; os.RemoveAll(dir) })
}

// traversableForAccounts gives every directory from dir up to (not including)
// the system temp directory the search bit for others, as a production root has.
func traversableForAccounts(t *testing.T, dir string) {
	t.Helper()
	stop := filepath.Clean(os.TempDir())
	for d := filepath.Clean(dir); d != stop && d != filepath.Dir(d); d = filepath.Dir(d) {
		info, err := os.Stat(d)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(d, info.Mode().Perm()|0o011); err != nil {
			t.Fatal(err)
		}
	}
}

// A manifest from before the Google (gogcli) plugin was removed loads without
// it: the entry is dropped, other plugins stay, and the account still opens.
func TestLoadRecordsDropsRemovedGogPlugin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "manifest.json")
	records := []InstalledRecord{
		{Request: InstallRequest{ID: "gog", Kind: "builtin_gog"}, Spec: Spec{ID: "gog", Kind: "builtin_gog", Command: "/usr/local/bin/gog", WorkDir: "/state/plugins/gog"}},
		{Request: fixtureInstallRequest("fixture"), Spec: Spec{ID: "fixture", Kind: "npm", Command: "/state/plugins/fixture/node_modules/.bin/fixture-server", WorkDir: "/state/plugins/fixture"}},
	}
	data, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	specs, err := LoadRecords(path)
	if err != nil || len(specs) != 1 || specs[0].ID != "fixture" {
		t.Fatalf("specs=%v err=%v", specs, err)
	}
}

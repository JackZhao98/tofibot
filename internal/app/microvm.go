package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JackZhao98/tofibot/internal/computer"
	"github.com/JackZhao98/tofibot/internal/tooloutcome"
)

// microVMComputerID is the id of the Firecracker computer in the guest
// protocol (recovery identities, legacy routes). Routes resolve the id through
// the provider (isVMRoute), so this value is a default, not an assumption.
const microVMComputerID = computer.DefaultID

var microVMActions = map[string]bool{
	"shell.exec": true,
	"files.list": true, "files.read": true, "files.write": true, "files.export_chunk": true, "files.import_chunk": true,
	"desktop.start": true, "desktop.stop": true, "desktop.capture": true,
	"desktop.click": true, "desktop.type": true, "desktop.key": true, "desktop.scroll": true,
	"browser.navigate": true, "browser.snapshot": true, "browser.action": true, "browser.mcp": true, "desktop.mcp": true,
	"terminal.open": true, "terminal.list": true, "terminal.read": true,
	"terminal.write": true, "terminal.resize": true, "terminal.close": true,
}

func (s *Server) microVMConfigured() bool { return s.computer() != nil }

func (s *Server) microVMInfo(ctx context.Context) (computer.Info, error) {
	if s.computer() == nil {
		return computer.Info{}, errors.New("computer VM is not configured")
	}
	return s.computer().Info(ctx)
}

const (
	microVMInfoTTL     = 30 * time.Second
	microVMInfoWait    = 300 * time.Millisecond
	microVMInfoTimeout = 5 * time.Second
)

// microVMInfoCache keeps run start off the VM control socket: a stale entry is
// served while one background refresh runs, and a cold cache waits briefly.
type microVMInfoCache struct {
	mu      sync.Mutex
	info    computer.Info
	err     error
	at      time.Time
	pending chan struct{}
}

func (s *Server) cachedMicroVMInfo(ctx context.Context) (computer.Info, error, bool) {
	if s.computer() == nil {
		return computer.Info{}, errors.New("computer VM is not configured"), true
	}
	c := &s.microVMInfoCache
	c.mu.Lock()
	if !c.at.IsZero() && time.Since(c.at) < microVMInfoTTL {
		info, err := c.info, c.err
		c.mu.Unlock()
		return info, err, true
	}
	wait := c.pending
	if wait == nil {
		wait = make(chan struct{})
		c.pending = wait
		go s.refreshMicroVMInfo(wait)
	}
	if !c.at.IsZero() {
		info, err := c.info, c.err
		c.mu.Unlock()
		return info, err, true
	}
	c.mu.Unlock()
	timer := time.NewTimer(microVMInfoWait)
	defer timer.Stop()
	select {
	case <-wait:
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.info, c.err, true
	case <-timer.C:
	case <-ctx.Done():
	}
	return computer.Info{}, nil, false
}

func (s *Server) refreshMicroVMInfo(done chan struct{}) {
	ctx, cancel := context.WithTimeout(context.Background(), microVMInfoTimeout)
	defer cancel()
	info, err := s.computer().Info(ctx)
	c := &s.microVMInfoCache
	c.mu.Lock()
	c.info, c.err, c.at, c.pending = info, err, time.Now(), nil
	c.mu.Unlock()
	close(done)
}

// microVMStatus is volatile, so it belongs in the trailing run context rather
// than the cache-stable system text.
func (s *Server) microVMStatus(ctx context.Context) string {
	if s.computer() == nil {
		return ""
	}
	info, err, known := s.cachedMicroVMInfo(ctx)
	if !known {
		return "Bot computer status unknown"
	}
	state := strings.TrimSpace(info.State)
	if state == "" {
		state = "unknown"
	}
	status := state
	if phase := strings.TrimSpace(info.Phase); phase != "" {
		status += "/" + phase
	}
	if state == computer.StateHibernated || state == computer.StateHibernating || state == computer.StateResuming {
		// Hibernation keeps Chrome tabs, logins and processes; tools work.
		status += " (idle snapshot; resumes automatically with tabs and logins on the next Bot computer tool call)"
	}
	if err != nil {
		status += "; status unavailable: " + err.Error()
	}
	if health := s.watchdog().view(); health != nil && (health.State == computerRestarting || health.State == computerUnresponsive) {
		status += "; health " + health.State
	}
	if strings.TrimSpace(info.Error) != "" {
		status += "; manager reports: " + info.Error
	}
	return "Bot computer status " + status
}

// microVMEnvironmentPrompt keeps the model aware of the real computer boundary
// without exposing the control socket or any credentials. The VM is one
// workspace-wide environment; Bot profiles and displays provide separation
// between Bots while /workspace/shared and other Bot directories remain
// intentionally addressable for collaboration.
func (s *Server) microVMEnvironmentPrompt(ctx context.Context, botID string, runs ...Run) string {
	var r Run
	if len(runs) > 0 {
		r = runs[0]
	}
	if s.computer() == nil {
		return ""
	}
	info, _, _ := s.cachedMicroVMInfo(ctx)
	root := strings.TrimRight(strings.TrimSpace(info.WorkspaceRoot), "/")
	if root == "" {
		root = "/workspace"
	}
	browser := strings.TrimSpace(info.Browser)
	if browser == "" {
		browser = "Google Chrome"
	}
	idle := ""
	if info.DesktopIdleSeconds != nil && info.Hibernation && *info.DesktopIdleSeconds > 0 {
		idle = fmt.Sprintf(" After %ds idle the Bot computer hibernates; the next tool call resumes it with tabs and logins intact.", *info.DesktopIdleSeconds)
	} else if info.DesktopIdleSeconds != nil {
		idle = fmt.Sprintf(" Desktop idle timeout: %ds (0 disables).", *info.DesktopIdleSeconds)
	}
	return fmt.Sprintf("\nBot computer (Linux VM), separate from the service host and Mac; work here is never host/Mac access. cwd=%s/bots/%s, HOME=/workspace/home; /workspace/shared, files, tools, Chrome profile and display are shared. Browser: %s. %s Attached files are on this Bot computer at the listed paths. %s Stop the desktop only on user intent. Private keys use Secret Input; return public keys only.", root, botID, browser, botComputerMeans(), computerBrowserEssentialsFor(s.browserEnginePlaywright() && s.browserBotFirst(r))+computerDesktopEssentialsFor(s.desktopEngineA11y())) + idle
}

// TestBotComputerToolboxIsInstalled checks both lists against the packages
// in deploy/microvm/Dockerfile, the shared base for VMs and E2B templates.
type computerProgram struct {
	Name     string
	Packages []string
}

// The browser is not listed here. info.Browser names it per image.
var botComputerToolbox = []computerProgram{
	{"Python 3 (pandas, matplotlib, Pillow, openpyxl, python-docx, python-pptx, reportlab, pypdf)", []string{"python3-venv", "python3-pandas", "python3-matplotlib", "python3-pil", "python3-openpyxl", "python3-docx", "python-pptx==", "python3-reportlab", "python3-pypdf"}},
	{"Node.js 22 with npm", []string{"node:22"}},
	{"ffmpeg", []string{"ffmpeg"}},
	{"ImageMagick", []string{"imagemagick"}},
	{"LibreOffice", []string{"libreoffice-core"}},
	{"pandoc", []string{"pandoc"}},
	{"Poppler", []string{"poppler-utils"}},
	{"Tesseract", []string{"tesseract-ocr"}},
	{"git", []string{"git"}},
	{"curl", []string{"curl"}},
	{"wget", []string{"wget"}},
}

// Older VMs and custom E2B templates may lack these additions. Ask for a local
// check when needed, without waking a computer to populate a system prompt.
var imageDependentPrograms = []computerProgram{
	{"jq", []string{"jq"}},
	{"sqlite3", []string{"sqlite3"}},
	{"zip", []string{"zip"}},
	{"rsvg-convert", []string{"librsvg2-bin"}},
	{"img2pdf", []string{"img2pdf"}},
	{"Python requests, bs4, yaml, tabulate, xlrd", []string{"python3-requests", "python3-bs4", "python3-soupsieve", "python3-yaml", "python3-tabulate", "python3-xlrd"}},
}

func programNames(programs []computerProgram) string {
	names := make([]string, len(programs))
	for i, item := range programs {
		names[i] = item.Name
	}
	return strings.Join(names, ", ")
}

// botComputerFontPackages back the fonts sentence of botComputerMeans.
var botComputerFontPackages = []string{"fonts-liberation", "fonts-noto-cjk"}

// botComputerMeans is the Bot computer's capability picture: what is
// installed, how more gets installed, and that programs written here are the
// route for work no tool or Skill is made for. It is fixed text, so the system
// prompt stays cache-stable.
func botComputerMeans() string {
	return "Installed: " + programNames(botComputerToolbox) + ", Latin/CJK fonts. Check locally before using " + programNames(imageDependentPrograms) + ". Open network. Read-only system, no sudo. Install in user space (skill: install-software), Python packages in a venv, fonts and OCR data in user directories. Write and run programs for work no tool or Skill covers. Deliver requested items through send_message attachments: files in your own directory (path), web addresses (url), or screen captures (capture_id)."
}

// computerBrowserEssentials is the always-present browser recipe; computer_help
// keeps the longer procedure.
const computerBrowserEssentials = "Browser: if the desktop is stopped, run desktop.start once. Read pages with browser.read and open items with browser.click by their visible text; use browser.snapshot only for layout or coordinates (latest snapshot only). Open searches and sites directly by URL. Reuse the current tab; at most 2 tabs stay open."

// computerFallbackNote opens the computer tools' descriptions: the computer is not the first resort.
const computerFallbackNote = "Fallback after connected tools: use this when no connected tool fits, when one fails or is not connected or authorized, or when the person asks for it."

const computerResearchGuidance = " For research, open primary pages (the article itself), not search results, and cite their URLs with dates."

func (s *Server) listComputers(ctx context.Context) ([]Computer, error) {
	items, err := s.store.listComputers(s.instance.ID)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if slot := s.slotFor(items[i].ID); slot != nil {
			// A slot stays attached until the sweep marks it lost; the last poll decides.
			items[i].Online = slot.currentState() == slotAttached && (items[i].Kind != computer.RowKindPersonal || computerRecentlySeen(items[i].LastSeen))
			items[i].Region = slot.region
			items[i].InUse = slot.holder() != ""
		}
	}
	for i := range items {
		if items[i].Kind == computer.RowKindPersonal {
			items[i].Features = environmentFeatures(ComputerRow{Kind: computer.RowKindPersonal, Capabilities: items[i].Capabilities}, items[i].Online, s.browserHub(items[i].ID))
		}
	}
	vm := s.computer()
	if vm == nil {
		return items, nil
	}
	info, infoErr := s.microVMInfo(ctx)
	name, _ := botComputerRowLabel(vm)
	item := Computer{ID: vm.ID(), Name: name, Platform: "linux", Kind: computer.RowKindVM, Status: computerRowAttached, Default: true, Capabilities: []string{"shell.exec", "files.list", "files.read", "files.write", "desktop.start", "desktop.stop", "desktop.capture", "desktop.click", "desktop.type", "desktop.key", "desktop.scroll", "browser.navigate", "browser.snapshot", "browser.action", "terminal.open", "terminal.list", "terminal.read", "terminal.write", "terminal.resize", "terminal.close"}}
	if slot := s.slotFor(vm.ID()); slot != nil && slot.currentState() == slotLost {
		item.Status = computerRowLost
	}
	if infoErr == nil {
		item.Online = computer.Available(info.State) && item.Status == computerRowAttached
		if info.WorkspaceRoot != "" {
			item.Name = name + " · " + info.WorkspaceRoot
		}
	} else {
		item.Online = false
	}
	item.Features = environmentFeatures(ComputerRow{Kind: computer.RowKindVM}, infoErr == nil && computer.Available(info.State), nil)
	items = append(items, item)
	return items, nil
}

func (s *Server) microVMAction(ctx context.Context, r Run, name string, args json.RawMessage) (string, error) {
	if s.computer() == nil {
		return "", tooloutcome.New(tooloutcome.Permanent, "computer_unavailable", "not_executed", "computer VM is not configured", "explain_blocker").Err()
	}
	if !microVMActions[name] {
		return "", tooloutcome.InvalidArguments(fmt.Sprintf("unsupported computer action %q", name))
	}
	// A restarting computer fails fast, before queueing for the desktop.
	if err := s.computerAdmission(); err != nil {
		return "", err
	}
	if !isGraphicAction(name) {
		if strings.HasPrefix(name, "terminal.") && name != "terminal.list" && name != "terminal.read" && !s.terminalAvailable(r.BotID, r.ID) {
			return "", tooloutcome.New(tooloutcome.Denied, "terminal_busy", "not_executed", "terminal_busy: user controls this Bot's terminal", "explain_blocker").Err()
		}
		if name == "terminal.open" || name == "terminal.write" {
			if err := s.store.registerRunTerminals(ctx, r, computerSocket(s.computer())); err != nil {
				return "", err
			}
		}
		return s.microVMActionFromSource(ctx, r, name, args, "model")
	}
	release, err := s.acquireDesktop(ctx, r)
	if err != nil {
		return "", err
	}
	defer release()

	if actionNeedsObservation(name) && !s.desktopObservedFor(r) {
		return "", tooloutcome.New(tooloutcome.Validation, tooloutcome.NeedsObservation, "not_executed", "needs_observation: the shared desktop changed since the last view. Call desktop.capture or browser.snapshot, then repeat this action. Nothing was changed.", "repair_arguments").Err()
	}
	if strings.HasPrefix(name, "browser.") {
		// Even a failed navigation may change the focused page.
		s.computerOwnerMu.Lock()
		s.desktopPreviewRun = ""
		s.computerOwnerMu.Unlock()
	}
	result, err := s.microVMActionOnLease(ctx, r, name, args)
	if err == nil {
		s.recordDesktopAction(r, name, args)
	}
	if err == nil && name == "desktop.stop" && s.store != nil {
		// The screen is gone: a private input typed on it is gone with it.
		s.store.closeSecretWindow()
	}
	if err == nil && (name == "desktop.start" || name == "desktop.stop") {
		s.computerOwnerMu.Lock()
		delete(s.desktopObserved, r.ID)
		s.computerOwnerMu.Unlock()
	}
	// navigate and action answer with the page and tab data, which is the
	// observation the next call needs.
	if err == nil && (name == "desktop.capture" || name == "browser.snapshot" || name == "browser.navigate" || name == "browser.action") {
		s.markDesktopObserved(r)
	}
	return result, err
}

func lockComputerLease(ctx context.Context, lease *sync.Mutex) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if lease.TryLock() {
			if err := ctx.Err(); err != nil {
				lease.Unlock()
				return err
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (s *Server) microVMActionOnLease(ctx context.Context, r Run, name string, args json.RawMessage) (string, error) {
	return s.microVMActionFromSource(ctx, r, name, args, "model")
}

func (s *Server) microVMActionFromSource(ctx context.Context, r Run, name string, args json.RawMessage, source string) (string, error) {
	vm := s.computer()
	if vm == nil {
		return "", errors.New("computer VM is not configured")
	}
	// Every call is counted against its computer: a detach waits for the count
	// to reach zero, and ends the calls still running after its timeout.
	slot := s.slotFor(vm.ID())
	if slot == nil {
		return "", slotRefusal(slotDraining)
	}
	callCtx, endCall, gateErr := slot.begin(ctx, ctx.Value(detachSyncKey{}) != nil)
	if gateErr != nil {
		return "", gateErr
	}
	defer endCall()
	s.prepareGuestTimezoneForAction(ctx, name)
	if !microVMActions[name] {
		return "", fmt.Errorf("unsupported computer action %q", name)
	}
	if err := s.computerAdmission(); err != nil {
		return "", err
	}
	botName := ""
	if s.store != nil {
		if bot, err := s.store.GetBot(r.BotID); err == nil {
			botName = bot.Name
		}
	}
	if name == "desktop.start" {
		// The window shows "Starting the desktop" while any caller (a run, the person's window, a Chrome restart) is inside this call.
		s.desktopStarting.Add(1)
		defer s.desktopStarting.Add(-1)
	}
	action := computer.Action{BotID: r.BotID, BotName: botName, RunID: r.ID, Name: name, Args: args, Source: source}
	if identity, ok := tooloutcome.ExecutionIdentity(ctx); ok && name == "files.write" && identity.GuardVersion == 1 {
		action.WriteIdentity = &identity
	}
	limit := computerDispatchTimeoutFor(name, args)
	started := time.Now()
	result, err := vm.ActionWithin(callCtx, action, limit)
	s.store.recordRunComputer(r.ID, slot.id, slot.region, time.Since(started))
	if err != nil {
		if slot.endedByComputer(ctx) {
			return "", slot.lostOrDetachedError()
		}
		var deadline *computer.ActionDeadlineError
		if errors.As(err, &deadline) {
			return "", s.computerActionTimeoutError(ctx, name, deadline.Limit)
		}
		return "", err
	}
	return string(result.Result), nil
}

func (s *Server) claimComputerOwner(botID, runID string) bool {
	s.computerOwnerMu.Lock()
	defer s.computerOwnerMu.Unlock()
	oauthHuman := strings.HasPrefix(runID, "human-control:") && strings.HasPrefix(s.computerOwners["oauth:"+botID], oauthOwnerPrefix)
	for otherBot, owner := range s.computerOwners {
		if oauthHuman && otherBot == "oauth:"+botID {
			continue
		}
		if owner != "" && (otherBot != botID || owner != runID) {
			log.Printf("[desktop] claim denied bot=%s run=%s owner=%s=%s", botID, runID, otherBot, owner)
			return false
		}
	}
	if !oauthHuman && len(s.desktopWaiters) > 0 && s.computerOwners[botID] != runID {
		log.Printf("[desktop] claim queued bot=%s run=%s waiters=%d", botID, runID, len(s.desktopWaiters))
		return false
	}

	if s.computerOwners == nil {
		s.computerOwners = map[string]string{}
	}
	if s.computerOwners[botID] != runID {
		s.desktopPreviewRun = ""
	}
	s.computerOwners[botID] = runID
	s.desktopChangedLocked()
	return true
}

func (s *Server) releaseComputerOwner(botID, runID string) {
	s.computerOwnerMu.Lock()
	defer s.computerOwnerMu.Unlock()
	delete(s.desktopQueueLeft, runID)
	if s.computerOwners[botID] == runID {
		delete(s.computerOwners, botID)
		delete(s.desktopObserved, runID)
		if s.desktopPointer != nil && s.desktopPointer.RunID == runID {
			s.desktopPointer = nil
		}
		s.desktopChangedLocked()
	}
}

func isReadOnlyMicroVMAction(name string) bool {
	return computer.ObservationAction(name)
}

func (s *Server) botHasActiveRun(botID string) bool {
	var active int
	if err := s.store.db.QueryRow(`SELECT COUNT(*) FROM runs WHERE bot_id=? AND status IN ('queued','running')`, botID).Scan(&active); err != nil {
		return true
	}
	return active > 0
}

// computerLease is the shared-desktop lease of the VM. It is keyed by the
// computer, so a second computer has a lease of its own and two computers are
// never serialized behind each other.
func (s *Server) computerLease(botID string) *sync.Mutex {
	id := computer.DefaultID
	if vm := s.computer(); vm != nil {
		id = vm.ID()
	}
	return s.resourceLease("desktop:" + id)
}
func (s *Server) resourceLease(botID string) *sync.Mutex {
	s.computerLeaseMu.Lock()
	defer s.computerLeaseMu.Unlock()
	if s.computerLeases == nil {
		s.computerLeases = map[string]*sync.Mutex{}
	}
	lease := s.computerLeases[botID]
	if lease == nil {
		lease = &sync.Mutex{}
		s.computerLeases[botID] = lease
	}
	return lease
}

// microVMTools are intentionally separate from the paired-Mac queue. A VM is
// already bound to this service's one workspace and therefore never accepts a
// user-provided VM/socket identifier.
// effectParam is the model's own statement of a page action's effect.
var effectParam = map[string]any{"type": "string", "enum": actionEffects, "description": "For click/type/key: what this changes beyond reading. none: nothing is written, sent, closed, quit or discarded, and the previous state can be brought back; reading, opening, navigating, selecting and searching are none. discard: closes, quits or reverts something that may hold unsaved work, or throws away unsaved changes. delete: removes stored data. Otherwise submit, purchase, send, publish, account (sign-up, permissions, settings) or other_external. Actions with an effect may need the user's confirmation. Label every click, type and key with its real effect. Before an outside effect the person did not clearly ask for, ask with request_approval naming the exact button. Never enter payment, card, ID or password data the person did not provide for this purpose."}

// computerBrowserFallbackNote opens the description of computer_browser while the browser_ tools are offered.
const computerBrowserFallbackNote = "Fallback only: use the browser_ tools. Use this tool when a browser_ tool says the browser engine is unavailable."

func (s *Server) microVMTools(r Run) []Tool {
	if s.computer() == nil {
		tools := s.personalDesktopTools(r)
		if s.hasMacBrowser() {
			tools = append(tools, s.browserTool(r, nil))
		}
		return tools
	}
	inputs := &guestInputSync{}
	decode := func(raw json.RawMessage, target any) error {
		d := json.NewDecoder(strings.NewReader(string(raw)))
		d.DisallowUnknownFields()
		return d.Decode(target)
	}
	var viewed atomic.Int32
	// Values injected earlier in this run stay masked in every later computer
	// tool result of the run (a command may have written one to a file).
	injected := &injectedSecrets{}
	call := func(name, description string, schema map[string]any, parse func(json.RawMessage) (string, json.RawMessage, error)) Tool {
		t := Tool{Name: name, Description: description, Parameters: schema, Timeout: computerToolTimeout, Identity: func(raw json.RawMessage) tooloutcome.Identity {
			action, args, err := parse(raw)
			if err != nil {
				var in struct {
					Action string `json:"action"`
				}
				_ = json.Unmarshal(raw, &in)
				action, args = in.Action, raw
				if action == "" {
					action = name
				}
			}
			return computerRecoveryIdentity(r.BotID, s.desktopToolComputer(name, raw), action, args)
		}, ResolveIdentity: func(ctx context.Context, raw json.RawMessage) (tooloutcome.Identity, error) {
			action, args, err := parse(raw)
			if err != nil {
				return tooloutcome.Identity{}, tooloutcome.InvalidArguments(err.Error())
			}
			return s.resolveComputerRecovery(ctx, r, s.desktopToolComputer(name, raw), action, args)
		}, Execute: func(ctx context.Context, raw json.RawMessage) (string, error) {
			action, args, err := parse(raw)
			if err != nil {
				return "", err
			}
			captureDetail, err := captureDetailOf(raw)
			if err != nil {
				return "", err
			}
			var save captureSave
			if name == "computer_desktop" || name == "computer_browser" {
				if save, err = captureSaveOf(raw, action); err != nil {
					return "", err
				}
			}
			if cid := s.desktopToolComputer(name, raw); cid != microVMComputerID {
				return s.personalDesktop(ctx, r, cid, action, args, captureDetail, save)
			}
			inputs.ensure(ctx, s, r)
			s.flushGeneratedImages(ctx, r)
			// Scheduled work may run after idle cleanup has stopped Chrome.
			// Starting the shared desktop is idempotent, and makes the promised
			// browser fallback usable without relying on the model to infer a
			// separate recovery step from a failed snapshot.
			if name == "computer_browser" && (r.Kind == runKindSchedule || r.scheduleTask != nil) {
				if _, err := s.microVMAction(ctx, r, "desktop.start", json.RawMessage(`{}`)); err != nil {
					return "", fmt.Errorf("scheduled browser startup: %w", err)
				}
			}
			if action == "desktop.trace" {
				if viewed.Add(1) > viewsPerRunMax {
					return "", tooloutcome.InvalidArguments(fmt.Sprintf("desktop.trace is limited to %d images per run with files.view; judge from the views you already have", viewsPerRunMax))
				}
				s.waitTraceCaptures(r.ID)
				return s.traceForModel(ctx, r, args)
			}
			if action == "files.view" {
				if viewed.Add(1) > viewsPerRunMax {
					return "", tooloutcome.InvalidArguments(fmt.Sprintf("files.view is limited to %d images per run; judge from the views you already have", viewsPerRunMax))
				}
				return s.viewComputerFile(ctx, r, args)
			}
			if action == "browser.click" {
				out, err := s.browserClick(ctx, r, args)
				if err == nil {
					s.noteTraceAction(r.ID, traceActionLabel(action, args))
					s.noteTracePage(r.ID, pageURLFromResult(out))
				}
				return out, err
			}
			if action == "browser.upload" {
				return s.browserUpload(ctx, r, args)
			}
			if action == "browser.read" {
				out, err := s.browserRead(ctx, r, args)
				if err != nil && browserProcessGone(err) && s.restartDesktop(ctx, r) == nil {
					out, err = s.browserRead(ctx, r, args)
				}
				if err == nil {
					s.noteTracePage(r.ID, pageURLFromResult(out))
				}
				return out, err
			}
			var declared struct {
				Effect string `json:"effect"`
				Text   string `json:"text"`
				Key    string `json:"key"`
			}
			_ = json.Unmarshal(raw, &declared)
			settle := func(error) {}
			if (action == "desktop.click" || action == "desktop.type" || action == "desktop.key") && consequentialEffect(declared.Effect) {
				var target actionTarget
				if action == "desktop.click" {
					var at struct{ X, Y float64 }
					var dims struct {
						W float64 `json:"screenshot_width"`
						H float64 `json:"screenshot_height"`
					}
					_ = json.Unmarshal(args, &at)
					_ = json.Unmarshal(args, &dims)
					if dims.W <= 0 || dims.H <= 0 {
						dims.W, dims.H = 1280, 800
					}
					target = s.locateAction(ctx, r, browserReadArgs{Probe: []float64{at.X, at.Y, dims.W, dims.H}})
				} else {
					target = s.locateAction(ctx, r, browserReadArgs{Probe: []float64{-1, -1, 1, 1}})
				}
				text := declared.Text
				if action == "desktop.key" {
					text = "key " + declared.Key
				}
				var guardErr error
				if settle, guardErr = s.guardAction(ctx, r, actionReview{Kind: strings.TrimPrefix(action, "desktop."), Effect: declared.Effect, Element: target.Label, Text: text, URL: target.URL, Title: target.Title, Surface: surfaceBotComputer}); guardErr != nil {
					return "", guardErr
				}
			}
			// Secrets the command names are injected here, at dispatch, so they
			// never enter the recovery identity, the tool arguments or a log, and
			// are masked in everything that comes back.
			var mask func(string) string
			if name == "computer_shell" {
				names, nerr := shellSecretNames(raw)
				if nerr != nil {
					return "", nerr
				}
				if len(names) > 0 {
					env, rerr := s.resolveShellSecrets(r.BotID, names)
					if rerr != nil {
						return "", rerr
					}
					if args, rerr = withShellEnv(args, env); rerr != nil {
						return "", tooloutcome.InvalidArguments("invalid command")
					}
					injected.add(env)
					mask = shellSecretMask(env)
				}
			}
			out, err := s.microVMAction(ctx, r, action, args)
			if mask != nil {
				out = mask(out)
				if err != nil && mask(err.Error()) != err.Error() {
					err = errors.New("command failed; its error text held a secret and was withheld")
				}
			}
			// Chrome can exit under a still-registered desktop; every later
			// browser call then fails the same way. Restart it once and retry.
			if err != nil && name == "computer_browser" && browserProcessGone(err) && s.restartDesktop(ctx, r) == nil {
				out, err = s.microVMAction(ctx, r, action, args)
			}
			// A guest built before multi-click rejects the unknown field before
			// clicking anything: say so instead of letting the Bot retry.
			if err != nil && action == "desktop.click" && strings.Contains(err.Error(), `unknown field "clicks"`) {
				err = tooloutcome.InvalidArguments("double_click and triple_click need a newer Bot computer image; this Bot computer's guest does not support them yet. Nothing was clicked.")
			}
			// An approval spent above comes back only if the action provably did nothing.
			settle(err)
			if err == nil {
				picture := out
				out, err = s.afterComputerAction(ctx, r, name, action, raw, args, out, captureDetail)
				if err == nil && (action == "desktop.capture" || action == "browser.snapshot") {
					out = s.keepBotCapture(ctx, r, action, picture, out)
					if save.Path != "" {
						out, err = s.saveBotCapture(ctx, r, action, save, picture, out)
					}
				}
			}
			return out, err
		}}
		inner := t.Execute
		t.Execute = func(ctx context.Context, raw json.RawMessage) (string, error) {
			out, err := inner(ctx, raw)
			return injected.mask(out), err
		}
		return t
	}
	shell := call("computer_shell", "Run a bounded shell command with this Bot's default working directory inside the Bot computer; writing and running programs here is the route for work no other tool covers. HOME and installed tools are shared across all Bots in this Bot computer; installing or uninstalling a command affects all of them. Only default working directories differ and remain mutually accessible. Load a project's .env explicitly when needed. To use a saved secret, list its name in secrets: it is set as an environment variable for this command only and masked in the output.", objectSchema(map[string]any{"command": map[string]any{"type": "string", "description": "bash command, for example pwd"}, "secrets": map[string]any{"type": "array", "maxItems": maxShellSecrets, "items": map[string]any{"type": "string"}, "description": "Names of saved secrets this command needs"}, "timeout_sec": map[string]any{"type": "integer", "minimum": 1, "maximum": 120, "description": "Command timeout in seconds. Default 60, maximum 120. Nothing keeps running after the call returns; use computer_terminal for longer jobs."}}, []string{"command"}), func(raw json.RawMessage) (string, json.RawMessage, error) {
		var in struct {
			Command    string   `json:"command"`
			TimeoutSec int      `json:"timeout_sec,omitempty"`
			Secrets    []string `json:"secrets,omitempty"`
		}
		if err := decode(raw, &in); err != nil || strings.TrimSpace(in.Command) == "" {
			return "", nil, errors.New("computer_shell requires command")
		}
		args, _ := json.Marshal(map[string]any{"command": in.Command, "timeout_sec": in.TimeoutSec})
		return "shell.exec", args, nil
	})
	files := call("computer_files", "List, read, or write files in the Bot computer. Relative paths start in the current Bot profile; absolute paths under /workspace reach shared files or another Bot profile. Other Bots may write concurrently: read sha256, then send expected_sha256 on writes. Keep writes scoped to the requested Bot or shared workspace. A write result carries location, the absolute path on the Bot computer; the file stays with you until you attach it to a send_message. files.read returns whole lines, about 18 KB per call, with total_bytes and total_lines; a longer single line is cut and line_bytes_omitted says how much; when truncated is true, call again with offset set to next_offset. files.view shows a PNG, JPEG, GIF or WebP as an image (large ones scaled down, at most 16 views per run): a path or listing shows nothing of how a page, slide, chart or screenshot looks, so view what you rendered before you judge it.", objectSchema(map[string]any{"action": map[string]any{"type": "string", "enum": []string{"files.list", "files.read", "files.write", "files.view"}, "description": "files.list, files.read, files.write, or files.view"}, "path": map[string]any{"type": "string", "description": "Relative to this Bot profile, or an absolute path under /workspace such as /workspace/shared/..."}, "content": map[string]any{"type": "string"}, "expected_sha256": map[string]any{"type": "string", "description": "Optional SHA-256 from files.read for conditional writes to shared files; reject if another writer changed the file"}, "append": map[string]any{"type": "boolean"}, "offset": map[string]any{"type": "integer", "minimum": 1}, "limit": map[string]any{"type": "integer", "minimum": 1}}, []string{"action"}), func(raw json.RawMessage) (string, json.RawMessage, error) {
		var in struct {
			Action         string  `json:"action"`
			Path           string  `json:"path,omitempty"`
			Content        string  `json:"content,omitempty"`
			Append         bool    `json:"append,omitempty"`
			ExpectedSHA256 *string `json:"expected_sha256,omitempty"`
			Offset         int     `json:"offset,omitempty"`
			Limit          int     `json:"limit,omitempty"`
		}
		if err := decode(raw, &in); err != nil || !strings.HasPrefix(in.Action, "files.") {
			return "", nil, errors.New("computer_files requires a files action")
		}
		var args any
		switch in.Action {
		case "files.list":
			args = struct {
				Path string `json:"path,omitempty"`
			}{Path: in.Path}
		case "files.read":
			args = struct {
				Path   string `json:"path,omitempty"`
				Offset int    `json:"offset,omitempty"`
				Limit  int    `json:"limit,omitempty"`
			}{Path: in.Path, Offset: in.Offset, Limit: in.Limit}
		case "files.write":
			args = struct {
				Path           string  `json:"path,omitempty"`
				Content        string  `json:"content,omitempty"`
				Append         bool    `json:"append,omitempty"`
				ExpectedSHA256 *string `json:"expected_sha256,omitempty"`
			}{Path: in.Path, Content: in.Content, Append: in.Append, ExpectedSHA256: in.ExpectedSHA256}
		case "files.view":
			args = struct {
				Path string `json:"path,omitempty"`
			}{Path: in.Path}
		default:
			return "", nil, errors.New("computer_files requires files.list, files.read, files.write, or files.view")
		}
		argsJSON, _ := json.Marshal(args)
		return in.Action, argsJSON, nil
	})
	desktop := call("computer_desktop", computerFallbackNote+" Control one desktop screen. Without computer_id: first environment in run order with desktop control — Mac first means that Mac's real desktop, not the Bot computer. Name one with computer_id. Actions wait for exclusive control; inspect after acquiring it or after page changes. A successful browser.snapshot already includes a current screenshot: use it directly, without an extra desktop.start or desktop.capture. desktop.start when readiness is unknown; desktop.capture for non-browser UI. Input acts on the visible screen; inspect before claiming success. "+captureDetailSentence+" "+traceActionSentence, desktopToolSchema(), s.parseDesktopTool)
	browser := call("computer_browser", computerFallbackNote+" Use the shared Chrome. browser.read returns the focused page's text and links (use find to jump to a phrase); prefer it over a screenshot for reading pages, results and articles. browser.click clicks an item by its visible text (a mail subject, button, link) and returns the new page, so no screenshot or coordinates are needed. File uploads in web pages use browser.upload, never the system file dialog. browser.snapshot returns a screenshot for layout and click coordinates; "+captureDetailSentence+" browser.navigate opens a URL in the current tab. All Bots share this Chrome and its logged-in profile.", objectSchema(map[string]any{"action": map[string]any{"type": "string", "enum": []string{"browser.read", "browser.click", "browser.upload", "browser.navigate", "browser.snapshot", "browser.action", "read", "click", "upload", "navigate", "snapshot"}, "description": "browser.read: page text+links (optional find, max_chars); browser.click: click the element showing click text, then returns the page like read; browser.upload: attach files to a file input; browser.navigate needs url; browser.snapshot: screenshot; browser.action switches, opens or closes tabs with target_action"}, "click": map[string]any{"type": "string", "description": "browser.click: visible text of the item to click (a mail subject, button or link label); browser.upload: visible text of the element that opens the file chooser"}, "files": map[string]any{"type": "array", "maxItems": browserUploadMaxFiles, "items": map[string]any{"type": "string"}, "description": "browser.upload: paths of files on the Bot computer, inside /workspace. File uploads in web pages use browser.upload, never the system file dialog."}, "attachment_ids": map[string]any{"type": "array", "maxItems": browserUploadMaxFiles, "items": map[string]any{"type": "string"}, "description": "browser.upload: ids of files the person sent in this conversation"}, "selector": map[string]any{"type": "string", "description": "browser.upload: CSS selector of the file input (or a label around it); give selector or click"}, "effect": effectParam, "find": map[string]any{"type": "string", "description": "browser.read: return passages around this phrase"}, "max_chars": map[string]any{"type": "integer", "minimum": 1000, "maximum": 60000, "description": "browser.read: text budget, default 20000"}, "url": map[string]any{"type": "string", "description": "URL for browser.navigate"}, "target_action": map[string]any{"type": "string", "enum": []string{"navigate", "snapshot", "new", "switch", "close"}, "description": "Browser action; new explicitly opens a foreground tab; switch/close require target_id"}, "target_id": map[string]any{"type": "string", "description": "Exact target_id from browser.snapshot; omit to use the actual current foreground tab"}, "detail": captureDetailParam, "save_to": saveToParam, "full_page": fullPageParam}, []string{"action"}), func(raw json.RawMessage) (string, json.RawMessage, error) {
		var in struct {
			Action        string   `json:"action"`
			Detail        string   `json:"detail,omitempty"`
			URL           string   `json:"url,omitempty"`
			TargetAction  string   `json:"target_action,omitempty"`
			TargetID      string   `json:"target_id,omitempty"`
			Find          string   `json:"find,omitempty"`
			MaxChars      int      `json:"max_chars,omitempty"`
			Click         string   `json:"click,omitempty"`
			Effect        string   `json:"effect,omitempty"`
			Files         []string `json:"files,omitempty"`
			AttachmentIDs []string `json:"attachment_ids,omitempty"`
			Selector      string   `json:"selector,omitempty"`
			SaveTo        string   `json:"save_to,omitempty"`
			FullPage      bool     `json:"full_page,omitempty"`
		}
		if err := decode(raw, &in); err != nil || in.Action == "" {
			return "", nil, errors.New("computer_browser requires a browser action")
		}
		if _, err := normalizeCaptureDetail(in.Detail); err != nil {
			return "", nil, err
		}
		if !strings.HasPrefix(in.Action, "browser.") {
			in.Action = "browser." + in.Action // models drop the prefix
		}
		var args any
		switch in.Action {
		case "browser.read":
			args = browserReadArgs{Find: in.Find, MaxChars: in.MaxChars}
		case "browser.click":
			args = browserReadArgs{Click: in.Click, Find: in.Find, MaxChars: in.MaxChars, Effect: in.Effect}
		case "browser.upload":
			args = browserUploadArgs{Files: in.Files, AttachmentIDs: in.AttachmentIDs, Selector: in.Selector, Click: in.Click, Effect: in.Effect}
		case "browser.navigate":
			args = struct {
				URL      string `json:"url"`
				TargetID string `json:"target_id,omitempty"`
			}{URL: in.URL, TargetID: in.TargetID}
		case "browser.snapshot":
			args = struct {
				TargetID string `json:"target_id,omitempty"`
			}{in.TargetID}
		case "browser.action":
			args = struct {
				Action   string `json:"action"`
				URL      string `json:"url,omitempty"`
				TargetID string `json:"target_id,omitempty"`
			}{Action: in.TargetAction, URL: in.URL, TargetID: in.TargetID}
		default:
			return "", nil, errors.New("computer_browser requires a supported browser action")
		}
		argsJSON, _ := json.Marshal(args)
		return in.Action, argsJSON, nil
	})
	prepare := func(ctx context.Context) {
		inputs.ensure(ctx, s, r)
		s.flushGeneratedImages(ctx, r)
	}
	playwright, a11y := s.browserEnginePlaywright() && s.browserBotFirst(r), s.desktopEngineA11y()
	// Hybrid: with the accessibility engine the screenshot and coordinate tool stays
	// next to the desktop_ tools; the element tree is the first choice and the
	// coordinates are the fallback.
	if a11y {
		desktop.Description = computerDesktopHybridNote + " " + strings.ReplaceAll(strings.ReplaceAll(desktop.Description, captureDetailSentence+" ", ""), "A successful browser.snapshot already includes a current screenshot: use it directly, without an extra desktop.start or desktop.capture. ", "")
	}
	tools := []Tool{shell, files, s.environmentTool(r, desktop, false)}
	if a11y {
		tools = append(tools, s.desktopEngineTools(r, prepare)...)
	}
	if playwright {
		// The classic tool stays registered as the fallback the engine's tools point at.
		tools = append(tools, s.browserEngineTools(r, prepare, browser)...)
	}
	vmBrowser := browser
	browser = s.browserTool(r, &vmBrowser)
	tools = append(tools, browser)
	return append(tools, computerHelpToolFor(playwright, a11y), s.terminalTool(r), s.sshKeyTool(r))
}

// browserProcessGone reports a browser call that failed because Chrome's
// DevTools endpoint no longer answers, not because of the page or action.
func browserProcessGone(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "chrome is not running") ||
		strings.Contains(msg, "connection refused") && (strings.Contains(msg, "127.0.0.1") && strings.Contains(msg, "/json"))
}

// desktopRestartCooldown keeps a crash-looping Chrome from repeatedly wiping
// the shared desktop that other Bots are using.
const desktopRestartCooldown = 2 * time.Minute

// restartDesktop stops and starts the shared desktop once to bring Chrome back.
func (s *Server) restartDesktop(ctx context.Context, r Run) error {
	s.computerOwnerMu.Lock()
	recent := time.Since(s.desktopRestartedAt) < desktopRestartCooldown
	if !recent {
		s.desktopRestartedAt = time.Now()
	}
	s.computerOwnerMu.Unlock()
	if recent {
		return errors.New("Chrome restarted moments ago; not restarting again")
	}
	log.Printf("[computer] restarting shared desktop for run %s: Chrome DevTools unreachable", r.ID)
	if _, err := s.microVMAction(ctx, r, "desktop.stop", json.RawMessage(`{}`)); err != nil {
		return err
	}
	_, err := s.microVMAction(ctx, r, "desktop.start", json.RawMessage(`{}`))
	return err
}

// acquireDesktop waits for this run to own the shared desktop and holds its
// lease; the returned release unlocks the lease.
func (s *Server) acquireDesktop(ctx context.Context, r Run) (func(), error) {
	var lease *sync.Mutex
	for {
		if err := s.waitComputerOwner(ctx, r); err != nil {
			return nil, err
		}
		lease = s.computerLease(r.BotID)
		if err := lockComputerLease(ctx, lease); err != nil {
			s.releaseComputerOwner(r.BotID, r.ID)
			return nil, err
		}
		if !s.ownsComputer(r) {
			lease.Unlock()
			continue
		}
		break
	}
	if err := s.renewComputerHold(ctx, r); err != nil {
		lease.Unlock()
		s.releaseComputerOwner(r.BotID, r.ID)
		return nil, err
	}
	return lease.Unlock, nil
}

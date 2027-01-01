package app

import (
	"sort"
	"strings"
)

// The settings registry is the single source of truth for what a Bot may read
// or change about the workspace: key, scope, type, allowed values, risk class,
// the page that shows it and the manual page that explains it. The `settings`
// tool, the deep links and the manual's reference pages all derive from it.
//
//go:generate go run ../../cmd/tofi-settings-registry

// SettingScope says which id a call must carry.
type SettingScope string

const (
	ScopeAccount      SettingScope = "account"
	ScopeBot          SettingScope = "bot"
	ScopeConversation SettingScope = "conversation"
	ScopeConnection   SettingScope = "connection"
	ScopeSystem       SettingScope = "system"
)

// SettingKind is the value type.
type SettingKind string

const (
	KindString     SettingKind = "string"
	KindBool       SettingKind = "bool"
	KindInt        SettingKind = "int"
	KindEnum       SettingKind = "enum"
	KindModel      SettingKind = "model"
	KindEffort     SettingKind = "effort"
	KindTimezone   SettingKind = "timezone"
	KindLanguage   SettingKind = "language"
	KindBotList    SettingKind = "bot_list"
	KindCollection SettingKind = "collection"
	KindAction     SettingKind = "action"
	KindReadOnly   SettingKind = "readonly"
	KindNone       SettingKind = "none" // forbidden entries: no value is ever read or written
)

// RiskClass decides how a change is carried out.
type RiskClass string

const (
	RiskDirect    RiskClass = "direct"    // applied at once, recorded, undoable
	RiskConfirm   RiskClass = "confirm"   // applied only after a person approves the card
	RiskForbidden RiskClass = "forbidden" // never through the tool; the result carries the link
)

func (r RiskClass) rank() int {
	switch r {
	case RiskForbidden:
		return 2
	case RiskConfirm:
		return 1
	}
	return 0
}

// RiskSpec is the risk class of one setting. Self applies to account-level
// keys and to a Bot changing its own settings; Other applies when the target
// is another Bot; Loosen applies in addition when the change makes a limit
// looser (the stronger class wins).
type RiskSpec struct {
	Self   RiskClass `json:"self"`
	Other  RiskClass `json:"other,omitempty"`
	Loosen RiskClass `json:"loosen,omitempty"`
}

// ChangeContext is what the risk of one concrete change depends on.
type ChangeContext struct {
	SelfBot  bool // the target Bot is the Bot that acts
	Loosen   bool // the change makes a limit looser
	Attended bool // a person can see and answer the run
}

// RiskFor is the class of one concrete change.
func (d SettingDef) RiskFor(c ChangeContext) RiskClass {
	class := d.Risk.Self
	if d.Scope == ScopeBot && !c.SelfBot && d.Risk.Other != "" {
		class = d.Risk.Other
	}
	if c.Loosen && d.Risk.Loosen != "" && d.Risk.Loosen.rank() > class.rank() {
		class = d.Risk.Loosen
	}
	return class
}

// SettingDef is one entry of the registry.
type SettingDef struct {
	Key      string
	Scope    SettingScope
	Kind     SettingKind
	Options  []string // enum values; empty when the set is dynamic (models, Bots)
	Min, Max int      // int bounds
	MaxRunes int      // string bound
	Risk     RiskSpec
	// Link is the relative path that opens the setting in the app. Placeholders:
	// {bot}, {group}, {name} (a connection).
	Link string
	// Manual is the id of the manual page that explains the setting.
	Manual string
	// LabelKey is the locale key ("namespace:path") of the name the screen shows.
	LabelKey string
	// DescKey is the locale key of the one-line description, when the catalog has one.
	DescKey string
	// Tools are the existing tools that manage a collection.
	Tools []string
	// Audit is false only for collections, whose tools keep their own records.
	Audit bool
}

// settingsSurface describes the pages the registry links to. The same lists are
// exported to the UI test, which checks them against the real components.
type settingsPage struct {
	ID       string
	NameKey  string
	Sections []string
}

// settingsTabPages lists every Settings tab with the stable ids of the sections
// the app can scroll to (ui/src/settings/sections.ts mirrors this).
var settingsTabPages = []settingsPage{
	{"general", "settings:shell.page.general.name", []string{"account", "appearance", "region", "chats"}},
	{"connections", "settings:shell.page.connections.name", []string{"list", "web"}},
	{"skills", "settings:shell.page.skills.name", []string{"library"}},
	{"permissions", "settings:shell.page.permissions.name", []string{"mode", "standing", "advanced"}},
	{"models", "settings:shell.page.models.name", []string{"providers", "defaults", "more"}},
	{"computer", "settings:shell.page.computer.name", []string{"resources", "environment", "keys"}},
	{"usage", "settings:shell.page.usage.name", []string{"spend", "usage", "storage"}},
	// System holds Behavior (the automatic behaviors) as a subpage: "behavior" is its common rows, the five group ids
	// are its folded groups, "followups" its Follow-ups subpage.
	{"advanced", "settings:shell.page.advanced.name", []string{"version", "server", "behavior", "groups", "replies", "reviews", "tasks", "computer", "followups", "data", "diagnostics", "danger"}},
	{"admin", "settings:shell.page.admin.name", []string{"accounts"}},
	{"admin-groups", "settings:shell.page.admin-groups.name", []string{"policy", "members"}},
	{"admin-resources", "settings:shell.page.admin-resources.name", []string{"models", "computers", "storage", "backups", "web"}},
	{"admin-design", "settings:shell.page.admin-design.name", []string{}},
}

// settingsLegacyLinks maps an older settings position ("tab" or "tab#section") to where the setting lives now
// (settings-simplify section 7). Links a Bot sent earlier stay in conversation history, so the old positions keep
// resolving; ui/src/settings/sections.ts carries the same table (test:settings-registry compares them).
// "general#primary" is not listed: the app opens the primary Bot's settings for it, or General when there is no Bot.
var settingsLegacyLinks = map[string]string{
	"environments":           "computer",
	"admin#version":          "advanced#version",
	"approvals":              "permissions",
	"devices":                "computer",
	"allowances":             "permissions",
	"allowances#how":         "permissions",
	"allowances#standing":    "permissions#standing",
	"allowances#remembered":  "permissions#standing",
	"allowances#reviewer":    "permissions#advanced",
	"followups":              "advanced#followups",
	"tools":                  "connections#web",
	"keys":                   "computer#keys",
	"usage#health":           "advanced#diagnostics",
	"advanced#changes":       "advanced#data",
	"advanced#debug":         "advanced#diagnostics",
	"models#dictation":       "models#more",
	"automation":             "advanced#behavior",
	"automation#models":      "models#more",
	"automation#history":     "advanced#replies",
	"automation#checks":      "advanced#reviews",
	"automation#schedules":   "advanced#reviews",
	"automation#reliability": "advanced#tasks",
	"automation#replies":     "advanced#replies",
	"automation#computer":    "advanced#computer",
	"automation#widgets":     "advanced#behavior",
}

var botSettingsPages = []settingsPage{
	{"identity", "chat:botSettings.section.identity", nil},
	{"role", "chat:botSettings.section.role", nil},
	{"memory", "chat:botSettings.section.memory", nil},
	{"model", "chat:botSettings.section.model", nil},
	{"tools", "chat:botSettings.section.tools", nil},
	{"secrets", "chat:botSettings.section.secrets", nil},
	{"export", "chat:botSettings.section.export", nil},
	{"danger", "chat:botSettings.section.danger", nil},
}

var groupSettingsPages = []settingsPage{
	{"general", "chat:members.title", nil},
	{"members", "chat:members.members", nil},
}

// connectionSections are the sections of one connection's page.
var connectionSections = []string{"status", "tools", "advanced", "danger"}

// sidebarViews are the views `?side=` opens.
var sidebarViews = []string{"tasks", "memory", "terminal", "archive"}

// manualGuideIDs are the manual pages a person writes (the reference pages are
// generated from this file and the locale catalogs).
var manualGuideIDs = []string{
	"setup", "permissions", "memory", "schedules", "sidebar", "update", "bots", "groups",
	"computer/none", "computer/kvm", "computer/mac-folders",
	"connections/connect", "connections/google", "connections/microsoft", "connections/pause", "connections/disconnect", "connections/tool-permissions",
}

const (
	linkAccountGeneral = "/settings/general"
	linkBotSettings    = "/b/{bot}/settings"
	linkGroupSettings  = "/g/{group}/settings"
	linkConnection     = "/settings/connections/{name}"
)

var (
	riskDirect  = RiskSpec{Self: RiskDirect}
	riskConfirm = RiskSpec{Self: RiskConfirm}
	// riskOwn: a Bot changes its own value directly; another Bot's value needs a card.
	riskOwn       = RiskSpec{Self: RiskDirect, Other: RiskConfirm}
	riskForbidden = RiskSpec{Self: RiskForbidden}
)

// automationNoDescription lists the automation items whose name says it all: the catalog carries no "what" line for them.
var automationNoDescription = map[string]bool{"environment_order_web": true, "environment_order_app": true}

func entry(key string, scope SettingScope, kind SettingKind, risk RiskSpec, link, manual, label string) SettingDef {
	return SettingDef{Key: key, Scope: scope, Kind: kind, Risk: risk, Link: link, Manual: manual, LabelKey: label, Audit: true}
}

// settingsRegistry is the registry, built once. Automation entries come from
// automationItems, so a new automatic behavior enters it with no second edit.
var settingsRegistry = buildSettingsRegistry()

func buildSettingsRegistry() []SettingDef {
	var defs []SettingDef
	add := func(d SettingDef) { defs = append(defs, d) }
	acct := func(key string, kind SettingKind, risk RiskSpec, section, label string) SettingDef {
		return entry(key, ScopeAccount, kind, risk, linkAccountGeneral+"#"+section, "settings/general", label)
	}

	d := acct("account.timezone", KindTimezone, riskDirect, "region", "settings:timezone.label")
	add(d)
	d = acct("account.language", KindLanguage, riskDirect, "region", "settings:language.label")
	d.Options = append([]string{""}, sortedKeys(uiLanguages)...)
	add(d)
	d = acct("account.appearance", KindEnum, riskDirect, "appearance", "settings:appearance.label")
	d.Options = []string{"system", "light", "dark"}
	add(d)
	d = acct("account.show_activity", KindBool, riskDirect, "chats", "settings:general.activity_title")
	add(d)
	d = acct("account.notify_chats", KindBool, riskDirect, "chats", "settings:chats.chat_notifications")
	add(d)
	d = acct("account.notify_tasks", KindBool, riskDirect, "chats", "settings:chats.task_notifications")
	add(d)
	d = acct("account.notify_needs_you", KindBool, riskDirect, "chats", "settings:chats.needs_you_notifications")
	add(d)
	d = acct("account.notify_spend_alerts", KindBool, riskDirect, "chats", "settings:chats.spend_alert_notifications")
	add(d)
	// The Primary Assistant is chosen in a Bot's own settings ("Make primary"), so the link opens the acting Bot's settings.
	d = entry("account.primary_bot", ScopeAccount, KindString, riskConfirm, linkBotSettings+"#identity", "bot-settings/identity", "settings:primary.label")
	add(d)

	bot := func(key string, kind SettingKind, risk RiskSpec, section, page, label string) SettingDef {
		return entry(key, ScopeBot, kind, risk, linkBotSettings+"#"+section, "bot-settings/"+page, label)
	}
	d = bot("bot.name", KindString, riskOwn, "identity", "identity", "chat:botPanel.name")
	d.MaxRunes = maxTeamNameRunes
	add(d)
	d = bot("bot.instructions", KindString, riskOwn, "role", "role", "chat:botPanel.instructions")
	d.MaxRunes = maxSystemRunes
	add(d)
	d = bot("bot.avatar", KindString, riskOwn, "identity", "identity", "chat:botSettings.avatar_title")
	d.MaxRunes = 512
	add(d)
	d = bot("bot.model", KindModel, riskConfirm, "model", "model", "settings:model.label")
	add(d)
	d = bot("bot.reasoning_effort", KindEffort, riskConfirm, "model", "model", "settings:model.effort_label")
	add(d)
	d = bot("bot.skills", KindBotList, riskOwn, "tools", "tools", "settings:shell.page.skills.name")
	d.Tools = []string{"skill_enable", "skill_disable"}
	add(d)
	d = bot("bot.connections", KindBotList, riskConfirm, "tools", "tools", "settings:shell.page.connections.name")
	add(d)
	// One tool of one connection, for one Bot: "global" follows the connection's own tier. A Bot may ask for it, and it always
	// takes a card, for its own tier as for another Bot's.
	d = bot("bot.tool_tier", KindEnum, RiskSpec{Self: RiskConfirm, Other: RiskConfirm}, "tools", "tools", "extensions:tools.tier.write")
	d.Options = []string{"global", "read_only", "write", "high_risk"}
	add(d)
	d = bot("bot.archived", KindBool, riskConfirm, "identity", "identity", "chat:botSettings.archived_title")
	add(d)
	d = bot("bot.delete", KindAction, riskConfirm, "danger", "danger", "chat:header.delete_bot")
	d.Audit = true
	add(d)
	d = entry("bot.memory", ScopeBot, KindCollection, RiskSpec{}, "/b/{bot}?side=memory", "memory", "work:memory.title")
	d.Tools, d.Audit = []string{"list_memory", "save_memory", "update_memory", "delete_memory"}, false
	add(d)
	d = entry("bot.schedules", ScopeBot, KindCollection, RiskSpec{}, "/b/{bot}?side=tasks", "schedules", "chat:header.tasks")
	d.Tools, d.Audit = []string{"list_schedules", "create_schedule", "update_schedule", "pause_schedule", "resume_schedule", "delete_schedule"}, false
	add(d)
	d = bot("bot.secrets", KindNone, riskForbidden, "secrets", "secrets", "chat:botSettings.section.secrets")
	add(d)

	conv := func(key string, kind SettingKind, risk RiskSpec, link, manual, label string) SettingDef {
		return entry(key, ScopeConversation, kind, risk, link, manual, label)
	}
	d = conv("conversation.name", KindString, riskDirect, linkGroupSettings+"#general", "group-settings/general", "chat:members.name")
	d.MaxRunes = maxTeamNameRunes
	add(d)
	d = conv("conversation.pinned", KindBool, riskDirect, "/", "sidebar", "chat:sidebar.pinned")
	add(d)
	d = conv("conversation.members", KindBotList, riskConfirm, linkGroupSettings+"#members", "group-settings/members", "chat:members.members")
	add(d)
	d = conv("conversation.archived", KindBool, riskConfirm, linkGroupSettings+"#general", "group-settings/general", "chat:botSettings.archived_title")
	add(d)
	d = conv("conversation.delete", KindAction, riskConfirm, linkGroupSettings+"#general", "group-settings/general", "chat:header.delete_group")
	add(d)

	d = entry("permissions.approval_mode", ScopeAccount, KindEnum, riskConfirm, "/settings/permissions#mode", "settings/permissions", "settings:approval.label")
	d.Options = []string{"ask", "auto"}
	add(d)
	d = entry("permissions.standing_allowances", ScopeAccount, KindCollection, riskConfirm, "/settings/permissions#standing", "settings/permissions", "settings:permissionsPage.standing.title")
	d.Audit = false
	add(d)

	for _, item := range automationItems {
		if item.Key == autoMCPReview {
			continue // the approval mode owns this value
		}
		// The environment group is shown on the Computer page (Environments), so its manual entries live there too.
		manualPage := "settings/advanced"
		if item.Group == "environment" {
			manualPage = "settings/computer"
		}
		d := entry("automation."+item.Key, ScopeAccount, automationSettingKind(item), automationRisk(item), automationGroupLinks[item.Group], manualPage, "settings:automation.item."+item.Key+".name")
		if !automationNoDescription[item.Key] {
			d.DescKey = "settings:automation.item." + item.Key + ".what"
		}
		d.Options, d.Min, d.Max = item.Options, item.Min, item.Max
		add(d)
	}

	d = entry("models.default_model", ScopeAccount, KindModel, riskConfirm, "/settings/models#defaults", "settings/models", "settings:model.global_title")
	add(d)
	d = entry("models.default_effort", ScopeAccount, KindEffort, riskConfirm, "/settings/models#defaults", "settings/models", "settings:model.effort_label")
	add(d)
	add(entry("models.providers", ScopeAccount, KindNone, riskForbidden, "/settings/models#providers", "settings/models", "settings:providers.title"))

	conn := func(key string, kind SettingKind, risk RiskSpec, section, manual, label string) SettingDef {
		link := linkConnection
		if section != "" {
			link += "#" + section
		}
		return entry(key, ScopeConnection, kind, risk, link, manual, label)
	}
	d = conn("connection.connect", KindAction, riskDirect, "", "connections/connect", "extensions:mcp.connect")
	add(d)
	d = conn("connection.enabled", KindBool, riskDirect, "", "connections/pause", "extensions:connections.action.resume")
	add(d)
	d = conn("connection.disconnect", KindAction, riskConfirm, "danger", "connections/disconnect", "extensions:mcp.menu.disconnect")
	add(d)
	d = conn("connection.tool_tier", KindEnum, RiskSpec{Self: RiskDirect, Loosen: RiskConfirm}, "tools", "connections/tool-permissions", "extensions:tools.tier.write")
	d.Options = []string{"read_only", "write", "high_risk"}
	add(d)

	add(entry("web_tools.keys", ScopeAccount, KindNone, riskForbidden, "/settings/connections#web", "settings/connections", "settings:webtools.title"))

	for _, f := range []struct{ key, link, page, label string }{
		{"system.version", "/settings/advanced#version", "settings/advanced", "settings:advanced.version"},
		{"system.update", "/settings/advanced#version", "settings/advanced", "settings:advanced.version"},
		{"system.data", "/settings/advanced#data", "settings/advanced", "settings:advanced.data"},
		{"system.purge", "/settings/advanced#danger", "settings/advanced", "settings:advanced.danger"},
		{"system.accounts", "/settings/admin#accounts", "settings/admin", "settings:shell.page.admin.name"},
		{"system.computer_resources", "/settings/computer#resources", "settings/computer", "settings:shell.page.computer.name"},
		{"keys.secrets", "/settings/computer#keys", "settings/computer", "settings:computer.keys_row"},
		{"account.sign_out", "/settings/general#account", "settings/general", "settings:shell.page.general.name"},
	} {
		scope := ScopeSystem
		if strings.HasPrefix(f.key, "account.") {
			scope = ScopeAccount
		}
		add(entry(f.key, scope, KindNone, riskForbidden, f.link, f.page, f.label))
	}
	return defs
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func automationSettingKind(item automationItem) SettingKind {
	if automationRisk(item).Self == RiskForbidden {
		return KindReadOnly
	}
	switch item.Kind {
	case autoKindBool:
		return KindBool
	case autoKindInt:
		return KindInt
	case autoKindEnum:
		return KindEnum
	case autoKindModel:
		return KindModel
	case autoKindText:
		return KindString
	}
	return KindReadOnly
}

// automationRisk: model items cost money; everything else is a reversible switch or number.
func automationRisk(item automationItem) RiskSpec {
	// The cap on the tool itself and the window that remembered approvals last are the person's: the first would let a Bot lift its own limit, the second makes approvals reach further.
	if item.Key == autoSettingsChangeLimit || item.Key == autoMonthlySpendLimit {
		return riskForbidden
	}
	// A shorter list of private origins would keep pictures of pages the person marked private.
	// A shorter upload retention deletes files the person still has.
	if item.Key == autoTracePrivateOrigins || item.Key == autoUploadRetentionDays || item.Kind == autoKindModel {
		return riskConfirm
	}
	if item.Kind == autoKindReadOnly {
		return riskForbidden
	}
	return riskDirect
}

// automationGroupLinks says where each automation group is shown. Most live in System > Behavior; the groups named for
// another page ("models", "permissions", ...) sit beside the setting they belong with (settings-simplify section 3).
var automationGroupLinks = map[string]string{
	"common": "/settings/advanced#behavior", "groups": "/settings/advanced#groups", "replies": "/settings/advanced#replies",
	"reviews": "/settings/advanced#reviews", "tasks": "/settings/advanced#tasks", "computer": "/settings/advanced#computer",
	"defaults": "/settings/models#defaults", "models": "/settings/models#more",
	"permissions": "/settings/permissions#advanced",
	"environment": "/settings/computer#environment", "changes": "/settings/advanced#data", "usage": "/settings/usage#spend",
}

// settingDefFor finds an entry by key.
func settingDefFor(key string) (SettingDef, bool) {
	for _, d := range settingsRegistry {
		if d.Key == key {
			return d, true
		}
	}
	return SettingDef{}, false
}

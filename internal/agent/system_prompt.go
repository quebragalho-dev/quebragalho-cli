package agent

import (
	_ "embed"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/repomap"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
	"github.com/quebragalho-dev/quebragalho-cli/internal/workspaceseed"
)

//go:embed system_prompt.md
var coreSystemPrompt string

//go:embed confirmation_policy.md
var confirmationPolicy string

const fallbackSystemPrompt = "You are QG, a terminal coding agent. Help with the current workspace and use tools when needed."

var ProjectContextFiles = []string{"AGENTS.md", "QG.md", ".qg/AGENTS.md"}

const userContextFile = "QG.md"

var userConfigDirForPrompt = config.UserConfigDir

const MaxProjectContextBytes = 8 << 10 // 8 KiB per file

const maxProjectContextBytes = MaxProjectContextBytes

const maxProjectContextTotalBytes = 32 << 10 // 32 KiB total

const MaxRepoMapContextBytes = 4 << 10 // 4 KiB

const (
	workspaceSeedMaxLines = 12
	workspaceSeedWidth    = 100
)

func buildSystemPrompt(options Options) string {
	return buildSystemPromptParts(options).prompt
}

type systemPromptParts struct {
	prompt             string
	sections           []string
	baseInstructions   string
	confirmationPolicy string
	projectContext     string
	skills             string
}

func buildSystemPromptParts(options Options) systemPromptParts {
	core := strings.TrimSpace(options.SystemPrompt)
	if core == "" {
		core = strings.TrimSpace(coreSystemPrompt)
	}
	if core == "" {
		core = fallbackSystemPrompt
	}
	sections := []string{core}
	if transient := strings.TrimSpace(options.TransientSystemPrompt); transient != "" {
		sections = append(sections, transient)
	}
	if addendum := modelPromptAddendum(options.Model); addendum != "" {
		sections = append(sections, addendum)
	}
	if session := sessionRuntimeContext(options); session != "" {
		sections = append(sections, session)
	}
	if prefixes := approvedCommandPrefixContext(options); prefixes != "" {
		sections = append(sections, prefixes)
	}
	if seed := workspaceSeedContext(options.Cwd); seed != "" {
		sections = append(sections, seed)
	}
	if user := userGuidelines(); user != "" {
		sections = append(sections, user)
	}
	projectEnv, projectGuides, projectRepoMap := workspaceContextParts(options.Cwd)
	project := joinWorkspaceParts(projectEnv, projectGuides, projectRepoMap)
	if projectEnv != "" {
		sections = append(sections, projectEnv)
	}
	sections = append(sections, projectGuides...)
	if projectRepoMap != "" {
		sections = append(sections, projectRepoMap)
	}
	if modeCtx := permissionModeContext(options); modeCtx != "" {
		sections = append(sections, modeCtx)
	}
	if delegation := specialistDelegationContext(options); delegation != "" {
		sections = append(sections, delegation)
	}
	detected := DetectOrchestrators(options.Skills, nil)
	if orc := OrchestratorsContext(detected); orc != "" {
		sections = append(sections, orc)
	}
	skillsBlock := skillsContext(options.Skills, detected)
	if skillsBlock != "" {
		sections = append(sections, skillsBlock)
	}
	if style := responseStyleContext(options); style != "" {
		sections = append(sections, style)
	}
	policy := strings.TrimSpace(confirmationPolicy)
	if policy != "" {
		sections = append(sections, policy)
	}
	return systemPromptParts{
		prompt:             strings.Join(sections, "\n\n"),
		sections:           sections,
		baseInstructions:   core,
		confirmationPolicy: policy,
		projectContext:     project,
		skills:             skillsBlock,
	}
}

func continuationUserMessage(promptParts systemPromptParts, options Options, prompt string) qgruntime.Message {
	content := prompt
	if note := contextUpdateNote(promptParts.sections, options.Continuation[0].Content); note != "" {
		content = note + "\n\n" + prompt
	}
	return qgruntime.Message{Role: qgruntime.MessageRoleUser, Content: content, Images: qgruntime.CloneImageBlocks(options.Images)}
}

func contextUpdateNote(sections []string, frozen string) string {
	var missing []string
	for _, section := range sections {
		if !strings.Contains(frozen, section) {
			if delta := approvedPrefixDelta(section, frozen); delta != "" {
				missing = append(missing, delta)
			} else {
				missing = append(missing, section)
			}
		}
	}
	missing = append(missing, removedGuidelineNotes(sections, frozen)...)
	if len(missing) == 0 {
		return ""
	}
	return "[context update]\n" + strings.Join(missing, "\n\n")
}

const guidelineHeaderPrefix = "## Project guidelines ("

func parenTrailerLabel(header, prefix string) (string, bool) {
	trimmed := strings.TrimSpace(header)
	if !strings.HasPrefix(trimmed, prefix) || !strings.HasSuffix(trimmed, ")") {
		return "", false
	}
	if label := strings.TrimSpace(trimmed[len(prefix) : len(trimmed)-1]); label != "" {
		return label, true
	}
	return "", false
}

func guidelineLabelOf(header string) (string, bool) {
	return parenTrailerLabel(header, guidelineHeaderPrefix)
}

func guidelineSectionLabel(section string) (string, bool) {
	header := section
	if i := strings.IndexByte(header, '\n'); i >= 0 {
		header = header[:i]
	}
	return guidelineLabelOf(header)
}

func removedGuidelineNotes(sections []string, frozen string) []string {
	fresh := make(map[string]bool)
	for _, section := range sections {
		if label, ok := guidelineSectionLabel(section); ok {
			fresh[label] = true
		}
	}
	var notes []string
	seen := make(map[string]bool)
	for _, line := range strings.Split(frozen, "\n") {
		label, ok := guidelineLabelOf(line)
		if !ok || fresh[label] || seen[label] {
			continue
		}
		seen[label] = true
		notes = append(notes, "Project guidelines removed: "+label+" (no longer applies)")
	}
	return notes
}

func approvedPrefixDelta(section, frozen string) string {
	const header = "## Approved Command Prefixes"
	if !strings.HasPrefix(section, header) {
		return ""
	}
	frozenLines := make(map[string]bool)
	for _, line := range strings.Split(frozen, "\n") {
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "- ") {
			frozenLines[trimmed] = true
		}
	}
	var fresh []string
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		if !frozenLines[line] {
			fresh = append(fresh, line)
		}
	}
	if len(fresh) == 0 {
		return ""
	}
	return "New approved command prefixes (already approved, no prompt needed):\n" + strings.Join(fresh, "\n")
}

func responseStyleContext(options Options) string {
	switch strings.ToLower(strings.TrimSpace(options.ResponseStyle)) {
	case "concise":
		return "Response style: concise. Lead with the result and keep answers short and direct; omit preamble, restating the question, and any explanation not needed to be correct."
	case "explanatory":
		return "Response style: explanatory. Explain the reasoning behind your answers and changes, surface relevant trade-offs, and add brief context a learner would want — while staying on task and not padding."
	case "review":
		return "Response style: review. Work like a critical reviewer: call out risks, edge cases, and unstated assumptions, flag anything questionable, and prefer precise, evidence-backed statements over reassurance."
	default:
		return ""
	}
}

func approvedCommandPrefixContext(options Options) string {
	if options.Sandbox == nil {
		return ""
	}
	prefixes := options.Sandbox.ApprovedCommandPrefixes()
	if len(prefixes) == 0 {
		return ""
	}
	lines := make([]string, 0, len(prefixes))
	for _, grant := range prefixes {
		if len(grant.Prefix) == 0 {
			continue
		}
		lines = append(lines, "- "+grant.ToolName+": "+strings.Join(grant.Prefix, " "))
	}
	if len(lines) == 0 {
		return ""
	}
	return "## Approved Command Prefixes\n\nThe following command prefixes have already been approved and do not need another permission prompt:\n" + strings.Join(lines, "\n")
}

func specialistDelegationContext(options Options) string {
	if len(options.Specialists) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<specialists>\n")
	b.WriteString("Use the Task tool when a specialist's focused context, expertise, or an independent parallel subtask is likely to improve quality or reduce total context. ")
	b.WriteString("Do not delegate small direct work, duplicate exploration, or split sequential steps merely because a specialist is available. ")
	b.WriteString("When delegating, give a bounded assignment and consume its concise evidence instead of importing a long transcript.\n")
	b.WriteString("Available specialists (call Task with the matching name when the task fits its purpose):\n")
	for _, info := range options.Specialists {
		name := strings.TrimSpace(info.Name)
		if name == "" {
			continue
		}
		if desc := strings.TrimSpace(info.WhenToUse); desc != "" {
			b.WriteString("- " + name + ": " + desc + "\n")
		} else {
			b.WriteString("- " + name + "\n")
		}
	}
	b.WriteString("</specialists>")
	return b.String()
}

type skillDescriptionCharBudget int

const skillsContextListBudget skillDescriptionCharBudget = 4096

func skillsContext(skills []SkillInfo, detected []DetectedOrchestrator) string {
	if len(skills) == 0 {
		return ""
	}
	pins := orchestratorPinNames(skills, detected)
	pinned := make(map[string]bool, len(pins))
	for _, name := range pins {
		pinned[name] = true
	}
	seen := make(map[string]bool, len(skills))
	ordered := make([]SkillInfo, 0, len(skills))
	for _, info := range skills {
		name := strings.TrimSpace(info.Name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		ordered = append(ordered, SkillInfo{Name: name, Description: strings.TrimSpace(info.Description)})
	}
	if len(ordered) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<available_skills>\n")
	b.WriteString("Reusable, on-demand instruction sets you can load with the skill tool. Before acting on a request, scan this list; when the request matches a skill's name or description, call skill with its exact name FIRST and follow the loaded guidance — do not guess names, do not skip a matching skill, and do not substitute your own approach for its instructions.\n")
	for _, name := range pins {
		for _, info := range ordered {
			if info.Name != name {
				continue
			}
			line := "- " + name + " (orchestrator: prefer this skill for coordination tasks)"
			if info.Description != "" {
				line += ": " + info.Description
			}
			b.WriteString(line + "\n")
			break
		}
	}
	spent := 0
	for _, info := range ordered {
		if pinned[info.Name] {
			continue
		}
		line := "- " + info.Name
		if info.Description != "" {
			desc := truncateForSkillLine(info.Description)
			if spent+len(desc) <= int(skillsContextListBudget) {
				line += ": " + desc
				spent += len(desc)
			}
		}
		line += "\n"
		b.WriteString(line)
	}
	b.WriteString("</available_skills>")
	return b.String()
}

func truncateForSkillLine(desc string) string {
	const maxDescRunes = 200
	runes := []rune(desc)
	if len(runes) <= maxDescRunes {
		return desc
	}
	return strings.TrimSpace(string(runes[:maxDescRunes])) + "…"
}

func sessionRuntimeContext(options Options) string {
	provider := strings.TrimSpace(options.ProviderName)
	model := strings.TrimSpace(options.Model)
	if provider == "" && model == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("<session>\n")
	if provider != "" {
		b.WriteString("Active provider: " + provider + "\n")
	}
	if model != "" {
		b.WriteString("Active model: " + model + "\n")
	}
	b.WriteString("Use the active provider/model above when answering questions about what is currently running. Persisted config commands may show saved defaults that differ from this live run/session.\n")
	b.WriteString("</session>")
	return b.String()
}

func workspaceContextParts(cwd string) (env string, guides []string, repoMap string) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return "", nil, ""
	}
	var b strings.Builder
	b.WriteString("<environment>\n")
	b.WriteString("Working directory: " + cwd + "\n")
	b.WriteString("Operating system: " + runtime.GOOS + "\n")
	b.WriteString(tools.HostShellEnvironmentGuidance() + "\n")
	if branch := gitBranchForPrompt(cwd); branch != "" {
		b.WriteString("Git branch: " + branch + "\n")
	}
	b.WriteString("</environment>")
	env = b.String()
	guides = projectGuidelineBlocks(cwd, FindProjectGitRoot(cwd))
	if snapshot := repoMapContext(cwd); snapshot != "" {
		repoMap = "## Repo map\n\n" + snapshot
	}
	return env, guides, repoMap
}

func joinWorkspaceParts(env string, guides []string, repoMap string) string {
	if env == "" && len(guides) == 0 && repoMap == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString(env)
	for _, guide := range guides {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(guide)
	}
	if repoMap != "" {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(repoMap)
	}
	return b.String()
}

func projectGuidelineBlocks(cwd, gitRoot string) []string {
	dirs := projectGuidelineDirs(cwd, gitRoot)
	if len(dirs) == 0 {
		return nil
	}
	var blocks []string
	totalUsed := 0
	for _, dir := range dirs {
		if totalUsed >= maxProjectContextTotalBytes {
			break
		}
		match := findProjectContextFile(dir)
		if match == "" {
			continue
		}
		data, err := os.ReadFile(match)
		if err != nil {
			continue
		}
		content := strings.TrimSpace(string(data))
		if content == "" {
			continue
		}
		limit := maxProjectContextBytes
		if remaining := maxProjectContextTotalBytes - totalUsed; remaining < limit {
			limit = remaining
		}
		content = truncateGuidelineContent(content, limit)
		label := projectGuidelineLabel(match, gitRoot)
		blocks = append(blocks, "## Project guidelines ("+label+")\n\n"+content)
		totalUsed += len(content)
	}
	return blocks
}

func userGuidelines() string {
	configDir, err := userConfigDirForPrompt()
	if err != nil {
		return ""
	}
	configDir = strings.TrimSpace(configDir)
	if configDir == "" {
		return ""
	}
	match := findCaseInsensitiveFile(filepath.Join(configDir, "qg"), userContextFile)
	if match == "" {
		return ""
	}
	data, err := os.ReadFile(match)
	if err != nil {
		return ""
	}
	content := strings.TrimSpace(string(data))
	if content == "" {
		return ""
	}
	content = truncateGuidelineContent(content, maxProjectContextBytes)
	return "## User guidelines (" + filepath.Base(match) + ")\n\n" +
		"These are the operator's personal preferences, not project policy. " +
		"Where they conflict with a repository's project guidelines below (AGENTS.md/QG.md), the project guidelines take precedence.\n\n" +
		content
}

const truncationMarker = "\n… (truncated)"

func truncateGuidelineContent(content string, limit int) string {
	if len(content) <= limit {
		return content
	}
	if limit <= 0 {
		return ""
	}
	cut := limit - len(truncationMarker)
	if cut < 0 {
		cut = 0
	}
	for cut > 0 && !utf8.RuneStart(content[cut]) {
		cut--
	}
	if truncated := content[:cut] + truncationMarker; len(truncated) <= limit {
		return truncated
	}
	end := limit
	for end > 0 && !utf8.RuneStart(content[end]) {
		end--
	}
	return content[:end]
}

func findCaseInsensitiveFile(dir, basename string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(e.Name(), basename) {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

func projectGuidelineDirs(cwd, gitRoot string) []string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return nil
	}
	gitRoot = strings.TrimSpace(gitRoot)
	if gitRoot == "" {
		return []string{cwd}
	}
	rel, err := filepath.Rel(gitRoot, cwd)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return []string{cwd}
	}
	if rel == "." {
		return []string{gitRoot}
	}
	dirs := []string{gitRoot}
	cur := gitRoot
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		dirs = append(dirs, cur)
	}
	return dirs
}

func projectGuidelineLabel(match, gitRoot string) string {
	if gitRoot == "" {
		return filepath.Base(match)
	}
	rel, err := filepath.Rel(gitRoot, match)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.Base(match)
	}
	return filepath.ToSlash(rel)
}

func findProjectContextFile(dir string) string {
	for _, name := range ProjectContextFiles {
		parent, ok := resolveDirCaseInsensitive(filepath.Dir(filepath.Join(dir, name)), dir)
		if !ok {
			continue
		}
		if match := findCaseInsensitiveFile(parent, filepath.Base(name)); match != "" {
			return match
		}
	}
	return ""
}

func resolveDirCaseInsensitive(target, anchor string) (string, bool) {
	if target == "" || target == "." {
		return anchor, true
	}
	rel, err := filepath.Rel(anchor, target)
	if err != nil {
		return "", false
	}
	if rel == "." {
		return anchor, true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	parts := strings.Split(rel, string(filepath.Separator))
	cur := anchor
	for _, p := range parts {
		if p == "" {
			continue
		}
		entries, err := os.ReadDir(cur)
		if err != nil {
			return "", false
		}
		found := false
		for _, e := range entries {
			if e.IsDir() && strings.EqualFold(e.Name(), p) {
				cur = filepath.Join(cur, e.Name())
				found = true
				break
			}
		}
		if !found {
			return "", false
		}
	}
	return cur, true
}

func FindProjectGitRoot(cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return ""
	}
	cur := cwd
	for {
		if HasGitMetadata(cur) {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

func HasGitMetadata(dir string) bool {
	gitPath := filepath.Join(dir, ".git")
	info, err := os.Stat(gitPath)
	if err != nil {
		return false
	}
	if info.IsDir() {
		_, err := os.Stat(filepath.Join(gitPath, "HEAD"))
		return err == nil
	}
	data, err := os.ReadFile(gitPath)
	if err != nil {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(string(data)), "gitdir: ")
}

func workspaceSeedContext(cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return ""
	}
	seed, err := workspaceseed.BuildFromWorkspace(cwd, workspaceseed.GitInfo{
		Branch: gitBranchForPrompt(cwd),
	})
	if err != nil {
		return ""
	}
	rendered := strings.TrimSpace(workspaceseed.Render(seed, workspaceseed.RenderOptions{
		MaxLines: workspaceSeedMaxLines,
		Width:    workspaceSeedWidth,
	}))
	if rendered == "" {
		return ""
	}
	return "<workspace_seed>\n" + rendered + "\n</workspace_seed>"
}

func repoMapContext(cwd string) string {
	snapshot, err := repomap.Scan(cwd, repomap.Options{
		MaxFiles: 300,
		MaxDepth: 5,
	})
	if err != nil {
		return ""
	}
	return repomap.RenderPrompt(snapshot, MaxRepoMapContextBytes)
}

func gitBranchForPrompt(cwd string) string {
	gitRoot := FindProjectGitRoot(cwd)
	if gitRoot == "" {
		return ""
	}
	gitPath := filepath.Join(gitRoot, ".git")
	info, err := os.Stat(gitPath)
	if err != nil {
		return ""
	}
	headPath := filepath.Join(gitPath, "HEAD")
	if !info.IsDir() {
		data, err := os.ReadFile(gitPath)
		if err != nil {
			return ""
		}
		dir := strings.TrimPrefix(strings.TrimSpace(string(data)), "gitdir: ")
		if dir == "" {
			return ""
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(gitRoot, dir)
		}
		headPath = filepath.Join(dir, "HEAD")
	}
	data, err := os.ReadFile(headPath)
	if err != nil {
		return ""
	}
	ref := strings.TrimSpace(string(data))
	if strings.HasPrefix(ref, "ref: ") {
		return strings.TrimPrefix(strings.TrimPrefix(ref, "ref: "), "refs/heads/")
	}
	if len(ref) >= 7 {
		return ref[:7]
	}
	return ref
}

func permissionModeContext(options Options) string {
	switch options.PermissionMode {
	case PermissionModePlan:
		return "Plan mode is active on this session. Your role is read-only exploration and planning: inspect the workspace and shape the plan with update_plan, but do not make changes to files or execute commands."
	default:
		return ""
	}
}

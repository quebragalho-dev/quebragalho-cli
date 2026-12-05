package tui

import (
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/workspaceindex"
)

type commandSuggestion struct {
	Name    string
	Desc    string
	IsSkill bool // true for skill rows (Enter inserts, never submits)
}

const (
	maxCommandSuggestions = 32
	maxFileSuggestions    = 16
)

const fileIndexTTL = 30 * time.Second

type fileSuggestionIndex struct {
	files []string
	dirs  []string
}

type cachedFileSuggestionIndex struct {
	index     fileSuggestionIndex
	expiresAt time.Time
}

type fileSuggestionCandidate struct {
	path  string
	isDir bool
}

var fileSuggestionIndexCache = struct {
	sync.Mutex
	entries map[string]cachedFileSuggestionIndex
}{entries: map[string]cachedFileSuggestionIndex{}}

func (m model) suggestionsActive() bool {
	if m.pendingPermission != nil || m.pendingAskUser != nil || m.pendingSpecReview != nil || m.mcpManager != nil {
		return false
	}
	if len(m.suggestions) > 0 {
		return true
	}
	return m.commandPaletteOpen || m.filePaletteOpen
}

func (m *model) clearSuggestions() {
	m.suggestions = nil
	m.suggestionIdx = 0
	m.suggestionScroll.unpin()
	m.suggestionsAreFiles = false
	m.suggestionsAreSpecialists = false
	m.commandPaletteOpen = false
	m.filePaletteOpen = false
}

func (m *model) recomputeSuggestions() {
	m.suggestionScroll.unpin()
	if m.pendingPermission != nil || m.pendingAskUser != nil || m.pendingSpecReview != nil || m.mcpManager != nil {
		m.clearSuggestions()
		return
	}

	value := m.input.Value()
	m.suggestionsAreSpecialists = false

	if query := extractPathQuery(value, m.input.Position()); query != nil {
		if specs := m.leadingSpecialistSuggestions(value, query); len(specs) > 0 {
			m.commandPaletteOpen = false
			m.filePaletteOpen = true
			m.suggestionsAreFiles = true
			m.suggestionsAreSpecialists = true
			m.suggestions = specs
			if m.suggestionIdx >= len(specs) || m.suggestionIdx < 0 {
				m.suggestionIdx = 0
			}
			return
		}
		m.commandPaletteOpen = false
		m.filePaletteOpen = true
		m.suggestionsAreFiles = true
		m.suggestions = fileSuggestions(m.cwd, query.Query)
		if m.suggestionIdx >= len(m.suggestions) || m.suggestionIdx < 0 {
			m.suggestionIdx = 0
		}
		return
	}
	m.suggestionsAreFiles = false

	if !commandSuggestionsOpen(value) || parseCommand(value).kind == commandProvider {
		m.suggestions = nil
		m.suggestionIdx = 0
		m.commandPaletteOpen = false
		m.filePaletteOpen = false
		return
	}
	matchToken := trailingSlashToken(value)
	if matchToken == "" {
		m.suggestions = nil
		m.suggestionIdx = 0
		m.commandPaletteOpen = false
		m.filePaletteOpen = false
		return
	}

	m.commandPaletteOpen = true
	matches := m.matchCommandSuggestions(matchToken)
	m.suggestions = matches
	if m.suggestionIdx >= len(matches) {
		m.suggestionIdx = 0
	}
	if m.suggestionIdx < 0 {
		m.suggestionIdx = 0
	}
}

func commandSuggestionsOpen(value string) bool {
	return trailingSlashToken(value) != ""
}

func trailingSlashToken(value string) string {
	if value == "" || strings.HasSuffix(value, " ") || strings.HasSuffix(value, "\t") || strings.HasSuffix(value, "\n") {
		return ""
	}
	last := value[strings.LastIndexAny(value, " \t\n")+1:]
	if !strings.HasPrefix(last, "/") {
		return ""
	}
	return last
}

func replaceTrailingSlashToken(value, replacement string) string {
	if i := strings.LastIndexAny(value, " \t\n"); i >= 0 {
		return value[:i+1] + replacement
	}
	return replacement
}

func fileSuggestionOnlyInput(value string) bool {
	trimmed := strings.TrimSpace(value)
	return strings.HasPrefix(trimmed, "@") && !strings.ContainsAny(trimmed, " \t\n")
}

type pathQuery struct {
	Query      string
	StartIndex int
	EndIndex   int
}

func extractPathQuery(text string, cursorPos int) *pathQuery {
	runes := []rune(text)
	cursorPos = clampInt(cursorPos, 0, len(runes))
	at := -1
	for i := cursorPos - 1; i >= 0; i-- {
		if runes[i] == '@' {
			at = i
			break
		}
		if isPathQueryBoundary(runes[i]) {
			break
		}
	}
	if at < 0 {
		return nil
	}
	end := at + 1
	for end < len(runes) && !isPathQueryBoundary(runes[end]) {
		end++
	}
	if cursorPos > end {
		return nil
	}
	return &pathQuery{
		Query:      string(runes[at+1 : end]),
		StartIndex: at,
		EndIndex:   end,
	}
}

func isPathQueryBoundary(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r'
}

func (m model) matchCommandSuggestions(token string) []commandSuggestion {
	out := matchCommandSuggestionsWithFilter(token, func(command commandDefinition) bool {
		return command.kind != commandSandboxSetup || m.sandboxSetupCommand != nil
	})
	out = append(out, m.matchUserCommandSuggestions(token)...)
	out = append(out, m.matchSkillSuggestions(token)...)
	if len(out) > maxCommandSuggestions {
		out = out[:maxCommandSuggestions]
	}
	return out
}

func (m model) matchSkillSuggestions(token string) []commandSuggestion {
	prefix := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(token, "/")))
	if prefix == "" || m.loadSkills == nil {
		return nil
	}
	taken := m.takenSlashNames()
	var out []commandSuggestion
	for _, skill := range m.installedSkills() {
		name := skillSlashName(skill.Name)
		if name == "" || taken[name] || !strings.HasPrefix(name, prefix) {
			continue
		}
		taken[name] = true
		desc := strings.TrimSpace(skill.Description)
		if desc == "" {
			desc = "Skill: /" + name
		} else {
			desc += " (skill)"
		}
		out = append(out, commandSuggestion{Name: "/" + name, Desc: desc, IsSkill: true})
		if len(out) >= maxCommandSuggestions {
			break
		}
	}
	return out
}

func (m model) matchUserCommandSuggestions(token string) []commandSuggestion {
	prefix := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(token, "/")))
	if prefix == "" {
		return nil
	}
	var out []commandSuggestion
	for _, cmd := range m.userCommands {
		if strings.HasPrefix(cmd.Name, prefix) {
			out = append(out, commandSuggestion{Name: "/" + cmd.Name, Desc: cmd.Description})
			if len(out) >= maxCommandSuggestions {
				break
			}
		}
	}
	return out
}

func matchCommandSuggestionsWithFilter(token string, include func(commandDefinition) bool) []commandSuggestion {
	prefix := strings.ToLower(strings.TrimSpace(token))
	if prefix == "" {
		return nil
	}
	out := make([]commandSuggestion, 0, minInt(maxCommandSuggestions, len(commandDefinitions)))
	for _, command := range commandDefinitions {
		if include != nil && !include(command) {
			continue
		}
		if !commandHasPrefix(command, prefix) {
			continue
		}
		out = append(out, commandSuggestion{Name: command.name, Desc: command.description})
		if len(out) >= maxCommandSuggestions {
			break
		}
	}
	return out
}

func commandHasPrefix(command commandDefinition, prefix string) bool {
	if strings.HasPrefix(command.name, prefix) {
		return true
	}
	for _, alias := range command.aliases {
		if strings.HasPrefix(alias, prefix) {
			return true
		}
	}
	return false
}

func (m *model) moveSuggestion(delta int) {
	m.suggestionScroll.unpin()
	n := len(m.suggestions)
	if n == 0 {
		return
	}
	m.suggestionIdx = ((m.suggestionIdx+delta)%n + n) % n
}

func (m model) completeSuggestion() model {
	if !m.suggestionsActive() || len(m.suggestions) == 0 {
		return m
	}
	idx := m.suggestionIdx
	if idx < 0 || idx >= len(m.suggestions) {
		idx = 0
	}
	chosen := m.suggestions[idx].Name
	switch {
	case m.suggestionsAreSpecialists:
		m = m.completeSpecialistSuggestion(chosen)
	case m.suggestionsAreFiles:
		isDir := fileSuggestionIsDirectory(m.suggestions[idx])
		m = m.completeFileSuggestion(chosen, !isDir)
	default:
		if m.suggestions[idx].IsSkill {
			m.input.SetValue(replaceTrailingSlashToken(m.input.Value(), chosen+" "))
			m.input.CursorEnd()
			break
		}
		if commandSelectionRequiresInput(chosen) {
			m.input.SetValue(chosen)
		} else {
			m.input.SetValue(chosen + " ")
		}
		m.input.CursorEnd()
	}
	m.suggestions = nil
	m.suggestionIdx = 0
	m.suggestionScroll.unpin()
	m.suggestionsAreFiles = false
	m.suggestionsAreSpecialists = false
	m.commandPaletteOpen = false
	m.filePaletteOpen = false
	return m
}

func (m model) completeFileSuggestion(chosen string, trailingSpace bool) model {
	state := m.fileSuggestionComposerState()
	query := extractPathQuery(state.text, state.cursor)
	if query == nil {
		nextValue, nextCursor := completePathQueryWithTrailingSpace(m.input.Value(), m.input.Position(), chosen, trailingSpace)
		m.input.SetValue(nextValue)
		m.input.SetCursor(nextCursor)
		m.resetComposerFromInput()
		return m
	}
	replacement := chosen
	if trailingSpace {
		replacement += " "
	}
	return m.replaceComposerRangeWithPastePreviews(state, query.StartIndex, query.EndIndex, replacement)
}

func (m model) fileSuggestionComposerState() composerState {
	state := m.currentComposerState()
	inputState := normalizeComposerState(composerState{text: m.input.Value(), cursor: m.input.Position()})
	if m.composerActive && inputState.text == state.text && inputState.cursor != state.cursor {
		return inputState
	}
	return state
}

func (m model) selectedSuggestionIsSkill() bool {
	if m.suggestionsAreFiles || len(m.suggestions) == 0 {
		return false
	}
	idx := clampInt(m.suggestionIdx, 0, len(m.suggestions)-1)
	return m.suggestions[idx].IsSkill
}

func (m model) selectedSuggestionIsDirectory() bool {
	if !m.suggestionsAreFiles || len(m.suggestions) == 0 {
		return false
	}
	idx := clampInt(m.suggestionIdx, 0, len(m.suggestions)-1)
	return fileSuggestionIsDirectory(m.suggestions[idx])
}

func (m model) selectedCommandSuggestionRequiresInput() bool {
	if m.suggestionsAreFiles || len(m.suggestions) == 0 {
		return false
	}
	idx := clampInt(m.suggestionIdx, 0, len(m.suggestions)-1)
	return commandSelectionRequiresInput(m.suggestions[idx].Name)
}

func fileSuggestionIsDirectory(suggestion commandSuggestion) bool {
	return suggestion.Desc == "pasta" || strings.HasSuffix(suggestion.Name, "/")
}

func trailingAtToken(value string) (string, bool) {
	last := value
	if i := strings.LastIndexAny(value, " \t\n"); i >= 0 {
		last = value[i+1:]
	}
	if !strings.HasPrefix(last, "@") {
		return "", false
	}
	return last[1:], true
}

func replaceTrailingAtToken(value, path string) string {
	if i := strings.LastIndexAny(value, " \t\n"); i >= 0 {
		return value[:i+1] + path
	}
	return path
}

func (m model) leadingSpecialistSuggestions(value string, query *pathQuery) []commandSuggestion {
	if query == nil || len(m.agentOptions.Specialists) == 0 {
		return nil
	}
	runes := []rune(value)
	if query.StartIndex < 0 || query.StartIndex > len(runes) {
		return nil
	}
	if strings.TrimSpace(string(runes[:query.StartIndex])) != "" {
		return nil // "@" is not the first word: treat as a file reference
	}
	prefix := strings.ToLower(strings.TrimSpace(query.Query))
	out := make([]commandSuggestion, 0, len(m.agentOptions.Specialists))
	for _, spec := range m.agentOptions.Specialists {
		name := strings.TrimSpace(spec.Name)
		if name == "" {
			continue
		}
		if prefix != "" && !strings.HasPrefix(strings.ToLower(name), prefix) {
			continue
		}
		out = append(out, commandSuggestion{Name: "@" + name, Desc: strings.TrimSpace(spec.WhenToUse)})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (m model) completeSpecialistSuggestion(chosen string) model {
	state := m.fileSuggestionComposerState()
	query := extractPathQuery(state.text, state.cursor)
	if query == nil {
		m.input.SetValue(chosen + " ")
		m.input.CursorEnd()
		m.resetComposerFromInput()
		return m
	}
	return m.replaceComposerRangeWithPastePreviews(state, query.StartIndex, query.EndIndex, chosen+" ")
}

func expandSpecialistMention(prompt string, specialists []agent.SpecialistInfo) (string, bool) {
	trimmed := strings.TrimLeft(prompt, " \t")
	if !strings.HasPrefix(trimmed, "@") {
		return "", false
	}
	rest := trimmed[1:]
	name := rest
	task := ""
	if i := strings.IndexAny(rest, " \t\n"); i >= 0 {
		name = rest[:i]
		task = strings.TrimSpace(rest[i+1:])
	}
	if name = strings.TrimSpace(name); name == "" || task == "" {
		return "", false
	}
	matched := ""
	for _, spec := range specialists {
		if strings.EqualFold(strings.TrimSpace(spec.Name), name) {
			matched = strings.TrimSpace(spec.Name)
			break
		}
	}
	if matched == "" {
		return "", false
	}
	return "Use the Task tool to delegate this to the " + matched +
		" specialist, then report its result back to me:\n\n" + task, true
}

func completePathQueryWithTrailingSpace(value string, cursorPos int, selectedPath string, trailingSpace bool) (string, int) {
	query := extractPathQuery(value, cursorPos)
	suffix := ""
	if trailingSpace {
		suffix = " "
	}
	if query == nil {
		next := replaceTrailingAtToken(value, selectedPath) + suffix
		return next, len([]rune(next))
	}
	replacement := []rune(selectedPath + suffix)
	runes := []rune(value)
	out := make([]rune, 0, len(runes)-query.EndIndex+query.StartIndex+len(replacement))
	out = append(out, runes[:query.StartIndex]...)
	out = append(out, replacement...)
	out = append(out, runes[query.EndIndex:]...)
	return string(out), query.StartIndex + len(replacement)
}

const maxFileWalk = 4000

func fileSuggestions(cwd, partial string) []commandSuggestion {
	return fileSuggestionsBounded(cwd, partial, maxFileWalk)
}

func fileSuggestionsBounded(cwd, partial string, maxVisited int) []commandSuggestion {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return nil
	}
	index := cachedFileSuggestionsIndex(cwd, maxVisited)
	return rankedFileSuggestions(index, partial, maxFileSuggestions)
}

func cachedFileSuggestionsIndex(cwd string, maxVisited int) fileSuggestionIndex {
	key := filepath.Clean(cwd) + "\x00" + strconv.Itoa(maxVisited)
	now := time.Now()
	fileSuggestionIndexCache.Lock()
	if cached, ok := fileSuggestionIndexCache.entries[key]; ok && now.Before(cached.expiresAt) {
		fileSuggestionIndexCache.Unlock()
		return cached.index
	}
	fileSuggestionIndexCache.Unlock()

	index := buildFileSuggestionsIndex(cwd, maxVisited)
	fileSuggestionIndexCache.Lock()
	fileSuggestionIndexCache.entries[key] = cachedFileSuggestionIndex{index: index, expiresAt: now.Add(fileIndexTTL)}
	fileSuggestionIndexCache.Unlock()
	return index
}

func buildFileSuggestionsIndex(cwd string, maxVisited int) fileSuggestionIndex {
	index := fileSuggestionIndex{}
	visited := 0
	_ = filepath.WalkDir(cwd, func(currentPath string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if visited >= maxVisited {
			return fs.SkipAll
		}
		visited++
		if d.IsDir() {
			if currentPath != cwd && workspaceindex.ShouldSkipDir(d.Name()) {
				return fs.SkipDir
			}
			if currentPath != cwd {
				rel, relErr := filepath.Rel(cwd, currentPath)
				if relErr == nil {
					rel = filepath.ToSlash(rel)
					index.dirs = append(index.dirs, rel)
				}
			}
			return nil
		}
		rel, relErr := filepath.Rel(cwd, currentPath)
		if relErr != nil {
			rel = filepath.Base(currentPath)
		}
		rel = filepath.ToSlash(rel)
		if workspaceindex.ShouldSkipFile(rel) {
			return nil
		}
		index.files = append(index.files, rel)
		return nil
	})
	sort.Strings(index.files)
	sort.Strings(index.dirs)
	return index
}

func rankedFileSuggestions(index fileSuggestionIndex, partial string, limit int) []commandSuggestion {
	query := strings.ToLower(strings.TrimSpace(partial))
	candidates := make([]fileSuggestionCandidate, 0, len(index.files)+len(index.dirs))
	for _, file := range index.files {
		candidates = append(candidates, fileSuggestionCandidate{path: file})
	}
	for _, dir := range index.dirs {
		candidates = append(candidates, fileSuggestionCandidate{path: dir, isDir: true})
	}
	type scoredCandidate struct {
		candidate fileSuggestionCandidate
		score     int
	}
	scored := make([]scoredCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		score, ok := scoreFileSuggestion(candidate, query)
		if ok {
			scored = append(scored, scoredCandidate{candidate: candidate, score: score})
		}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		left, right := scored[i], scored[j]
		if left.score != right.score {
			return left.score < right.score
		}
		leftDepth := strings.Count(left.candidate.path, "/")
		rightDepth := strings.Count(right.candidate.path, "/")
		if leftDepth != rightDepth {
			return leftDepth < rightDepth
		}
		if left.candidate.isDir != right.candidate.isDir {
			return !left.candidate.isDir
		}
		return left.candidate.path < right.candidate.path
	})

	out := make([]commandSuggestion, 0, minInt(limit, len(scored)))
	for _, item := range scored {
		if len(out) >= limit {
			break
		}
		name := "@" + item.candidate.path
		desc := "arquivo"
		if item.candidate.isDir {
			name += "/"
			desc = "pasta"
		}
		out = append(out, commandSuggestion{Name: name, Desc: desc})
	}
	return out
}

func scoreFileSuggestion(candidate fileSuggestionCandidate, query string) (int, bool) {
	cleanPath := strings.TrimSuffix(filepath.ToSlash(candidate.path), "/")
	base := strings.ToLower(path.Base(cleanPath))
	full := strings.ToLower(cleanPath)
	depth := strings.Count(cleanPath, "/")
	dirPenalty := 0
	if candidate.isDir {
		dirPenalty = 5
	}
	if query == "" {
		return depth*20 + len(base)/8 + dirPenalty, true
	}
	switch {
	case base == query:
		return 0 + depth + dirPenalty, true
	case strings.HasPrefix(base, query):
		return 20 + depth + dirPenalty, true
	case strings.Contains(base, query):
		return 40 + depth + dirPenalty, true
	case strings.HasPrefix(full, query):
		return 60 + depth + dirPenalty, true
	case strings.Contains(full, query):
		return 80 + depth + dirPenalty, true
	default:
		if gap, ok := fuzzySubsequenceGap(full, query); ok {
			return 120 + gap + depth + dirPenalty, true
		}
		return 0, false
	}
}

func fuzzySubsequenceGap(value, query string) (int, bool) {
	if query == "" {
		return 0, true
	}
	valueRunes := []rune(value)
	gap := 0
	last := -1
	pos := 0
	for _, q := range query {
		found := -1
		for pos < len(valueRunes) {
			if valueRunes[pos] == q {
				found = pos
				pos++
				break
			}
			pos++
		}
		if found < 0 {
			return 0, false
		}
		if last >= 0 {
			gap += found - last - 1
		}
		last = found
	}
	return gap, true
}

func (m model) dismissSuggestions() model {
	if m.suggestionsAreFiles {
		state := m.fileSuggestionComposerState()
		if query := extractPathQuery(state.text, state.cursor); query != nil {
			m = m.replaceComposerRangeWithPastePreviews(state, query.StartIndex, query.EndIndex, "")
		}
	} else {
		m.clearComposer()
	}
	m.suggestions = nil
	m.suggestionIdx = 0
	m.suggestionScroll.unpin()
	m.suggestionsAreFiles = false
	m.commandPaletteOpen = false
	m.filePaletteOpen = false
	return m
}

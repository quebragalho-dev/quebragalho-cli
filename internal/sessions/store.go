package sessions

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/envstr"
	"github.com/quebragalho-dev/quebragalho-cli/internal/fsutil"
)

const (
	MetadataFile    = "metadata.json"
	EventsFile      = "events.jsonl"
	CachePrefixFile = "cache_prefix.json"
)

type EventType string

const (
	EventMessage            EventType = "message"
	EventToolCall           EventType = "tool_call"
	EventPermission         EventType = "permission"
	EventPermissionRequest  EventType = "permission_request"
	EventPermissionDecision EventType = "permission_decision"
	EventToolResult         EventType = "tool_result"
	EventProviderUsage      EventType = "provider_usage"
	EventUsage              EventType = EventProviderUsage
	EventError              EventType = "error"
	EventSessionCheckpoint  EventType = "session_checkpoint"
	EventSessionRewind      EventType = "session_rewind"
	EventCompaction         EventType = "session_compaction"
	EventSessionFork        EventType = "session_fork"
	EventSessionChild       EventType = "session_child"
	EventSpecialistStart    EventType = "specialist_start"
	EventSpecialistStop     EventType = "specialist_stop"
	EventSpecDraft          EventType = "spec_draft"
	EventSpecApproved       EventType = "spec_approved"
	EventSpecRejected       EventType = "spec_rejected"
	EventGoalCreated        EventType = "goal_created"
	EventGoalUpdated        EventType = "goal_updated"
	EventGoalCleared        EventType = "goal_cleared"
)

type SessionKind string

const (
	SessionKindFork      SessionKind = "fork"
	SessionKindChild     SessionKind = "child"
	SessionKindSide      SessionKind = "side"
	SessionKindSpecDraft SessionKind = "spec-draft"
	SessionKindSpecImpl  SessionKind = "spec-impl"
)

type SpecStatus string

const (
	SpecStatusDraft    SpecStatus = "draft"
	SpecStatusApproved SpecStatus = "approved"
	SpecStatusRejected SpecStatus = "rejected"
)

type GoalStatus string

const (
	GoalStatusActive        GoalStatus = "active"
	GoalStatusPaused        GoalStatus = "paused"
	GoalStatusBlocked       GoalStatus = "blocked"
	GoalStatusBudgetLimited GoalStatus = "budget_limited"
	GoalStatusUsageLimited  GoalStatus = "usage_limited"
	GoalStatusComplete      GoalStatus = "complete"
)

type Goal struct {
	Objective         string     `json:"objective"`
	Status            GoalStatus `json:"status"`
	StatusReason      string     `json:"statusReason,omitempty"`
	TokenBudget       int        `json:"tokenBudget,omitempty"`
	TokensUsed        int        `json:"tokensUsed,omitempty"`
	ContinuationCount int        `json:"continuationCount,omitempty"`
	ContinuationLimit int        `json:"continuationLimit,omitempty"`
	CreatedAt         string     `json:"createdAt"`
	UpdatedAt         string     `json:"updatedAt"`
}

type Metadata struct {
	SessionID           string      `json:"sessionId"`
	SessionKind         SessionKind `json:"sessionKind,omitempty"`
	Title               string      `json:"title,omitempty"`
	Cwd                 string      `json:"cwd,omitempty"`
	ModelID             string      `json:"modelId,omitempty"`
	Provider            string      `json:"provider,omitempty"`
	Tag                 string      `json:"tag,omitempty"`
	Depth               int         `json:"depth,omitempty"`
	ParentSessionID     string      `json:"parentSessionId,omitempty"`
	RootSessionID       string      `json:"rootSessionId,omitempty"`
	AgentName           string      `json:"agentName,omitempty"`
	TaskID              string      `json:"taskId,omitempty"`
	ForkedFromEventID   string      `json:"forkedFromEventId,omitempty"`
	ForkedFromSequence  int         `json:"forkedFromSequence,omitempty"`
	SpawnedFromEventID  string      `json:"spawnedFromEventId,omitempty"`
	SpawnedFromSequence int         `json:"spawnedFromSequence,omitempty"`
	SpecID              string      `json:"specId,omitempty"`
	SpecFilePath        string      `json:"specFilePath,omitempty"`
	SpecStatus          SpecStatus  `json:"specStatus,omitempty"`
	SpecDraftModelID    string      `json:"specDraftModelId,omitempty"`
	SpecDraftReasoning  string      `json:"specDraftReasoning,omitempty"`
	SpecUserComment     string      `json:"specUserComment,omitempty"`
	SpecRejectReason    string      `json:"specRejectReason,omitempty"`
	SpecSourceSessionID string      `json:"specSourceSessionId,omitempty"`
	SpecImplSessionID   string      `json:"specImplSessionId,omitempty"`
	Goal                *Goal       `json:"goal,omitempty"`
	CreatedAt           string      `json:"createdAt"`
	UpdatedAt           string      `json:"updatedAt"`
	EventCount          int         `json:"eventCount"`
	LastEventType       EventType   `json:"lastEventType,omitempty"`
}

type CreateInput struct {
	SessionID           string
	SessionKind         SessionKind
	Title               string
	Cwd                 string
	ModelID             string
	Provider            string
	Tag                 string
	Depth               int
	ParentSessionID     string
	RootSessionID       string
	AgentName           string
	TaskID              string
	ForkedFromEventID   string
	ForkedFromSequence  int
	SpawnedFromEventID  string
	SpawnedFromSequence int
	SpecID              string
	SpecFilePath        string
	SpecStatus          SpecStatus
	SpecDraftModelID    string
	SpecDraftReasoning  string
	SpecUserComment     string
	SpecRejectReason    string
	SpecSourceSessionID string
	SpecImplSessionID   string
	Goal                *Goal
}

type ForkInput struct {
	SessionID   string
	SessionKind SessionKind
	Title       string
	Cwd         string
	ModelID     string
	Provider    string
	Tag         string
}

type ChildInput struct {
	SessionID string
	Title     string
	Cwd       string
	ModelID   string
	Provider  string
	Tag       string
	Depth     int
	AgentName string
	TaskID    string
	Prompt    string
}

type TreeNode struct {
	Session  Metadata   `json:"session"`
	Children []TreeNode `json:"children"`
}

type AppendEventInput struct {
	Type    EventType
	Payload any
}

type preparedAppendEvent struct {
	Type    EventType
	Payload json.RawMessage
}

type RecordSpecInput struct {
	SpecID              string
	SpecFilePath        string
	SpecStatus          SpecStatus
	SpecDraftModelID    string
	SpecDraftReasoning  string
	SpecUserComment     string
	SpecRejectReason    string
	SpecSourceSessionID string
	SpecImplSessionID   string
}

type Event struct {
	ID        string          `json:"id"`
	SessionID string          `json:"sessionId"`
	Sequence  int             `json:"sequence"`
	Type      EventType       `json:"type"`
	CreatedAt string          `json:"createdAt"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

type StoreOptions struct {
	RootDir string
	Now     func() time.Time
	Env     map[string]string
}

type Store struct {
	RootDir      string
	now          func() time.Time
	locksMu      sync.Mutex
	sessionLocks map[string]*sync.Mutex
	idCounter    atomic.Uint64
}

var sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

func NewStore(options StoreOptions) *Store {
	rootDir := strings.TrimSpace(options.RootDir)
	if rootDir == "" {
		rootDir = DefaultRoot(options.Env)
	}
	now := options.Now
	if now == nil {
		now = time.Now
	}
	return &Store{RootDir: rootDir, now: now, sessionLocks: map[string]*sync.Mutex{}}
}

func DefaultRoot(env map[string]string) string {
	dataHome := strings.TrimSpace(envstr.Value(env, "XDG_DATA_HOME"))
	home := strings.TrimSpace(envstr.Value(env, "HOME"))
	if home == "" {
		if userHome, err := os.UserHomeDir(); err == nil {
			home = userHome
		}
	}
	base := dataHome
	if base == "" {
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "qg", "sessions")
}

func ValidSessionID(sessionID string) bool {
	return sessionIDPattern.MatchString(strings.TrimSpace(sessionID))
}

func (store *Store) Create(input CreateInput) (Metadata, error) {
	sessionID := strings.TrimSpace(input.SessionID)
	if sessionID == "" {
		sessionID = store.createID()
	}
	if !ValidSessionID(sessionID) {
		return Metadata{}, fmt.Errorf("invalid qg session id %q", input.SessionID)
	}
	if input.Depth < 0 {
		return Metadata{}, fmt.Errorf("invalid qg session depth %d", input.Depth)
	}

	timestamp := store.timestamp()
	session := Metadata{
		SessionID:           sessionID,
		SessionKind:         input.SessionKind,
		Title:               strings.TrimSpace(input.Title),
		Cwd:                 strings.TrimSpace(input.Cwd),
		ModelID:             strings.TrimSpace(input.ModelID),
		Provider:            strings.TrimSpace(input.Provider),
		Tag:                 strings.TrimSpace(input.Tag),
		Depth:               input.Depth,
		ParentSessionID:     strings.TrimSpace(input.ParentSessionID),
		RootSessionID:       strings.TrimSpace(input.RootSessionID),
		AgentName:           strings.TrimSpace(input.AgentName),
		TaskID:              strings.TrimSpace(input.TaskID),
		ForkedFromEventID:   strings.TrimSpace(input.ForkedFromEventID),
		ForkedFromSequence:  input.ForkedFromSequence,
		SpawnedFromEventID:  strings.TrimSpace(input.SpawnedFromEventID),
		SpawnedFromSequence: input.SpawnedFromSequence,
		SpecID:              strings.TrimSpace(input.SpecID),
		SpecFilePath:        strings.TrimSpace(input.SpecFilePath),
		SpecStatus:          normalizeSpecStatus(input.SpecStatus),
		SpecDraftModelID:    strings.TrimSpace(input.SpecDraftModelID),
		SpecDraftReasoning:  strings.TrimSpace(input.SpecDraftReasoning),
		SpecUserComment:     strings.TrimSpace(input.SpecUserComment),
		SpecRejectReason:    strings.TrimSpace(input.SpecRejectReason),
		SpecSourceSessionID: strings.TrimSpace(input.SpecSourceSessionID),
		SpecImplSessionID:   strings.TrimSpace(input.SpecImplSessionID),
		Goal:                cloneGoal(input.Goal),
		CreatedAt:           timestamp,
		UpdatedAt:           timestamp,
		EventCount:          0,
	}

	if err := os.MkdirAll(store.RootDir, 0o700); err != nil {
		return Metadata{}, fmt.Errorf("create qg session root: %w", err)
	}
	if err := os.Mkdir(store.sessionPath(sessionID), 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return Metadata{}, fmt.Errorf("qg session already exists: %s", sessionID)
		}
		return Metadata{}, fmt.Errorf("create qg session directory: %w", err)
	}
	if err := syncDir(store.RootDir); err != nil {
		return Metadata{}, fmt.Errorf("sync qg session root: %w", err)
	}
	if err := store.writeMetadata(session); err != nil {
		return Metadata{}, err
	}
	file, err := os.OpenFile(store.eventsPath(sessionID), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return Metadata{}, fmt.Errorf("create qg session events file: %w", err)
	}
	if err := file.Close(); err != nil {
		return Metadata{}, fmt.Errorf("close qg session events file: %w", err)
	}
	if err := syncDir(store.sessionPath(sessionID)); err != nil {
		return Metadata{}, fmt.Errorf("sync qg session dir: %w", err)
	}
	return session, nil
}

func (store *Store) Get(sessionID string) (*Metadata, error) {
	if !ValidSessionID(sessionID) {
		return nil, fmt.Errorf("invalid qg session id %q", sessionID)
	}
	session, err := store.loadSession(sessionID)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return &session, nil
}

func (store *Store) List() ([]Metadata, error) {
	if err := os.MkdirAll(store.RootDir, 0o700); err != nil {
		return nil, fmt.Errorf("create qg session root: %w", err)
	}
	entries, err := os.ReadDir(store.RootDir)
	if err != nil {
		return nil, fmt.Errorf("read qg session root: %w", err)
	}
	sessions := []Metadata{}
	for _, entry := range entries {
		if !entry.IsDir() || !ValidSessionID(entry.Name()) {
			continue
		}
		session, err := store.Get(entry.Name())
		if err != nil || session == nil {
			continue
		}
		sessions = append(sessions, *session)
	}
	sort.SliceStable(sessions, func(left int, right int) bool {
		if sessions[left].UpdatedAt == sessions[right].UpdatedAt {
			return sessions[left].SessionID < sessions[right].SessionID
		}
		return sessions[left].UpdatedAt > sessions[right].UpdatedAt
	})
	return sessions, nil
}

func (store *Store) Latest() (*Metadata, error) {
	sessions, err := store.List()
	if err != nil || len(sessions) == 0 {
		return nil, err
	}
	return &sessions[0], nil
}

func IsResumableKind(kind SessionKind) bool {
	switch kind {
	case "", SessionKindFork:
		return true
	default:
		return false
	}
}

func (store *Store) ListResumable() ([]Metadata, error) {
	all, err := store.List()
	if err != nil {
		return nil, err
	}
	resumable := make([]Metadata, 0, len(all))
	for _, session := range all {
		if IsResumableKind(session.SessionKind) {
			resumable = append(resumable, session)
		}
	}
	return resumable, nil
}

func (store *Store) LatestResumable() (*Metadata, error) {
	resumable, err := store.ListResumable()
	if err != nil || len(resumable) == 0 {
		return nil, err
	}
	return &resumable[0], nil
}

func (store *Store) Fork(parentSessionID string, input ForkInput) (Metadata, error) {
	if !ValidSessionID(parentSessionID) {
		return Metadata{}, fmt.Errorf("invalid qg session id %q", parentSessionID)
	}
	parent, err := store.Get(parentSessionID)
	if err != nil {
		return Metadata{}, err
	}
	if parent == nil {
		return Metadata{}, fmt.Errorf("qg session not found: %s", parentSessionID)
	}
	events, err := store.ReadEvents(parentSessionID)
	if err != nil {
		return Metadata{}, err
	}
	var last Event
	if len(events) > 0 {
		last = events[len(events)-1]
	}

	title := strings.TrimSpace(input.Title)
	if title == "" && parent.Title != "" {
		title = parent.Title + " (fork)"
	}
	kind := input.SessionKind
	if kind == "" {
		kind = SessionKindFork
	}
	if kind != SessionKindFork && kind != SessionKindSide {
		return Metadata{}, fmt.Errorf("invalid qg fork session kind %q", kind)
	}
	fork, err := store.Create(CreateInput{
		SessionID:          input.SessionID,
		SessionKind:        kind,
		Title:              title,
		Cwd:                envstr.FirstNonEmpty(input.Cwd, parent.Cwd),
		ModelID:            envstr.FirstNonEmpty(input.ModelID, parent.ModelID),
		Provider:           envstr.FirstNonEmpty(input.Provider, parent.Provider),
		Tag:                input.Tag,
		ParentSessionID:    parent.SessionID,
		RootSessionID:      envstr.FirstNonEmpty(parent.RootSessionID, parent.SessionID),
		ForkedFromEventID:  last.ID,
		ForkedFromSequence: last.Sequence,
	})
	if err != nil {
		return Metadata{}, err
	}
	copyInputs := []AppendEventInput{}
	for _, event := range events {
		if event.Type == EventUsage {
			continue
		}
		copyInputs = append(copyInputs, AppendEventInput{Type: event.Type, Payload: event.Payload})
	}
	if _, err := store.AppendEvents(fork.SessionID, copyInputs); err != nil {
		return Metadata{}, err
	}
	copied := len(copyInputs)
	if err := store.copyBlobs(parent.SessionID, fork.SessionID); err != nil {
		return Metadata{}, err
	}
	if _, err := store.AppendEvent(fork.SessionID, AppendEventInput{
		Type: EventSessionFork,
		Payload: map[string]any{
			"parentSessionId":    parent.SessionID,
			"parentEventCount":   parent.EventCount,
			"copiedEventCount":   copied,
			"forkedFromEventId":  last.ID,
			"forkedFromSequence": last.Sequence,
		},
	}); err != nil {
		return Metadata{}, err
	}
	loaded, err := store.loadSession(fork.SessionID)
	if err != nil {
		return Metadata{}, err
	}
	return loaded, nil
}

func (store *Store) RecordSpec(sessionID string, input RecordSpecInput) (Metadata, Event, error) {
	if !ValidSessionID(sessionID) {
		return Metadata{}, Event{}, fmt.Errorf("invalid qg session id %q", sessionID)
	}
	status := normalizeSpecStatus(input.SpecStatus)
	if status == "" {
		return Metadata{}, Event{}, fmt.Errorf("qg spec status is required")
	}
	unlock, err := store.lockSession(sessionID)
	if err != nil {
		return Metadata{}, Event{}, err
	}
	defer unlock()

	session, err := store.readMetadata(sessionID)
	if err != nil {
		return Metadata{}, Event{}, err
	}
	eventType, err := transitionSpecRecord(&session, input, status)
	if err != nil {
		return Metadata{}, Event{}, err
	}
	if err := store.writeMetadata(session); err != nil {
		return Metadata{}, Event{}, err
	}
	event, err := store.appendEventLocked(sessionID, AppendEventInput{
		Type: eventType,
		Payload: map[string]any{
			"specId":              session.SpecID,
			"specFilePath":        session.SpecFilePath,
			"specStatus":          session.SpecStatus,
			"specDraftModelId":    session.SpecDraftModelID,
			"specDraftReasoning":  session.SpecDraftReasoning,
			"specUserComment":     session.SpecUserComment,
			"specRejectReason":    session.SpecRejectReason,
			"specSourceSessionId": session.SpecSourceSessionID,
			"specImplSessionId":   session.SpecImplSessionID,
		},
	})
	if err != nil {
		return Metadata{}, Event{}, err
	}
	loaded, err := store.loadSession(sessionID)
	if err != nil {
		return Metadata{}, Event{}, err
	}
	return loaded, event, nil
}

func (store *Store) AppendEvent(sessionID string, input AppendEventInput) (Event, error) {
	events, err := store.AppendEvents(sessionID, []AppendEventInput{input})
	if err != nil {
		return Event{}, err
	}
	return events[0], nil
}

func (store *Store) AppendEvents(sessionID string, inputs []AppendEventInput) ([]Event, error) {
	if !ValidSessionID(sessionID) {
		return nil, fmt.Errorf("invalid qg session id %q", sessionID)
	}
	prepared, err := prepareAppendEventInputs(inputs)
	if err != nil {
		return nil, err
	}
	if len(prepared) == 0 {
		return []Event{}, nil
	}
	unlock, err := store.lockSession(sessionID)
	if err != nil {
		return nil, err
	}
	defer unlock()

	return store.appendPreparedEventsLocked(sessionID, prepared)
}

func (store *Store) AppendEventUnlessExists(sessionID string, input AppendEventInput, exists func([]Event) bool) (Event, bool, error) {
	if !ValidSessionID(sessionID) {
		return Event{}, false, fmt.Errorf("invalid qg session id %q", sessionID)
	}
	if strings.TrimSpace(string(input.Type)) == "" {
		return Event{}, false, fmt.Errorf("qg session event type is required")
	}
	unlock, err := store.lockSession(sessionID)
	if err != nil {
		return Event{}, false, err
	}
	defer unlock()

	if exists != nil {
		events, err := store.ReadEvents(sessionID)
		if err != nil {
			return Event{}, false, err
		}
		if exists(events) {
			return Event{}, false, nil
		}
	}
	event, err := store.appendEventLocked(sessionID, input)
	if err != nil {
		return Event{}, false, err
	}
	return event, true, nil
}

func (store *Store) appendEventLocked(sessionID string, input AppendEventInput) (Event, error) {
	prepared, err := prepareAppendEventInputs([]AppendEventInput{input})
	if err != nil {
		return Event{}, err
	}
	events, err := store.appendPreparedEventsLocked(sessionID, prepared)
	if err != nil {
		return Event{}, err
	}
	return events[0], nil
}

func (store *Store) appendPreparedEventsLocked(sessionID string, inputs []preparedAppendEvent) ([]Event, error) {
	if len(inputs) == 0 {
		return []Event{}, nil
	}
	session, err := store.readMetadata(sessionID)
	if err != nil {
		return nil, err
	}
	sequence := session.EventCount + 1
	if logSeq, err := store.lastEventSequence(sessionID); err == nil && logSeq >= sequence {
		sequence = logSeq + 1
	}
	events := make([]Event, 0, len(inputs))
	var batch bytes.Buffer
	for index, input := range inputs {
		timestamp := store.timestamp()
		event := Event{
			ID:        fmt.Sprintf("%s:%d", sessionID, sequence+index),
			SessionID: sessionID,
			Sequence:  sequence + index,
			Type:      input.Type,
			CreatedAt: timestamp,
			Payload:   input.Payload,
		}
		data, err := json.Marshal(event)
		if err != nil {
			return nil, fmt.Errorf("encode qg session event: %w", err)
		}
		batch.Write(data)
		batch.WriteByte('\n')
		events = append(events, event)
	}
	file, err := os.OpenFile(store.eventsPath(sessionID), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("append qg session event: %w", err)
	}
	if _, err := file.Write(batch.Bytes()); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("append qg session event: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("sync qg session event: %w", err)
	}
	if err := file.Close(); err != nil {
		return nil, fmt.Errorf("close qg session event file: %w", err)
	}
	last := events[len(events)-1]
	if session.EventCount == 0 {
		session.UpdatedAt = last.CreatedAt
		session.EventCount = last.Sequence
		session.LastEventType = last.Type
		if err := store.writeMetadata(session); err != nil {
			return nil, err
		}
	}
	return events, nil
}

func (store *Store) UpdateTitle(sessionID string, title string) (Metadata, error) {
	if !ValidSessionID(sessionID) {
		return Metadata{}, fmt.Errorf("invalid qg session id %q", sessionID)
	}
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return Metadata{}, fmt.Errorf("qg session title is required")
	}
	unlock, err := store.lockSession(sessionID)
	if err != nil {
		return Metadata{}, err
	}
	defer unlock()

	session, err := store.readMetadata(sessionID)
	if err != nil {
		return Metadata{}, err
	}
	if session.Title == trimmed {
		return store.reconcileMetadata(sessionID, session), nil
	}
	session.Title = trimmed
	if err := store.writeMetadata(session); err != nil {
		return Metadata{}, err
	}
	return store.reconcileMetadata(sessionID, session), nil
}

func (store *Store) UpdateTitleIfCurrent(sessionID string, expected string, title string) (Metadata, bool, error) {
	if !ValidSessionID(sessionID) {
		return Metadata{}, false, fmt.Errorf("invalid qg session id %q", sessionID)
	}
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return Metadata{}, false, fmt.Errorf("qg session title is required")
	}
	unlock, err := store.lockSession(sessionID)
	if err != nil {
		return Metadata{}, false, err
	}
	defer unlock()

	session, err := store.readMetadata(sessionID)
	if err != nil {
		return Metadata{}, false, err
	}
	if session.Title != strings.TrimSpace(expected) {
		return store.reconcileMetadata(sessionID, session), false, nil
	}
	if session.Title == trimmed {
		return store.reconcileMetadata(sessionID, session), true, nil
	}
	session.Title = trimmed
	if err := store.writeMetadata(session); err != nil {
		return Metadata{}, false, err
	}
	return store.reconcileMetadata(sessionID, session), true, nil
}

func (store *Store) UpdateModel(sessionID string, modelID string) (Metadata, error) {
	if !ValidSessionID(sessionID) {
		return Metadata{}, fmt.Errorf("invalid qg session id %q", sessionID)
	}
	modelID = strings.TrimSpace(modelID)
	unlock, err := store.lockSession(sessionID)
	if err != nil {
		return Metadata{}, err
	}
	defer unlock()

	session, err := store.readMetadata(sessionID)
	if err != nil {
		return Metadata{}, err
	}
	if session.ModelID == modelID {
		return store.reconcileMetadata(sessionID, session), nil
	}
	session.ModelID = modelID
	if err := store.writeMetadata(session); err != nil {
		return Metadata{}, err
	}
	return store.reconcileMetadata(sessionID, session), nil
}

func (store *Store) ReadEvents(sessionID string) ([]Event, error) {
	events, _, err := store.ReadEventsWithPresence(sessionID)
	return events, err
}

func (store *Store) ReadEventsWithPresence(sessionID string) ([]Event, bool, error) {
	if !ValidSessionID(sessionID) {
		return nil, false, fmt.Errorf("invalid qg session id %q", sessionID)
	}
	data, err := os.ReadFile(store.eventsPath(sessionID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []Event{}, false, nil
		}
		return nil, false, fmt.Errorf("read qg session events: %w", err)
	}
	tornTailPossible := len(data) > 0 && data[len(data)-1] != '\n'
	lines := bytes.Split(data, []byte{'\n'})
	lastNonEmpty := -1
	for index, line := range lines {
		if len(bytes.TrimSpace(line)) > 0 {
			lastNonEmpty = index
		}
	}
	events := []Event{}
	for index, line := range lines {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var event Event
		if err := json.Unmarshal(line, &event); err != nil {
			if index == lastNonEmpty && tornTailPossible {
				break
			}
			return nil, true, fmt.Errorf("invalid json in qg session %s %s at line %d: %w", sessionID, EventsFile, index+1, err)
		}
		events = append(events, event)
	}
	return events, true, nil
}

func (store *Store) timestamp() string {
	return store.now().UTC().Format(time.RFC3339)
}

func (store *Store) createID() string {
	timestamp := store.now().UTC()
	return fmt.Sprintf("qg_%s_%d_%d", timestamp.Format("20060102150405"), timestamp.UnixNano(), store.idCounter.Add(1))
}

func (store *Store) sessionLock(sessionID string) *sync.Mutex {
	store.locksMu.Lock()
	defer store.locksMu.Unlock()
	if store.sessionLocks == nil {
		store.sessionLocks = map[string]*sync.Mutex{}
	}
	lock := store.sessionLocks[sessionID]
	if lock == nil {
		lock = &sync.Mutex{}
		store.sessionLocks[sessionID] = lock
	}
	return lock
}

func (store *Store) lockSession(sessionID string) (func(), error) {
	mu := store.sessionLock(sessionID)
	mu.Lock()
	release, err := store.acquireFileLock(sessionID)
	if err != nil {
		mu.Unlock()
		return nil, err
	}
	return func() {
		release()
		mu.Unlock()
	}, nil
}

func (store *Store) lockPath(sessionID string) string {
	return filepath.Join(store.sessionPath(sessionID), "session.lock")
}

func (store *Store) sessionPath(sessionID string) string {
	return filepath.Join(store.RootDir, sessionID)
}

func (store *Store) metadataPath(sessionID string) string {
	return filepath.Join(store.sessionPath(sessionID), MetadataFile)
}

func (store *Store) eventsPath(sessionID string) string {
	return filepath.Join(store.sessionPath(sessionID), EventsFile)
}

func (store *Store) readMetadata(sessionID string) (Metadata, error) {
	data, err := os.ReadFile(store.metadataPath(sessionID))
	if err != nil {
		return Metadata{}, err
	}
	var session Metadata
	if err := json.Unmarshal(data, &session); err != nil {
		return Metadata{}, fmt.Errorf("invalid qg session metadata %s: %w", sessionID, err)
	}
	return session, nil
}

func (store *Store) WriteCachePrefixSnapshot(sessionID string, data []byte) error {
	if !sessionIDPattern.MatchString(sessionID) {
		return fmt.Errorf("invalid qg session id %q", sessionID)
	}
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil {
		return fmt.Errorf("invalid qg cache prefix snapshot: %w", err)
	}
	path := filepath.Join(store.sessionPath(sessionID), CachePrefixFile)
	tmpFile, err := os.CreateTemp(filepath.Dir(path), ".cache-prefix-*.tmp")
	if err != nil {
		return fmt.Errorf("create qg cache prefix snapshot temp file: %w", err)
	}
	tmp := tmpFile.Name()
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("close qg cache prefix snapshot temp file: %w", err)
	}
	if err := writeFileSync(tmp, data, 0o600); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("write qg cache prefix snapshot: %w", err)
	}
	if err := fsutil.RenameWithRetry(tmp, path, nil); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace qg cache prefix snapshot: %w", err)
	}
	if err := syncDir(filepath.Dir(path)); err != nil {
		return fmt.Errorf("sync qg cache prefix snapshot dir: %w", err)
	}
	return nil
}

func (store *Store) ReadCachePrefixSnapshot(sessionID string) ([]byte, error) {
	if !sessionIDPattern.MatchString(sessionID) {
		return nil, fmt.Errorf("invalid qg session id %q", sessionID)
	}
	data, err := os.ReadFile(filepath.Join(store.sessionPath(sessionID), CachePrefixFile))
	if err != nil {
		return nil, err
	}
	return data, nil
}

func (store *Store) writeMetadata(session Metadata) error {
	data, err := json.MarshalIndent(session, "", "  ")
	if err != nil {
		return fmt.Errorf("encode qg session metadata: %w", err)
	}
	path := store.metadataPath(session.SessionID)
	tmp := fmt.Sprintf("%s.tmp-%d", path, store.idCounter.Add(1))
	if err := writeFileSync(tmp, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write qg session metadata: %w", err)
	}
	if err := fsutil.RenameWithRetry(tmp, path, nil); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace qg session metadata: %w", err)
	}
	if err := syncDir(filepath.Dir(path)); err != nil {
		return fmt.Errorf("sync qg session dir: %w", err)
	}
	return nil
}

func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return nil
	}
	syncErr := d.Sync()
	closeErr := d.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

func writeFileSync(path string, data []byte, perm os.FileMode) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

func (store *Store) writeFileAtomicSync(path string, content []byte, perm os.FileMode) error {
	tmp := fmt.Sprintf("%s.tmp-%d", path, store.idCounter.Add(1))
	if err := writeFileSync(tmp, content, perm); err != nil {
		return err
	}
	if err := fsutil.RenameWithRetry(tmp, path, nil); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return syncDir(filepath.Dir(path))
}

type eventHead struct {
	sequence  int
	eventType EventType
	createdAt string
}

func (store *Store) lastEventHead(sessionID string) (eventHead, error) {
	file, err := os.Open(store.eventsPath(sessionID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return eventHead{}, nil
		}
		return eventHead{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return eventHead{}, err
	}
	size := info.Size()
	if size == 0 {
		return eventHead{}, nil
	}
	window := int64(64 * 1024)
	for {
		if window > size {
			window = size
		}
		buf := make([]byte, window)
		if _, err := file.ReadAt(buf, size-window); err != nil {
			return eventHead{}, err
		}
		lastNL := bytes.LastIndexByte(buf, '\n')
		if lastNL < 0 {
			if window >= size {
				return eventHead{}, nil
			}
			window *= 2
			continue
		}
		prevNL := bytes.LastIndexByte(buf[:lastNL], '\n')
		if prevNL < 0 && window < size {
			window *= 2
			continue
		}
		line := bytes.TrimSpace(buf[prevNL+1 : lastNL])
		if len(line) == 0 {
			return eventHead{}, nil
		}
		var probe struct {
			Sequence  int       `json:"sequence"`
			Type      EventType `json:"type"`
			CreatedAt string    `json:"createdAt"`
		}
		if err := json.Unmarshal(line, &probe); err != nil {
			events, rerr := store.ReadEvents(sessionID)
			if rerr != nil {
				return eventHead{}, rerr
			}
			var head eventHead
			for _, event := range events {
				if event.Sequence > head.sequence {
					head = eventHead{sequence: event.Sequence, eventType: event.Type, createdAt: event.CreatedAt}
				}
			}
			return head, nil
		}
		return eventHead{sequence: probe.Sequence, eventType: probe.Type, createdAt: probe.CreatedAt}, nil
	}
}

func (store *Store) lastEventSequence(sessionID string) (int, error) {
	head, err := store.lastEventHead(sessionID)
	return head.sequence, err
}

func (store *Store) reconcileMetadata(sessionID string, session Metadata) Metadata {
	head, err := store.lastEventHead(sessionID)
	if err != nil || head.sequence == 0 || head.sequence <= session.EventCount {
		return session
	}
	session.EventCount = head.sequence
	session.LastEventType = head.eventType
	if head.createdAt != "" {
		session.UpdatedAt = head.createdAt
	}
	return session
}

func (store *Store) loadSession(sessionID string) (Metadata, error) {
	session, err := store.readMetadata(sessionID)
	if err != nil {
		return Metadata{}, err
	}
	return store.reconcileMetadata(sessionID, session), nil
}

func rawPayload(payload any) (json.RawMessage, error) {
	if payload == nil {
		return nil, nil
	}
	if raw, ok := payload.(json.RawMessage); ok {
		copied := append(json.RawMessage{}, bytes.TrimSpace(raw)...)
		if len(copied) == 0 {
			return nil, nil
		}
		if !json.Valid(copied) {
			return nil, fmt.Errorf("invalid raw JSON payload")
		}
		return copied, nil
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode qg session payload: %w", err)
	}
	return data, nil
}

func prepareAppendEventInputs(inputs []AppendEventInput) ([]preparedAppendEvent, error) {
	prepared := make([]preparedAppendEvent, 0, len(inputs))
	for _, input := range inputs {
		if strings.TrimSpace(string(input.Type)) == "" {
			return nil, fmt.Errorf("qg session event type is required")
		}
		payload, err := rawPayload(input.Payload)
		if err != nil {
			return nil, err
		}
		prepared = append(prepared, preparedAppendEvent{
			Type:    input.Type,
			Payload: payload,
		})
	}
	return prepared, nil
}

func normalizeSpecStatus(status SpecStatus) SpecStatus {
	switch SpecStatus(strings.ToLower(strings.TrimSpace(string(status)))) {
	case SpecStatusDraft:
		return SpecStatusDraft
	case SpecStatusApproved:
		return SpecStatusApproved
	case SpecStatusRejected:
		return SpecStatusRejected
	default:
		return ""
	}
}

func specEventType(status SpecStatus) EventType {
	switch normalizeSpecStatus(status) {
	case SpecStatusApproved:
		return EventSpecApproved
	case SpecStatusRejected:
		return EventSpecRejected
	default:
		return EventSpecDraft
	}
}
